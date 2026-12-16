package wa

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"

	"whats-go/internal/model"
)

// Histórico sob demanda ("carregar mensagens mais antigas do celular"). O envio real do
// pedido (mensagem peer para a própria conta) não é testável sem rede: o teste troca o
// envio por um gancho (x.histSend) que só captura a mensagem montada pela whatsmeow e
// injeta a resposta como a biblioteca entregaria (events.HistorySync ON_DEMAND).

type sentReqs struct {
	mu   sync.Mutex
	msgs []*waE2E.Message
	err  error
}

func (s *sentReqs) hook(id string) func(context.Context, *waE2E.Message) (string, error) {
	return func(_ context.Context, m *waE2E.Message) (string, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.err != nil {
			return "", s.err
		}
		s.msgs = append(s.msgs, m)
		return id, nil
	}
}

func (s *sentReqs) n() int { s.mu.Lock(); defer s.mu.Unlock(); return len(s.msgs) }

func (s *sentReqs) last() *waE2E.PeerDataOperationRequestMessage_HistorySyncOnDemandRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.msgs) == 0 {
		return nil
	}
	pd := s.msgs[len(s.msgs)-1].GetProtocolMessage().GetPeerDataOperationRequestMessage()
	if pd.GetPeerDataOperationRequestType() != waE2E.PeerDataOperationRequestType_HISTORY_SYNC_ON_DEMAND {
		return nil
	}
	return pd.GetHistorySyncOnDemandRequest()
}

// onDemand monta o bloco que o celular manda em resposta (uma conversa, mais nova primeiro).
func onDemand(raw types.JID, participant types.JID, ids []string, ts []int64, fromMe []bool) *events.HistorySync {
	conv := &waHistorySync.Conversation{ID: proto.String(raw.String())}
	for i := len(ids) - 1; i >= 0; i-- {
		k := mkey(raw, ids[i], fromMe[i], types.EmptyJID)
		if !fromMe[i] && !participant.IsEmpty() {
			k.Participant = proto.String(participant.String())
		}
		conv.Messages = append(conv.Messages, &waHistorySync.HistorySyncMsg{Message: &waWeb.WebMessageInfo{
			Key: k, MessageTimestamp: proto.Uint64(uint64(ts[i])),
			Message: &waE2E.Message{Conversation: proto.String("antiga " + ids[i])},
		}})
	}
	return &events.HistorySync{Data: &waHistorySync.HistorySync{
		SyncType: waHistorySync.HistorySync_ON_DEMAND.Enum(), Conversations: []*waHistorySync.Conversation{conv},
	}}
}

func (e *itEnv) histLoaded(jid string) []model.EvHistoryLoaded {
	var out []model.EvHistoryLoaded
	for _, ev := range e.log.snapshot() {
		if h, ok := ev.(model.EvHistoryLoaded); ok && h.ChatJID == jid {
			out = append(out, h)
		}
	}
	return out
}

func (e *itEnv) seed(chat types.JID, sender types.JID, ids []string, ts []int64, fromMe []bool) {
	e.t.Helper()
	ms := make([]*model.Message, len(ids))
	for i := range ids {
		s := sender.String()
		if fromMe[i] {
			s = tMe.String()
		}
		ms[i] = &model.Message{ChatJID: chat.String(), ID: ids[i], SenderJID: s, FromMe: fromMe[i], TS: ts[i],
			Type: model.TypeText, Text: "local " + ids[i]}
	}
	must(e.t, e.st.PutMessages(ms))
	must(e.t, e.st.RecalcChat(chat.String()))
}

