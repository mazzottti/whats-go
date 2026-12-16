package wa

// Mensagens fixadas (PinInChatMessage) e temporárias guardadas (KeepInChatMessage): envio,
// recebimento ao vivo (de outra pessoa ou do meu celular) e no histórico (WebMessageInfo
// pinInChat, messageAddOns e keepInChat). O estado fica nas tabelas do store (model.PinStore).
//
// O app não apaga mensagens temporárias no prazo (nunca apagou): guardar vale para o celular
// e os outros aparelhos, e aqui só aparece a marca de guardada.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

var _ model.Pins = (*Client)(nil)

const (
	// pinDefaultSecs: prazo quando a fixação chega sem duração (o padrão do WhatsApp é 7 dias).
	pinDefaultSecs = 604800
	groupPermTTL   = 3 * time.Minute
)

// pinState guarda quem pode fixar em cada grupo (cache curto e limitado).
type pinState struct {
	once  sync.Once
	perms *lru[string, groupPerm]
}

type groupPerm struct {
	locked bool            // só administradores editam os dados (e fixam mensagens)
	admins map[string]bool // JIDs normalizados (número e LID)
	at     time.Time
}

func (c *Client) groupPerms() *lru[string, groupPerm] {
	c.pins.once.Do(func() { c.pins.perms = newLRU[string, groupPerm](64) })
	return c.pins.perms
}

// addonSendHook substitui o envio pela rede (só testes).
var addonSendHook atomic.Pointer[func(types.JID, *waE2E.Message) error]

func (c *Client) pinStore() model.PinStore {
	ps, _ := c.store.(model.PinStore)
	return ps
}

// --- leitura -------------------------------------------------------------------

func (c *Client) PinnedMessages(chatJID string) ([]model.Pin, error) {
	ps := c.pinStore()
	if ps == nil {
		return nil, nil
	}
	return ps.Pins(chatJID, time.Now().Unix())
}

func (c *Client) KeepOf(chatJID, msgID string) (*model.Keep, error) {
	ps := c.pinStore()
	if ps == nil {
		return nil, nil
	}
	return ps.KeepOf(chatJID, msgID)
}

func (c *Client) KeptIDs(chatJID string) ([]string, error) {
	ps := c.pinStore()
	if ps == nil {
		return nil, nil
	}
	return ps.KeptIDs(chatJID)
}

// --- envio ---------------------------------------------------------------------

// msgKey monta a chave da mensagem alvo do ponto de vista deste aparelho.
func (c *Client) msgKey(chat types.JID, m *model.Message) *waCommon.MessageKey {
	k := &waCommon.MessageKey{RemoteJID: proto.String(chat.String()), ID: proto.String(m.ID), FromMe: proto.Bool(m.FromMe)}
	if !m.FromMe && chat.Server == types.GroupServer {
		k.Participant = proto.String(c.senderOf(m).String())
	}
	return k
}

// buildPin monta a fixação (secs > 0) ou a desafixação. O prazo vai em
// MessageContextInfo.messageAddOnDurationInSecs; a whatsmeow põe o atributo edit="2" na
// stanza por conta própria (getEditAttribute).
func buildPin(key *waCommon.MessageKey, secs int, tsMS int64) *waE2E.Message {
	typ := waE2E.PinInChatMessage_UNPIN_FOR_ALL
	if secs > 0 {
		typ = waE2E.PinInChatMessage_PIN_FOR_ALL
	}
	msg := &waE2E.Message{PinInChatMessage: &waE2E.PinInChatMessage{
		Key: key, Type: typ.Enum(), SenderTimestampMS: proto.Int64(tsMS),
	}}
	if secs > 0 {
		msg.MessageContextInfo = &waE2E.MessageContextInfo{MessageAddOnDurationInSecs: proto.Uint32(uint32(secs))}
	}
	return msg
}

