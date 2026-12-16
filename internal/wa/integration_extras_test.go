package wa

// Integração dos recursos extras com store e mídia reais, sem rede: status a partir de
// eventos injetados, temporizador aplicado no envio, prévia de link e comportamento offline.

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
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

func jsonSize(v any) (int, error) {
	b, err := json.Marshal(v)
	return len(b), err
}

func writeFile(p string, b []byte) error { return os.WriteFile(p, b, 0o600) }

// captureSends registra o proto final de cada envio (sendStored) até o fim do teste.
func captureSends(t *testing.T) func() map[string]*waE2E.Message {
	var mu sync.Mutex
	got := map[string]*waE2E.Message{}
	f := func(chat types.JID, msg *waE2E.Message) {
		mu.Lock()
		got[chat.String()] = msg
		mu.Unlock()
	}
	sendHook.Store(&f)
	t.Cleanup(func() { sendHook.Store(nil) })
	return func() map[string]*waE2E.Message {
		mu.Lock()
		defer mu.Unlock()
		out := map[string]*waE2E.Message{}
		for k, v := range got {
			out[k] = v
		}
		return out
	}
}

func statusEv(sender types.JID, id string, ts time.Time, msg *waE2E.Message) *events.Message {
	return live(types.StatusBroadcastJID, sender, id, ts, msg)
}