func TestHistoryOnDemand(t *testing.T) {
	e := newIT(t)
	ctx := context.Background()
	sent := &sentReqs{}
	e.c.x.histSend = sent.hook("REQ-1")

	// conversa individual: aviso local (sys-) mais antigo que a primeira mensagem real
	e.seed(tAna, tAna, []string{"sys-eph-1", "A1", "A2", "A3"}, []int64{900, 1000, 1100, 1200}, []bool{true, true, false, false})

	// --- sem âncora / sem pareamento ---
	if err := e.c.RequestHistory(ctx, tBeto.String(), 50); !errors.Is(err, errHistNoAnchor) {
		t.Fatalf("conversa vazia: esperava errHistNoAnchor, veio %v", err)
	}

	// --- pedido: âncora é a mensagem real mais antiga ---
	must(t, e.c.RequestHistory(ctx, tAna.String(), 50))
	r := sent.last()
	if r == nil {
		t.Fatal("pedido não foi montado como HISTORY_SYNC_ON_DEMAND")
	}
	if r.GetChatJID() != tAna.String() || r.GetOldestMsgID() != "A1" || !r.GetOldestMsgFromMe() ||
		r.GetOldestMsgTimestampMS() != 1000 || r.GetOnDemandMsgCount() != 50 {
		t.Fatalf("âncora errada: %+v", r)
	}
	// pedido repetido enquanto o primeiro não terminou: não duplica
	must(t, e.c.RequestHistory(ctx, tAna.String(), 50))
	if sent.n() != 1 {
		t.Fatalf("pedido duplicado: %d envios", sent.n())
	}
	if !e.c.historyPending(tAna.String()) {
		t.Fatal("pedido não ficou pendente")
	}

	// --- resposta: 3 mais antigas + 1 repetida ---
	e.log.reset()
	e.inject(onDemand(tAna, types.EmptyJID, []string{"O1", "O2", "O3", "A1"}, []int64{700, 800, 850, 1000}, []bool{false, true, false, true}))
	for _, id := range []string{"O1", "O2", "O3"} {
		m := e.msg(tAna, id)
		if m == nil || m.Text != "antiga "+id {
			t.Fatalf("mensagem %s do histórico sob demanda não gravada: %+v", id, m)
		}
	}
	if m := e.msg(tAna, "A1"); m.Text != "local A1" {
		t.Fatalf("mensagem já existente foi sobrescrita: %q", m.Text)
	}
	hl := e.histLoaded(tAna.String())
	if len(hl) != 1 || hl[0].Added != 3 || hl[0].Err != "" {
		t.Fatalf("EvHistoryLoaded esperado com Added=3, veio %+v", hl)
	}
	if e.c.historyPending(tAna.String()) {
		t.Fatal("pedido continua pendente depois da resposta")
	}
	if n := countEv[model.EvConn](e.log, func(c model.EvConn) bool { return c.State == model.ConnSyncing }); n != 0 {
		t.Fatal("bloco sob demanda pôs o app em \"sincronizando\"")
	}
	if n := len(walkBack(t, e.st, tAna.String(), 2)); n != 7 {
		t.Fatalf("esperava 7 mensagens na conversa, há %d", n)
	}
	if c := e.chat(tAna); c.LastTS != 1200 {
		t.Fatalf("prévia da conversa mudou com mensagens antigas: last_ts %d", c.LastTS)
	}

	// --- deduplicação: o mesmo bloco de novo (sem pedido e com pedido) ---
	e.log.reset()
	e.inject(onDemand(tAna, types.EmptyJID, []string{"O1", "O2", "O3"}, []int64{700, 800, 850}, []bool{false, true, false}))
	if len(e.histLoaded(tAna.String())) != 0 {
		t.Fatal("bloco sem pedido pendente gerou EvHistoryLoaded")
	}
	must(t, e.c.RequestHistory(ctx, tAna.String(), 50))
	if r := sent.last(); r.GetOldestMsgID() != "O1" || r.GetOldestMsgTimestampMS() != 700 {
		t.Fatalf("segundo pedido com âncora errada: %+v", r)
	}
	e.inject(onDemand(tAna, types.EmptyJID, []string{"O1", "O2"}, []int64{700, 800}, []bool{false, true}))
	if hl := e.histLoaded(tAna.String()); len(hl) != 1 || hl[0].Added != 0 || hl[0].Err != "" {
		t.Fatalf("resposta só com repetidas: esperava Added=0, veio %+v", hl)
	}
	if n := len(walkBack(t, e.st, tAna.String(), 3)); n != 7 {
		t.Fatalf("repetidas duplicaram: %d mensagens", n)
	}
}