// buildKeep monta guardar/deixar de guardar. Desfazer numa mensagem minha sai com
// edit="7" (a whatsmeow decide).
func buildKeep(key *waCommon.MessageKey, keep bool, tsMS int64) *waE2E.Message {
	typ := waE2E.KeepType_UNDO_KEEP_FOR_ALL
	if keep {
		typ = waE2E.KeepType_KEEP_FOR_ALL
	}
	return &waE2E.Message{KeepInChatMessage: &waE2E.KeepInChatMessage{
		Key: key, KeepType: typ.Enum(), TimestampMS: proto.Int64(tsMS),
	}}
}

func (c *Client) sendAddon(chat types.JID, msg *waE2E.Message) error {
	if f := addonSendHook.Load(); f != nil {
		return (*f)(chat, msg)
	}
	cli, err := c.connectedWA()
	if err != nil {
		return err
	}
	ctx, cancel := c.opCtx()
	defer cancel()
	_, err = cli.SendMessage(ctx, chat, msg)
	return err
}

// addonTarget valida a conversa e a mensagem alvo de uma ação.
func (c *Client) addonTarget(chatJID, msgID string) (types.JID, *model.Message, model.PinStore, error) {
	ps := c.pinStore()
	if ps == nil {
		return types.EmptyJID, nil, nil, errors.New(i18n.T("recurso indisponível"))
	}
	if _, err := c.sendWA(); err != nil {
		return types.EmptyJID, nil, nil, err
	}
	chat, err := c.chatJID(chatJID)
	if err != nil {
		return chat, nil, nil, err
	}
	m, err := c.store.Message(chat.String(), msgID)
	if err != nil {
		return chat, nil, nil, err
	}
	if m == nil {
		return chat, nil, nil, errNotFound
	}
	if m.Type == model.TypeRevoked {
		return chat, nil, nil, model.ErrPinRevoked
	}
	return chat, m, ps, nil
}

// PinMessage fixa a mensagem para todos por secs. A fixação aparece na hora; se o envio
// falhar, as fixadas voltam ao que eram.
func (c *Client) PinMessage(chatJID, msgID string, secs int) error {
	if !slices.Contains(model.PinDurations, secs) {
		return model.ErrPinDuration
	}
	return c.setPin(chatJID, msgID, secs)
}

func (c *Client) UnpinMessage(chatJID, msgID string) error { return c.setPin(chatJID, msgID, 0) }

func (c *Client) setPin(chatJID, msgID string, secs int) error {
	chat, m, ps, err := c.addonTarget(chatJID, msgID)
	if err != nil {
		return err
	}
	jid := chat.String()
	if chat.Server == types.GroupServer && !c.mayPin(jid, c.SelfJID(), true) {
		return model.ErrPinAdmin
	}
	before, err := ps.PinRows(jid)
	if err != nil {
		return err
	}
	now := time.Now()
	p := model.Pin{ChatJID: jid, MsgID: msgID, By: c.SelfJID(), TS: now.UnixMilli(), Pinned: secs > 0}
	for _, r := range before { // sempre depois da última ação gravada (ordem das fixadas)
		p.TS = max(p.TS, r.TS+1)
	}
	if secs > 0 {
		p.Until = now.Unix() + int64(secs)
	}
	if _, err := ps.ApplyPin(p); err != nil {
		return err
	}
	c.emit(model.EvPins{ChatJID: jid})
	if err := c.sendAddon(chat, buildPin(c.msgKey(chat, m), secs, p.TS)); err != nil {
		if e := ps.RestorePins(jid, before); e != nil {
			c.log.Warnf("desfazendo fixação de %s: %v", msgID, e)
		}
		c.emit(model.EvPins{ChatJID: jid})
		op := "desafixando a mensagem"
		if secs > 0 {
			op = "fixando a mensagem"
		}
		return ptErr(op, err)
	}
	if secs > 0 {
		c.pinNotice(jid, "pin-"+msgID+"-"+strconv.FormatInt(p.TS, 36), c.SelfJID(), now.Unix())
	}
	return nil
}

