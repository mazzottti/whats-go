package wa

import (
	"crypto/sha256"
	"encoding/json"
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

type evLog struct {
	mu  sync.Mutex
	evs []model.Event
}

func (l *evLog) add(e model.Event) { l.mu.Lock(); l.evs = append(l.evs, e); l.mu.Unlock() }

func (l *evLog) count(f func(model.Event) bool) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, e := range l.evs {
		if f(e) {
			n++
		}
	}
	return n
}

func newTestClient(t *testing.T) (*Client, *fakeStore, *evLog) {
	t.Helper()
	fs := newFakeStore()
	c, err := New(Config{DataDir: t.TempDir(), Store: fs})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	l := &evLog{}
	c.Subscribe(l.add)
	return c, fs, l
}

var _ model.Backend = (*Client)(nil)

func TestLiveMessageFlow(t *testing.T) {
	c, fs, l := newTestClient(t)
	if c.SelfJID() != "" {
		t.Fatalf("sem pareamento SelfJID deveria ser vazio")
	}
	// mensagem nova
	c.handleEvent(dm(&waE2E.Message{Conversation: proto.String("olá")}))
	m, _ := fs.Message(tAna.String(), "MSG1")
	if m == nil || m.Text != "olá" {
		t.Fatalf("mensagem não gravada: %+v", m)
	}
	ch, _ := fs.Chat(tAna.String())
	if ch == nil || ch.Unread != 1 || ch.Name != "+55 11 98888-7777" {
		t.Fatalf("conversa: %+v", ch)
	}
	if l.count(func(e model.Event) bool { _, ok := e.(model.EvMessageNew); return ok }) != 1 {
		t.Fatal("EvMessageNew esperado")
	}
	fresh := dm(&waE2E.Message{Conversation: proto.String("agora")})
	fresh.Info.ID, fresh.Info.Timestamp = "NOW1", time.Now()
	c.handleEvent(fresh)
	if l.count(func(e model.Event) bool { ev, ok := e.(model.EvMessageNew); return ok && ev.Notify }) != 1 {
		t.Fatal("só a mensagem recente deveria notificar")
	}
	// repetida: não duplica
	c.handleEvent(dm(&waE2E.Message{Conversation: proto.String("olá")}))
	if ch, _ = fs.Chat(tAna.String()); ch.Unread != 2 {
		t.Fatalf("duplicata contou como não lida: %d", ch.Unread)
	}

	key := &waCommon.MessageKey{ID: proto.String("MSG1"), RemoteJID: proto.String(tAna.String())}
	react := dm(&waE2E.Message{ReactionMessage: &waE2E.ReactionMessage{Key: key, Text: proto.String("😂")}})
	react.Info.ID = "R1"
	c.handleEvent(react)
	if m, _ = fs.Message(tAna.String(), "MSG1"); len(m.Reactions) != 1 || m.Reactions[0].Emoji != "😂" {
		t.Fatalf("reação: %+v", m.Reactions)
	}

	edit := dm(&waE2E.Message{EditedMessage: &waE2E.FutureProofMessage{Message: &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
		Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(), Key: key, EditedMessage: &waE2E.Message{Conversation: proto.String("olá!")}}}}})
	edit.Info.ID = "E1"
	c.handleEvent(edit)
	if m, _ = fs.Message(tAna.String(), "MSG1"); m.Text != "olá!" || !m.Edited {
		t.Fatalf("edição: %+v", m)
	}

	rev := dm(&waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_REVOKE.Enum(), Key: key}})
	rev.Info.ID = "X1"
	c.handleEvent(rev)
	if m, _ = fs.Message(tAna.String(), "MSG1"); m.Type != model.TypeRevoked || m.Text != "" {
		t.Fatalf("revogação: %+v", m)
	}

	// mensagem enviada pelo celular + recibos
	out := &events.Message{Info: types.MessageInfo{MessageSource: types.MessageSource{Chat: tAna, Sender: tMe, IsFromMe: true}, ID: "OUT1", Timestamp: tTS},
		RawMessage: &waE2E.Message{Conversation: proto.String("do celular")}}
	c.handleEvent(out.UnwrapRaw())
	if m, _ = fs.Message(tAna.String(), "OUT1"); m == nil || !m.FromMe || m.Status != model.StatusSent {
		t.Fatalf("mensagem do celular: %+v", m)
	}
	c.handleEvent(&events.Receipt{MessageSource: types.MessageSource{Chat: tAna, Sender: tAna}, MessageIDs: []string{"OUT1"}, Type: types.ReceiptTypeRead})
	if m, _ = fs.Message(tAna.String(), "OUT1"); m.Status != model.StatusRead {
		t.Fatalf("recibo: %v", m.Status)
	}
	c.handleEvent(&events.Receipt{MessageSource: types.MessageSource{Chat: tAna, Sender: tMe, IsFromMe: true}, MessageIDs: []string{"MSG1", "NOW1"}, Type: types.ReceiptTypeReadSelf})
	if ch, _ = fs.Chat(tAna.String()); ch.Unread != 0 {
		t.Fatalf("read-self deveria zerar: %d", ch.Unread)
	}

	// app state vindo do celular
	c.handleEvent(&events.Star{ChatJID: tAna, MessageID: "OUT1", Action: nil})
	c.handleEvent(&events.MarkChatAsRead{JID: tAna})
	if ch, _ = fs.Chat(tAna.String()); ch.Unread != -1 {
		t.Fatalf("marcar não lida: %d", ch.Unread)
	}
	c.handleEvent(&events.DeleteChat{JID: tAna})
	if ch, _ = fs.Chat(tAna.String()); ch != nil {
		t.Fatal("conversa deveria ter sido apagada")
	}
}