func TestITStatus(t *testing.T) {
	e := newIT(t)
	now := time.Now()
	mk, sha := mediaFields()
	img := &waE2E.Message{ImageMessage: &waE2E.ImageMessage{
		URL: proto.String("https://mmg.whatsapp.net/x"), DirectPath: proto.String("/v/x"), MediaKey: mk,
		FileSHA256: sha, FileEncSHA256: sha, FileLength: proto.Uint64(1234), Mimetype: proto.String("image/jpeg"),
		Caption: proto.String("praia"), JPEGThumbnail: tinyJPEG,
	}}
	textSt := &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("bom dia"),
		BackgroundArgb: proto.Uint32(0xFF7ACBA5), Font: waE2E.ExtendedTextMessage_FB_SCRIPT.Enum()}}
	e.inject(
		statusEv(tAna, "S1", now.Add(-2*time.Hour), textSt),
		statusEv(tAna, "S2", now.Add(-time.Hour), img),
		statusEv(tAna, "S2", now.Add(-time.Hour), img), // repetido
		statusEv(tBeto, "S3", now.Add(-25*time.Hour), txt("velho demais")),
		statusEv(itCarlaL, "S4", now.Add(-30*time.Minute), &waE2E.Message{AudioMessage: &waE2E.AudioMessage{
			URL: proto.String("https://mmg.whatsapp.net/a"), DirectPath: proto.String("/v/a"), MediaKey: mk,
			FileSHA256: sha, FileEncSHA256: sha, PTT: proto.Bool(true), Mimetype: proto.String("audio/ogg; codecs=opus")}}),
		statusEv(tBeto, "S5", now.Add(-10*time.Minute), &waE2E.Message{ReactionMessage: &waE2E.ReactionMessage{
			Key: mkey(types.StatusBroadcastJID, "S1", false, tAna), Text: proto.String("❤")}}), // ignorado
		statusEv(tMe, "S6", now.Add(-5*time.Minute), txt("meu status")),
	)
	// nada disso vira conversa
	if ch := e.chat(types.StatusBroadcastJID); ch != nil {
		t.Fatalf("status@broadcast virou conversa: %+v", ch)
	}
	feeds, err := e.c.StatusFeeds()
	if err != nil {
		t.Fatal(err)
	}
	byS := map[string]model.StatusFeed{}
	for _, f := range feeds {
		byS[f.SenderJID] = f
	}
	if len(feeds) != 3 || feeds[0].SenderJID != tMe.String() || feeds[0].Name != "Meu status" {
		t.Fatalf("feeds: %+v", feeds)
	}
	ana := byS[tAna.String()]
	if ana.Name != "Ana Souza" || len(ana.Items) != 2 || ana.Items[0].ID != "S1" || ana.Items[1].ID != "S2" {
		t.Fatalf("Ana: %+v", ana)
	}
	if it := ana.Items[0]; it.Type != model.TypeText || it.Text != "bom dia" || it.Extra != `{"bg":"#7acba5","font":2}` || it.Seen {
		t.Errorf("texto: %+v", it)
	}
	if it := ana.Items[1]; it.Type != model.TypeImage || it.Text != "praia" || len(it.Thumb) == 0 || it.MediaPath != "" {
		t.Errorf("imagem: %+v", it)
	}
	// Carla veio pelo LID e foi normalizada para o número
	if carla, ok := byS[itCarla.String()]; !ok || carla.Items[0].Type != model.TypeVoice {
		t.Errorf("Carla: %+v", byS)
	}
	if !byS[tMe.String()].Items[0].Seen {
		t.Error("status próprio deveria estar visto")
	}
	if n := countEv(e.log, func(v model.EvStatus) bool { return v.SenderJID == tAna.String() }); n != 2 {
		t.Errorf("EvStatus da Ana: %d", n)
	}

	// visto offline: marca aqui e avisa que o recibo não saiu
	err = e.c.MarkStatusSeen(context.Background(), tAna.String(), "S1")
	if !errors.Is(err, errNotConnected) {
		t.Errorf("MarkStatusSeen offline: %v", err)
	}
	feeds, _ = e.c.StatusFeeds()
	for _, f := range feeds {
		if f.SenderJID == tAna.String() && !f.Items[0].Seen {
			t.Error("S1 deveria estar visto")
		}
	}
	// com confirmações de leitura desligadas no app, não tenta enviar recibo
	must(t, e.st.SetSetting(model.SetReadReceipts, "0"))
	if err := e.c.MarkStatusSeen(context.Background(), tAna.String(), "S2"); err != nil {
		t.Errorf("MarkStatusSeen sem recibos: %v", err)
	}
	must(t, e.st.SetSetting(model.SetReadReceipts, "1"))
	if _, err := e.c.DownloadStatus(context.Background(), tAna.String(), "S2"); !errors.Is(err, errNotConnected) {
		t.Errorf("DownloadStatus offline: %v", err)
	}
	if _, err := e.c.DownloadStatus(context.Background(), tAna.String(), "S1"); err == nil {
		t.Error("status de texto não tem mídia")
	}
	if err := e.c.MarkStatusSeen(context.Background(), tAna.String(), "NAO"); !errors.Is(err, errStatusNotFound) {
		t.Errorf("inexistente: %v", err)
	}

	// apagado pelo autor
	e.inject(statusEv(tAna, "R1", now, &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
		Type: waE2E.ProtocolMessage_REVOKE.Enum(), Key: mkey(types.StatusBroadcastJID, "S2", false, tAna)}}))
	feeds, _ = e.c.StatusFeeds()
	for _, f := range feeds {
		if f.SenderJID == tAna.String() && len(f.Items) != 1 {
			t.Errorf("revogado continua: %+v", f.Items)
		}
	}

	// expiração: item que passou de 24 h some na próxima leitura
	must(t, e.c.updateStatus(func(d *statusDoc) bool {
		d.Feeds[tAna.String()][0].TS = now.Add(-25 * time.Hour).Unix()
		return true
	}))
	feeds, _ = e.c.StatusFeeds()
	for _, f := range feeds {
		if f.SenderJID == tAna.String() {
			t.Errorf("Ana deveria ter sumido: %+v", f)
		}
	}

	// histórico: conversa status@broadcast vai para o feed, não para a lista de conversas
	hs := &waHistorySync.HistorySync{SyncType: waHistorySync.HistorySync_INITIAL_BOOTSTRAP.Enum(),
		Conversations: []*waHistorySync.Conversation{{
			ID: proto.String(types.StatusBroadcastJID.String()),
			Messages: []*waHistorySync.HistorySyncMsg{
				{Message: &waWeb.WebMessageInfo{
					Key: &waCommon.MessageKey{RemoteJID: proto.String(types.StatusBroadcastJID.String()), ID: proto.String("H1"),
						Participant: proto.String(tBeto.String())},
					MessageTimestamp: proto.Uint64(uint64(now.Add(-3 * time.Hour).Unix())),
					Message:          txt("do histórico"),
				}},
				{Message: &waWeb.WebMessageInfo{
					Key: &waCommon.MessageKey{RemoteJID: proto.String(types.StatusBroadcastJID.String()), ID: proto.String("H2"),
						Participant: proto.String(tBeto.String())},
					MessageTimestamp: proto.Uint64(uint64(now.Add(-48 * time.Hour).Unix())),
					Message:          txt("antigo"),
				}},
			},
		}}}
	e.inject(&events.HistorySync{Data: hs})
	if ch := e.chat(types.StatusBroadcastJID); ch != nil {
		t.Fatal("histórico de status virou conversa")
	}
	feeds, _ = e.c.StatusFeeds()
	found := false
	for _, f := range feeds {
		if f.SenderJID == tBeto.String() {
			found = len(f.Items) == 1 && f.Items[0].ID == "H1" && f.Items[0].Text == "do histórico"
		}
	}
	if !found {
		t.Errorf("status do histórico: %+v", feeds)
	}
	// o arquivo persiste (outra instância leria o mesmo)
	if _, err := os.Stat(e.c.statusPath()); err != nil {
		t.Error(err)
	}
}