// KeepMessage guarda (ou deixa de guardar) uma mensagem temporária para todos.
func (c *Client) KeepMessage(chatJID, msgID string, keep bool) error {
	chat, m, ps, err := c.addonTarget(chatJID, msgID)
	if err != nil {
		return err
	}
	jid := chat.String()
	old, err := ps.KeepOf(jid, msgID)
	if err != nil {
		return err
	}
	if old == nil {
		return model.ErrNotEphemeral
	}
	self := c.SelfJID()
	author := c.senderOf(m).String()
	nk, ok := keepAction(old, self, author, keep, time.Now().UnixMilli())
	if !ok {
		if keep {
			return model.ErrKeepLocked
		}
		return errors.New(i18n.T("só quem guardou ou quem enviou a mensagem pode desfazer"))
	}
	nk.ChatJID, nk.MsgID = jid, msgID
	if _, err := ps.ApplyKeep(nk, true); err != nil {
		return err
	}
	c.emit(evChanged(jid, msgID))
	if err := c.sendAddon(chat, buildKeep(c.msgKey(chat, m), keep, nk.TS)); err != nil {
		if _, e := ps.ApplyKeep(*old, true); e != nil {
			c.log.Warnf("desfazendo guardar %s: %v", msgID, e)
		}
		c.emit(evChanged(jid, msgID))
		op := "deixando de guardar a mensagem"
		if keep {
			op = "guardando a mensagem"
		}
		return ptErr(op, err)
	}
	return nil
}

// keepAction aplica as regras do WhatsApp: qualquer um guarda, a menos que quem enviou tenha
// desfeito (aí só ele); desfazer cabe a quem guardou ou a quem enviou, e o desfazer de quem
// enviou impede novos "guardar". old pode ser nil (mensagem ainda não registrada).
func keepAction(old *model.Keep, actor, author string, keep bool, tsMS int64) (model.Keep, bool) {
	byAuthor := actor != "" && actor == author
	nk := model.Keep{By: actor, TS: tsMS, Kept: keep}
	if keep {
		if old != nil && old.Locked && !byAuthor {
			return nk, false
		}
		return nk, true
	}
	if byAuthor {
		nk.Locked = true
		return nk, true
	}
	if old != nil && old.Kept && old.By != "" && old.By != actor {
		return nk, false
	}
	if old != nil {
		nk.Locked = old.Locked
	}
	return nk, true
}

// --- permissão em grupos ----------------------------------------------------------

// mayPin diz se actor pode fixar no grupo: com o grupo restrito (só admins editam os dados),
// só administradores. Sem como saber (desconectado, falha), deixa passar: o servidor e o
// celular de cada um aplicam a regra também (SUPOSIÇÃO).
func (c *Client) mayPin(jid, actor string, fetch bool) bool {
	gp, ok := c.groupPerms().Get(jid)
	if !ok || time.Since(gp.at) > groupPermTTL {
		if !fetch {
			return true
		}
		var err error
		if gp, err = c.fetchGroupPerm(jid); err != nil {
			return true
		}
	}
	return !gp.locked || gp.admins[actor]
}

func (c *Client) fetchGroupPerm(jid string) (groupPerm, error) {
	cli, err := c.connectedWA()
	if err != nil {
		return groupPerm{}, err
	}
	j, err := types.ParseJID(jid)
	if err != nil {
		return groupPerm{}, err
	}
	ctx, cancel := c.ctxOp(context.Background(), 20*time.Second)
	defer cancel()
	gi, err := cli.GetGroupInfo(ctx, j)
	if err != nil {
		return groupPerm{}, err
	}
	gp := groupPerm{locked: gi.IsLocked, admins: map[string]bool{}, at: time.Now()}
	for _, p := range gi.Participants {
		if !p.IsAdmin && !p.IsSuperAdmin {
			continue
		}
		for _, x := range []types.JID{p.JID, p.PhoneNumber, p.LID} {
			if !x.IsEmpty() {
				gp.admins[c.norm(x.ToNonAD()).String()] = true
				gp.admins[x.ToNonAD().String()] = true
			}
		}
	}
	c.groupPerms().Put(jid, gp)
	return gp, nil
}

