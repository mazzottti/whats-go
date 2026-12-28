package wa

import (
	"log"
	"time"

	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"

	"whats-go/internal/model"
)

func skipChat(j types.JID) bool {
	return j == types.StatusBroadcastJID || j.Server == types.NewsletterServer ||
		j.Server == types.BroadcastServer
}

// onMessage trata uma mensagem recebida ao vivo (inclusive as enviadas pelo celular).
func (c *Client) onMessage(evt *events.Message, live bool) {
	// resposta do celular a um pedido nosso (reenvio de figurinhas): a whatsmeow não trata
	if c.onPeerResponse(evt) {
		return
	}
	// status, canais, listas de transmissão e mensagens de protocolo entre os próprios aparelhos
	if skipChat(evt.Info.Chat) || evt.Info.Category == "peer" {
		return
	}
	p := convertEvent(evt, c)
	m := p.msg
	actorJID := m.SenderJID
	if m.FromMe {
		actorJID = c.SelfJID()
	}
	if live && m.Type == model.TypeUnsupported {
		// só o nome do tipo, sem conteúdo nem contato: diz o que falta tratar
		log.Printf("mensagem de tipo não tratado: %v", contentFields(evt.Message))
	}
	switch p.kind {
	case actNew:
		c.storeNew(m, live && !m.FromMe && countsAsUnread(m), live)
	case actReaction:
		c.applyReaction(m.ChatJID, p.targetID, actorJID, p.emoji, true)
	case actEncReaction:
		cli := c.wa()
		if cli == nil {
			return
		}
		ctx, cancel := c.opCtx()
		defer cancel()
		rm, err := cli.DecryptReaction(ctx, evt)
		if err != nil {
			c.log.Warnf("falha ao decifrar reação %s: %v", evt.Info.ID, err)
			return
		}
		c.applyReaction(m.ChatJID, p.targetID, actorJID, rm.GetText(), true)
	case actEdit:
		if c.canEdit(m.ChatJID, p.targetID, m) {
			c.applyEdit(m.ChatJID, p.targetID, m, true)
		}
	case actSecretEdit:
		cli := c.wa()
		if cli == nil {
			return
		}
		ctx, cancel := c.opCtx()
		defer cancel()
		dec, err := cli.DecryptSecretEncryptedMessage(ctx, evt)
		if err != nil {
			c.log.Warnf("falha ao decifrar edição %s: %v", evt.Info.ID, err)
			return
		}
		content := dec
		if pm := dec.GetProtocolMessage(); pm.GetEditedMessage() != nil {
			content = pm.GetEditedMessage()
		}
		nm := *m
		if convertContent(content, &nm, c) && c.canEdit(m.ChatJID, p.targetID, &nm) {
			c.applyEdit(m.ChatJID, p.targetID, &nm, true)
		}
	case actRevoke:
		// em grupo, admin pode apagar mensagem de outro; em conversa individual só o autor
		if m.ChatJID == "" || isGroupJID(m.ChatJID) || c.canEdit(m.ChatJID, p.targetID, m) {
			c.applyRevoke(m.ChatJID, p.targetID, true)
		}
	case actPollVote:
		cli := c.wa()
		if cli == nil {
			return
		}
		ctx, cancel := c.opCtx()
		defer cancel()
		vote, err := cli.DecryptPollVote(ctx, evt)
		if err != nil {
			c.log.Warnf("falha ao decifrar voto %s: %v", evt.Info.ID, err)
			return
		}
		c.applyPollVote(m.ChatJID, p.targetID, actorJID, vote.GetSelectedOptions(), true)
	case actEventResponse:
		c.onEventResponse(evt, m.ChatJID, p.targetID, actorJID)
	}
}

func isGroupJID(s string) bool {
	j, err := types.ParseJID(s)
	return err == nil && j.Server == types.GroupServer
}

// canEdit diz se a edição/revogação nm veio do autor da mensagem target (WhatsApp oficial ignora
// edições de terceiros; sem isto, qualquer membro de grupo poderia reescrever mensagens alheias).
// Se a original ainda não existe, deixa passar (applyEdit não faz nada).
func (c *Client) canEdit(chat, target string, nm *model.Message) bool {
	old, err := c.store.Message(chat, target)
	if err != nil || old == nil {
		return true
	}
	if old.FromMe || nm.FromMe {
		return old.FromMe == nm.FromMe
	}
	return old.SenderJID == nm.SenderJID || c.normStr(old.SenderJID) == c.normStr(nm.SenderJID)
}

func countsAsUnread(m *model.Message) bool {
	return m.Type != model.TypeSystem && m.Type != model.TypeRevoked
}

