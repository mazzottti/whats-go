package wa

import (
	"strings"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"

	"whats-go/internal/model"
)

const historyBatch = 200

// onHistorySync grava o histórico conversa por conversa, soltando cada uma após gravar.
func (c *Client) onHistorySync(evt *events.HistorySync) {
	data := evt.Data
	if data == nil {
		return
	}
	cli := c.wa()
	if cli == nil {
		return
	}
	st := data.GetSyncType()
	onDemand := st == waHistorySync.HistorySync_ON_DEMAND
	if c.importHistoryStickers(data) {
		c.emit(model.EvStickers{})
		if !onDemand && len(data.GetConversations()) == 0 && len(data.GetPushnames()) == 0 {
			// bloco só de figurinhas: não é sincronização de conversas
			c.storeLIDMappings(cli, data.GetPhoneNumberToLidMappings())
			return
		}
	}
	if !onDemand {
		// bloco pedido pelo usuário ("carregar mais antigas") não é sincronização
		c.markSyncing()
	}
	// A whatsmeow grava os mapeamentos LID→número deste bloco em paralelo ao evento; grava antes de
	// importar para que remetentes/conversas não fiquem com o LID no lugar do número.
	c.storeLIDMappings(cli, data.GetPhoneNumberToLidMappings())
	// Estado da conversa (não lidas, fixada, arquivada, silenciada) só vale nos blocos iniciais;
	// blocos FULL/ON_DEMAND chegam minutos ou horas depois com valores do momento do pareamento.
	withState := st == waHistorySync.HistorySync_INITIAL_BOOTSTRAP || st == waHistorySync.HistorySync_RECENT
	n := 0
	var touched []string // conversas do bloco sob demanda (para responder aos pedidos)
	convs := data.GetConversations()
	for i, conv := range convs {
		if conv != nil && c.importStatusHistory(cli, conv) {
			convs[i] = nil
			continue
		}
		if onDemand && conv != nil {
			if raw, err := types.ParseJID(conv.GetID()); err == nil && !raw.IsEmpty() {
				touched = append(touched, c.convChatJID(raw, conv).String())
			}
		}
		if c.importConversation(cli, conv, withState) {
			n++
		}
		convs[i] = nil // libera a conversa já gravada
	}
	data.Conversations = nil
	if pns := data.GetPushnames(); len(pns) > 0 {
		// a whatsmeow grava os push names em paralelo ao evento: grava antes de recalcular os nomes
		c.storePushNames(cli, pns)
		go c.refreshAllChatNames()
	}
	data.Pushnames = nil
	if onDemand {
		for _, jid := range touched {
			c.emit(model.EvChat{JID: jid})
		}
		c.finishHistoryRequests(touched, evt.Notification.GetPeerDataRequestSessionID(), len(convs))
		return
	}
	if n > 0 {
		c.emit(evChatsReset())
	}
	c.markSyncing()
}

type pendingAct struct {
	kind   actionKind
	target string
	sender string
	emoji  string
	msg    *model.Message
}

func (c *Client) storeLIDMappings(cli *whatsmeow.Client, ms []*waHistorySync.PhoneNumberToLIDMapping) {
	if len(ms) == 0 || cli.Store == nil || cli.Store.LIDs == nil {
		return
	}
	pairs := make([]store.LIDMapping, 0, len(ms))
	for _, m := range ms {
		pn, err1 := types.ParseJID(m.GetPnJID())
		lid, err2 := types.ParseJID(m.GetLidJID())
		if err1 != nil || err2 != nil || pn.IsEmpty() || lid.Server != types.HiddenUserServer {
			continue
		}
		if pn.Server == types.LegacyUserServer {
			pn.Server = types.DefaultUserServer
		}
		pairs = append(pairs, store.LIDMapping{LID: lid.ToNonAD(), PN: pn.ToNonAD()})
	}
	if len(pairs) == 0 {
		return
	}
	if err := cli.Store.LIDs.PutManyLIDMappings(c.bg(), pairs); err != nil {
		c.log.Warnf("gravando mapeamentos LID do histórico: %v", err)
	}
}

func (c *Client) storePushNames(cli *whatsmeow.Client, pns []*waHistorySync.Pushname) {
	if cli.Store == nil || cli.Store.Contacts == nil {
		return
	}
	for _, p := range pns {
		j, err := types.ParseJID(p.GetID())
		if err != nil || j.IsEmpty() || p.GetPushname() == "" || p.GetPushname() == "-" {
			continue
		}
		if _, _, err := cli.Store.Contacts.PutPushName(c.bg(), j.ToNonAD(), p.GetPushname()); err != nil {
			c.log.Warnf("gravando push name do histórico: %v", err)
			return
		}
	}
}

