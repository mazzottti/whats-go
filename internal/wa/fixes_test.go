package wa

import (
	"context"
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

// dmAt cria uma mensagem de texto recebida da Ana com ID e horário dados.
func dmAt(id string, ts time.Time, text string) *events.Message {
	e := dm(&waE2E.Message{Conversation: proto.String(text)})
	e.Info.ID, e.Info.Timestamp = id, ts
	return e
}

func unreadOf(t *testing.T, fs *fakeStore, jid string) int {
	t.Helper()
	ch, _ := fs.Chat(jid)
	if ch == nil {
		t.Fatalf("conversa %s não existe", jid)
	}
	return ch.Unread
}

// Recibo "read" vindo do meu celular (confirmação de leitura ligada) deve baixar as não lidas.
func TestReadReceiptFromOwnPhone(t *testing.T) {
	c, fs, _ := newTestClient(t)
	for i, id := range []string{"A1", "A2", "A3"} {
		c.handleEvent(dmAt(id, tTS.Add(time.Duration(i)*time.Second), "oi"))
	}
	if n := unreadOf(t, fs, tAna.String()); n != 3 {
		t.Fatalf("não lidas: %d", n)
	}
	me := types.MessageSource{Chat: tAna, Sender: types.NewADJID(tMe.User, 0, 0), IsFromMe: true}
	c.handleEvent(&events.Receipt{MessageSource: me, MessageIDs: []string{"A1", "A2"}, Type: types.ReceiptTypeRead})
	if n := unreadOf(t, fs, tAna.String()); n != 1 {
		t.Fatalf("após ler A1,A2 no celular deveria sobrar 1, veio %d", n)
	}
	c.handleEvent(&events.Receipt{MessageSource: me, MessageIDs: []string{"A3"}, Type: types.ReceiptTypeRead})
	if n := unreadOf(t, fs, tAna.String()); n != 0 {
		t.Fatalf("após ler tudo no celular deveria zerar, veio %d", n)
	}
	// recibo de leitura de terceiros não mexe nas não lidas
	c.handleEvent(dmAt("A4", tTS.Add(10*time.Second), "mais"))
	c.handleEvent(&events.Receipt{MessageSource: types.MessageSource{Chat: tAna, Sender: tAna}, MessageIDs: []string{"A4"}, Type: types.ReceiptTypeRead})
	if n := unreadOf(t, fs, tAna.String()); n != 1 {
		t.Fatalf("recibo de terceiro alterou não lidas: %d", n)
	}
	// read-self com ID desconhecido: o celular leu a conversa, zera
	c.handleEvent(&events.Receipt{MessageSource: me, MessageIDs: []string{"NAOEXISTE"}, Type: types.ReceiptTypeReadSelf})
	if n := unreadOf(t, fs, tAna.String()); n != 0 {
		t.Fatalf("read-self deveria zerar, veio %d", n)
	}
}

func TestAccountSwitchWipesChats(t *testing.T) {
	c, fs, l := newTestClient(t)
	c.handleEvent(dmAt("A1", tTS, "conta antiga"))
	_ = fs.SetSetting(settingAccount, "5511911111111@s.whatsapp.net")

	// mesma conta: nada muda
	c.checkAccount(types.NewJID("5511911111111", types.DefaultUserServer), false)
	if ch, _ := fs.Chat(tAna.String()); ch == nil {
		t.Fatal("mesma conta não deveria apagar conversas")
	}

	// outra conta pareada: conversas antigas somem antes do histórico
	c.handleEvent(&events.PairSuccess{ID: types.NewADJID(tMe.User, 0, 7)})
	if ch, _ := fs.Chat(tAna.String()); ch != nil {
		t.Fatal("conversa da conta antiga deveria ter sido apagada")
	}
	if v, _ := fs.Setting(settingAccount); v != tMe.String() {
		t.Fatalf("account_jid: %q", v)
	}
	if l.count(func(e model.Event) bool { _, ok := e.(model.EvChatsReset); return ok }) == 0 {
		t.Fatal("EvChatsReset esperado após limpar")
	}

	// sessão existente sem conta registrada (dados antigos): só registra, não apaga
	fs2 := newFakeStore()
	c2, err := New(Config{DataDir: t.TempDir(), Store: fs2})
	if err != nil {
		t.Fatal(err)
	}
	defer c2.Close()
	_ = fs2.EnsureChat(tAna.String(), "Ana", false)
	c2.checkAccount(types.NewADJID(tMe.User, 0, 3), false)
	if ch, _ := fs2.Chat(tAna.String()); ch == nil {
		t.Fatal("sem conta registrada numa reconexão não deveria apagar")
	}
	if v, _ := fs2.Setting(settingAccount); v != tMe.String() {
		t.Fatalf("account_jid: %q", v)
	}
}

func notifyCount(l *evLog, id string) (total, notify int) {
	l.count(func(e model.Event) bool {
		if ev, ok := e.(model.EvMessageNew); ok && ev.ID == id {
			total++
			if ev.Notify {
				notify++
			}
		}
		return false
	})
	return
}

func TestNotifyRules(t *testing.T) {
	c, fs, l := newTestClient(t)
	now := time.Now()

	// conversa arquivada não notifica
	_ = fs.EnsureChat(tAna.String(), "Ana", false)
	arch := true
	_ = fs.SetChatFlags(tAna.String(), nil, nil, &arch)
	c.handleEvent(dmAt("N1", now, "oi"))
	if tot, n := notifyCount(l, "N1"); tot != 1 || n != 0 {
		t.Fatalf("arquivada: total=%d notify=%d", tot, n)
	}
	arch = false
	_ = fs.SetChatFlags(tAna.String(), nil, nil, &arch)

	// rajada offline não notifica
	c.handleEvent(&events.OfflineSyncPreview{Total: 5, Messages: 3})
	c.handleEvent(dmAt("N2", now, "perdida"))
	if _, n := notifyCount(l, "N2"); n != 0 {
		t.Fatal("mensagem da sincronização offline não deveria notificar")
	}
	c.handleEvent(&events.OfflineSyncCompleted{Count: 5})
	c.handleEvent(dmAt("N3", now, "ao vivo"))
	if _, n := notifyCount(l, "N3"); n != 1 {
		t.Fatal("mensagem ao vivo após a sincronização deveria notificar")
	}
}

func TestEditAndRevokeOnlyByAuthor(t *testing.T) {
	c, fs, _ := newTestClient(t)
	c.handleEvent(grp(tAna, &waE2E.Message{Conversation: proto.String("original")}))
	key := &waCommon.MessageKey{ID: proto.String("GMSG1"), RemoteJID: proto.String(tGroup.String()), Participant: proto.String(tAna.String())}
	edit := func(sender types.JID, id, text string) *events.Message {
		e := grp(sender, &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
			Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(), Key: key, EditedMessage: &waE2E.Message{Conversation: proto.String(text)}}})
		e.Info.ID = id
		return e
	}
	c.handleEvent(edit(tBeto, "E1", "falsificada"))
	if m, _ := fs.Message(tGroup.String(), "GMSG1"); m.Text != "original" || m.Edited {
		t.Fatalf("edição de terceiro aplicada: %+v", m)
	}
	c.handleEvent(edit(tAna, "E2", "corrigida"))
	if m, _ := fs.Message(tGroup.String(), "GMSG1"); m.Text != "corrigida" || !m.Edited {
		t.Fatalf("edição do autor não aplicada: %+v", m)
	}

	// conversa individual: a Ana não pode apagar mensagem minha
	out := &events.Message{Info: types.MessageInfo{MessageSource: types.MessageSource{Chat: tAna, Sender: tMe, IsFromMe: true}, ID: "OUT1", Timestamp: tTS},
		RawMessage: &waE2E.Message{Conversation: proto.String("minha")}}
	c.handleEvent(out.UnwrapRaw())
	rev := dm(&waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_REVOKE.Enum(),
		Key: &waCommon.MessageKey{ID: proto.String("OUT1"), RemoteJID: proto.String(tAna.String()), FromMe: proto.Bool(true)}}})
	rev.Info.ID = "X1"
	c.handleEvent(rev)
	if m, _ := fs.Message(tAna.String(), "OUT1"); m.Type == model.TypeRevoked {
		t.Fatal("revogação de mensagem alheia em conversa individual foi aplicada")
	}
}