// ensureChat cria a conversa com nome resolvido se ainda não existir.
func (c *Client) ensureChat(jid string) *model.Chat {
	ch, err := c.store.Chat(jid)
	if err == nil && ch != nil {
		return ch
	}
	j, _ := types.ParseJID(jid)
	isGroup := j.Server == types.GroupServer
	name := ""
	if isGroup {
		go c.fetchGroupName(j)
	} else {
		name = c.DisplayName(jid)
	}
	if err := c.store.EnsureChat(jid, name, isGroup); err != nil {
		c.log.Warnf("EnsureChat %s: %v", jid, err)
	}
	c.refreshChatName(jid) // o nome pode ter chegado (em paralelo) antes de a conversa existir
	ch, _ = c.store.Chat(jid)
	return ch
}

func isMuted(ch *model.Chat) bool {
	return ch != nil && (ch.MutedUntil == -1 || ch.MutedUntil > time.Now().Unix())
}

// storeNew grava uma mensagem nova e emite os eventos.
func (c *Client) storeNew(m *model.Message, incUnread, live bool) {
	ch := c.ensureChat(m.ChatJID)
	inserted, err := c.store.PutMessage(m, true, incUnread)
	if err != nil {
		c.log.Errorf("PutMessage %s/%s: %v", m.ChatJID, m.ID, err)
		return
	}
	if !inserted {
		// substitui o marcador "aguardando mensagem" pelo conteúdo real
		old, err := c.store.Message(m.ChatJID, m.ID)
		if err == nil && old != nil && old.Extra == pendingExtra && m.Extra != pendingExtra {
			m.Seq = old.Seq
			if c.store.UpdateMessage(m) == nil {
				_ = c.store.RecalcChat(m.ChatJID)
				c.emit(evChanged(m.ChatJID, m.ID))
				c.emit(evChat(m.ChatJID))
			}
		}
		return
	}
	// mensagens antigas entregues na reconexão não geram notificação
	recent := time.Since(time.Unix(m.TS, 0)) < 10*time.Minute
	notify := live && recent && !m.FromMe && countsAsUnread(m) && m.Extra != pendingExtra &&
		!isMuted(ch) && (ch == nil || !ch.Archived) && !c.inOfflineSync()
	c.emit(model.EvMessageNew{ChatJID: m.ChatJID, ID: m.ID, Notify: notify})
	c.emit(evChat(m.ChatJID))
	if m.Type == model.TypeSticker && c.media != nil && len(m.MediaMeta) > 0 {
		select {
		case c.stickerQ <- stickerJob{chat: m.ChatJID, id: m.ID}:
		default:
		}
	}
}

// inOfflineSync indica se estamos recebendo a rajada de eventos perdidos enquanto offline.
func (c *Client) inOfflineSync() bool {
	until := c.offlineUntil.Load()
	return until != 0 && time.Now().UnixNano() < until
}

func (c *Client) onUndecryptable(evt *events.UndecryptableMessage) {
	if skipChat(evt.Info.Chat) || evt.Info.Category == "peer" || evt.DecryptFailMode == events.DecryptFailHide {
		return
	}
	chat, sender := chatAndSender(&evt.Info, c)
	m := &model.Message{
		ChatJID:   chat.String(),
		ID:        evt.Info.ID,
		SenderJID: sender.String(),
		FromMe:    evt.Info.IsFromMe,
		TS:        evt.Info.Timestamp.Unix(),
		Type:      model.TypeUnsupported,
		Text:      "Aguardando esta mensagem. Isso pode levar algum tempo.",
		Extra:     pendingExtra,
	}
	if evt.IsUnavailable && evt.UnavailableType == events.UnavailableTypeViewOnce {
		m.Text = "Mensagem de visualização única. Abra no celular."
		m.ViewOnce = true
		m.Extra = ""
	}
	if !m.FromMe {
		m.SenderName = c.nameOf(sender)
	}
	c.storeNew(m, !m.FromMe, false)
}

func (c *Client) applyReaction(chat, target, sender, emoji string, notify bool) {
	if target == "" || sender == "" {
		return
	}
	if err := c.store.SetReaction(chat, target, sender, emoji); err != nil {
		c.log.Warnf("SetReaction: %v", err)
		return
	}
	if notify {
		c.emit(evChanged(chat, target))
	}
}

