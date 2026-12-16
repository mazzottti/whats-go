package wa

// Eventos: criação (EventMessage com segredo próprio), respostas cifradas
// (EncEventResponseMessage, "Event Response") e cancelamento (SecretEncryptedMessage
// EVENT_EDIT, "Event Edit"). A cifra é a da whatsmeow (DangerousInternals), a mesma das
// enquetes; aqui só montamos as mensagens e aplicamos o resultado no store.

import (
	"context"
	"crypto/rand"
	"errors"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

var _ model.Events = (*Client)(nil)

var (
	errEventCanceled = errors.New("este evento foi cancelado")
	errEventPast     = errors.New("este evento já aconteceu")
)

// eventInfoOf converte o proto do evento (o nome vai para Message.Text).
func eventInfoOf(x *waE2E.EventMessage) model.EventInfo {
	e := model.EventInfo{
		Name: x.GetName(), Description: x.GetDescription(), Location: x.GetLocation().GetName(),
		Start: x.GetStartTime(), End: x.GetEndTime(), Guests: x.GetExtraGuestsAllowed(),
		Reminder: x.GetHasReminder(), Canceled: x.GetIsCanceled(),
	}
	if e.Location == "" {
		e.Location = x.GetLocation().GetAddress()
	}
	// SUPOSIÇÃO: startTime/endTime em segundos (como no WhatsApp Web); milissegundos viram segundos
	if e.Start > 1e12 {
		e.Start /= 1000
	}
	if e.End > 1e12 {
		e.End /= 1000
	}
	return e
}

// eventProto monta o EventMessage a partir do modelo.
func eventProto(e *model.EventInfo) *waE2E.EventMessage {
	x := &waE2E.EventMessage{
		Name: proto.String(e.Name), StartTime: proto.Int64(e.Start),
		ExtraGuestsAllowed: proto.Bool(e.Guests), IsCanceled: proto.Bool(e.Canceled),
	}
	if e.Description != "" {
		x.Description = proto.String(e.Description)
	}
	if e.Location != "" {
		// SUPOSIÇÃO: local só com nome (sem coordenadas) é aceito, como o celular faz com texto livre
		x.Location = &waE2E.LocationMessage{Name: proto.String(e.Location),
			DegreesLatitude: proto.Float64(0), DegreesLongitude: proto.Float64(0)}
	}
	if e.End > 0 {
		x.EndTime = proto.Int64(e.End)
	}
	if e.Reminder {
		x.HasReminder = proto.Bool(true)
		x.ReminderOffsetSec = proto.Int64(model.EventReminderOffset)
	}
	return x
}

func responseOf(r waE2E.EventResponseMessage_EventResponseType) model.EventResponse {
	switch r {
	case waE2E.EventResponseMessage_GOING:
		return model.EventGoing
	case waE2E.EventResponseMessage_MAYBE:
		return model.EventMaybe
	case waE2E.EventResponseMessage_NOT_GOING:
		return model.EventNotGoing
	}
	return ""
}

func responseProto(r model.EventResponse) (waE2E.EventResponseMessage_EventResponseType, bool) {
	switch r {
	case model.EventGoing:
		return waE2E.EventResponseMessage_GOING, true
	case model.EventMaybe:
		return waE2E.EventResponseMessage_MAYBE, true
	case model.EventNotGoing:
		return waE2E.EventResponseMessage_NOT_GOING, true
	}
	return 0, false
}

// SendEvent cria o evento. Como nas enquetes, leva um messageSecret: é dele que saem as
// chaves das respostas e da edição/cancelamento.
// SUPOSIÇÃO: o WhatsApp aceita eventos também em conversa individual (o celular oferece).
func (c *Client) SendEvent(chatJID string, e model.EventInfo) error {
	if err := e.Validate(); err != nil {
		return err
	}
	cli, err := c.sendWA()
	if err != nil {
		return err
	}
	chat, err := c.chatJID(chatJID)
	if err != nil {
		return err
	}
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return err
	}
	e.Canceled, e.Responses = false, nil
	m, _ := c.newOutgoing(cli, chat, model.SendOpts{})
	m.Type, m.Text, m.Extra = model.TypeEvent, e.Name, e.JSON()
	msg := &waE2E.Message{EventMessage: eventProto(&e), MessageContextInfo: &waE2E.MessageContextInfo{MessageSecret: secret}}
	return c.sendTracked(cli, chat, m, msg)
}

// ownSecretID é o meu JID usado na chave das modificações (como EncryptPollVote: LID, ou o
// número quando a mensagem original veio endereçada por número).
func ownSecretID(cli *whatsmeow.Client, orig types.JID) types.JID {
	in := cli.DangerousInternals()
	if orig.Server == types.DefaultUserServer {
		return in.GetOwnID()
	}
	return in.GetOwnLID()
}