// --- recebimento -----------------------------------------------------------------------

// pinsOnMessage trata, ao vivo, fixar/desafixar, guardar/desfazer e a marca de temporária
// (mensagem já gravada por onMessage).
func (c *Client) pinsOnMessage(evt *events.Message) {
	ps := c.pinStore()
	msg := evt.Message
	if ps == nil || msg == nil {
		return
	}
	chat, sender := chatAndSender(&evt.Info, c)
	jid := chat.String()
	actor := sender.String()
	if evt.Info.IsFromMe {
		actor = c.SelfJID()
	}
	tsMS := evt.Info.Timestamp.UnixMilli()
	switch {
	case msg.GetPinInChatMessage() != nil:
		pm := msg.GetPinInChatMessage()
		if v := pm.GetSenderTimestampMS(); v > 0 {
			tsMS = v
		}
		pin := pm.GetType() == waE2E.PinInChatMessage_PIN_FOR_ALL
		if !pin && pm.GetType() != waE2E.PinInChatMessage_UNPIN_FOR_ALL {
			return
		}
		secs := msg.GetMessageContextInfo().GetMessageAddOnDurationInSecs()
		apply := func() {
			if c.applyPinAction(ps, jid, pm.GetKey().GetID(), actor, pin, tsMS, secs) && pin {
				c.pinNotice(jid, "pin-"+evt.Info.ID, actor, evt.Info.Timestamp.Unix())
			}
		}
		// em grupo, confere se quem fixou podia (o meu celular já conferiu)
		if chat.Server == types.GroupServer && !evt.Info.IsFromMe {
			if _, cached := c.groupPerms().Get(jid); !cached {
				if _, err := c.connectedWA(); err == nil {
					go func() {
						if c.mayPin(jid, actor, true) {
							apply()
						}
					}()
					return
				}
			}
			if !c.mayPin(jid, actor, false) {
				c.log.Warnf("fixação de %s em %s ignorada: só administradores fixam", actor, jid)
				return
			}
		}
		apply()
	case msg.GetKeepInChatMessage() != nil:
		km := msg.GetKeepInChatMessage()
		if v := km.GetTimestampMS(); v > 0 {
			tsMS = v
		}
		c.applyKeepKey(ps, jid, km.GetKey(), actor, km.GetKeepType(), tsMS)
	default:
		if ci := contextOf(msg); ci.GetExpiration() > 0 {
			c.markEphemeral(ps, jid, evt.Info.ID)
		}
	}
}

func (c *Client) markEphemeral(ps model.PinStore, jid, id string) {
	if err := ps.MarkEphemeral(jid, id); err != nil {
		c.log.Warnf("marcando temporária %s: %v", id, err)
	}
}

// noteSentEphemeral marca como temporária a mensagem que eu envio com prazo.
func (c *Client) noteSentEphemeral(m *model.Message, msg *waE2E.Message) {
	if ps := c.pinStore(); ps != nil && contextOf(msg).GetExpiration() > 0 {
		c.markEphemeral(ps, m.ChatJID, m.ID)
	}
}

// applyPinAction grava fixar/desafixar e avisa a UI. true = mudou.
func (c *Client) applyPinAction(ps model.PinStore, jid, target, actor string, pin bool, tsMS int64, secs uint32) bool {
	if target == "" {
		return false
	}
	p := model.Pin{ChatJID: jid, MsgID: target, By: actor, TS: tsMS, Pinned: pin}
	if pin {
		if secs == 0 {
			secs = pinDefaultSecs
		}
		p.Until = tsMS/1000 + int64(secs)
	}
	changed, err := ps.ApplyPin(p)
	if err != nil {
		c.log.Warnf("gravando fixação %s: %v", target, err)
		return false
	}
	if changed {
		c.emit(model.EvPins{ChatJID: jid})
	}
	return changed
}

