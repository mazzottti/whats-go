package wa

import (
	"errors"
	"sync"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"

	"whats-go/internal/model"
)

// captureAddons troca o envio pela rede por fail (nil = sucesso) e registra cada proto.
func captureAddons(t *testing.T) (sent func() []*waE2E.Message, fail func(error)) {
	var mu sync.Mutex
	var got []*waE2E.Message
	var next error
	f := func(_ types.JID, msg *waE2E.Message) error {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, msg)
		err := next
		next = nil
		return err
	}
	addonSendHook.Store(&f)
	t.Cleanup(func() { addonSendHook.Store(nil) })
	return func() []*waE2E.Message {
			mu.Lock()
			defer mu.Unlock()
			return append([]*waE2E.Message(nil), got...)
		}, func(err error) {
			mu.Lock()
			next = err
			mu.Unlock()
		}
}

func pinnedIDs(t *testing.T, e *itEnv, chat types.JID) []string {
	t.Helper()
	ps, err := e.c.PinnedMessages(chat.String())
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, p := range ps {
		out = append(out, p.MsgID)
	}
	return out
}

func sameIDs(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func pinMsg(key *waCommon.MessageKey, pin bool, tsMS int64, secs uint32) *waE2E.Message {
	typ := waE2E.PinInChatMessage_UNPIN_FOR_ALL
	if pin {
		typ = waE2E.PinInChatMessage_PIN_FOR_ALL
	}
	m := &waE2E.Message{PinInChatMessage: &waE2E.PinInChatMessage{Key: key, Type: typ.Enum(), SenderTimestampMS: proto.Int64(tsMS)}}
	if secs > 0 {
		m.MessageContextInfo = &waE2E.MessageContextInfo{MessageAddOnDurationInSecs: proto.Uint32(secs)}
	}
	return m
}

func ephTxt(s string) *waE2E.Message {
	return &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String(s),
		ContextInfo: &waE2E.ContextInfo{Expiration: proto.Uint32(86400)}}}
}