func TestPlaceholderReplaced(t *testing.T) {
	c, fs, _ := newTestClient(t)
	c.handleEvent(&events.UndecryptableMessage{Info: types.MessageInfo{MessageSource: types.MessageSource{Chat: tAna, Sender: tAna}, ID: "MSG1", Timestamp: tTS}})
	m, _ := fs.Message(tAna.String(), "MSG1")
	if m == nil || m.Extra != pendingExtra {
		t.Fatalf("marcador: %+v", m)
	}
	c.handleEvent(dm(&waE2E.Message{Conversation: proto.String("chegou")}))
	if m, _ = fs.Message(tAna.String(), "MSG1"); m.Text != "chegou" || m.Type != model.TypeText {
		t.Fatalf("marcador não substituído: %+v", m)
	}
}

func TestGroupInfoSystemMessages(t *testing.T) {
	c, fs, _ := newTestClient(t)
	_ = fs.EnsureChat(tGroup.String(), "Velho", true)
	sender := tAna
	c.handleEvent(&events.GroupInfo{JID: tGroup, Sender: &sender, Timestamp: tTS,
		Name: &types.GroupName{Name: "Novo"}, Leave: []types.JID{tBeto}, Join: []types.JID{tMe}})
	ch, _ := fs.Chat(tGroup.String())
	if ch.Name != "Novo" {
		t.Fatalf("assunto: %q", ch.Name)
	}
	msgs, _ := fs.MessagesBefore(tGroup.String(), nil, 10)
	texts := map[string]bool{}
	for _, m := range msgs {
		if m.Type != model.TypeSystem {
			t.Fatalf("tipo: %s", m.Type)
		}
		texts[m.Text] = true
	}
	for _, want := range []string{"+55 11 98888-7777 mudou o nome do grupo para “Novo”", "+55 11 98888-7777 adicionou +55 11 90000-0000", "+55 11 98888-7777 removeu +55 21 97777-6666"} {
		if !texts[want] {
			t.Errorf("faltou %q em %v", want, texts)
		}
	}
}