func TestITEphemeralOnSend(t *testing.T) {
	e := newIT(t)
	sent := captureSends(t)
	now := time.Now()

	// mensagem recebida com Expiration liga o temporizador da conversa
	e.inject(live(tAna, tAna, "E1", now, &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
		Text: proto.String("sumirá"), ContextInfo: &waE2E.ContextInfo{Expiration: proto.Uint32(604800),
			EphemeralSettingTimestamp: proto.Int64(now.Add(-time.Hour).Unix())}}}))
	if got := e.c.ephemeralSecs(tAna.String()); got != 604800 {
		t.Fatalf("temporizador da Ana: %d", got)
	}
	if v := e.c.setting(ephKeyPrefix + tAna.String()); !strings.HasPrefix(v, "604800:") {
		t.Errorf("setting: %q", v)
	}
	// offline: grava como erro, mas o proto montado já leva a expiração
	if err := e.c.SendText(tAna.String(), "resposta", model.SendOpts{QuotedID: "E1"}); !errors.Is(err, errNotConnected) {
		t.Errorf("SendText offline: %v", err)
	}
	msg := sent()[tAna.String()]
	ci := msg.GetExtendedTextMessage().GetContextInfo()
	if ci.GetExpiration() != 604800 || ci.GetStanzaID() != "E1" || ci.GetEphemeralSettingTimestamp() != now.Add(-time.Hour).Unix() {
		t.Errorf("texto enviado sem expiração: %v", msg)
	}
	if err := e.c.SendLocation(tAna.String(), -23.5, -46.6, "SP", model.SendOpts{}); err == nil {
		t.Error("SendLocation offline deveria falhar")
	}
	if got := sent()[tAna.String()].GetLocationMessage().GetContextInfo().GetExpiration(); got != 604800 {
		t.Errorf("localização: %d", got)
	}
	// indício mais antigo que a mudança registrada não troca o temporizador
	e.inject(live(tAna, tAna, "E2", now, &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
		Text: proto.String("velho"), ContextInfo: &waE2E.ContextInfo{Expiration: proto.Uint32(86400),
			EphemeralSettingTimestamp: proto.Int64(now.Add(-48 * time.Hour).Unix())}}}))
	if got := e.c.ephemeralSecs(tAna.String()); got != 604800 {
		t.Errorf("indício antigo trocou o temporizador: %d", got)
	}
	// desligado pela outra pessoa (mensagem de protocolo)
	e.inject(live(tAna, tAna, "E3", now.Add(time.Second), &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
		Type: waE2E.ProtocolMessage_EPHEMERAL_SETTING.Enum(), EphemeralExpiration: proto.Uint32(0)}}))
	if got := e.c.ephemeralSecs(tAna.String()); got != 0 {
		t.Errorf("deveria ter desligado: %d", got)
	}
	_ = e.c.SendText(tAna.String(), "normal", model.SendOpts{})
	if m := sent()[tAna.String()]; m.GetConversation() != "normal" || contextOf(m).GetExpiration() != 0 {
		t.Errorf("sem temporizador: %v", m)
	}

	// grupo: aviso de GroupInfo liga e desliga
	e.inject(live(tGroup, tBeto, "G0", now, txt("oi")))
	e.inject(&events.GroupInfo{JID: tGroup, Timestamp: now, Ephemeral: &types.GroupEphemeral{IsEphemeral: true, DisappearingTimer: 86400}})
	_ = e.c.SendText(tGroup.String(), "no grupo", model.SendOpts{})
	if got := contextOf(sent()[tGroup.String()]).GetExpiration(); got != 86400 {
		t.Errorf("grupo: %d", got)
	}
	e.inject(&events.GroupInfo{JID: tGroup, Timestamp: now.Add(time.Minute), Ephemeral: &types.GroupEphemeral{IsEphemeral: false}})
	if got := e.c.ephemeralSecs(tGroup.String()); got != 0 {
		t.Errorf("grupo desligado: %d", got)
	}

	// histórico traz o temporizador da conversa
	hs := &waHistorySync.HistorySync{SyncType: waHistorySync.HistorySync_INITIAL_BOOTSTRAP.Enum(),
		Conversations: []*waHistorySync.Conversation{{
			ID: proto.String(tBeto.String()), EphemeralExpiration: proto.Uint32(7776000),
			EphemeralSettingTimestamp: proto.Int64(now.Add(-time.Hour).Unix()),
			Messages: []*waHistorySync.HistorySyncMsg{{Message: &waWeb.WebMessageInfo{
				Key:              &waCommon.MessageKey{RemoteJID: proto.String(tBeto.String()), ID: proto.String("HB1")},
				MessageTimestamp: proto.Uint64(uint64(now.Add(-time.Hour).Unix())), Message: txt("antiga"),
			}}},
		}}}
	e.inject(&events.HistorySync{Data: hs})
	if got := e.c.ephemeralSecs(tBeto.String()); got != 7776000 {
		t.Errorf("histórico: %d", got)
	}
	// o perfil local informa o temporizador
	p, err := e.c.ContactProfile(context.Background(), tBeto.String())
	if err != nil || p.Ephemeral != 7776000 || p.Name != "Beto" || p.Phone == "" {
		t.Errorf("perfil: %+v %v", p, err)
	}
}

