package wa

import (
	"bytes"
	"context"
	"testing"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"

	"whats-go/internal/model"
)

func eventOf(t *testing.T, e *itEnv, chat types.JID, id string) model.EventInfo {
	t.Helper()
	m := e.msg(chat, id)
	if m == nil || m.Type != model.TypeEvent {
		t.Fatalf("%s não é evento: %+v", id, m)
	}
	info, ok := model.ParseEvent(m)
	if !ok {
		t.Fatalf("%s: Extra inválido %q", id, m.Extra)
	}
	return info
}

// TestEventSend: a criação leva messageSecret (32 bytes) e os campos do evento; a validação
// barra evento sem nome, sem início ou com término antes do início.
func TestEventSend(t *testing.T) {
	e := newIT(t)
	var sent []*waE2E.Message
	f := func(_ types.JID, m *waE2E.Message) { sent = append(sent, m) }
	sendHook.Store(&f)
	t.Cleanup(func() { sendHook.Store(nil) })

	start := time.Date(2030, 12, 20, 12, 0, 0, 0, time.Local).Unix()
	for _, bad := range []model.EventInfo{{Start: start}, {Name: "x"}, {Name: "x", Start: start, End: start - 60}} {
		if err := e.c.SendEvent(tAna.String(), bad); err == nil {
			t.Errorf("evento inválido aceito: %+v", bad)
		}
	}
	if len(sent) != 0 {
		t.Fatalf("evento inválido foi enviado")
	}
	info := model.EventInfo{Name: "Churrasco", Description: "Cada um leva uma bebida", Location: "Rua das Flores, 100",
		Start: start, End: start + 6*3600, Guests: true, Reminder: true}
	_ = e.c.SendEvent(tAna.String(), info) // desconectado: grava e marca erro, mas monta a mensagem
	if len(sent) != 1 {
		t.Fatalf("enviadas: %d", len(sent))
	}
	x := sent[0].GetEventMessage()
	if x == nil || x.GetName() != "Churrasco" || x.GetStartTime() != start || x.GetEndTime() != start+6*3600 ||
		x.GetLocation().GetName() != "Rua das Flores, 100" || x.GetDescription() != "Cada um leva uma bebida" ||
		!x.GetExtraGuestsAllowed() || !x.GetHasReminder() || x.GetReminderOffsetSec() != 3600 || x.GetIsCanceled() {
		t.Errorf("EventMessage: %+v", x)
	}
	if len(sent[0].GetMessageContextInfo().GetMessageSecret()) != 32 {
		t.Error("evento sem messageSecret de 32 bytes")
	}
	ms, _ := e.st.MessagesBefore(tAna.String(), nil, 1)
	if len(ms) != 1 || ms[0].Type != model.TypeEvent || ms[0].Text != "Churrasco" || !ms[0].FromMe {
		t.Fatalf("evento gravado: %+v", ms)
	}
	if ch := e.chat(tAna); ch.LastPreview != "Evento: Churrasco" {
		t.Errorf("prévia: %q", ch.LastPreview)
	}
	if got, _ := model.ParseEvent(&ms[0]); got.Location != info.Location || got.End != info.End || !got.Guests || !got.Reminder {
		t.Errorf("Extra gravado: %+v", got)
	}
}

