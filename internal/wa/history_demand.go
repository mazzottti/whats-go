package wa

// Histórico sob demanda ("carregar mensagens mais antigas do celular"): pede ao aparelho
// principal um lote de mensagens anteriores à mais antiga que temos da conversa. O pedido
// vai como mensagem "peer" para a própria conta (whatsmeow.BuildHistorySyncRequest +
// SendPeerMessage); a resposta chega depois, como events.HistorySync do tipo ON_DEMAND,
// é gravada por onHistorySync e encerra o pedido com model.EvHistoryLoaded.

import (
	"context"
	"errors"
	"math"
	"strings"
	"time"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

const (
	histDemandTimeout = 60 * time.Second
	histDemandMax     = 100 // teto do lote pedido (o recomendado pela whatsmeow é 50)
	histCountLimit    = 100000
)

var errHistNoAnchor = errors.New("a conversa não tem mensagens neste computador para servir de referência ao pedido")

const errHistTimeout = "O celular não respondeu. Confira se ele está ligado e com internet."

// histReq é um pedido de histórico em andamento para uma conversa.
type histReq struct {
	anchor model.Cursor // mensagem mais antiga no momento do pedido
	before int          // mensagens já existentes antes da âncora (mensagens locais de sistema)
	reqID  string       // ID da mensagem de pedido (pode voltar em peerDataRequestSessionID)
	timer  *time.Timer
}

// histAnchor devolve a mensagem mais antiga da conversa que existe também no celular
// (avisos gerados localmente, com ID "sys-…"/"call-…", não servem de referência).
func (c *Client) histAnchor(jid string) (*model.Message, error) {
	cur := model.Cursor{TS: math.MinInt64}
	for range 10 {
		ms, err := c.store.MessagesAfter(jid, cur, 50)
		if err != nil {
			return nil, err
		}
		for i := range ms {
			if id := ms[i].ID; id != "" && !strings.HasPrefix(id, "sys-") && !strings.HasPrefix(id, "call-") {
				return &ms[i], nil
			}
		}
		if len(ms) < 50 {
			break
		}
		cur = model.Cursor{TS: ms[len(ms)-1].TS, Seq: ms[len(ms)-1].Seq}
	}
	return nil, errHistNoAnchor
}

// countBefore conta as mensagens da conversa anteriores ao cursor (até histCountLimit).
func (c *Client) countBefore(jid string, cur model.Cursor) int {
	ms, err := c.store.MessagesBefore(jid, &cur, histCountLimit)
	if err != nil {
		return 0
	}
	return len(ms)
}

// RequestHistory pede ao celular até count mensagens anteriores à mais antiga que há
// neste computador. Retorna assim que o pedido é enviado; o resultado chega por
// model.EvHistoryLoaded. Um segundo pedido para a mesma conversa enquanto o primeiro não
// terminou é ignorado (devolve nil).
func (c *Client) RequestHistory(ctx context.Context, chatJID string, count int) error {
	cli := c.wa()
	if cli == nil || cli.Store == nil || cli.Store.ID == nil {
		return errNotPaired
	}
	send := c.x.histSend
	if send == nil {
		if !cli.IsConnected() {
			return errNotConnected
		}
		send = func(ctx context.Context, msg *waE2E.Message) (string, error) {
			resp, err := cli.SendPeerMessage(ctx, msg)
			return resp.ID, err
		}
	}
	j, err := c.chatJID(chatJID)
	if err != nil {
		return err
	}
	jid := j.String()
	if count <= 0 || count > histDemandMax {
		count = 50
	}
	anchor, err := c.histAnchor(jid)
	if err != nil {
		return err
	}
	cur := model.Cursor{TS: anchor.TS, Seq: anchor.Seq}

	c.x.histMu.Lock()
	if c.x.hist[jid] != nil {
		c.x.histMu.Unlock()
		return nil // já há um pedido em andamento para esta conversa
	}
	req := &histReq{anchor: cur}
	c.x.hist[jid] = req
	c.x.histMu.Unlock()
	req.before = c.countBefore(jid, cur)

	info := &types.MessageInfo{
		MessageSource: types.MessageSource{Chat: j, IsFromMe: anchor.FromMe, IsGroup: j.Server == types.GroupServer},
		ID:            anchor.ID,
		Timestamp:     time.Unix(anchor.TS, 0),
	}
	if s, err := parseJID(anchor.SenderJID); err == nil {
		info.Sender = s
	}
	id, err := send(ctx, cli.BuildHistorySyncRequest(info, count))
	if err != nil {
		c.x.histMu.Lock()
		if c.x.hist[jid] == req {
			delete(c.x.hist, jid)
		}
		c.x.histMu.Unlock()
		return ptErr("pedir mensagens antigas ao celular", err)
	}
	c.x.histMu.Lock()
	if c.x.hist[jid] == req { // a resposta pode ter chegado antes daqui
		req.reqID = id
		timeout := c.x.histTimeout
		if timeout <= 0 {
			timeout = histDemandTimeout
		}
		req.timer = time.AfterFunc(timeout, func() { c.endHistoryRequest(jid, req, 0, i18n.T(errHistTimeout)) })
	}
	c.x.histMu.Unlock()
	return nil
}

// endHistoryRequest encerra o pedido (se ainda for o vigente) e avisa a UI.
func (c *Client) endHistoryRequest(jid string, req *histReq, added int, errText string) {
	c.x.histMu.Lock()
	if c.x.hist[jid] != req {
		c.x.histMu.Unlock()
		return
	}
	delete(c.x.hist, jid)
	if req.timer != nil {
		req.timer.Stop()
	}
	c.x.histMu.Unlock()
	c.emit(model.EvHistoryLoaded{ChatJID: jid, Added: added, Err: errText})
}

// finishHistoryRequests responde aos pedidos atendidos por um bloco ON_DEMAND já gravado:
// pelas conversas que vieram no bloco ou pelo ID de sessão do pedido. Um bloco sem nenhuma
// conversa (o celular não tem mais nada) encerra o único pedido pendente, se houver só um.
func (c *Client) finishHistoryRequests(chats []string, sessionID string, nConvs int) {
	type done struct {
		jid string
		req *histReq
	}
	var ds []done
	c.x.histMu.Lock()
	seen := map[string]bool{}
	for _, jid := range chats {
		if r := c.x.hist[jid]; r != nil && !seen[jid] {
			seen[jid] = true
			ds = append(ds, done{jid, r})
		}
	}
	if len(ds) == 0 {
		for jid, r := range c.x.hist {
			if (sessionID != "" && r.reqID == sessionID) || (nConvs == 0 && len(c.x.hist) == 1) {
				ds = append(ds, done{jid, r})
				break
			}
		}
	}
	c.x.histMu.Unlock()
	for _, d := range ds {
		added := max(c.countBefore(d.jid, d.req.anchor)-d.req.before, 0)
		c.endHistoryRequest(d.jid, d.req, added, "")
	}
}

// historyPending informa se há pedido em andamento para a conversa (testes).
func (c *Client) historyPending(jid string) bool {
	c.x.histMu.Lock()
	defer c.x.histMu.Unlock()
	return c.x.hist[jid] != nil
}
