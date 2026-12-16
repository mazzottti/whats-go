package wa

import (
	"time"

	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waSyncAction"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"

	"whats-go/internal/model"
)

// lastKey devolve data e chave da última mensagem da conversa (para patches de app state).
func (c *Client) lastKey(chat types.JID) (time.Time, *waCommon.MessageKey) {
	cli := c.wa()
	msgs, err := c.store.MessagesBefore(chat.String(), nil, 1)
	if err != nil || len(msgs) == 0 || cli == nil {
		return time.Time{}, nil
	}
	m := &msgs[0]
	return time.Unix(m.TS, 0), cli.BuildMessageKey(chat, c.senderOf(m), m.ID)
}

func (c *Client) sendPatch(p appstate.PatchInfo) error {
	cli, err := c.connectedWA()
	if err != nil {
		return err
	}
	ctx, cancel := c.opCtx()
	defer cancel()
	return cli.SendAppState(ctx, p)
}

// MarkRead envia recibos de leitura das não lidas, zera o contador e sincroniza com o celular.
func (c *Client) MarkRead(chatJID string) error {
	chat, err := c.chatJID(chatJID)
	if err != nil {
		return err
	}
	jid := chat.String()
	ch, err := c.store.Chat(jid)
	if err != nil {
		return err
	}
	if ch == nil {
		return nil
	}
	if err := c.store.SetUnread(jid, 0); err != nil {
		return err
	}
	c.emit(evChat(jid))
	if ch.Unread == 0 {
		return nil
	}
	cli, err := c.connectedWA()
	if err != nil {
		return err
	}
	n := ch.Unread
	if n < 0 {
		n = 1
	}
	if n > 200 {
		n = 200
	}
	msgs, err := c.store.MessagesBefore(jid, nil, n+20)
	if err != nil {
		return err
	}
	// agrupa por remetente (exigência do protocolo em grupos)
	bySender := map[string][]string{}
	var order []string
	count := 0
	for i := len(msgs) - 1; i >= 0 && count < n; i-- {
		m := &msgs[i]
		if m.FromMe || m.Type == model.TypeSystem {
			continue
		}
		count++
		if _, ok := bySender[m.SenderJID]; !ok {
			order = append(order, m.SenderJID)
		}
		bySender[m.SenderJID] = append(bySender[m.SenderJID], m.ID)
	}
	ctx, cancel := c.opCtx()
	defer cancel()
	now := time.Now()
	// confirmações de leitura desligadas no app: "read-self" sincroniza os meus aparelhos sem
	// mostrar os tiques azuis ao remetente
	rt := types.ReceiptTypeRead
	if !c.sendReadReceipts() {
		rt = types.ReceiptTypeReadSelf
	}
	var firstErr error
	for _, s := range order {
		sender, _ := types.ParseJID(s)
		if err := cli.MarkRead(ctx, bySender[s], now, chat, sender, rt); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	// Os recibos de leitura já zeram o contador no celular. O patch de app state só é necessário
	// para desfazer "marcar como não lida" (fazê-lo a cada abertura de conversa gera escrita de app
	// state desnecessária e conflitos de versão).
	if ch.Unread < 0 {
		ts, key := c.lastKey(chat)
		if err := cli.SendAppState(ctx, appstate.BuildMarkChatAsRead(chat, true, ts, key)); err != nil {
			c.log.Warnf("app state marcar como lida: %v", err)
		}
	}
	return firstErr
}

// MarkUnread marca a conversa como não lida (aqui e no celular).
func (c *Client) MarkUnread(chatJID string) error {
	chat, err := c.chatJID(chatJID)
	if err != nil {
		return err
	}
	ts, key := c.lastKey(chat)
	if err := c.sendPatch(appstate.BuildMarkChatAsRead(chat, false, ts, key)); err != nil {
		return err
	}
	if err := c.store.SetUnread(chat.String(), -1); err != nil {
		return err
	}
	c.emit(evChat(chat.String()))
	return nil
}

// SetTyping informa "digitando"/"gravando áudio".
func (c *Client) SetTyping(chatJID string, typing, audio bool) {
	cli, err := c.connectedWA()
	if err != nil {
		return
	}
	chat, err := c.chatJID(chatJID)
	if err != nil {
		return
	}
	state, media := types.ChatPresencePaused, types.ChatPresenceMediaText
	if typing {
		state = types.ChatPresenceComposing
		if audio {
			media = types.ChatPresenceMediaAudio
		}
	}
	ctx, cancel := c.opCtx()
	defer cancel()
	_ = cli.SendChatPresence(ctx, chat, state, media)
}

// SubscribePresence pede atualizações de online/visto por último de um contato.
func (c *Client) SubscribePresence(jid string) {
	cli, err := c.connectedWA()
	if err != nil {
		return
	}
	j, err := c.chatJID(jid)
	if err != nil || j.Server != types.DefaultUserServer {
		return
	}
	ctx, cancel := c.opCtx()
	defer cancel()
	_ = cli.SubscribePresence(ctx, j)
}

// PinChat fixa/desafixa.
func (c *Client) PinChat(chatJID string, pinned bool) error {
	chat, err := c.chatJID(chatJID)
	if err != nil {
		return err
	}
	if err := c.sendPatch(appstate.BuildPin(chat, pinned)); err != nil {
		return err
	}
	if err := c.store.SetChatFlags(chat.String(), &pinned, nil, nil); err != nil {
		return err
	}
	c.emit(evChat(chat.String()))
	return nil
}

// MuteChat silencia até until (unix); 0 reativa; -1 para sempre.
func (c *Client) MuteChat(chatJID string, until int64) error {
	chat, err := c.chatJID(chatJID)
	if err != nil {
		return err
	}
	var p appstate.PatchInfo
	switch {
	case until == 0:
		p = appstate.BuildMuteAbs(chat, false, nil)
	case until < 0:
		p = appstate.BuildMuteAbs(chat, true, nil)
	default:
		ms := until * 1000
		p = appstate.BuildMuteAbs(chat, true, &ms)
	}
	if err := c.sendPatch(p); err != nil {
		return err
	}
	if err := c.store.SetChatFlags(chat.String(), nil, &until, nil); err != nil {
		return err
	}
	c.emit(evChat(chat.String()))
	return nil
}

// ArchiveChat arquiva/desarquiva (arquivar também desafixa).
func (c *Client) ArchiveChat(chatJID string, archived bool) error {
	chat, err := c.chatJID(chatJID)
	if err != nil {
		return err
	}
	ts, key := c.lastKey(chat)
	if err := c.sendPatch(appstate.BuildArchive(chat, archived, ts, key)); err != nil {
		return err
	}
	var pinned *bool
	if archived {
		f := false
		pinned = &f
	}
	if err := c.store.SetChatFlags(chat.String(), pinned, nil, &archived); err != nil {
		return err
	}
	c.emit(evChat(chat.String()))
	return nil
}

// DeleteChat apaga a conversa aqui e no celular.
func (c *Client) DeleteChat(chatJID string) error {
	chat, err := c.chatJID(chatJID)
	if err != nil {
		return err
	}
	ts, key := c.lastKey(chat)
	if err := c.sendPatch(appstate.BuildDeleteChat(chat, ts, key, false)); err != nil {
		return err
	}
	if err := c.store.DeleteChat(chat.String()); err != nil {
		return err
	}
	c.emit(model.EvChat{JID: chat.String(), Deleted: true})
	return nil
}

// buildDeleteForMe monta o patch "apagar para mim" (a whatsmeow não traz helper).
func buildDeleteForMe(chat, sender types.JID, id string, fromMe bool, ts time.Time) appstate.PatchInfo {
	fm, s := "0", "0"
	if fromMe {
		fm = "1"
	} else if chat.Server == types.GroupServer && !sender.IsEmpty() {
		s = sender.ToNonAD().String()
	}
	return appstate.PatchInfo{
		Type: appstate.WAPatchRegularHigh,
		Mutations: []appstate.MutationInfo{{
			Index:   []string{appstate.IndexDeleteMessageForMe, chat.String(), id, fm, s},
			Version: 3,
			Value: &waSyncAction.SyncActionValue{
				DeleteMessageForMeAction: &waSyncAction.DeleteMessageForMeAction{
					DeleteMedia:      proto.Bool(false),
					MessageTimestamp: proto.Int64(ts.Unix()),
				},
			},
		}},
	}
}

// DeleteForMe apaga só para mim (aqui e nos meus aparelhos).
func (c *Client) DeleteForMe(chatJID, msgID string) error {
	chat, err := c.chatJID(chatJID)
	if err != nil {
		return err
	}
	m, err := c.store.Message(chat.String(), msgID)
	if err != nil {
		return err
	}
	if m == nil {
		return errNotFound
	}
	if err := c.sendPatch(buildDeleteForMe(chat, c.senderOf(m), msgID, m.FromMe, time.Unix(m.TS, 0))); err != nil {
		return err
	}
	if err := c.store.DeleteMessage(chat.String(), msgID); err != nil {
		return err
	}
	_ = c.store.RecalcChat(chat.String())
	c.emit(model.EvMessageChanged{ChatJID: chat.String(), ID: msgID, Deleted: true})
	c.emit(evChat(chat.String()))
	return nil
}

// StarMessage marca/desmarca com estrela.
func (c *Client) StarMessage(chatJID, msgID string, starred bool) error {
	chat, err := c.chatJID(chatJID)
	if err != nil {
		return err
	}
	m, err := c.store.Message(chat.String(), msgID)
	if err != nil {
		return err
	}
	if m == nil {
		return errNotFound
	}
	if err := c.sendPatch(appstate.BuildStar(chat, c.senderOf(m), msgID, m.FromMe, starred)); err != nil {
		return err
	}
	if err := c.store.SetStarred(chat.String(), msgID, starred); err != nil {
		return err
	}
	c.emit(evChanged(chat.String(), msgID))
	return nil
}