// applyKeepKey aplica guardar/desfazer vindo de actor sobre a mensagem da chave (chave do
// ponto de vista de quem mandou a ação).
func (c *Client) applyKeepKey(ps model.PinStore, jid string, key *waCommon.MessageKey, actor string, kt waE2E.KeepType, tsMS int64) {
	c.applyKeep(ps, jid, key.GetID(), actor, c.keyAuthor(jid, key, actor), kt, tsMS)
}

func (c *Client) applyKeep(ps model.PinStore, jid, target, actor, author string, kt waE2E.KeepType, tsMS int64) {
	if target == "" || (kt != waE2E.KeepType_KEEP_FOR_ALL && kt != waE2E.KeepType_UNDO_KEEP_FOR_ALL) {
		return
	}
	old, err := ps.KeepOf(jid, target)
	if err != nil {
		return
	}
	nk, ok := keepAction(old, actor, author, kt == waE2E.KeepType_KEEP_FOR_ALL, tsMS)
	if !ok {
		c.log.Warnf("guardar %s em %s por %s ignorado (sem permissão)", target, jid, actor)
		return
	}
	nk.ChatJID, nk.MsgID = jid, target
	if changed, err := ps.ApplyKeep(nk, false); err == nil && changed {
		c.emit(evChanged(jid, target))
	}
}

// keyAuthor descobre quem enviou a mensagem alvo: pelo store, ou pela chave (fromMe é do
// ponto de vista de quem mandou a ação).
func (c *Client) keyAuthor(jid string, key *waCommon.MessageKey, actor string) string {
	if m, err := c.store.Message(jid, key.GetID()); err == nil && m != nil {
		if m.FromMe {
			return c.SelfJID()
		}
		return c.normStr(m.SenderJID)
	}
	if key.GetFromMe() {
		return actor
	}
	if p := key.GetParticipant(); p != "" {
		return c.normStr(p)
	}
	if actor == c.SelfJID() {
		return jid // conversa individual: a outra pessoa
	}
	return c.SelfJID()
}

// pinNotice grava o aviso "X fixou uma mensagem", como no WhatsApp.
func (c *Client) pinNotice(jid, id, by string, ts int64) {
	self := c.SelfJID()
	who := "Você"
	if by != self {
		j, _ := types.ParseJID(by)
		who = actor(j, c)
	}
	c.storeNew(&model.Message{ChatJID: jid, ID: id, SenderJID: by, FromMe: by == self,
		TS: ts, Type: model.TypeSystem, Text: fmt.Sprintf("%s fixou uma mensagem", who)}, false, true)
}

// --- histórico ---------------------------------------------------------------------------