func TestHistorySyncImport(t *testing.T) {
	c, fs, l := newTestClient(t)
	h := sha256.Sum256([]byte("B"))
	webPoll := &waWeb.WebMessageInfo{
		Key:              &waCommon.MessageKey{RemoteJID: proto.String(tGroup.String()), ID: proto.String("P1"), Participant: proto.String(tAna.String())},
		MessageTimestamp: proto.Uint64(uint64(tTS.Unix())),
		Message: &waE2E.Message{PollCreationMessage: &waE2E.PollCreationMessage{Name: proto.String("Q"),
			Options: []*waE2E.PollCreationMessage_Option{{OptionName: proto.String("A")}, {OptionName: proto.String("B")}}}},
		PollUpdates: []*waWeb.PollUpdate{{PollUpdateMessageKey: &waCommon.MessageKey{RemoteJID: proto.String(tGroup.String()), Participant: proto.String(tBeto.String())},
			Vote: &waE2E.PollVoteMessage{SelectedOptions: [][]byte{h[:]}}}},
	}
	mk := func(id string, ts int64, txt string) *waHistorySync.HistorySyncMsg {
		return &waHistorySync.HistorySyncMsg{Message: &waWeb.WebMessageInfo{
			Key:              &waCommon.MessageKey{RemoteJID: proto.String(tGroup.String()), ID: proto.String(id), Participant: proto.String(tBeto.String())},
			MessageTimestamp: proto.Uint64(uint64(ts)),
			Message:          &waE2E.Message{Conversation: proto.String(txt)},
		}}
	}
	editH1 := &waHistorySync.HistorySyncMsg{Message: &waWeb.WebMessageInfo{
		Key:              &waCommon.MessageKey{RemoteJID: proto.String(tGroup.String()), ID: proto.String("ED1"), Participant: proto.String(tBeto.String())},
		MessageTimestamp: proto.Uint64(uint64(tTS.Unix() + 5)),
		Message: &waE2E.Message{EditedMessage: &waE2E.FutureProofMessage{Message: &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
			Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(), Key: &waCommon.MessageKey{ID: proto.String("H1")},
			EditedMessage: &waE2E.Message{Conversation: proto.String("oi (editado)")}}}}},
	}}
	stub := &waHistorySync.HistorySyncMsg{Message: &waWeb.WebMessageInfo{
		Key:                   &waCommon.MessageKey{RemoteJID: proto.String(tGroup.String()), ID: proto.String("S1"), Participant: proto.String(tAna.String())},
		MessageTimestamp:      proto.Uint64(uint64(tTS.Unix() - 100)),
		MessageStubType:       waWeb.WebMessageInfo_GROUP_PARTICIPANT_ADD.Enum(),
		MessageStubParameters: []string{tBeto.String()},
	}}
	hs := &waHistorySync.HistorySync{
		SyncType: waHistorySync.HistorySync_INITIAL_BOOTSTRAP.Enum(),
		Conversations: []*waHistorySync.Conversation{
			{
				ID: proto.String(tGroup.String()), Name: proto.String("Turma"), UnreadCount: proto.Uint32(2),
				Pinned: proto.Uint32(1), Archived: proto.Bool(false),
				Messages: []*waHistorySync.HistorySyncMsg{mk("H2", tTS.Unix()+10, "tchau"), mk("H1", tTS.Unix(), "oi"), {Message: webPoll}, stub, editH1},
			},
			{ID: proto.String("status@broadcast")},
		},
	}
	c.handleEvent(&events.HistorySync{Data: hs})
	ch, _ := fs.Chat(tGroup.String())
	if ch == nil || ch.Name != "Turma" || ch.Unread != 2 || !ch.Pinned || ch.LastPreview != "tchau" {
		t.Fatalf("conversa do histórico: %+v", ch)
	}
	msgs, _ := fs.MessagesBefore(tGroup.String(), nil, 50)
	if len(msgs) != 4 {
		t.Fatalf("esperava 4 mensagens, veio %d", len(msgs))
	}
	poll, _ := fs.Message(tGroup.String(), "P1")
	var pe pollExtra
	if poll == nil || mustUnmarshal(poll.Extra, &pe) != nil || len(pe.Options[1].Voters) != 1 || pe.Options[1].Voters[0] != tBeto.String() {
		t.Fatalf("votos do histórico: %+v", poll)
	}
	if e, _ := fs.Message(tGroup.String(), "H1"); e == nil || e.Text != "oi (editado)" || !e.Edited {
		t.Fatalf("edição do histórico: %+v", e)
	}
	if s, _ := fs.Message(tGroup.String(), "S1"); s == nil || s.Type != model.TypeSystem {
		t.Fatalf("stub do histórico: %+v", s)
	}
	if hs.Conversations != nil {
		t.Fatal("as conversas deveriam ter sido soltas")
	}
	if l.count(func(e model.Event) bool { _, ok := e.(model.EvChatsReset); return ok }) == 0 {
		t.Fatal("EvChatsReset esperado")
	}
	if l.count(func(e model.Event) bool { ev, ok := e.(model.EvConn); return ok && ev.State == model.ConnSyncing }) == 0 {
		t.Fatal("EvConn syncing esperado")
	}
	if fs.chats["status@broadcast"] != nil {
		t.Fatal("status@broadcast não deveria virar conversa")
	}
}

func TestSendWithoutConnection(t *testing.T) {
	c, _, _ := newTestClient(t)
	if err := c.SendText(tAna.String(), "x", model.SendOpts{}); err != errNotConnected {
		t.Fatalf("esperava errNotConnected, veio %v", err)
	}
	if c.DisplayName(tAna.String()) != "+55 11 98888-7777" {
		t.Fatalf("DisplayName: %q", c.DisplayName(tAna.String()))
	}
}

func mustUnmarshal(s string, v any) error {
	return json.Unmarshal([]byte(s), v)
}