func TestITLinkPreviewOnSend(t *testing.T) {
	e := newIT(t)
	sent := captureSends(t)
	// prévia explícita
	err := e.c.SendTextWithPreview(tAna.String(), "olha https://exemplo.com/a", model.SendOpts{}, "Exemplo", "Descrição", tinyJPEG)
	if !errors.Is(err, errNotConnected) {
		t.Errorf("offline: %v", err)
	}
	x := sent()[tAna.String()].GetExtendedTextMessage()
	if x.GetMatchedText() != "https://exemplo.com/a" || x.GetTitle() != "Exemplo" || len(x.GetJPEGThumbnail()) == 0 {
		t.Errorf("prévia: %v", x)
	}
	ms, _ := e.st.MessagesBefore(tAna.String(), nil, 1)
	if len(ms) != 1 || !strings.Contains(ms[0].Extra, `"title":"Exemplo"`) || len(ms[0].Thumb) == 0 || ms[0].Status != model.StatusError {
		t.Errorf("gravada: %+v", ms)
	}
	// prévia já buscada pela UI é usada pelo SendText comum
	e.c.x.previews.Put("https://exemplo.com/b", linkPreview{title: "Cacheada", desc: "d"})
	_ = e.c.SendText(tAna.String(), "e esta: https://exemplo.com/b.", model.SendOpts{})
	if got := sent()[tAna.String()].GetExtendedTextMessage().GetTitle(); got != "Cacheada" {
		t.Errorf("SendText com prévia em cache: %q", got)
	}
	// sem URL: texto comum
	_ = e.c.SendTextWithPreview(tAna.String(), "sem link", model.SendOpts{}, "T", "D", nil)
	if got := sent()[tAna.String()].GetConversation(); got != "sem link" {
		t.Errorf("sem URL: %v", sent()[tAna.String()])
	}
}