// TestEventLive: evento recebido, respostas cifradas (de outra pessoa, minha pelo celular,
// repetidas e fora de ordem, forjada), cancelamento só pelo autor e o meu cancelamento cifrado.
func TestEventLive(t *testing.T) {
	e := newIT(t)
	base := time.Now().Add(-time.Minute).Truncate(time.Second)
	ctx := context.Background()
	in := e.c.wa().DangerousInternals()
	start := time.Now().Add(48 * time.Hour).Unix()
	secret := bytes.Repeat([]byte{5}, 32)
	ev := &waE2E.EventMessage{Name: proto.String("Churrasco"), StartTime: proto.Int64(start),
		Location: &waE2E.LocationMessage{Name: proto.String("Rua A")}}
	e.inject(live(tGroup, tBeto, "EV1", base, &waE2E.Message{EventMessage: ev,
		MessageContextInfo: &waE2E.MessageContextInfo{MessageSecret: secret}}, withPush("Beto")))
	e.putSecret(tGroup, tBeto, "EV1", secret) // o que a whatsmeow faz ao decifrar o evento
	if info := eventOf(t, e, tGroup, "EV1"); info.Name != "Churrasco" || info.Start != start || info.Location != "Rua A" {
		t.Fatalf("evento: %+v", info)
	}
	evKey := mkey(tGroup, "EV1", false, tBeto)
	resp := func(from types.JID, id string, r waE2E.EventResponseMessage_EventResponseType, tsMS int64) *events.Message {
		plain, _ := proto.Marshal(&waE2E.EventResponseMessage{Response: r.Enum(), TimestampMS: proto.Int64(tsMS)})
		ct, iv, err := in.EncryptMsgSecret(ctx, from, tGroup, tBeto, "EV1", whatsmeow.EncSecretEventResponse, plain)
		must(t, err)
		return live(tGroup, from, id, base.Add(time.Second), &waE2E.Message{EncEventResponseMessage: &waE2E.EncEventResponseMessage{
			EventCreationMessageKey: evKey, EncPayload: ct, EncIV: iv}})
	}
	t0 := base.UnixMilli()
	e.inject(resp(tAna, "R1", waE2E.EventResponseMessage_MAYBE, t0+1000))
	e.inject(resp(tAna, "R2", waE2E.EventResponseMessage_GOING, t0+3000))
	e.inject(resp(tAna, "R3", waE2E.EventResponseMessage_NOT_GOING, t0+2000)) // atrasada: não vale
	// resposta forjada: a Carla manda o que foi cifrado pela Ana (a chave depende do remetente)
	forged := resp(tAna, "R4", waE2E.EventResponseMessage_NOT_GOING, t0+9000)
	forged.Info.Sender, forged.Info.ID = itCarla, "R4"
	e.inject(forged)
	// a minha, dada no celular (montada pelo mesmo código que envia daqui)
	evm := e.msg(tGroup, "EV1")
	mine, err := e.c.buildEventResponse(ctx, e.c.wa(), tGroup, evm, model.EventMaybe, t0+4000)
	must(t, err)
	e.inject(live(tGroup, tMe, "R5", base.Add(2*time.Second), mine))

	info := eventOf(t, e, tGroup, "EV1")
	if r := info.Responses[tAna.String()]; r.R != model.EventGoing || r.TS != t0+3000 {
		t.Errorf("resposta da Ana: %+v", r)
	}
	if r := info.Responses[tMe.String()]; r.R != model.EventMaybe {
		t.Errorf("minha resposta (celular): %+v (todas: %+v)", r, info.Responses)
	}
	if _, ok := info.Responses[itCarla.String()]; ok || len(info.Responses) != 2 {
		t.Errorf("resposta forjada aceita: %+v", info.Responses)
	}

	// cancelamento: a Ana não pode cancelar o evento do Beto; o Beto pode
	cancel := func(from types.JID, id string) *events.Message {
		c := proto.Clone(ev).(*waE2E.EventMessage)
		c.IsCanceled = proto.Bool(true)
		plain, _ := proto.Marshal(&waE2E.Message{EventMessage: c})
		ct, iv, err := in.EncryptMsgSecret(ctx, from, tGroup, tBeto, "EV1", whatsmeow.EncSecretEventEdit, plain)
		must(t, err)
		return live(tGroup, from, id, base.Add(3*time.Second), &waE2E.Message{SecretEncryptedMessage: &waE2E.SecretEncryptedMessage{
			TargetMessageKey: evKey, EncPayload: ct, EncIV: iv, SecretEncType: waE2E.SecretEncryptedMessage_EVENT_EDIT.Enum()}})
	}
	e.inject(cancel(tAna, "C1"))
	if eventOf(t, e, tGroup, "EV1").Canceled {
		t.Fatal("evento cancelado por quem não criou")
	}
	e.inject(cancel(tBeto, "C2"))
	info = eventOf(t, e, tGroup, "EV1")
	if !info.Canceled || len(info.Responses) != 2 || info.Name != "Churrasco" {
		t.Errorf("cancelamento pelo autor: %+v", info)
	}

	// o meu evento, cancelado pelo celular com a cifra que este app usa
	mySecret := bytes.Repeat([]byte{6}, 32)
	e.inject(live(tAna, tMe, "EV2", base, &waE2E.Message{EventMessage: &waE2E.EventMessage{Name: proto.String("Reunião"),
		StartTime: proto.Int64(start)}, MessageContextInfo: &waE2E.MessageContextInfo{MessageSecret: mySecret}}))
	e.putSecret(tAna, tMe, "EV2", mySecret)
	cm, err := e.c.buildEventCancel(ctx, e.c.wa(), tAna, e.msg(tAna, "EV2"))
	must(t, err)
	if cm.GetSecretEncryptedMessage().GetSecretEncType() != waE2E.SecretEncryptedMessage_EVENT_EDIT {
		t.Fatalf("cancelamento: %+v", cm)
	}
	e.inject(live(tAna, tMe, "C3", base.Add(time.Second), cm))
	if info := eventOf(t, e, tAna, "EV2"); !info.Canceled || info.Name != "Reunião" {
		t.Errorf("meu cancelamento: %+v", info)
	}
	if e.msg(tAna, "EV2").Edited {
		t.Error("cancelamento marcou o evento como editado")
	}
}