func TestITPinSend(t *testing.T) {
	e := newIT(t)
	sent, fail := captureAddons(t)
	now := time.Now()
	for i, id := range []string{"m1", "m2", "m3", "m4"} {
		e.inject(live(tAna, tAna, id, now.Add(time.Duration(i-10)*time.Second), txt("oi "+id)))
	}
	if err := e.c.PinMessage(tAna.String(), "m1", 1234); !errors.Is(err, model.ErrPinDuration) {
		t.Fatalf("prazo inválido aceito: %v", err)
	}
	must(t, e.c.PinMessage(tAna.String(), "m1", 86400))
	got := sent()
	if len(got) != 1 {
		t.Fatalf("envios: %d", len(got))
	}
	pm := got[0].GetPinInChatMessage()
	if pm.GetType() != waE2E.PinInChatMessage_PIN_FOR_ALL || pm.GetKey().GetID() != "m1" || pm.GetKey().GetFromMe() ||
		pm.GetKey().GetRemoteJID() != tAna.String() || pm.GetSenderTimestampMS() < now.UnixMilli() {
		t.Fatalf("fixação enviada: %v", pm)
	}
	if d := got[0].GetMessageContextInfo().GetMessageAddOnDurationInSecs(); d != 86400 {
		t.Fatalf("prazo enviado: %d", d)
	}
	ps, _ := e.c.PinnedMessages(tAna.String())
	if len(ps) != 1 || ps[0].By != tMe.String() || ps[0].Until < now.Unix()+86400-5 || ps[0].Until > now.Unix()+86400+5 {
		t.Fatalf("fixada local: %+v", ps)
	}
	if countEv(e.log, func(ev model.EvPins) bool { return ev.ChatJID == tAna.String() }) == 0 {
		t.Fatal("sem EvPins")
	}
	if ms, _ := e.st.MessagesBefore(tAna.String(), nil, 1); len(ms) == 0 || ms[0].Type != model.TypeSystem || ms[0].Text != "Você fixou uma mensagem" {
		t.Fatalf("aviso de fixação: %+v", ms)
	}

	// limite de 3: a quarta tira a mais antiga
	must(t, e.c.PinMessage(tAna.String(), "m2", 604800))
	must(t, e.c.PinMessage(tAna.String(), "m3", 2592000))
	must(t, e.c.PinMessage(tAna.String(), "m4", 604800))
	if ids := pinnedIDs(t, e, tAna); !sameIDs(ids, []string{"m4", "m3", "m2"}) {
		t.Fatalf("limite de 3: %v", ids)
	}

	// desafixar: sem prazo
	must(t, e.c.UnpinMessage(tAna.String(), "m3"))
	got = sent()
	last := got[len(got)-1]
	if last.GetPinInChatMessage().GetType() != waE2E.PinInChatMessage_UNPIN_FOR_ALL || last.GetMessageContextInfo() != nil {
		t.Fatalf("desafixação enviada: %v", last)
	}
	if ids := pinnedIDs(t, e, tAna); !sameIDs(ids, []string{"m4", "m2"}) {
		t.Fatalf("depois de desafixar: %v", ids)
	}

	// envio falhou: volta ao anterior
	fail(errors.New("falha simulada"))
	if err := e.c.PinMessage(tAna.String(), "m1", 86400); err == nil {
		t.Fatal("falha de envio não devolveu erro")
	}
	if ids := pinnedIDs(t, e, tAna); !sameIDs(ids, []string{"m4", "m2"}) {
		t.Fatalf("depois da falha: %v", ids)
	}
	fail(errors.New("falha simulada"))
	if err := e.c.UnpinMessage(tAna.String(), "m4"); err == nil {
		t.Fatal("falha ao desafixar não devolveu erro")
	}
	if ids := pinnedIDs(t, e, tAna); !sameIDs(ids, []string{"m4", "m2"}) {
		t.Fatalf("depois da falha ao desafixar: %v", ids)
	}

	// apagada para todos deixa de estar fixada
	e.inject(live(tAna, tAna, "rv", now, &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
		Type: waE2E.ProtocolMessage_REVOKE.Enum(), Key: mkey(tAna, "m4", true, types.EmptyJID)}}))
	if ids := pinnedIDs(t, e, tAna); !sameIDs(ids, []string{"m2"}) {
		t.Fatalf("depois de apagar para todos: %v", ids)
	}
	if err := e.c.PinMessage(tAna.String(), "m4", 86400); !errors.Is(err, model.ErrPinRevoked) {
		t.Fatalf("fixar apagada: %v", err)
	}
	// apagada para mim também
	must(t, e.st.DeleteMessage(tAna.String(), "m2"))
	if ids := pinnedIDs(t, e, tAna); len(ids) != 0 {
		t.Fatalf("depois de apagar para mim: %v", ids)
	}
}

func TestITPinReceive(t *testing.T) {
	e := newIT(t)
	now := time.Now()
	e.inject(live(tAna, tAna, "a1", now.Add(-time.Minute), txt("da Ana")))
	e.inject(live(tAna, tMe, "a2", now.Add(-time.Minute), txt("minha")))
	// Ana fixa a minha mensagem (a chave é do ponto de vista dela)
	e.inject(live(tAna, tAna, "P1", now, pinMsg(mkey(tAna, "a2", false, types.EmptyJID), true, now.UnixMilli(), 2592000)))
	ps, _ := e.c.PinnedMessages(tAna.String())
	if len(ps) != 1 || ps[0].MsgID != "a2" || ps[0].By != tAna.String() || ps[0].Until != now.UnixMilli()/1000+2592000 {
		t.Fatalf("fixada recebida: %+v", ps)
	}
	if m := e.msg(tAna, "pin-P1"); m == nil || m.Type != model.TypeSystem || m.Text != "Ana Souza fixou uma mensagem" {
		t.Fatalf("aviso: %+v", m)
	}
	// do meu celular: fixa a da Ana sem prazo (vale o padrão de 7 dias)
	e.inject(live(tAna, tMe, "P2", now.Add(time.Second), pinMsg(mkey(tAna, "a1", false, types.EmptyJID), true, now.Add(time.Second).UnixMilli(), 0)))
	ps, _ = e.c.PinnedMessages(tAna.String())
	if len(ps) != 2 || ps[0].MsgID != "a1" || ps[0].By != tMe.String() || ps[0].Until != now.Add(time.Second).UnixMilli()/1000+pinDefaultSecs {
		t.Fatalf("fixada pelo celular: %+v", ps)
	}
	// desafixação mais velha que a fixação (fora de ordem) é ignorada
	e.inject(live(tAna, tAna, "U0", now.Add(-time.Hour), pinMsg(mkey(tAna, "a1", true, types.EmptyJID), false, now.Add(-time.Hour).UnixMilli(), 0)))
	if ids := pinnedIDs(t, e, tAna); len(ids) != 2 {
		t.Fatalf("desafixação velha aplicada: %v", ids)
	}
	e.inject(live(tAna, tAna, "U1", now.Add(2*time.Second), pinMsg(mkey(tAna, "a1", true, types.EmptyJID), false, now.Add(2*time.Second).UnixMilli(), 0)))
	if ids := pinnedIDs(t, e, tAna); !sameIDs(ids, []string{"a2"}) {
		t.Fatalf("desafixada: %v", ids)
	}
	// vencida: fixada há 25 horas por 24 horas
	old := now.Add(-25 * time.Hour)
	e.inject(live(tAna, tAna, "P3", now.Add(3*time.Second), pinMsg(mkey(tAna, "a1", true, types.EmptyJID), true, old.UnixMilli(), 86400)))
	if ids := pinnedIDs(t, e, tAna); !sameIDs(ids, []string{"a2"}) {
		t.Fatalf("vencida apareceu: %v", ids)
	}
}

