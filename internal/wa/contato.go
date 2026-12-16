package wa

// Nota sobre o contato recebida do celular e recusa automática de chamadas.
//
// Nota: o WhatsApp guarda as notas no app state, índice "note_edit" (appstate.IndexNoteEdit,
// listado pela whatsmeow entre os da coleção regular_low), valor waSyncAction.NoteEditAction
// {type, chatJID, createdAt, deleted, unstructuredContent}. A whatsmeow não tem evento
// próprio: as mudanças incrementais chegam como *events.AppState genérico (só SET); na
// sincronização completa nada é emitido (EmitAppStateEventsOnFullSync = false), então notas
// que já existiam antes de parear não são importadas. Só recebemos: a nota fica ligada à
// conversa pelo campo chatJID, e só se a conversa já existe aqui. Nada é enviado ao app
// state (o formato do índice não está documentado e um patch errado iria para a conta real),
// então notas escritas neste computador ficam só nele.
// SUPOSIÇÃO (só a conta real confirma): uma nota por conversa, texto em unstructuredContent
// com type UNSTRUCTURED; notas de outro tipo são ignoradas.
//
// Chamadas: com model.SetRejectCalls ligado, uma oferta de chamada individual recebida ao
// vivo é recusada uma vez (Client.RejectCall) e vira o aviso "Chamada … recusada" na conversa.
// Não recusa chamadas de grupo, ofertas antigas entregues na reconexão nem chamadas minhas.

import (
	"context"
	"encoding/binary"
	"hash/fnv"
	"strings"
	"sync"
	"time"

	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/proto/waSyncAction"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"

	"whats-go/internal/model"
)

// Janela em que uma oferta conta como "ao vivo" (o toque dura uns 45 s); a folga negativa
// cobre relógio local um pouco atrasado.
const (
	callLiveWindow = 40 * time.Second
	callClockSkew  = 2 * time.Minute
)

type contatoState struct {
	once     sync.Once
	rejected *lru[string, bool] // chamadas já recusadas (uma vez por chamada)
	// testes: substitui o envio da recusa pela rede
	rejectSend func(ctx context.Context, from types.JID, callID string) error
}

func (s *contatoState) init() {
	s.once.Do(func() { s.rejected = newLRU[string, bool](32) })
}

// contatoEvent recebe todos os eventos depois do tratamento principal (handleEvent).
func (c *Client) contatoEvent(raw any) {
	switch evt := raw.(type) {
	case *events.AppState:
		c.onNoteEdit(evt)
	case *events.CallOffer:
		c.maybeRejectCall(evt)
	}
}

// --- nota -------------------------------------------------------------------------

func (c *Client) onNoteEdit(evt *events.AppState) {
	if len(evt.Index) == 0 || evt.Index[0] != appstate.IndexNoteEdit || evt.SyncActionValue == nil {
		return
	}
	act := evt.GetNoteEditAction()
	if act == nil {
		return
	}
	if act.Type != nil && act.GetType() != waSyncAction.NoteEditAction_UNSTRUCTURED {
		c.log.Debugf("nota do celular de tipo %v ignorada", act.GetType())
		return
	}
	j, err := types.ParseJID(act.GetChatJID())
	if err != nil || j.User == "" ||
		(j.Server != types.DefaultUserServer && j.Server != types.HiddenUserServer && j.Server != types.GroupServer) {
		c.log.Debugf("nota do celular sem conversa válida ignorada")
		return
	}
	chat := c.norm(j)
	// o índice pode trazer um JID; se trouxer outro que não o da nota, não dá para ligar com segurança
	for _, s := range evt.Index[1:] {
		if ij, e := types.ParseJID(s); e == nil && ij.User != "" && strings.Contains(s, "@") &&
			c.norm(ij).ToNonAD() != chat.ToNonAD() {
			c.log.Debugf("nota do celular com índice divergente ignorada")
			return
		}
	}
	if ch, err := c.store.Chat(chat.String()); err != nil || ch == nil {
		c.log.Debugf("nota do celular de conversa desconhecida ignorada")
		return
	}
	text := act.GetUnstructuredContent()
	changed, err := c.store.PutRemoteContactNote(chat.String(), text, act.GetDeleted(), time.Now().Unix(), noteMark(evt.Index, act))
	if err != nil {
		c.log.Warnf("gravando nota do celular: %v", err)
		return
	}
	if changed {
		// nunca o texto no log
		c.log.Debugf("nota do contato %s atualizada pelo celular", chat)
		c.emit(model.EvContactNote{ChatJID: chat.String()})
	}
}

// noteMark identifica a versão recebida (a mesma mutação entregue de novo dá a mesma marca).
func noteMark(index []string, act *waSyncAction.NoteEditAction) int64 {
	h := fnv.New64a()
	for _, s := range index {
		h.Write([]byte(s))
		h.Write([]byte{0})
	}
	var b [9]byte
	binary.LittleEndian.PutUint64(b[:8], uint64(act.GetCreatedAt()))
	if act.GetDeleted() {
		b[8] = 1
	}
	h.Write(b[:])
	h.Write([]byte(act.GetUnstructuredContent()))
	m := int64(h.Sum64() >> 1) // positivo; 0 fica reservado para "nada do celular"
	if m == 0 {
		m = 1
	}
	return m
}

// clearContactNotes apaga as notas da conta anterior (troca de conta).
func (c *Client) clearContactNotes() {
	if err := c.store.ClearContactNotes(); err != nil {
		c.log.Warnf("apagando notas da conta anterior: %v", err)
		return
	}
	c.emit(model.EvContactNote{})
}

// --- chamadas ---------------------------------------------------------------------

func (c *Client) maybeRejectCall(evt *events.CallOffer) {
	if c.setting(model.SetRejectCalls) != "1" || !evt.GroupJID.IsEmpty() || evt.CallID == "" {
		return
	}
	from := callFrom(&evt.BasicCallMeta)
	if c.isSelf(c.norm(from)) || (!evt.CallCreator.IsEmpty() && c.isSelf(c.norm(evt.CallCreator))) {
		return
	}
	age := time.Since(evt.Timestamp)
	if evt.Timestamp.IsZero() || age > callLiveWindow || age < -callClockSkew {
		return // oferta antiga (reconexão) ou sem horário
	}
	c.ct.init()
	if _, done := c.ct.rejected.Get(evt.CallID); done {
		return
	}
	c.ct.rejected.Put(evt.CallID, true)
	send := c.ct.rejectSend
	if send == nil {
		cli := c.wa()
		if cli == nil {
			return
		}
		send = cli.RejectCall
	}
	ctx, cancel := context.WithTimeout(c.baseCtx, 10*time.Second)
	err := send(ctx, evt.From, evt.CallID)
	cancel()
	if err != nil {
		// a chamada segue o caminho normal (vira "perdida" no fim)
		c.log.Warnf("recusar a chamada %s: %v", evt.CallID, err)
		return
	}
	c.calls.Delete(evt.CallID)
	chat := c.norm(from)
	c.storeNew(&model.Message{
		ChatJID:    chat.String(),
		ID:         "call-" + evt.CallID,
		SenderJID:  chat.String(),
		SenderName: c.nameOf(chat),
		TS:         evt.Timestamp.Unix(),
		Type:       model.TypeSystem,
		Text:       model.RejectedCallText(callIsVideo(evt.Data)),
	}, true, true)
}