// eventKey é a chave da mensagem do evento (como a whatsmeow monta para enquetes).
func eventKey(info *types.MessageInfo) *waCommon.MessageKey {
	k := &waCommon.MessageKey{RemoteJID: proto.String(info.Chat.String()), FromMe: proto.Bool(info.IsFromMe), ID: proto.String(info.ID)}
	if info.IsGroup {
		k.Participant = proto.String(info.Sender.ToNonAD().String())
	}
	return k
}

// buildEventResponse cifra a minha resposta ao evento ev.
func (c *Client) buildEventResponse(ctx context.Context, cli *whatsmeow.Client, chat types.JID, ev *model.Message,
	r model.EventResponse, tsMS int64) (*waE2E.Message, error) {
	rt, ok := responseProto(r)
	if !ok {
		return nil, errors.New(i18n.T("resposta inválida"))
	}
	plain, err := proto.Marshal(&waE2E.EventResponseMessage{Response: rt.Enum(), TimestampMS: proto.Int64(tsMS)})
	if err != nil {
		return nil, err
	}
	info := c.msgInfo(chat, ev)
	ct, iv, err := cli.DangerousInternals().EncryptMsgSecret(ctx, ownSecretID(cli, info.Sender), info.Chat, info.Sender, info.ID,
		whatsmeow.EncSecretEventResponse, plain)
	if err != nil {
		return nil, err
	}
	return &waE2E.Message{EncEventResponseMessage: &waE2E.EncEventResponseMessage{
		EventCreationMessageKey: eventKey(info), EncPayload: ct, EncIV: iv}}, nil
}

// buildEventCancel cifra a edição que cancela o meu evento ev.
// SUPOSIÇÃO: o conteúdo cifrado é um Message com o EventMessage inteiro e isCanceled=true
// (é o que DecryptSecretEncryptedMessage devolve para EVENT_EDIT).
func (c *Client) buildEventCancel(ctx context.Context, cli *whatsmeow.Client, chat types.JID, ev *model.Message) (*waE2E.Message, error) {
	e, _ := model.ParseEvent(ev)
	e.Canceled = true
	plain, err := proto.Marshal(&waE2E.Message{EventMessage: eventProto(&e)})
	if err != nil {
		return nil, err
	}
	info := c.msgInfo(chat, ev)
	ct, iv, err := cli.DangerousInternals().EncryptMsgSecret(ctx, ownSecretID(cli, info.Sender), info.Chat, info.Sender, info.ID,
		whatsmeow.EncSecretEventEdit, plain)
	if err != nil {
		return nil, err
	}
	return &waE2E.Message{SecretEncryptedMessage: &waE2E.SecretEncryptedMessage{
		TargetMessageKey: eventKey(info), EncPayload: ct, EncIV: iv,
		SecretEncType: waE2E.SecretEncryptedMessage_EVENT_EDIT.Enum()}}, nil
}

// storedEvent busca o evento msgID da conversa.
func (c *Client) storedEvent(chat types.JID, msgID string) (*model.Message, model.EventInfo, error) {
	ev, err := c.store.Message(chat.String(), msgID)
	if err != nil {
		return nil, model.EventInfo{}, err
	}
	if ev == nil || ev.Type != model.TypeEvent {
		return nil, model.EventInfo{}, errNotFound
	}
	info, _ := model.ParseEvent(ev)
	return ev, info, nil
}

// RespondEvent envia a minha resposta (vou, talvez, não vou).
func (c *Client) RespondEvent(chatJID, msgID string, r model.EventResponse) error {
	cli, err := c.connectedWA()
	if err != nil {
		return err
	}
	chat, err := c.chatJID(chatJID)
	if err != nil {
		return err
	}
	ev, info, err := c.storedEvent(chat, msgID)
	switch {
	case err != nil:
		return err
	case info.Canceled:
		return errEventCanceled
	case info.Past(time.Now()):
		return errEventPast
	}
	ctx, cancel := c.opCtx()
	defer cancel()
	now := time.Now().UnixMilli()
	msg, err := c.buildEventResponse(ctx, cli, chat, ev, r, now)
	if err != nil {
		return err
	}
	if _, err := cli.SendMessage(ctx, chat, msg); err != nil {
		return err
	}
	c.applyEventResponse(chat.String(), msgID, c.SelfJID(), r, now, 0, true)
	return nil
}