func TestITPinGroupAdmin(t *testing.T) {
	e := newIT(t)
	sent, _ := captureAddons(t)
	now := time.Now()
	e.inject(live(tGroup, tAna, "g1", now.Add(-time.Minute), txt("no grupo")))
	// grupo restrito: só administradores (Beto) fixam
	e.c.groupPerms().Put(tGroup.String(), groupPerm{locked: true, admins: map[string]bool{tBeto.String(): true}, at: time.Now()})
	e.inject(live(tGroup, tAna, "GP1", now, pinMsg(mkey(tGroup, "g1", true, types.EmptyJID), true, now.UnixMilli(), 86400)))
	if ids := pinnedIDs(t, e, tGroup); len(ids) != 0 {
		t.Fatalf("fixação de quem não é admin aplicada: %v", ids)
	}
	if err := e.c.PinMessage(tGroup.String(), "g1", 86400); !errors.Is(err, model.ErrPinAdmin) {
		t.Fatalf("fixar sem ser admin: %v", err)
	}
	if len(sent()) != 0 {
		t.Fatal("enviou sem permissão")
	}
	e.inject(live(tGroup, tBeto, "GP2", now, pinMsg(mkey(tGroup, "g1", false, tAna), true, now.UnixMilli(), 86400)))
	if ids := pinnedIDs(t, e, tGroup); !sameIDs(ids, []string{"g1"}) {
		t.Fatalf("fixação do admin: %v", ids)
	}
	// grupo aberto: qualquer um
	e.c.groupPerms().Put(tGroup.String(), groupPerm{locked: false, at: time.Now()})
	must(t, e.c.PinMessage(tGroup.String(), "g1", 604800))
	pm := sent()[0].GetPinInChatMessage()
	if pm.GetKey().GetParticipant() != tAna.String() || pm.GetKey().GetFromMe() {
		t.Fatalf("chave em grupo: %v", pm.GetKey())
	}
}