// historyPinKeep aplica o que uma mensagem do histórico traz: a própria ação (fixar/guardar),
// a fixação anexada (pinInChat, messageAddOns), o guardar anexado (keepInChat) e a marca de
// temporária. O histórico vem do meu celular, que já conferiu quem podia (sem nova checagem).
func (c *Client) historyPinKeep(jid string, web *waWeb.WebMessageInfo, evt *events.Message) {
	ps := c.pinStore()
	if ps == nil || web == nil || evt == nil {
		return
	}
	_, sender := chatAndSender(&evt.Info, c)
	actor := sender.String()
	if evt.Info.IsFromMe {
		actor = c.SelfJID()
	}
	id := evt.Info.ID
	tsMS := evt.Info.Timestamp.UnixMilli()
	msg := evt.Message
	switch {
	case msg.GetPinInChatMessage() != nil:
		pm := msg.GetPinInChatMessage()
		if v := pm.GetSenderTimestampMS(); v > 0 {
			tsMS = v
		}
		if t := pm.GetType(); t == waE2E.PinInChatMessage_PIN_FOR_ALL || t == waE2E.PinInChatMessage_UNPIN_FOR_ALL {
			c.applyPinAction(ps, jid, pm.GetKey().GetID(), actor, t == waE2E.PinInChatMessage_PIN_FOR_ALL, tsMS,
				msg.GetMessageContextInfo().GetMessageAddOnDurationInSecs())
		}
	case msg.GetKeepInChatMessage() != nil:
		km := msg.GetKeepInChatMessage()
		if v := km.GetTimestampMS(); v > 0 {
			tsMS = v
		}
		c.applyKeepKey(ps, jid, km.GetKey(), actor, km.GetKeepType(), tsMS)
	}
	// SUPOSIÇÃO: pinInChat acompanha o aviso "fixou" (stub) e aponta, pela chave, a mensagem fixada.
	if pc := web.GetPinInChat(); pc != nil {
		ts := pc.GetSenderTimestampMS()
		if ts == 0 {
			ts = pc.GetServerTimestampMS()
		}
		if ts == 0 {
			ts = tsMS
		}
		if t := pc.GetType(); t == waWeb.PinInChat_PIN_FOR_ALL || t == waWeb.PinInChat_UNPIN_FOR_ALL {
			c.applyPinAction(ps, jid, pc.GetKey().GetID(), actor, t == waWeb.PinInChat_PIN_FOR_ALL, ts,
				pc.GetMessageAddOnContextInfo().GetMessageAddOnDurationInSecs())
		}
	}
	// fixações anexadas à própria mensagem fixada
	for _, ao := range web.GetMessageAddOns() {
		if ao.GetMessageAddOnType() != waWeb.MessageAddOn_PIN_IN_CHAT {
			continue
		}
		pm := ao.GetMessageAddOn().GetPinInChatMessage()
		t := pm.GetType()
		if t != waE2E.PinInChatMessage_PIN_FOR_ALL && t != waE2E.PinInChatMessage_UNPIN_FOR_ALL {
			continue
		}
		ts := pm.GetSenderTimestampMS()
		if ts == 0 {
			ts = ao.GetSenderTimestampMS()
		}
		by := keySender(ao.GetMessageAddOnKey(), jid, c)
		target := pm.GetKey().GetID()
		if target == "" {
			target = id
		}
		c.applyPinAction(ps, jid, target, by, t == waE2E.PinInChatMessage_PIN_FOR_ALL, ts,
			ao.GetAddOnContextInfo().GetMessageAddOnDurationInSecs())
	}
	// SUPOSIÇÃO: keepInChat vem na própria mensagem guardada; deviceJID é quem guardou.
	if kc := web.GetKeepInChat(); kc != nil {
		ts := kc.GetClientTimestampMS()
		if ts == 0 {
			ts = kc.GetServerTimestampMS()
		}
		by := ""
		if d, err := types.ParseJID(kc.GetDeviceJID()); err == nil && !d.IsEmpty() {
			by = c.norm(d.ToNonAD()).String()
		}
		if by == "" {
			by = actor
		}
		// a chave aqui é do ponto de vista do meu celular (fromMe = eu)
		target, author := kc.GetKey().GetID(), actor
		if target == "" || target == id {
			target = id
		} else if m, err := c.store.Message(jid, target); err == nil && m != nil {
			author = c.senderOf(m).String()
		} else {
			author = keySender(kc.GetKey(), jid, c)
		}
		c.applyKeep(ps, jid, target, by, author, kc.GetKeepType(), ts)
	}
	if contextOf(msg).GetExpiration() > 0 || web.GetEphemeralDuration() > 0 {
		c.markEphemeral(ps, jid, id)
	}
}