// CancelEvent cancela um evento meu para todos.
func (c *Client) CancelEvent(chatJID, msgID string) error {
	cli, err := c.connectedWA()
	if err != nil {
		return err
	}
	chat, err := c.chatJID(chatJID)
	if err != nil {
		return err
	}
	ev, info, err := c.storedEvent(chat, msgID)
	switch {
	case err != nil:
		return err
	case !ev.FromMe:
		return errors.New(i18n.T("só quem criou o evento pode cancelá-lo"))
	case info.Canceled:
		return nil
	}
	ctx, cancel := c.opCtx()
	defer cancel()
	msg, err := c.buildEventCancel(ctx, cli, chat, ev)
	if err != nil {
		return err
	}
	if _, err := cli.SendMessage(ctx, chat, msg); err != nil {
		return err
	}
	info.Canceled = true
	ev.Extra = info.JSON()
	if c.store.UpdateMessage(ev) == nil {
		c.emit(evChanged(ev.ChatJID, ev.ID))
	}
	return nil
}

// onEventResponse decifra e aplica uma resposta recebida ao vivo (de outra pessoa ou minha,
// dada no celular). A chave depende de quem respondeu (Info.Sender): uma resposta forjada em
// nome de outro não decifra.
func (c *Client) onEventResponse(evt *events.Message, chat, target, actor string) {
	cli := c.wa()
	if cli == nil {
		return
	}
	enc := evt.Message.GetEncEventResponseMessage()
	ctx, cancel := c.opCtx()
	defer cancel()
	plain, err := cli.DangerousInternals().DecryptMsgSecret(ctx, evt, whatsmeow.EncSecretEventResponse, enc, enc.GetEventCreationMessageKey())
	if err != nil {
		c.log.Warnf("falha ao decifrar resposta a evento %s: %v", evt.Info.ID, err)
		return
	}
	var r waE2E.EventResponseMessage
	if err := proto.Unmarshal(plain, &r); err != nil {
		c.log.Warnf("resposta a evento %s ilegível: %v", evt.Info.ID, err)
		return
	}
	ts := r.GetTimestampMS()
	if ts <= 0 {
		ts = evt.Info.Timestamp.UnixMilli()
	}
	c.applyEventResponse(chat, target, actor, responseOf(r.GetResponse()), ts, int(r.GetExtraGuestCount()), true)
}

// applyEventResponse grava a resposta de who no evento (vale a mais recente por pessoa).
func (c *Client) applyEventResponse(chat, target, who string, r model.EventResponse, tsMS int64, guests int, notify bool) {
	ev, err := c.store.Message(chat, target)
	if err != nil || ev == nil || ev.Type != model.TypeEvent {
		return
	}
	info, ok := model.ParseEvent(ev)
	if !ok || !info.Respond(who, r, tsMS, guests) {
		return
	}
	ev.Extra = info.JSON()
	if c.store.UpdateMessage(ev) == nil && notify {
		c.emit(evChanged(chat, target))
	}
}

// historyEventResponses aplica as respostas que vêm junto do evento no histórico (já decifradas).
func historyEventResponses(m *model.Message, web *waWeb.WebMessageInfo, r resolver) {
	info, ok := model.ParseEvent(m)
	if !ok || len(web.GetEventResponses()) == 0 {
		return
	}
	for _, er := range web.GetEventResponses() {
		who := keySender(er.GetEventResponseMessageKey(), m.ChatJID, r)
		x := er.GetEventResponseMessage()
		ts := x.GetTimestampMS()
		if ts <= 0 {
			ts = er.GetTimestampMS()
		}
		info.Respond(who, responseOf(x.GetResponse()), ts, int(x.GetExtraGuestCount()))
	}
	m.Extra = info.JSON()
}

// applyEventEdit aplica a edição (ou o cancelamento) do evento, mantendo as respostas.
// Edição que não é de evento sobre um evento (ou o contrário) é ignorada.
func (c *Client) applyEventEdit(old, nm *model.Message, notify bool) {
	if old.Type != model.TypeEvent || nm.Type != model.TypeEvent {
		return
	}
	prev, _ := model.ParseEvent(old)
	next, ok := model.ParseEvent(nm)
	if !ok {
		return
	}
	next.Responses = prev.Responses
	next.Canceled = next.Canceled || prev.Canceled // cancelado não volta
	if next.Name == "" {
		next.Name = prev.Name
	}
	onlyCancel := next.Canceled && !prev.Canceled
	if onlyCancel {
		cmp := next
		cmp.Canceled = false
		onlyCancel = cmp.JSON() == prev.JSON() && next.Name == prev.Name
	}
	old.Text, old.Extra = next.Name, next.JSON()
	old.Edited = old.Edited || !onlyCancel
	if c.store.UpdateMessage(old) != nil {
		return
	}
	_ = c.store.RecalcChat(old.ChatJID)
	if notify {
		c.emit(evChanged(old.ChatJID, old.ID))
		c.emit(evChat(old.ChatJID))
	}
}

// actEventResponse: resposta a evento (o chamador decifra; onEventResponse).
const actEventResponse = actPollVote + 1