func TestITKeep(t *testing.T) {
	e := newIT(t)
	sent, fail := captureAddons(t)
	now := time.Now()
	e.inject(live(tAna, tAna, "k1", now.Add(-time.Minute), ephTxt("temporária")))
	e.inject(live(tAna, tAna, "k2", now.Add(-time.Minute), txt("comum")))
	if k, _ := e.c.KeepOf(tAna.String(), "k1"); k == nil || k.Kept {
		t.Fatalf("temporária não registrada: %+v", k)
	}
	if err := e.c.KeepMessage(tAna.String(), "k2", true); !errors.Is(err, model.ErrNotEphemeral) {
		t.Fatalf("guardar comum: %v", err)
	}
	must(t, e.c.KeepMessage(tAna.String(), "k1", true))
	km := sent()[0].GetKeepInChatMessage()
	if km.GetKeepType() != waE2E.KeepType_KEEP_FOR_ALL || km.GetKey().GetID() != "k1" || km.GetKey().GetFromMe() || km.GetTimestampMS() < now.UnixMilli() {
		t.Fatalf("guardar enviado: %v", km)
	}
	if ids, _ := e.c.KeptIDs(tAna.String()); !sameIDs(ids, []string{"k1"}) {
		t.Fatalf("guardadas: %v", ids)
	}
	// falha ao desfazer: continua guardada
	fail(errors.New("falha simulada"))
	if err := e.c.KeepMessage(tAna.String(), "k1", false); err == nil {
		t.Fatal("falha não devolveu erro")
	}
	if k, _ := e.c.KeepOf(tAna.String(), "k1"); k == nil || !k.Kept {
		t.Fatalf("estado depois da falha: %+v", k)
	}
	must(t, e.c.KeepMessage(tAna.String(), "k1", false))
	got := sent()
	if got[len(got)-1].GetKeepInChatMessage().GetKeepType() != waE2E.KeepType_UNDO_KEEP_FOR_ALL {
		t.Fatal("desfazer enviado errado")
	}
	// Ana guarda e depois, como autora, desfaz: ninguém mais guarda
	keep := func(id string, sender types.JID, kt waE2E.KeepType, fromMe bool, ts time.Time) {
		e.inject(live(tAna, sender, id, ts, &waE2E.Message{KeepInChatMessage: &waE2E.KeepInChatMessage{
			Key: mkey(tAna, "k1", fromMe, types.EmptyJID), KeepType: kt.Enum(), TimestampMS: proto.Int64(ts.UnixMilli())}}))
	}
	keep("K1", tAna, waE2E.KeepType_KEEP_FOR_ALL, true, now.Add(time.Second))
	if k, _ := e.c.KeepOf(tAna.String(), "k1"); k == nil || !k.Kept || k.By != tAna.String() {
		t.Fatalf("guardada pela Ana: %+v", k)
	}
	keep("K2", tAna, waE2E.KeepType_UNDO_KEEP_FOR_ALL, true, now.Add(2*time.Second))
	if k, _ := e.c.KeepOf(tAna.String(), "k1"); k == nil || k.Kept || !k.Locked {
		t.Fatalf("desfeita pela autora: %+v", k)
	}
	if err := e.c.KeepMessage(tAna.String(), "k1", true); !errors.Is(err, model.ErrKeepLocked) {
		t.Fatalf("guardar depois da recusa: %v", err)
	}
	// minha mensagem temporária enviada: eu guardo; a Ana não pode desfazer o meu guardar
	e.inject(live(tAna, tMe, "k3", now, ephTxt("minha temporária")))
	must(t, e.c.KeepMessage(tAna.String(), "k3", true))
	if km := sent()[len(sent())-1].GetKeepInChatMessage(); !km.GetKey().GetFromMe() {
		t.Fatalf("chave da minha mensagem: %v", km.GetKey())
	}
	e.inject(live(tAna, tAna, "K3", now.Add(3*time.Second), &waE2E.Message{KeepInChatMessage: &waE2E.KeepInChatMessage{
		Key: mkey(tAna, "k3", false, types.EmptyJID), KeepType: waE2E.KeepType_UNDO_KEEP_FOR_ALL.Enum(), TimestampMS: proto.Int64(now.Add(3 * time.Second).UnixMilli())}}))
	if k, _ := e.c.KeepOf(tAna.String(), "k3"); k == nil || !k.Kept {
		t.Fatalf("desfazer de terceiro aplicado: %+v", k)
	}
}

func TestITKeepSentEphemeral(t *testing.T) {
	e := newIT(t)
	e.c.saveEph(tAna.String(), ephVal{86400, time.Now().Unix()})
	_ = e.c.SendText(tAna.String(), "vai sumir", model.SendOpts{}) // desconectado: fica com erro de envio
	ms, _ := e.st.MessagesBefore(tAna.String(), nil, 1)
	if len(ms) != 1 {
		t.Fatal("mensagem não gravada")
	}
	if k, _ := e.c.KeepOf(tAna.String(), ms[0].ID); k == nil {
		t.Fatal("minha mensagem temporária não foi registrada")
	}
}