func TestPeerAndHiddenMessagesIgnored(t *testing.T) {
	c, fs, _ := newTestClient(t)
	c.handleEvent(&events.UndecryptableMessage{Info: types.MessageInfo{
		MessageSource: types.MessageSource{Chat: tMe, Sender: types.NewADJID(tMe.User, 0, 0), IsFromMe: true},
		ID:            "P1", Timestamp: tTS, Category: "peer"}})
	if len(fs.chats) != 0 {
		t.Fatalf("mensagem de protocolo entre aparelhos virou conversa: %v", fs.chats)
	}
	for _, msg := range []*waE2E.Message{
		{AlbumMessage: &waE2E.AlbumMessage{}},
		{ProtocolMessage: &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_HISTORY_SYNC_NOTIFICATION.Enum()}},
		{ProtocolMessage: &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_APP_STATE_SYNC_KEY_SHARE.Enum()}},
	} {
		c.handleEvent(dm(msg))
	}
	if len(fs.msgs) != 0 {
		t.Fatalf("mensagens sem conteúdo visível foram gravadas: %d", len(fs.msgs))
	}
}

// Blocos FULL chegam depois, com contadores do momento do pareamento: não podem ressuscitar não lidas.
func TestHistoryLateChunkKeepsLocalState(t *testing.T) {
	c, fs, _ := newTestClient(t)
	conv := func(unread uint32, id string) *waHistorySync.Conversation {
		return &waHistorySync.Conversation{
			ID: proto.String(tGroup.String()), Name: proto.String("Turma"), UnreadCount: proto.Uint32(unread),
			Archived: proto.Bool(false),
			Messages: []*waHistorySync.HistorySyncMsg{{Message: &waWeb.WebMessageInfo{
				Key:              &waCommon.MessageKey{RemoteJID: proto.String(tGroup.String()), ID: proto.String(id), Participant: proto.String(tAna.String())},
				MessageTimestamp: proto.Uint64(uint64(tTS.Unix())),
				Message:          &waE2E.Message{Conversation: proto.String("x")},
			}}},
		}
	}
	c.handleEvent(&events.HistorySync{Data: &waHistorySync.HistorySync{
		SyncType: waHistorySync.HistorySync_INITIAL_BOOTSTRAP.Enum(), Conversations: []*waHistorySync.Conversation{conv(2, "H1")}}})
	if n := unreadOf(t, fs, tGroup.String()); n != 2 {
		t.Fatalf("bootstrap: %d", n)
	}
	_ = fs.SetUnread(tGroup.String(), 0) // usuário leu
	c.handleEvent(&events.HistorySync{Data: &waHistorySync.HistorySync{
		SyncType: waHistorySync.HistorySync_FULL.Enum(), Conversations: []*waHistorySync.Conversation{conv(5, "H0")}}})
	if n := unreadOf(t, fs, tGroup.String()); n != 0 {
		t.Fatalf("bloco FULL ressuscitou não lidas: %d", n)
	}
	if m, _ := fs.Message(tGroup.String(), "H0"); m == nil {
		t.Fatal("mensagens do bloco FULL deveriam ser gravadas")
	}
}