func (c *Client) importConversation(cli *whatsmeow.Client, conv *waHistorySync.Conversation, withState bool) bool {
	if conv == nil {
		return false
	}
	raw, err := types.ParseJID(conv.GetID())
	if err != nil || raw.IsEmpty() || skipChat(raw) {
		return false
	}
	chatJ := c.convChatJID(raw, conv)
	jid := chatJ.String()
	if conv.EphemeralExpiration != nil {
		c.noteEphemeral(jid, conv.GetEphemeralExpiration(), conv.GetEphemeralSettingTimestamp(), true)
	}
	isGroup := chatJ.Server == types.GroupServer
	prev, err := c.store.Chat(jid)
	if err != nil {
		c.log.Warnf("Chat %s: %v", jid, err)
		return false
	}
	isNew := prev == nil
	if isNew {
		withState = true // conversa nova: o estado do histórico é o melhor que temos
	}
	name := conv.GetName()
	if !isGroup {
		c.names.Delete(jid)
		name = c.DisplayName(jid)
		if strings.HasPrefix(name, "+") && conv.GetDisplayName() != "" {
			name = conv.GetDisplayName()
		}
		if prev != nil && !betterName(prev.Name, name) {
			name = "" // não troca um nome melhor (ex.: displayName de outro bloco) pelo número
		}
	}
	// A conversa só é criada quando há o que gravar: conversas do histórico sem nenhuma mensagem
	// exibível virariam linhas vazias, sem prévia nem data, na lista (exceto fixadas).
	ensured := false
	ensure := func() bool {
		if ensured {
			return true
		}
		if err := c.store.EnsureChat(jid, name, isGroup); err != nil {
			c.log.Warnf("EnsureChat %s: %v", jid, err)
			return false
		}
		if isGroup && name != "" {
			c.names.Delete(jid)
		}
		c.refreshChatName(jid) // o nome pode ter chegado (em paralelo) antes de a conversa existir
		ensured = true
		return true
	}

	batch := make([]*model.Message, 0, historyBatch)
	var acts []pendingAct
	flush := func() {
		if len(batch) == 0 || !ensure() {
			return
		}
		if err := c.store.PutMessages(batch); err != nil {
			c.log.Errorf("PutMessages %s: %v", jid, err)
		}
		clear(batch)
		batch = batch[:0]
	}
	msgs := conv.GetMessages()
	for i, hm := range msgs {
		web := hm.GetMessage()
		msgs[i] = nil
		if web == nil {
			continue
		}
		evt, err := cli.ParseWebMessage(raw, web)
		if err != nil {
			continue
		}
		c.historyPinKeep(jid, web, evt) // fixadas e guardadas (pins.go)
		p := convertEvent(evt, c)
		m := p.msg
		m.ChatJID = jid
		actorJID := m.SenderJID
		if m.FromMe {
			actorJID = c.SelfJID()
		}
		switch p.kind {
		case actNew:
			if m.Type == model.TypePoll {
				for _, pu := range web.GetPollUpdates() {
					voter := keySender(pu.GetPollUpdateMessageKey(), jid, c)
					if extra, ok := applyVote(m.Extra, voter, pu.GetVote().GetSelectedOptions()); ok {
						m.Extra = extra
					}
				}
			}
			if m.Type == model.TypeEvent {
				historyEventResponses(m, web, c) // eventmsg.go
			}
			batch = append(batch, m)
			if len(batch) >= historyBatch {
				flush()
			}
		case actReaction:
			acts = append(acts, pendingAct{kind: actReaction, target: p.targetID, sender: actorJID, emoji: p.emoji})
		case actEdit:
			acts = append(acts, pendingAct{kind: actEdit, target: p.targetID, msg: m})
		case actRevoke:
			acts = append(acts, pendingAct{kind: actRevoke, target: p.targetID})
		}
	}
	flush()
	if isNew && !ensured && conv.GetPinned() == 0 {
		conv.Messages = nil
		return false
	}
	if !ensure() {
		return false
	}
	for _, a := range acts {
		switch a.kind {
		case actReaction:
			c.applyReaction(jid, a.target, a.sender, a.emoji, false)
		case actEdit:
			if !c.applyEdit(jid, a.target, a.msg, false) && a.msg.Type != "" {
				// original ausente no histórico: grava a versão editada
				a.msg.ID = a.target
				_ = c.store.PutMessages([]*model.Message{a.msg})
			}
		case actRevoke:
			c.applyRevoke(jid, a.target, false)
		}
	}
	conv.Messages = nil

	if err := c.store.RecalcChat(jid); err != nil {
		c.log.Warnf("RecalcChat %s: %v", jid, err)
	}
	if !withState {
		return true
	}
	unread := int(conv.GetUnreadCount())
	if conv.GetMarkedAsUnread() && unread == 0 {
		unread = -1
	}
	if conv.UnreadCount != nil || conv.MarkedAsUnread != nil {
		_ = c.store.SetUnread(jid, unread)
	}
	var pinned, archived *bool
	var muted *int64
	if conv.Pinned != nil {
		v := conv.GetPinned() > 0
		pinned = &v
	}
	if conv.Archived != nil {
		v := conv.GetArchived()
		archived = &v
	}
	if conv.MuteEndTime != nil {
		v := muteFromHistory(conv.GetMuteEndTime())
		muted = &v
	}
	if pinned != nil || archived != nil || muted != nil {
		_ = c.store.SetChatFlags(jid, pinned, muted, archived)
	}
	return true
}

// convChatJID normaliza o JID da conversa do histórico (LID → número quando conhecido).
func (c *Client) convChatJID(raw types.JID, conv *waHistorySync.Conversation) types.JID {
	chatJ := c.norm(raw)
	if chatJ.Server == types.HiddenUserServer && conv.GetPnJID() != "" {
		if pn, err := types.ParseJID(conv.GetPnJID()); err == nil && pn.Server == types.DefaultUserServer {
			chatJ = pn.ToNonAD()
		}
	}
	return chatJ
}

// muteFromHistory interpreta muteEndTime do histórico (segundos ou ms; valores enormes = para sempre).
func muteFromHistory(v uint64) int64 {
	if v == 0 {
		return 0
	}
	if int64(v) < 0 {
		return -1
	}
	s := int64(v)
	if s > 100_000_000_000 { // está em milissegundos
		s /= 1000
	}
	if s > 253370764800 { // depois do ano 9999
		return -1
	}
	return s
}
