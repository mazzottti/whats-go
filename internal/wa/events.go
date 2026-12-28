package wa

import (
	"time"

	"go.mau.fi/whatsmeow/appstate"
	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

type callInfo struct {
	from  types.JID
	ts    time.Time
	video bool
	group bool
}

// handleEvent recebe todos os eventos da whatsmeow (a maioria em sequência; histórico,
// push name e nome comercial chegam em paralelo, de outras goroutines da lib).
func (c *Client) handleEvent(raw any) {
	defer func() {
		if r := recover(); r != nil {
			c.log.Errorf("pânico tratando evento %T: %v", raw, r)
		}
	}()
	switch evt := raw.(type) {
	case *events.Connected:
		c.connected.Store(true)
		if c.syncing.Load() {
			c.markSyncing() // garante que o estado "sincronizando" termine mesmo sem histórico
		}
		c.emitConn(c.connectedState(), "", "")
		// Presença conforme o foco da janela (SetActive). Ficar sempre "disponível" faz o celular
		// parar de notificar; enviar algo a cada conexão também informa o push name ao servidor.
		c.resetPresence()
	case *events.PushNameSetting:
		go c.syncPresence() // logo após parear o push name ainda não existe e SendPresence falha
	case *events.PairSuccess:
		c.syncing.Store(true)
		// conta nova pareada: limpa conversas de outra conta antes de o histórico chegar
		c.checkAccount(evt.ID, true)
	case *events.Disconnected:
		c.connected.Store(false)
		c.emitConn(model.ConnDisconnected, "", "")
	case *events.KeepAliveTimeout:
		c.emitConn(model.ConnDisconnected, "", i18n.T("sem resposta do servidor"))
	case *events.KeepAliveRestored:
		c.emitConn(c.connectedState(), "", "")
	case *events.LoggedOut:
		c.connected.Store(false)
		c.names.Clear()
		c.lidCache.Clear()
		c.emitConn(model.ConnLoggedOut, "", evt.PermanentDisconnectDescription())
		select {
		case c.relogin <- struct{}{}:
		default:
		}
	case *events.StreamReplaced:
		c.connected.Store(false)
		c.emitConn(model.ConnDisconnected, "", i18n.T("sessão aberta em outro lugar com as mesmas chaves"))
	case *events.TemporaryBan:
		c.connected.Store(false)
		c.emitConn(model.ConnDisconnected, "", evt.String())
		// a whatsmeow não reconecta sozinha após banimento temporário: tenta de novo quando expirar
		if evt.Expire > 0 {
			time.AfterFunc(evt.Expire+time.Minute, func() {
				select {
				case c.reconnect <- struct{}{}:
				default:
				}
			})
		}
	case *events.ClientOutdated:
		c.connected.Store(false)
		c.emitConn(model.ConnDisconnected, "", i18n.T("versão do cliente desatualizada (atualizar whatsmeow)"))
	case *events.ConnectFailure:
		c.emitConn(model.ConnDisconnected, "", evt.PermanentDisconnectDescription())

	case *events.Message:
		c.onMessage(evt, true)
	case *events.UndecryptableMessage:
		c.onUndecryptable(evt)
	case *events.HistorySync:
		c.onHistorySync(evt)
	case *events.Receipt:
		c.onReceipt(evt)
	case *events.ChatPresence:
		chat, sender := chatAndSender(&types.MessageInfo{MessageSource: evt.MessageSource}, c)
		c.emit(model.EvTyping{
			ChatJID: chat.String(), SenderJID: sender.String(),
			Typing: evt.State == types.ChatPresenceComposing,
			Audio:  evt.Media == types.ChatPresenceMediaAudio,
		})
	case *events.Presence:
		var ls int64
		if !evt.LastSeen.IsZero() {
			ls = evt.LastSeen.Unix()
		}
		c.emit(model.EvPresence{JID: c.norm(evt.From).String(), Online: !evt.Unavailable, LastSeen: ls})

	case *events.PushName:
		c.forgetName(evt.JID)
		if !evt.JIDAlt.IsEmpty() {
			c.forgetName(evt.JIDAlt)
		}
		c.refreshChatName(c.norm(evt.JID).String())
	case *events.BusinessName:
		c.forgetName(evt.JID)
		c.refreshChatName(c.norm(evt.JID).String())
	case *events.Contact:
		c.forgetName(evt.JID)
		c.refreshChatName(c.norm(evt.JID).String())
	case *events.Picture:
		c.onPicture(evt)
	case *events.GroupInfo:
		c.onGroupInfo(evt)
	case *events.JoinedGroup:
		c.onJoinedGroup(evt)

	case *events.Pin:
		jid := c.norm(evt.JID).String()
		v := evt.Action.GetPinned()
		c.setFlags(jid, &v, nil, nil)
	case *events.Archive:
		jid := c.norm(evt.JID).String()
		v := evt.Action.GetArchived()
		c.setFlags(jid, nil, nil, &v)
	case *events.Mute:
		jid := c.norm(evt.JID).String()
		var until int64
		if evt.Action.GetMuted() {
			until = muteFromMillis(evt.Action.GetMuteEndTimestamp())
		}
		c.setFlags(jid, nil, &until, nil)
	case *events.Star:
		chat := c.norm(evt.ChatJID).String()
		if err := c.store.SetStarred(chat, evt.MessageID, evt.Action.GetStarred()); err == nil {
			c.emit(evChanged(chat, evt.MessageID))
		}
	case *events.DeleteForMe:
		chat := c.norm(evt.ChatJID).String()
		if err := c.store.DeleteMessage(chat, evt.MessageID); err == nil {
			_ = c.store.RecalcChat(chat)
			c.emit(model.EvMessageChanged{ChatJID: chat, ID: evt.MessageID, Deleted: true})
			c.emit(evChat(chat))
		}
	case *events.DeleteChat:
		chat := c.norm(evt.JID).String()
		if err := c.store.DeleteChat(chat); err == nil {
			c.emit(model.EvChat{JID: chat, Deleted: true})
		}
	case *events.ClearChat:
		chat := c.norm(evt.JID).String()
		if err := c.store.ClearChat(chat); err == nil {
			_ = c.store.RecalcChat(chat)
			c.emit(evChat(chat))
		}
	case *events.MarkChatAsRead:
		chat := c.norm(evt.JID).String()
		n := 0
		if !evt.Action.GetRead() {
			n = -1
		}
		if err := c.store.SetUnread(chat, n); err == nil {
			c.emit(evChat(chat))
		}
	case *events.AppStateSyncComplete:
		switch evt.Name {
		case appstate.WAPatchCriticalUnblockLow:
			// contatos sincronizados em massa: recalcula nomes
			go c.refreshAllChatNames()
		case appstate.WAPatchRegularLow, appstate.WAPatchRegularHigh, appstate.WAPatchRegular:
			go c.reconcileChatSettings()
		case appstate.WAPatchCriticalBlock:
			// push name chega aqui na sincronização completa (sem evento PushNameSetting)
			go c.syncPresence()
		}

	case *events.CallOffer:
		c.calls.Put(evt.CallID, callInfo{from: callFrom(&evt.BasicCallMeta), ts: evt.Timestamp, video: callIsVideo(evt.Data), group: !evt.GroupJID.IsEmpty()})
	case *events.CallOfferNotice:
		c.calls.Put(evt.CallID, callInfo{from: callFrom(&evt.BasicCallMeta), ts: evt.Timestamp, video: evt.Media == "video", group: evt.Type == "group"})
	case *events.CallAccept:
		c.calls.Delete(evt.CallID)
	case *events.CallReject:
		c.calls.Delete(evt.CallID)
	case *events.CallTerminate:
		c.onCallTerminate(evt)

	case *events.MediaRetry:
		c.onMediaRetry(evt)
	case *events.OfflineSyncPreview:
		// rajada de mensagens perdidas enquanto offline: não notificar uma a uma
		if evt.Messages > 0 {
			c.offlineUntil.Store(time.Now().Add(2 * time.Minute).UnixNano())
		}
	case *events.OfflineSyncCompleted:
		c.offlineUntil.Store(0)
		if c.connected.Load() && !c.syncing.Load() {
			c.emitConn(model.ConnConnected, "", "")
		}
	}
	c.extrasEvent(raw)  // status, temporizadores, caches e download automático (extras.go)
	c.contatoEvent(raw) // nota do contato e recusa de chamadas (contato.go)
	c.labelEvent(raw)   // etiquetas (labels.go)
}

// muteFromMillis converte o fim do silêncio (ms; -1 = para sempre) para o modelo (s; -1 = sempre).
func muteFromMillis(ms int64) int64 {
	if ms < 0 || ms > 253370764800000 { // ano 9999
		return -1
	}
	if ms == 0 {
		return -1
	}
	return ms / 1000
}

func (c *Client) setFlags(jid string, pinned *bool, muted *int64, archived *bool) {
	if ch, err := c.store.Chat(jid); err != nil || ch == nil {
		return
	}
	if err := c.store.SetChatFlags(jid, pinned, muted, archived); err == nil {
		c.emit(evChat(jid))
	}
}

// reconcileChatSettings aplica fixar/silenciar/arquivar gravados pela whatsmeow na sincronização
// completa de app state (que não emite eventos individuais).
func (c *Client) reconcileChatSettings() {
	cli := c.wa()
	if cli == nil || cli.Store == nil || cli.Store.ChatSettings == nil {
		return
	}
	changed := false
	now := time.Now().Unix()
	for _, arch := range []bool{false, true} {
		chats, err := c.store.Chats(arch)
		if err != nil {
			continue
		}
		for _, ch := range chats {
			j, err := types.ParseJID(ch.JID)
			if err != nil {
				continue
			}
			st, err := cli.Store.ChatSettings.GetChatSettings(c.bg(), j)
			if (err != nil || !st.Found) && j.Server == types.DefaultUserServer && cli.Store.LIDs != nil {
				if lid, e := cli.Store.LIDs.GetLIDForPN(c.bg(), j); e == nil && !lid.IsEmpty() {
					st, err = cli.Store.ChatSettings.GetChatSettings(c.bg(), lid)
				}
			}
			if err != nil || !st.Found {
				continue
			}
			var muted int64
			if !st.MutedUntil.IsZero() {
				if st.MutedUntil.Year() >= 9999 {
					muted = -1
				} else if st.MutedUntil.Unix() > now {
					muted = st.MutedUntil.Unix()
				}
			}
			if st.Pinned != ch.Pinned || st.Archived != ch.Archived || muted != ch.MutedUntil {
				p, a := st.Pinned, st.Archived
				if c.store.SetChatFlags(ch.JID, &p, &muted, &a) == nil {
					changed = true
				}
			}
		}
	}
	if changed {
		c.emit(evChatsReset())
	}
}

// callFrom prefere o número (CallCreatorAlt) quando a chamada vem de um LID: sem isso, um LID ainda
// sem mapeamento criaria uma conversa duplicada com o LID cru como nome.
func callFrom(m *types.BasicCallMeta) types.JID {
	if m.From.Server == types.HiddenUserServer && m.CallCreatorAlt.Server == types.DefaultUserServer &&
		(m.CallCreator.IsEmpty() || m.CallCreator.User == m.From.User) {
		return m.CallCreatorAlt
	}
	return m.From
}

func callIsVideo(n *waBinary.Node) bool {
	if n == nil {
		return false
	}
	for _, ch := range n.GetChildren() {
		if ch.Tag == "video" {
			return true
		}
	}
	return false
}

func (c *Client) onCallTerminate(evt *events.CallTerminate) {
	ci, ok := c.calls.Get(evt.CallID)
	c.calls.Delete(evt.CallID)
	if !ok {
		return
	}
	from := c.norm(ci.from)
	if c.isSelf(from) {
		return
	}
	chat := from
	if !evt.GroupJID.IsEmpty() {
		chat = evt.GroupJID
	}
	ts := ci.ts
	if ts.IsZero() {
		ts = time.Now()
	}
	m := &model.Message{
		ChatJID:    chat.String(),
		ID:         "call-" + evt.CallID,
		SenderJID:  from.String(),
		SenderName: c.nameOf(from),
		TS:         ts.Unix(),
		Type:       model.TypeSystem,
		Text:       callText(ci.video, true, 0),
	}
	c.storeNew(m, true, true)
}