// Falta de mapeamento LID→número não pode ficar em cache: ele costuma chegar depois.
func TestLIDMissNotCached(t *testing.T) {
	c, _, _ := newTestClient(t)
	cli := c.wa()
	cli.Store.LIDs = c.container.LIDMap
	if _, ok := c.lidToPN(tLID); ok {
		t.Fatal("não deveria haver mapeamento ainda")
	}
	if err := c.container.LIDMap.PutLIDMapping(context.Background(), tLID, tBeto); err != nil {
		t.Fatal(err)
	}
	if pn, ok := c.lidToPN(tLID); !ok || pn.User != tBeto.User {
		t.Fatalf("mapeamento novo ignorado: %v %v", pn, ok)
	}
}

func TestSetActiveOffline(t *testing.T) {
	c, _, _ := newTestClient(t)
	if c.active.Load() {
		t.Fatal("estado inicial deveria ser inativo")
	}
	c.SetActive(true)
	c.SetActive(true)
	if !c.active.Load() {
		t.Fatal("SetActive(true) não guardou o estado")
	}
	c.SetActive(false)
	c.handleEvent(&events.Connected{}) // sem login real: não envia nada nem trava
	c.handleEvent(&events.PushNameSetting{})
	if c.active.Load() {
		t.Fatal("SetActive(false) não guardou o estado")
	}
}
