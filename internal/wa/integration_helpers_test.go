package wa

// Infraestrutura dos testes de integração: store SQLite real (internal/store), media.Tools
// real e o cliente pareado sem rede (PairForTest). Eventos entram por InjectForTest, que
// usa o despacho da própria whatsmeow (o handler registrado), como na rede.

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"

	"whats-go/internal/media"
	"whats-go/internal/model"
	"whats-go/internal/store"
)

var (
	itMeLID   = types.NewJID("111111111111111", types.HiddenUserServer)
	itCarla   = types.NewJID("5531966665555", types.DefaultUserServer)
	itCarlaL  = types.NewJID("222222222222222", types.HiddenUserServer)
	itDaniL   = types.NewJID("333333333333333", types.HiddenUserServer) // LID sem mapeamento
	itUnknown = types.NewJID("5541955554444", types.DefaultUserServer)
	itGroup2  = types.NewJID("120363000000000002", types.GroupServer)
	itNews    = types.NewJID("120363999999999999", types.NewsletterServer)
	itBcast   = types.NewJID("1765400000", types.BroadcastServer)
)

type itEnv struct {
	t     *testing.T
	c     *Client
	st    *store.Store
	tools *media.Tools
	cache string
	data  string
	log   *evLog
}

// newIT monta store real + mídia real + cliente pareado (desconectado) em diretórios temporários.
func newIT(t testing.TB) *itEnv {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	tools, err := media.New(media.Config{CacheDir: filepath.Join(dir, "cache"), DataDir: filepath.Join(dir, "data")})
	if err != nil {
		t.Fatal(err)
	}
	c, err := New(Config{DataDir: filepath.Join(dir, "data"), Store: st, Media: tools})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = c.Close()
		_ = st.Close()
	})
	if err := c.PairForTest(tMe.String(), itMeLID.String(), "Eu"); err != nil {
		t.Fatal(err)
	}
	e := &itEnv{c: c, st: st, tools: tools, cache: filepath.Join(dir, "cache"), data: filepath.Join(dir, "data"), log: &evLog{}}
	if tt, ok := t.(*testing.T); ok {
		e.t = tt
	}
	c.Subscribe(e.log.add)
	// contatos: Ana salva na agenda; Beto só com push name; Carla conhecida só pelo LID
	must(t, c.PutContactForTest(tAna.String(), "Ana Souza", "Aninha"))
	must(t, c.PutContactForTest(tBeto.String(), "", "Beto"))
	must(t, c.PutLIDForTest(itCarlaL.String(), itCarla.String()))
	must(t, c.PutContactForTest(itCarlaL.String(), "", "Carlinha"))
	return e
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (e *itEnv) inject(evts ...any) {
	for _, ev := range evts {
		e.c.InjectForTest(ev)
	}
}

func (e *itEnv) chat(j types.JID) *model.Chat {
	e.t.Helper()
	ch, err := e.st.Chat(j.String())
	if err != nil {
		e.t.Fatal(err)
	}
	return ch
}

func (e *itEnv) msg(chat types.JID, id string) *model.Message {
	e.t.Helper()
	m, err := e.st.Message(chat.String(), id)
	if err != nil {
		e.t.Fatal(err)
	}
	return m
}

// allChats devolve as conversas (normais e arquivadas) por JID.
func (e *itEnv) allChats() map[string]model.Chat {
	out := map[string]model.Chat{}
	for _, arch := range []bool{false, true} {
		cs, err := e.st.Chats(arch)
		if err != nil {
			e.t.Fatal(err)
		}
		for _, c := range cs {
			out[c.JID] = c
		}
	}
	return out
}

// walkBack percorre a conversa inteira como a UI: últimas `page`, depois MessagesBefore com o
// cursor da mais antiga. Verifica ordem crescente e ausência de repetição; devolve em ordem crescente.
func walkBack(t testing.TB, st model.Store, chat string, page int) []model.Message {
	t.Helper()
	var all []model.Message
	var cur *model.Cursor
	for i := 0; ; i++ {
		ms, err := st.MessagesBefore(chat, cur, page)
		if err != nil {
			t.Fatal(err)
		}
		if len(ms) == 0 {
			break
		}
		if len(ms) > page {
			t.Fatalf("%s: página com %d > %d", chat, len(ms), page)
		}
		for k := 1; k < len(ms); k++ {
			if !cursorLess(ms[k-1], ms[k]) {
				t.Fatalf("%s: página fora de ordem em %d: %+v / %+v", chat, k, ms[k-1].ID, ms[k].ID)
			}
		}
		if len(all) > 0 && !cursorLess(ms[len(ms)-1], all[0]) {
			t.Fatalf("%s: páginas sobrepostas (%s >= %s)", chat, ms[len(ms)-1].ID, all[0].ID)
		}
		all = append(append([]model.Message(nil), ms...), all...)
		cur = &model.Cursor{TS: ms[0].TS, Seq: ms[0].Seq}
		if i > 100000 {
			t.Fatal("paginação não termina")
		}
	}
	return all
}