// applyEdit aplica a edição; false se a mensagem original não existe.
func (c *Client) applyEdit(chat, target string, nm *model.Message, notify bool) bool {
	old, err := c.store.Message(chat, target)
	if err != nil || old == nil {
		return false
	}
	if old.Type == model.TypeEvent || nm.Type == model.TypeEvent {
		c.applyEventEdit(old, nm, notify) // eventmsg.go
		return true
	}
	old.Text = nm.Text
	old.Mentions = nm.Mentions
	if nm.Type == model.TypeText && old.Type == model.TypeText && nm.Extra != "" {
		old.Extra = nm.Extra
	}
	old.Edited = true
	if err := c.store.UpdateMessage(old); err != nil {
		return true
	}
	_ = c.store.RecalcChat(chat)
	if notify {
		c.emit(evChanged(chat, target))
		c.emit(evChat(chat))
	}
	return true
}

func (c *Client) applyRevoke(chat, target string, notify bool) {
	old, err := c.store.Message(chat, target)
	if err != nil || old == nil {
		return
	}
	old.Type = model.TypeRevoked
	old.Text, old.Extra, old.QuotedPreview, old.FileName, old.Mime = "", "", "", "", ""
	old.Thumb, old.MediaMeta, old.Waveform, old.Mentions = nil, nil, nil, nil
	old.Reactions = nil
	old.FileSize, old.Duration, old.Width, old.Height = 0, 0, 0, 0
	if err := c.store.UpdateMessage(old); err != nil {
		return
	}
	_ = c.store.RecalcChat(chat)
	if notify {
		c.emit(evChanged(chat, target))
		c.emit(evChat(chat))
	}
}

func (c *Client) applyPollVote(chat, target, voter string, hashes [][]byte, notify bool) {
	poll, err := c.store.Message(chat, target)
	if err != nil || poll == nil || poll.Type != model.TypePoll {
		return
	}
	extra, ok := applyVote(poll.Extra, voter, hashes)
	if !ok {
		return
	}
	poll.Extra = extra
	if c.store.UpdateMessage(poll) == nil && notify {
		c.emit(evChanged(chat, target))
	}
}

// onReceipt aplica recibos de entrega/leitura/reprodução.
func (c *Client) onReceipt(evt *events.Receipt) {
	chat, _ := chatAndSender(&types.MessageInfo{MessageSource: evt.MessageSource}, c)
	chatJID := chat.String()
	if evt.IsFromMe && (evt.Type == types.ReceiptTypePlayed || evt.Type == types.ReceiptTypePlayedSelf) {
		c.viewOnceOpenedElsewhere(chatJID, evt.MessageIDs) // abri a visualização única no celular
		if evt.Type == types.ReceiptTypePlayedSelf {
			return
		}
	}
	var st model.Status
	switch evt.Type {
	case types.ReceiptTypeDelivered:
		st = model.StatusDelivered
	case types.ReceiptTypeRead:
		st = model.StatusRead
	case types.ReceiptTypePlayed:
		st = model.StatusPlayed
	case types.ReceiptTypeReadSelf:
		// lidas em outro aparelho (com confirmação de leitura desligada na privacidade)
		c.readElsewhere(chatJID, evt.MessageIDs)
		return
	default:
		return
	}
	if evt.IsFromMe {
		// recibo enviado por outro aparelho meu: "read" = li no celular (com confirmação de leitura
		// ligada, que é o padrão). Sem isto o contador de não lidas nunca zerava.
		if evt.Type == types.ReceiptTypeRead {
			c.readElsewhere(chatJID, evt.MessageIDs)
		}
		return
	}
	bump := false
	for _, id := range evt.MessageIDs {
		changed, err := c.store.SetStatus(chatJID, id, st)
		if err == nil && changed {
			c.emit(evChanged(chatJID, id))
			bump = true
		}
	}
	if bump {
		c.emit(evChat(chatJID))
	}
}

// readElsewhere recalcula as não lidas depois que outro aparelho meu leu ids: continuam não lidas
// só as mensagens de terceiros mais novas que a mais recente lida.
func (c *Client) readElsewhere(chatJID string, ids []string) {
	ch, err := c.store.Chat(chatJID)
	if err != nil || ch == nil || ch.Unread == 0 {
		return
	}
	var last *model.Message
	for _, id := range ids {
		m, err := c.store.Message(chatJID, id)
		if err != nil || m == nil {
			continue
		}
		if last == nil || m.TS > last.TS || (m.TS == last.TS && m.Seq > last.Seq) {
			last = m
		}
	}
	n := 0
	if last != nil {
		newer, err := c.store.MessagesAfter(chatJID, model.Cursor{TS: last.TS, Seq: last.Seq}, 500)
		if err != nil {
			return
		}
		for i := range newer {
			if !newer[i].FromMe && countsAsUnread(&newer[i]) {
				n++
			}
		}
		if ch.Unread > 0 && n > ch.Unread {
			n = ch.Unread
		}
	}
	if n != ch.Unread && c.store.SetUnread(chatJID, n) == nil {
		c.emit(evChat(chatJID))
	}
}