func TestITPinKeepHistory(t *testing.T) {
	e := newIT(t)
	now := time.Now()
	key := func(id string, fromMe bool) *waCommon.MessageKey { return mkey(tAna, id, fromMe, types.EmptyJID) }
	ts := func(d time.Duration) *uint64 { return proto.Uint64(uint64(now.Add(d).Unix())) }
	conv := &waHistorySync.Conversation{ID: proto.String(tAna.String())}
	add := func(w *waWeb.WebMessageInfo) {
		conv.Messages = append(conv.Messages, &waHistorySync.HistorySyncMsg{Message: w})
	}
	// h1: fixada pela Ana (add-on na própria mensagem)
	add(&waWeb.WebMessageInfo{Key: key("h1", false), MessageTimestamp: ts(-time.Hour), Message: txt("um"),
		MessageAddOns: []*waWeb.MessageAddOn{{
			MessageAddOnType: waWeb.MessageAddOn_PIN_IN_CHAT.Enum(),
			MessageAddOn:     pinMsg(key("h1", false), true, now.Add(-30*time.Minute).UnixMilli(), 0),
			MessageAddOnKey:  key("ph1", false),
			AddOnContextInfo: &waWeb.MessageAddOnContextInfo{MessageAddOnDurationInSecs: proto.Uint32(86400)},
		}}})
	// h2: fixada por mim, informada pelo aviso (stub) com pinInChat
	add(&waWeb.WebMessageInfo{Key: key("h2", true), MessageTimestamp: ts(-50 * time.Minute), Message: txt("dois")})
	add(&waWeb.WebMessageInfo{Key: key("st2", true), MessageTimestamp: ts(-20 * time.Minute),
		MessageStubType: waWeb.WebMessageInfo_PINNED_MESSAGE_IN_CHAT.Enum(),
		PinInChat: &waWeb.PinInChat{Type: waWeb.PinInChat_PIN_FOR_ALL.Enum(), Key: key("h2", true),
			SenderTimestampMS:       proto.Int64(now.Add(-20 * time.Minute).UnixMilli()),
			MessageAddOnContextInfo: &waWeb.MessageAddOnContextInfo{MessageAddOnDurationInSecs: proto.Uint32(604800)}}})
	// h3: temporária guardada pela Ana
	add(&waWeb.WebMessageInfo{Key: key("h3", false), MessageTimestamp: ts(-10 * time.Minute), Message: ephTxt("três"),
		EphemeralDuration: proto.Uint32(86400),
		KeepInChat: &waWeb.KeepInChat{KeepType: waE2E.KeepType_KEEP_FOR_ALL.Enum(), Key: key("h3", false),
			DeviceJID: proto.String(tAna.String()), ClientTimestampMS: proto.Int64(now.Add(-5 * time.Minute).UnixMilli())}})
	// h4: temporária não guardada; h5: fixada pela própria mensagem de protocolo e depois desafixada
	add(&waWeb.WebMessageInfo{Key: key("h4", true), MessageTimestamp: ts(-9 * time.Minute), Message: ephTxt("quatro")})
	add(&waWeb.WebMessageInfo{Key: key("h5", false), MessageTimestamp: ts(-8 * time.Minute), Message: txt("cinco")})
	add(&waWeb.WebMessageInfo{Key: key("pp5", false), MessageTimestamp: ts(-7 * time.Minute),
		Message: pinMsg(key("h5", true), true, now.Add(-7*time.Minute).UnixMilli(), 86400)})
	add(&waWeb.WebMessageInfo{Key: key("up5", true), MessageTimestamp: ts(-6 * time.Minute),
		Message: pinMsg(key("h5", false), false, now.Add(-6*time.Minute).UnixMilli(), 0)})
	e.inject(&events.HistorySync{Data: &waHistorySync.HistorySync{
		SyncType: waHistorySync.HistorySync_INITIAL_BOOTSTRAP.Enum(), Conversations: []*waHistorySync.Conversation{conv}}})

	ps, _ := e.c.PinnedMessages(tAna.String())
	if len(ps) != 2 || ps[0].MsgID != "h2" || ps[0].By != tMe.String() || ps[1].MsgID != "h1" || ps[1].By != tAna.String() {
		t.Fatalf("fixadas do histórico: %+v", ps)
	}
	if ps[1].Until != now.Add(-30*time.Minute).UnixMilli()/1000+86400 {
		t.Fatalf("prazo do histórico: %+v", ps[1])
	}
	if k, _ := e.c.KeepOf(tAna.String(), "h3"); k == nil || !k.Kept || k.By != tAna.String() {
		t.Fatalf("guardada do histórico: %+v", k)
	}
	if k, _ := e.c.KeepOf(tAna.String(), "h4"); k == nil || k.Kept {
		t.Fatalf("temporária do histórico: %+v", k)
	}
	if k, _ := e.c.KeepOf(tAna.String(), "h1"); k != nil {
		t.Fatalf("comum vista como temporária: %+v", k)
	}
}