// TestEventHistory: evento do histórico com as respostas junto (repetidas: vale a mais recente),
// inclusive a minha.
func TestEventHistory(t *testing.T) {
	e := newIT(t)
	ts := time.Now().Add(-time.Hour)
	key := func(id string, fromMe bool, part types.JID) *waCommon.MessageKey {
		k := &waCommon.MessageKey{RemoteJID: proto.String(tGroup.String()), ID: proto.String(id), FromMe: proto.Bool(fromMe)}
		if !part.IsEmpty() {
			k.Participant = proto.String(part.String())
		}
		return k
	}
	r := func(id string, fromMe bool, who types.JID, x waE2E.EventResponseMessage_EventResponseType, ms int64) *waWeb.EventResponse {
		return &waWeb.EventResponse{EventResponseMessageKey: key(id, fromMe, who), TimestampMS: proto.Int64(ms),
			EventResponseMessage: &waE2E.EventResponseMessage{Response: x.Enum(), TimestampMS: proto.Int64(ms)}}
	}
	web := &waWeb.WebMessageInfo{
		Key: key("HEV1", false, tBeto), Participant: proto.String(tBeto.String()), MessageTimestamp: proto.Uint64(uint64(ts.Unix())),
		Message: &waE2E.Message{EventMessage: &waE2E.EventMessage{Name: proto.String("Aniversário"),
			StartTime: proto.Int64(ts.Add(72 * time.Hour).Unix()), ExtraGuestsAllowed: proto.Bool(true)}},
		EventResponses: []*waWeb.EventResponse{
			r("x1", false, tAna, waE2E.EventResponseMessage_GOING, 2000),
			r("x2", false, tAna, waE2E.EventResponseMessage_NOT_GOING, 1000), // mais antiga
			r("x3", true, types.EmptyJID, waE2E.EventResponseMessage_MAYBE, 1500),
		},
	}
	hs := &waHistorySync.HistorySync{SyncType: waHistorySync.HistorySync_INITIAL_BOOTSTRAP.Enum(),
		Conversations: []*waHistorySync.Conversation{{ID: proto.String(tGroup.String()), Name: proto.String("Grupo"),
			Messages: []*waHistorySync.HistorySyncMsg{{Message: web, MsgOrderID: proto.Uint64(1)}}}}}
	e.inject(&events.HistorySync{Data: hs})
	info := eventOf(t, e, tGroup, "HEV1")
	if info.Name != "Aniversário" || !info.Guests {
		t.Errorf("evento do histórico: %+v", info)
	}
	if info.Responses[tAna.String()].R != model.EventGoing || info.Responses[tMe.String()].R != model.EventMaybe || len(info.Responses) != 2 {
		t.Errorf("respostas do histórico: %+v", info.Responses)
	}
}