func TestHistoryOnDemandLIDGroupEmptyTimeout(t *testing.T) {
	e := newIT(t)
	ctx := context.Background()
	sent := &sentReqs{}
	e.c.x.histSend = sent.hook("REQ-LID")

	// conversa conhecida pelo número; o celular responde pelo LID
	e.seed(itCarla, itCarla, []string{"C1", "C2"}, []int64{5000, 5100}, []bool{false, true})
	must(t, e.c.RequestHistory(ctx, itCarla.String(), 20))
	if r := sent.last(); r.GetChatJID() != itCarla.String() || r.GetOldestMsgID() != "C1" || r.GetOldestMsgFromMe() {
		t.Fatalf("pedido por número com âncora errada: %+v", r)
	}
	e.inject(onDemand(itCarlaL, types.EmptyJID, []string{"CL1", "CL2"}, []int64{4000, 4500}, []bool{false, false}))
	if hl := e.histLoaded(itCarla.String()); len(hl) != 1 || hl[0].Added != 2 {
		t.Fatalf("resposta por LID não encerrou o pedido do número: %+v", hl)
	}
	if m := e.msg(itCarla, "CL1"); m == nil || m.SenderJID != itCarla.String() {
		t.Fatalf("mensagem por LID gravada com remetente errado: %+v", m)
	}
	if ch, _ := e.st.Chat(itCarlaL.String()); ch != nil {
		t.Fatal("resposta por LID criou conversa duplicada")
	}

	// grupo: âncora recebida de um participante
	e.seed(itGroup2, tAna, []string{"G1", "G2"}, []int64{7000, 7100}, []bool{false, false})
	sent.mu.Lock()
	e.c.x.histSend = sent.hook("REQ-G")
	sent.mu.Unlock()
	must(t, e.c.RequestHistory(ctx, itGroup2.String(), 50))
	if r := sent.last(); r.GetChatJID() != itGroup2.String() || r.GetOldestMsgID() != "G1" || r.GetOldestMsgFromMe() {
		t.Fatalf("pedido de grupo com âncora errada: %+v", r)
	}
	e.inject(onDemand(itGroup2, tBeto, []string{"GO1"}, []int64{6000}, []bool{false}))
	if hl := e.histLoaded(itGroup2.String()); len(hl) != 1 || hl[0].Added != 1 {
		t.Fatalf("grupo: %+v", hl)
	}
	if m := e.msg(itGroup2, "GO1"); m == nil || m.SenderJID != tBeto.String() {
		t.Fatalf("grupo: remetente errado: %+v", m)
	}

	// resposta vazia (bloco sem conversas) identificada pelo ID do pedido
	e.seed(tBeto, tBeto, []string{"B1"}, []int64{9000}, []bool{false})
	e.c.x.histSend = sent.hook("REQ-B")
	must(t, e.c.RequestHistory(ctx, tBeto.String(), 50))
	e.inject(&events.HistorySync{
		Data:         &waHistorySync.HistorySync{SyncType: waHistorySync.HistorySync_ON_DEMAND.Enum()},
		Notification: &waE2E.HistorySyncNotification{PeerDataRequestSessionID: proto.String("REQ-B")},
	})
	if hl := e.histLoaded(tBeto.String()); len(hl) != 1 || hl[0].Added != 0 || hl[0].Err != "" {
		t.Fatalf("resposta vazia: %+v", hl)
	}

	// tempo esgotado
	e.c.x.histTimeout = 150 * time.Millisecond
	must(t, e.c.RequestHistory(ctx, tBeto.String(), 50))
	deadline := time.Now().Add(3 * time.Second)
	for len(e.histLoaded(tBeto.String())) < 2 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	hl := e.histLoaded(tBeto.String())
	if len(hl) != 2 || hl[1].Err != errHistTimeout {
		t.Fatalf("tempo esgotado não avisou: %+v", hl)
	}
	if e.c.historyPending(tBeto.String()) {
		t.Fatal("pedido vencido continua pendente")
	}
	// resposta atrasada depois do tempo esgotado: grava, mas não gera evento
	e.inject(onDemand(tBeto, types.EmptyJID, []string{"BO1"}, []int64{8000}, []bool{false}))
	if len(e.histLoaded(tBeto.String())) != 2 || e.msg(tBeto, "BO1") == nil {
		t.Fatal("resposta atrasada tratada errado")
	}

	// falha no envio: erro claro e nada pendente
	sent.mu.Lock()
	sent.err = fmt.Errorf("falhou: %w", context.DeadlineExceeded)
	sent.mu.Unlock()
	if err := e.c.RequestHistory(ctx, tBeto.String(), 50); err == nil || e.c.historyPending(tBeto.String()) {
		t.Fatalf("falha no envio: err=%v pendente=%v", err, e.c.historyPending(tBeto.String()))
	}

	// sem o gancho de teste: cliente desconectado
	e.c.x.histSend = nil
	if err := e.c.RequestHistory(ctx, tBeto.String(), 50); !errors.Is(err, errNotConnected) {
		t.Fatalf("desconectado: esperava errNotConnected, veio %v", err)
	}
}