// TestITExtrasOffline: com a conta pareada e sem conexão, cada método devolve erro claro
// (ou dado local), sem pânico e sem travar.
func TestITExtrasOffline(t *testing.T) {
	e := newIT(t)
	img := t.TempDir() + "/f.png"
	must(t, writeFile(img, testPNG(t, 50, 50)))
	ctx := context.Background()
	tr, fa := true, false
	calls := map[string]func() error{
		"SetMyName":          func() error { return e.c.SetMyName(ctx, "Novo") },
		"SetMyAbout":         func() error { return e.c.SetMyAbout(ctx, "recado") },
		"SetMyAvatar":        func() error { return e.c.SetMyAvatar(ctx, img) },
		"SetMyAvatarRemove":  func() error { return e.c.SetMyAvatar(ctx, "") },
		"Block":              func() error { return e.c.Block(ctx, tAna.String(), true) },
		"Blocked":            func() error { _, err := e.c.Blocked(ctx); return err },
		"CheckPhone":         func() error { _, _, err := e.c.CheckPhone(ctx, "(11) 98888-7777"); return err },
		"CreateGroup":        func() error { _, err := e.c.CreateGroup(ctx, "G", []string{tAna.String(), "21977776666"}); return err },
		"LeaveGroup":         func() error { return e.c.LeaveGroup(ctx, tGroup.String()) },
		"SetGroupName":       func() error { return e.c.SetGroupName(ctx, tGroup.String(), "N") },
		"SetGroupTopic":      func() error { return e.c.SetGroupTopic(ctx, tGroup.String(), "T") },
		"SetGroupAvatar":     func() error { return e.c.SetGroupAvatar(ctx, tGroup.String(), img) },
		"UpdateParticipants": func() error { return e.c.UpdateParticipants(ctx, tGroup.String(), []string{tAna.String()}, "add") },
		"GroupInviteLink":    func() error { _, err := e.c.GroupInviteLink(ctx, tGroup.String(), false); return err },
		"JoinGroupLink": func() error {
			_, err := e.c.JoinGroupLink(ctx, "https://chat.whatsapp.com/AbCdEfGhIjKlMn12")
			return err
		},
		"SetGroupSettings": func() error { return e.c.SetGroupSettings(ctx, tGroup.String(), &tr, &fa) },
		"SetEphemeral":     func() error { return e.c.SetEphemeral(ctx, tAna.String(), 86400) },
		"ClearChat":        func() error { return e.c.ClearChat(ctx, tAna.String()) },
		"PostTextStatus":   func() error { return e.c.PostTextStatus(ctx, "oi") },
		"PostMediaStatus":  func() error { return e.c.PostMediaStatus(ctx, img, model.TypeImage, "") },
		"GetPrivacy":       func() error { _, err := e.c.GetPrivacy(ctx); return err },
		"SetPrivacy":       func() error { return e.c.SetPrivacy(ctx, "last", "contacts") },
	}
	for name, f := range calls {
		t.Run(name, func(t *testing.T) {
			err := runGuarded(t, f)
			if !errors.Is(err, errNotConnected) {
				t.Errorf("%s: quer erro de não conectado, veio %v", name, err)
			}
		})
	}
	// validação antes da rede
	invalid := map[string]func() error{
		"nome vazio":         func() error { return e.c.SetMyName(ctx, " ") },
		"nome longo":         func() error { return e.c.SetMyName(ctx, strings.Repeat("a", 26)) },
		"telefone":           func() error { _, _, err := e.c.CheckPhone(ctx, "abc"); return err },
		"não é grupo":        func() error { return e.c.LeaveGroup(ctx, tAna.String()) },
		"ação":               func() error { return e.c.UpdateParticipants(ctx, tGroup.String(), []string{tAna.String()}, "kick") },
		"timer":              func() error { return e.c.SetEphemeral(ctx, tAna.String(), 3600) },
		"privacidade campo":  func() error { return e.c.SetPrivacy(ctx, "xyz", "all") },
		"privacidade valor":  func() error { return e.c.SetPrivacy(ctx, "online", "contacts") },
		"status vazio":       func() error { return e.c.PostTextStatus(ctx, "  ") },
		"status tipo":        func() error { return e.c.PostMediaStatus(ctx, img, model.TypeDocument, "") },
		"link":               func() error { _, err := e.c.JoinGroupLink(ctx, "https://exemplo.com/x"); return err },
		"avatar inexistente": func() error { return e.c.SetMyAvatar(ctx, "/nao/existe.png") },
	}
	for name, f := range invalid {
		if err := runGuarded(t, f); err == nil || errors.Is(err, errNotConnected) {
			t.Errorf("%s: quer erro de validação, veio %v", name, err)
		}
	}
	// leitura local funciona offline
	p, err := e.c.MyProfile(ctx)
	if err != nil || p.JID != tMe.String() || p.Name != "Eu" || p.Phone == "" {
		t.Errorf("MyProfile offline: %+v %v", p, err)
	}
	p, err = e.c.ContactProfile(ctx, itCarlaL.String())
	if err != nil || p.JID != itCarla.String() || p.Name != "Carlinha" {
		t.Errorf("ContactProfile offline: %+v %v", p, err)
	}
	if _, err := e.c.StatusFeeds(); err != nil {
		t.Error(err)
	}
	// pareamento por código: conta já vinculada / laço parado
	if _, err := e.c.PairPhone(ctx, "11988887777"); err == nil {
		t.Error("PairPhone sem laço de conexão deveria falhar")
	}
}