// walkForward percorre a conversa do início com MessagesAfter.
func walkForward(t testing.TB, st model.Store, chat string, page int) []model.Message {
	t.Helper()
	cur := model.Cursor{TS: -1 << 62}
	var all []model.Message
	for {
		ms, err := st.MessagesAfter(chat, cur, page)
		if err != nil {
			t.Fatal(err)
		}
		if len(ms) == 0 {
			return all
		}
		for k := 1; k < len(ms); k++ {
			if !cursorLess(ms[k-1], ms[k]) {
				t.Fatalf("%s: MessagesAfter fora de ordem", chat)
			}
		}
		all = append(all, ms...)
		last := ms[len(ms)-1]
		cur = model.Cursor{TS: last.TS, Seq: last.Seq}
	}
}

func cursorLess(a, b model.Message) bool {
	return a.TS < b.TS || (a.TS == b.TS && a.Seq < b.Seq)
}

// checkChatSummary confere last_ts/prévia/remetente/status da conversa contra a mensagem mais recente.
func checkChatSummary(t testing.TB, st model.Store, ch model.Chat) {
	t.Helper()
	ms, err := st.MessagesBefore(ch.JID, nil, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) == 0 {
		if ch.LastPreview != "" {
			t.Errorf("%s: sem mensagens mas prévia %q", ch.JID, ch.LastPreview)
		}
		return
	}
	last := ms[0]
	if ch.LastTS != last.TS || ch.LastPreview != store.Preview(&last) || ch.LastFromMe != last.FromMe || ch.LastStatus != last.Status {
		t.Errorf("%s: resumo da conversa não bate com a última mensagem %s:\n conversa: ts=%d prev=%q fromMe=%v st=%d\n mensagem: ts=%d prev=%q fromMe=%v st=%d",
			ch.JID, last.ID, ch.LastTS, ch.LastPreview, ch.LastFromMe, ch.LastStatus, last.TS, store.Preview(&last), last.FromMe, last.Status)
	}
}

// --- construtores de eventos ---

type msgOpt func(*events.Message)

func withPush(n string) msgOpt { return func(e *events.Message) { e.Info.PushName = n } }
func withSenderAlt(j types.JID) msgOpt {
	return func(e *events.Message) { e.Info.SenderAlt = j }
}
func withRecipientAlt(j types.JID) msgOpt {
	return func(e *events.Message) { e.Info.RecipientAlt = j }
}
func withCategory(c string) msgOpt { return func(e *events.Message) { e.Info.Category = c } }

// live monta um events.Message como a whatsmeow entrega (RawMessage + UnwrapRaw).
func live(chat, sender types.JID, id string, ts time.Time, raw *waE2E.Message, opts ...msgOpt) *events.Message {
	fromMe := sender.User == tMe.User || sender.User == itMeLID.User
	evt := &events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{
				Chat: chat, Sender: sender, IsFromMe: fromMe,
				IsGroup: chat.Server == types.GroupServer,
			},
			ID: id, Timestamp: ts,
		},
		RawMessage: raw,
	}
	if !fromMe {
		evt.Info.PushName = "Push " + sender.User[len(sender.User)-4:]
	}
	for _, o := range opts {
		o(evt)
	}
	return evt.UnwrapRaw()
}

func txt(s string) *waE2E.Message { return &waE2E.Message{Conversation: proto.String(s)} }

func mkey(chat types.JID, id string, fromMe bool, participant types.JID) *waCommon.MessageKey {
	k := &waCommon.MessageKey{RemoteJID: proto.String(chat.String()), ID: proto.String(id), FromMe: proto.Bool(fromMe)}
	if !participant.IsEmpty() {
		k.Participant = proto.String(participant.String())
	}
	return k
}

func countEv[T model.Event](l *evLog, f func(T) bool) int {
	return l.count(func(e model.Event) bool {
		v, ok := e.(T)
		return ok && (f == nil || f(v))
	})
}

func (l *evLog) snapshot() []model.Event {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]model.Event(nil), l.evs...)
}

func (l *evLog) reset() {
	l.mu.Lock()
	l.evs = nil
	l.mu.Unlock()
}

func evString(e model.Event) string { return fmt.Sprintf("%T%+v", e, e) }

// putSecret grava o segredo de uma mensagem (o que a whatsmeow faz ao decifrar a original).
func (e *itEnv) putSecret(chat, sender types.JID, id string, secret []byte) {
	e.t.Helper()
	must(e.t, e.c.wa().Store.MsgSecrets.PutMessageSecret(context.Background(), chat, sender, id, secret))
}