// TestExtrasUnpaired: sem conta vinculada, tudo falha com errNotPaired (ou validação).
func TestExtrasUnpaired(t *testing.T) {
	c, _, _ := newTestClient(t)
	ctx := context.Background()
	for name, f := range map[string]func() error{
		"MyProfile":      func() error { _, err := c.MyProfile(ctx); return err },
		"ContactProfile": func() error { _, err := c.ContactProfile(ctx, tAna.String()); return err },
		"CheckPhone":     func() error { _, _, err := c.CheckPhone(ctx, "+55 11 98888-7777"); return err },
		"GetPrivacy":     func() error { _, err := c.GetPrivacy(ctx); return err },
		"ClearChat":      func() error { return c.ClearChat(ctx, tAna.String()) },
		"PostTextStatus": func() error { return c.PostTextStatus(ctx, "x") },
	} {
		if err := runGuarded(t, f); !errors.Is(err, errNotPaired) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if fs, err := c.StatusFeeds(); err != nil || len(fs) != 0 {
		t.Errorf("StatusFeeds: %v %v", fs, err)
	}
	// PairPhone com laço iniciado mas sem rede: desiste pelo contexto, sem travar
	ctx2, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	c.mu.Lock()
	c.cancel = func() {}
	c.mu.Unlock()
	err := runGuarded(t, func() error { _, err := c.PairPhone(ctx2, "11988887777"); return err })
	c.mu.Lock()
	c.cancel = nil
	c.mu.Unlock()
	if err == nil || !strings.Contains(err.Error(), "pareamento") {
		t.Errorf("PairPhone: %v", err)
	}
}

// runGuarded executa f com prazo e transforma pânico em falha.
func runGuarded(t *testing.T, f func() error) error {
	t.Helper()
	done := make(chan error, 1)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				done <- errors.New("pânico")
				t.Errorf("pânico: %v", r)
			}
		}()
		done <- f()
	}()
	select {
	case err := <-done:
		return err
	case <-time.After(10 * time.Second):
		t.Fatal("travou")
		return nil
	}
}
