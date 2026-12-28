package wa

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"

	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/reflect/protoreflect"

	"whats-go/internal/model"
)

// resolver é o que a conversão precisa do cliente (falsificável em testes).
type resolver interface {
	norm(types.JID) types.JID
	nameOf(types.JID) string
	isSelf(types.JID) bool
	self() types.JID
}

func (c *Client) nameOf(j types.JID) string { return c.DisplayName(c.norm(j).String()) }

type actionKind int

const (
	actNone        actionKind = iota // nada a gravar
	actNew                           // mensagem nova (parsed.msg)
	actReaction                      // reação a targetID
	actEncReaction                   // reação criptografada (o chamador decifra)
	actEdit                          // edição: parsed.msg traz o novo conteúdo
	actSecretEdit                    // edição criptografada (o chamador decifra)
	actRevoke                        // apagada para todos
	actPollVote                      // voto (o chamador decifra; ou voteHashes já preenchido)
)

type parsed struct {
	kind       actionKind
	msg        *model.Message // base preenchida sempre (chat, id, remetente, ts)
	targetID   string
	emoji      string
	voteHashes [][]byte
}

const pendingExtra = `{"pending":true}`

// chatAndSender normaliza chat e remetente, preferindo o número de telefone ao LID.
func chatAndSender(info *types.MessageInfo, r resolver) (chat, sender types.JID) {
	chat = r.norm(info.Chat)
	sender = r.norm(info.Sender)
	if sender.Server == types.HiddenUserServer && info.SenderAlt.Server == types.DefaultUserServer {
		sender = info.SenderAlt.ToNonAD()
	}
	if chat.Server == types.HiddenUserServer && !info.IsGroup {
		switch {
		case !info.IsFromMe && info.SenderAlt.Server == types.DefaultUserServer:
			chat = info.SenderAlt.ToNonAD()
		case info.IsFromMe && info.RecipientAlt.Server == types.DefaultUserServer:
			chat = info.RecipientAlt.ToNonAD()
		}
	}
	return
}

// convertEvent converte um events.Message (ao vivo ou do histórico) em ação sobre o store.
func convertEvent(evt *events.Message, r resolver) parsed {
	info := &evt.Info
	chat, sender := chatAndSender(info, r)
	m := &model.Message{
		ChatJID:   chat.String(),
		ID:        info.ID,
		SenderJID: sender.String(),
		FromMe:    info.IsFromMe,
		TS:        info.Timestamp.Unix(),
	}
	if info.IsFromMe {
		m.Status = model.StatusSent
	} else {
		m.SenderName = r.nameOf(sender)
		// sem nome salvo: push name em vez do número (ou do LID cru, quando não há mapeamento)
		if info.PushName != "" && (m.SenderName == "" || strings.HasPrefix(m.SenderName, "+") || m.SenderName == sender.User) {
			m.SenderName = info.PushName
		}
	}
	p := parsed{kind: actNone, msg: m}
	web := evt.SourceWebMsg
	if web != nil {
		applyWebInfo(web, m, r)
		if st := web.GetMessageStubType(); st != 0 {
			if stubToSystem(web, m, sender, r) {
				p.kind = actNew
			}
			return p
		}
	}
	msg := evt.Message
	if msg == nil {
		return p
	}
	if pm := msg.GetProtocolMessage(); pm != nil {
		switch pm.GetType() {
		case waE2E.ProtocolMessage_REVOKE:
			p.kind, p.targetID = actRevoke, pm.GetKey().GetID()
		case waE2E.ProtocolMessage_MESSAGE_EDIT:
			p.kind, p.targetID = actEdit, pm.GetKey().GetID()
			convertContent(pm.GetEditedMessage(), m, r)
		case waE2E.ProtocolMessage_EPHEMERAL_SETTING:
			m.Type = model.TypeSystem
			who := actor(sender, r)
			if pm.GetEphemeralExpiration() == 0 {
				m.Text = fmt.Sprintf("%s desativou as mensagens temporárias", who)
			} else {
				m.Text = fmt.Sprintf("%s ativou as mensagens temporárias (%s)", who, humanDuration(int64(pm.GetEphemeralExpiration())))
			}
			p.kind = actNew
		}
		return p
	}
	switch {
	case msg.GetReactionMessage() != nil:
		rm := msg.GetReactionMessage()
		p.kind, p.targetID, p.emoji = actReaction, rm.GetKey().GetID(), rm.GetText()
		return p
	case msg.GetEncReactionMessage() != nil:
		p.kind, p.targetID = actEncReaction, msg.GetEncReactionMessage().GetTargetMessageKey().GetID()
		return p
	case msg.GetPollUpdateMessage() != nil:
		p.kind, p.targetID = actPollVote, msg.GetPollUpdateMessage().GetPollCreationMessageKey().GetID()
		return p
	case msg.GetEncEventResponseMessage() != nil:
		p.kind, p.targetID = actEventResponse, msg.GetEncEventResponseMessage().GetEventCreationMessageKey().GetID()
		return p
	case msg.GetSecretEncryptedMessage() != nil:
		sm := msg.GetSecretEncryptedMessage()
		if t := sm.GetSecretEncType(); t == waE2E.SecretEncryptedMessage_MESSAGE_EDIT || t == waE2E.SecretEncryptedMessage_EVENT_EDIT {
			p.kind, p.targetID = actSecretEdit, sm.GetTargetMessageKey().GetID()
		}
		return p
	}
	if md := sharedHistory(msg); md != nil {
		m.Type, m.Text, p.kind = model.TypeSystem, sharedHistoryText(md, actor(sender, r), r), actNew
		return p
	}
	if duplicateMedia(msg) {
		return p
	}
	if in := msg.GetAssociatedChildMessage().GetMessage(); in != nil {
		msg = in
	}
	if !convertContent(msg, m, r) {
		return p
	}
	if m.FromMe && m.Type == model.TypeUnsupported {
		return p // enviada por mim: costuma ser complemento de outra já visível; o aviso só confunde
	}
	if evt.IsViewOnce {
		m.ViewOnce = true
	}
	if m.ViewOnce {
		m.Thumb = nil // a visualização única não tem prévia em lugar nenhum (lista, citação, notificação)
	}
	if evt.IsLottieSticker && m.Type == model.TypeSticker {
		m.Extra = stickerExtra(true, true, strings.Contains(m.Extra, `"sound":true`))
	}
	p.kind = actNew
	if evt.IsEdit {
		// histórico: ParseWebMessage já troca a edição pelo conteúdo novo com o ID original
		m.Edited = true
		p.kind, p.targetID = actEdit, info.ID
	}
	return p
}

// applyWebInfo copia dados que só existem no histórico (status, estrela, reações).
func applyWebInfo(web *waWeb.WebMessageInfo, m *model.Message, r resolver) {
	if m.FromMe {
		m.Status = webStatus(web)
	}
	m.Starred = web.GetStarred()
	for _, rc := range web.GetReactions() {
		if rc.GetText() == "" {
			continue
		}
		who := keySender(rc.GetKey(), m.ChatJID, r)
		m.Reactions = append(m.Reactions, model.Reaction{SenderJID: who, Emoji: rc.GetText()})
	}
}

func webStatus(web *waWeb.WebMessageInfo) model.Status {
	if web.Status == nil {
		return model.StatusSent
	}
	switch web.GetStatus() {
	case waWeb.WebMessageInfo_ERROR:
		return model.StatusError
	case waWeb.WebMessageInfo_PENDING:
		return model.StatusPending
	case waWeb.WebMessageInfo_DELIVERY_ACK:
		return model.StatusDelivered
	case waWeb.WebMessageInfo_READ:
		return model.StatusRead
	case waWeb.WebMessageInfo_PLAYED:
		return model.StatusPlayed
	}
	return model.StatusSent
}

// keySender descobre quem é o autor indicado por uma MessageKey.
func keySender(key *waCommon.MessageKey, chatJID string, r resolver) string {
	if key == nil {
		return ""
	}
	if key.GetFromMe() {
		return r.self().String()
	}
	s := key.GetParticipant()
	if s == "" {
		s = key.GetRemoteJID()
	}
	if s == "" {
		s = chatJID
	}
	j, err := types.ParseJID(s)
	if err != nil {
		return s
	}
	return r.norm(j).String()
}

// contextOf devolve o ContextInfo do conteúdo principal da mensagem.
func contextOf(msg *waE2E.Message) *waE2E.ContextInfo {
	type withCtx interface{ GetContextInfo() *waE2E.ContextInfo }
	if in := viewOnceInner(msg); in != nil { // enviada por nós (a recebida já vem desembrulhada)
		msg = in
	}
	for _, x := range []withCtx{
		msg.GetExtendedTextMessage(), msg.GetImageMessage(), msg.GetVideoMessage(), msg.GetAudioMessage(),
		msg.GetDocumentMessage(), msg.GetStickerMessage(), msg.GetLocationMessage(), msg.GetLiveLocationMessage(),
		msg.GetContactMessage(), msg.GetContactsArrayMessage(), msg.GetPollCreationMessage(),
		msg.GetPollCreationMessageV2(), msg.GetPollCreationMessageV3(), msg.GetPollCreationMessageV5(),
		msg.GetPollCreationMessageV6(), msg.GetPtvMessage(), msg.GetInstantImageMessage(), msg.GetInstantVideoMessage(),
		msg.GetGroupInviteMessage(), msg.GetEventMessage(),
	} {
		if ci := x.GetContextInfo(); ci != nil {
			return ci
		}
	}
	return nil
}

// stickerExtra monta o Extra da figurinha ("" se nada se aplica).
func stickerExtra(animated, lottie, sound bool) string {
	if !animated && !lottie && !sound {
		return ""
	}
	ex := map[string]any{"animated": animated || lottie, "lottie": lottie}
	if sound {
		ex["sound"] = true
	}
	return mustJSON(ex)
}

func smallThumb(b []byte) []byte {
	if len(b) == 0 || len(b) > 64*1024 {
		return nil
	}
	return b
}

func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(b)
}

func pollOf(msg *waE2E.Message) *waE2E.PollCreationMessage {
	for _, p := range []*waE2E.PollCreationMessage{msg.GetPollCreationMessage(), msg.GetPollCreationMessageV2(),
		msg.GetPollCreationMessageV3(), msg.GetPollCreationMessageV5(), msg.GetPollCreationMessageV6()} {
		if p != nil {
			return p
		}
	}
	return nil
}

type pollOption struct {
	Name   string   `json:"name"`
	Voters []string `json:"voters"`
}

type pollExtra struct {
	Options []pollOption `json:"options"`
	Max     int          `json:"max"`
}

// convertContent preenche tipo, texto, mídia e contexto a partir do conteúdo. false = nada reconhecível.
func convertContent(msg *waE2E.Message, m *model.Message, r resolver) bool {
	if msg == nil {
		return false
	}
	switch {
	case msg.Conversation != nil:
		m.Type, m.Text = model.TypeText, msg.GetConversation()
	case msg.GetExtendedTextMessage() != nil:
		x := msg.GetExtendedTextMessage()
		m.Type, m.Text = model.TypeText, x.GetText()
		if x.GetMatchedText() != "" {
			m.Extra = mustJSON(map[string]any{"link": map[string]string{
				"url": x.GetMatchedText(), "title": x.GetTitle(), "desc": x.GetDescription()}})
			m.Thumb = smallThumb(x.GetJPEGThumbnail())
		}
	case msg.GetImageMessage() != nil || msg.GetInstantImageMessage() != nil:
		x := msg.GetImageMessage()
		if x == nil {
			x = msg.GetInstantImageMessage()
		}
		m.Type, m.Text = model.TypeImage, x.GetCaption()
		m.Mime, m.FileSize = x.GetMimetype(), int64(x.GetFileLength())
		m.Width, m.Height = int(x.GetWidth()), int(x.GetHeight())
		m.Thumb = smallThumb(x.GetJPEGThumbnail())
		m.MediaMeta = encodeMeta(metaFromImage(x))
		m.ViewOnce = m.ViewOnce || x.GetViewOnce()
	case msg.GetVideoMessage() != nil || msg.GetPtvMessage() != nil || msg.GetInstantVideoMessage() != nil:
		x := msg.GetVideoMessage()
		if x == nil {
			x = msg.GetPtvMessage()
		}
		if x == nil {
			x = msg.GetInstantVideoMessage()
		}
		m.Type, m.Text = model.TypeVideo, x.GetCaption()
		if x.GetGifPlayback() {
			m.Type = model.TypeGIF
		}
		m.Mime, m.FileSize, m.Duration = x.GetMimetype(), int64(x.GetFileLength()), int(x.GetSeconds())
		m.Width, m.Height = int(x.GetWidth()), int(x.GetHeight())
		m.Thumb = smallThumb(x.GetJPEGThumbnail())
		m.MediaMeta = encodeMeta(metaFromVideo(x))
		m.ViewOnce = m.ViewOnce || x.GetViewOnce()
	case msg.GetAudioMessage() != nil:
		x := msg.GetAudioMessage()
		m.Type = model.TypeAudio
		if x.GetPTT() {
			m.Type = model.TypeVoice
			m.Waveform = x.GetWaveform()
		}
		m.Mime, m.FileSize, m.Duration = x.GetMimetype(), int64(x.GetFileLength()), int(x.GetSeconds())
		m.MediaMeta = encodeMeta(metaFromAudio(x))
		m.ViewOnce = m.ViewOnce || x.GetViewOnce()
	case msg.GetDocumentMessage() != nil:
		x := msg.GetDocumentMessage()
		m.Type, m.Text = model.TypeDocument, x.GetCaption()
		m.FileName = x.GetFileName()
		if m.FileName == "" {
			m.FileName = x.GetTitle()
		}
		m.Mime, m.FileSize = x.GetMimetype(), int64(x.GetFileLength())
		m.Thumb = smallThumb(x.GetJPEGThumbnail())
		m.MediaMeta = encodeMeta(metaFromDocument(x))
	case msg.GetStickerMessage() != nil:
		x := msg.GetStickerMessage()
		m.Type = model.TypeSticker
		m.Mime, m.FileSize = x.GetMimetype(), int64(x.GetFileLength())
		if m.Mime == "" {
			m.Mime = "image/webp"
		}
		m.Width, m.Height = int(x.GetWidth()), int(x.GetHeight())
		m.Thumb = smallThumb(x.GetPngThumbnail())
		meta := metaFromSticker(x)
		// figurinha com som: o áudio é uma AudioMessage com mídia própria dentro da
		// StickerMessage (não está no arquivo da figurinha); só vale se dá para baixar
		if a := x.GetAudioMessage(); a != nil {
			if am := metaFromAudio(a); am.DirectPath != "" || am.URL != "" {
				meta.Audio = am
			}
		}
		m.MediaMeta = encodeMeta(meta)
		m.Extra = stickerExtra(x.GetIsAnimated() || x.GetIsLottie(), x.GetIsLottie(), meta.Audio != nil)
	case msg.GetLocationMessage() != nil:
		x := msg.GetLocationMessage()
		m.Type = model.TypeLocation
		m.Text = x.GetComment()
		m.Thumb = smallThumb(x.GetJPEGThumbnail())
		m.Extra = mustJSON(map[string]any{"lat": x.GetDegreesLatitude(), "lng": x.GetDegreesLongitude(),
			"name": x.GetName(), "address": x.GetAddress(), "live": x.GetIsLive()})
	case msg.GetLiveLocationMessage() != nil:
		x := msg.GetLiveLocationMessage()
		m.Type = model.TypeLocation
		m.Text = x.GetCaption()
		m.Thumb = smallThumb(x.GetJPEGThumbnail())
		m.Extra = mustJSON(map[string]any{"lat": x.GetDegreesLatitude(), "lng": x.GetDegreesLongitude(),
			"name": "", "address": "", "live": true})
	case msg.GetContactMessage() != nil:
		x := msg.GetContactMessage()
		m.Type = model.TypeContact
		m.Text = x.GetDisplayName()
		m.Extra = mustJSON(map[string]any{"contacts": []map[string]string{{"name": x.GetDisplayName(), "vcard": x.GetVcard()}}})
	case msg.GetContactsArrayMessage() != nil:
		x := msg.GetContactsArrayMessage()
		m.Type = model.TypeContact
		m.Text = x.GetDisplayName()
		list := make([]map[string]string, 0, len(x.GetContacts()))
		for _, ct := range x.GetContacts() {
			list = append(list, map[string]string{"name": ct.GetDisplayName(), "vcard": ct.GetVcard()})
		}
		if m.Text == "" {
			m.Text = fmt.Sprintf("%d contatos", len(list))
		}
		m.Extra = mustJSON(map[string]any{"contacts": list})
	case pollOf(msg) != nil:
		x := pollOf(msg)
		m.Type, m.Text = model.TypePoll, x.GetName()
		pe := pollExtra{Max: int(x.GetSelectableOptionsCount())}
		for _, o := range x.GetOptions() {
			pe.Options = append(pe.Options, pollOption{Name: o.GetOptionName(), Voters: []string{}})
		}
		m.Extra = mustJSON(pe)
	case msg.GetCallLogMesssage() != nil:
		x := msg.GetCallLogMesssage()
		m.Type = model.TypeSystem
		m.Text = callText(x.GetIsVideo(), x.GetCallOutcome() == waE2E.CallLogMessage_MISSED, x.GetDurationSecs())
	case msg.GetGroupInviteMessage() != nil:
		x := msg.GetGroupInviteMessage()
		m.Type = model.TypeText
		m.Text = fmt.Sprintf("Convite para o grupo “%s”", x.GetGroupName())
		if x.GetCaption() != "" {
			m.Text += "\n" + x.GetCaption()
		}
		m.Thumb = smallThumb(x.GetJPEGThumbnail())
		// o cartão do convite: sem o código não dá para entrar no grupo
		m.Extra = mustJSON(map[string]any{"invite": map[string]any{
			"group": x.GetGroupJID(), "code": x.GetInviteCode(), "exp": x.GetInviteExpiration(),
			"name": x.GetGroupName(), "caption": x.GetCaption(),
		}})
	case msg.GetEventMessage() != nil:
		e := eventInfoOf(msg.GetEventMessage()) // eventmsg.go
		m.Type, m.Text, m.Extra = model.TypeEvent, e.Name, e.JSON()
	default:
		if !hasContent(msg) {
			return false
		}
		m.Type = model.TypeUnsupported
		m.Text = "Mensagem não suportada neste aplicativo. Veja no celular."
	}
	if ci := contextOf(msg); ci != nil {
		applyContext(ci, m, r)
	}
	return true
}

func applyContext(ci *waE2E.ContextInfo, m *model.Message, r resolver) {
	if id := ci.GetStanzaID(); id != "" {
		m.QuotedID = id
		if p := ci.GetParticipant(); p != "" {
			if j, err := types.ParseJID(p); err == nil {
				m.QuotedSender = r.norm(j).String()
			}
		}
		if ci.GetQuotedMessage() != nil {
			m.QuotedPreview = previewOf(ci.GetQuotedMessage())
		}
	}
	for _, s := range ci.GetMentionedJID() {
		if j, err := types.ParseJID(s); err == nil {
			n := r.norm(j)
			// marcação por identificador oculto (LID): o texto passa a citar o mesmo número
			// da lista, senão a interface não acha o nome e mostra o identificador
			if n.User != j.User {
				m.Text = strings.ReplaceAll(m.Text, "@"+j.User, "@"+n.User)
			}
			m.Mentions = append(m.Mentions, n.String())
		}
	}
	if ci.GetIsForwarded() {
		m.Forwarded = true
	}
}

// ignoráveis: campos que não são conteúdo visível.
var ignoredFields = map[protoreflect.Name]bool{
	"senderKeyDistributionMessage":               true,
	"fastRatchetKeySenderKeyDistributionMessage": true,
	"messageContextInfo":                         true,
	"keepInChatMessage":                          true,
	"pinInChatMessage":                           true,
	"stickerSyncRmrMessage":                      true,
	"placeholderMessage":                         true,
	// sem conteúdo próprio para exibir: chaves, respostas a evento, cabeçalho de álbum (as fotos
	// chegam como mensagens separadas)
	"encEventResponseMessage":     true,
	"groupRootKeyShare":           true,
	"rootSecretDistributeMessage": true,
	"albumMessage":                true,
	"statusLinkPreviewMetadata":   true,
}

// duplicateMedia diz se a mensagem é só outra versão de uma mídia já enviada: o celular manda a
// foto ou o vídeo comum e, logo depois, a cópia em HD, a original ou o vídeo da foto em movimento.
func duplicateMedia(msg *waE2E.Message) bool {
	a := msg.GetMessageContextInfo().GetMessageAssociation()
	if a == nil {
		a = msg.GetAssociatedChildMessage().GetMessage().GetMessageContextInfo().GetMessageAssociation()
	}
	switch a.GetAssociationType() {
	case waE2E.MessageAssociation_HD_VIDEO_DUAL_UPLOAD, waE2E.MessageAssociation_HD_IMAGE_DUAL_UPLOAD,
		waE2E.MessageAssociation_MOTION_PHOTO, waE2E.MessageAssociation_HEVC_VIDEO_DUAL_UPLOAD,
		waE2E.MessageAssociation_AV1_VIDEO_DUAL_UPLOAD, waE2E.MessageAssociation_STREAMED_HD_VIDEO_DUAL_UPLOAD,
		waE2E.MessageAssociation_ORIGINAL_VIDEO_DUAL_UPLOAD, waE2E.MessageAssociation_ORIGINAL_IMAGE_DUAL_UPLOAD:
		return true
	}
	return false
}

func hasContent(msg *waE2E.Message) bool { return len(contentFields(msg)) > 0 }

// contentFields devolve os nomes dos campos com conteúdo visível.
func contentFields(msg *waE2E.Message) []string {
	var out []string
	msg.ProtoReflect().Range(func(fd protoreflect.FieldDescriptor, _ protoreflect.Value) bool {
		if !ignoredFields[fd.Name()] {
			out = append(out, string(fd.Name()))
		}
		return true
	})
	return out
}

// previewOf gera um texto curto de uma mensagem (citações).
func previewOf(msg *waE2E.Message) string {
	if msg == nil {
		return ""
	}
	var m model.Message
	for _, w := range []*waE2E.FutureProofMessage{msg.GetViewOnceMessage(), msg.GetViewOnceMessageV2(), msg.GetViewOnceMessageV2Extension()} {
		if w.GetMessage() != nil { // citação de uma visualização única
			msg, m.ViewOnce = w.GetMessage(), true
			break
		}
	}
	convertContent(msg, &m, nopResolver{})
	return previewText(&m)
}

// previewText resume uma mensagem do modelo em uma linha.
func previewText(m *model.Message) string {
	if m.IsViewOnceMedia() {
		return model.ViewOnceLabel(m.Type) // sem a legenda: ela só aparece ao abrir
	}
	label := ""
	switch m.Type {
	case model.TypeImage:
		label = "Foto"
	case model.TypeVideo:
		label = "Vídeo"
	case model.TypeGIF:
		label = "GIF"
	case model.TypeAudio:
		label = "Áudio"
	case model.TypeVoice:
		label = "Mensagem de voz"
		if m.Duration > 0 {
			label = fmt.Sprintf("Mensagem de voz (%d:%02d)", m.Duration/60, m.Duration%60)
		}
	case model.TypeDocument:
		label = m.FileName
		if label == "" {
			label = "Documento"
		}
	case model.TypeSticker:
		label = "Figurinha"
	case model.TypeLocation:
		label = "Localização"
	case model.TypeContact:
		return fmt.Sprintf("Contato: %s", m.Text)
	case model.TypePoll:
		return fmt.Sprintf("Enquete: %s", m.Text)
	case model.TypeEvent:
		return fmt.Sprintf("Evento: %s", m.Text)
	case model.TypeRevoked:
		return "Mensagem apagada"
	}
	t := strings.TrimSpace(m.Text)
	if label == "" {
		return t
	}
	if t != "" && m.Type != model.TypeDocument {
		return label + ": " + t
	}
	return label
}

type nopResolver struct{}

func (nopResolver) norm(j types.JID) types.JID { return normalizeJID(j, nil) }
func (nopResolver) nameOf(j types.JID) string  { return formatPhone(j.User) }
func (nopResolver) isSelf(types.JID) bool      { return false }
func (nopResolver) self() types.JID            { return types.EmptyJID }

func actor(j types.JID, r resolver) string {
	if r.isSelf(j) {
		return "Você"
	}
	if j.IsEmpty() {
		return "Alguém"
	}
	return r.nameOf(j)
}

func joinNames(jids []string, r resolver) string {
	names := make([]string, 0, len(jids))
	for _, s := range jids {
		j, err := types.ParseJID(s)
		if err != nil {
			continue
		}
		if r.isSelf(j) {
			names = append(names, "você")
		} else {
			names = append(names, r.nameOf(r.norm(j)))
		}
	}
	switch len(names) {
	case 0:
		return "alguém"
	case 1:
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " e " + names[len(names)-1]
}

// sharedHistory devolve os dados do aviso de que alguém enviou o histórico do grupo a um
// participante novo (nil = não é isso): messageHistoryNotice vai para o grupo e
// messageHistoryBundle leva o arquivo. As mensagens do arquivo não são importadas.
func sharedHistory(msg *waE2E.Message) *waE2E.MessageHistoryMetadata {
	var md *waE2E.MessageHistoryMetadata
	switch {
	case msg.GetMessageHistoryNotice() != nil:
		md = msg.GetMessageHistoryNotice().GetMessageHistoryMetadata()
	case msg.GetMessageHistoryBundle() != nil:
		md = msg.GetMessageHistoryBundle().GetMessageHistoryMetadata()
	default:
		return nil
	}
	if md == nil {
		md = &waE2E.MessageHistoryMetadata{}
	}
	return md
}

func sharedHistoryText(md *waE2E.MessageHistoryMetadata, who string, r resolver) string {
	to := md.GetHistoryReceivers()
	if len(to) == 0 {
		return fmt.Sprintf("%s enviou o histórico de mensagens", who)
	}
	names := joinNames(to, r)
	for _, s := range to {
		if j, err := types.ParseJID(s); err == nil && r.isSelf(j) {
			return fmt.Sprintf("%s enviou o histórico de mensagens para %s. Veja essas mensagens no celular.", who, names)
		}
	}
	return fmt.Sprintf("%s enviou o histórico de mensagens para %s", who, names)
}

func callText(video, missed bool, secs int64) string {
	switch {
	case missed && video:
		return "Chamada de vídeo perdida"
	case missed:
		return "Chamada de voz perdida"
	case secs > 0 && video:
		return fmt.Sprintf("Chamada de vídeo (%d:%02d)", secs/60, secs%60)
	case secs > 0:
		return fmt.Sprintf("Chamada de voz (%d:%02d)", secs/60, secs%60)
	case video:
		return "Chamada de vídeo"
	}
	return "Chamada de voz"
}

func humanDuration(secs int64) string {
	switch {
	case secs >= 86400 && secs%86400 == 0:
		d := secs / 86400
		if d == 1 {
			return "24 horas"
		}
		return fmt.Sprintf("%d dias", d)
	case secs >= 3600:
		return fmt.Sprintf("%d horas", secs/3600)
	}
	return fmt.Sprintf("%d segundos", secs)
}

// stubToSystem converte mensagens de sistema do histórico. false = ignorar.
func stubToSystem(web *waWeb.WebMessageInfo, m *model.Message, sender types.JID, r resolver) bool {
	params := web.GetMessageStubParameters()
	first := ""
	if len(params) > 0 {
		first = params[0]
	}
	who := actor(sender, r)
	m.Type = model.TypeSystem
	switch web.GetMessageStubType() {
	case waWeb.WebMessageInfo_REVOKE, waWeb.WebMessageInfo_ADMIN_REVOKE:
		m.Type = model.TypeRevoked
		m.Text = ""
	case waWeb.WebMessageInfo_GROUP_CREATE:
		m.Text = fmt.Sprintf("%s criou o grupo “%s”", who, first)
	case waWeb.WebMessageInfo_GROUP_CHANGE_SUBJECT:
		m.Text = fmt.Sprintf("%s mudou o nome do grupo para “%s”", who, first)
	case waWeb.WebMessageInfo_GROUP_CHANGE_DESCRIPTION:
		m.Text = fmt.Sprintf("%s mudou a descrição do grupo", who)
	case waWeb.WebMessageInfo_GROUP_CHANGE_ICON:
		m.Text = fmt.Sprintf("%s mudou a imagem do grupo", who)
	case waWeb.WebMessageInfo_GROUP_PARTICIPANT_ADD:
		m.Text = fmt.Sprintf("%s adicionou %s", who, joinNames(params, r))
	case waWeb.WebMessageInfo_GROUP_PARTICIPANT_REMOVE:
		m.Text = fmt.Sprintf("%s removeu %s", who, joinNames(params, r))
	case waWeb.WebMessageInfo_GROUP_PARTICIPANT_LEAVE:
		m.Text = fmt.Sprintf("%s saiu", capitalize(joinNames(params, r)))
	case waWeb.WebMessageInfo_GROUP_PARTICIPANT_INVITE, waWeb.WebMessageInfo_GROUP_PARTICIPANT_ACCEPT,
		waWeb.WebMessageInfo_GROUP_PARTICIPANT_LINKED_GROUP_JOIN, waWeb.WebMessageInfo_GROUP_PARTICIPANT_ADD_REQUEST_JOIN:
		if len(params) == 0 {
			m.Text = fmt.Sprintf("%s entrou usando o link de convite", who)
		} else {
			m.Text = fmt.Sprintf("%s entrou usando o link de convite", capitalize(joinNames(params, r)))
		}
	case waWeb.WebMessageInfo_GROUP_PARTICIPANT_PROMOTE:
		m.Text = fmt.Sprintf("%s tornou %s admin", who, joinNames(params, r))
	case waWeb.WebMessageInfo_GROUP_PARTICIPANT_DEMOTE:
		m.Text = fmt.Sprintf("%s removeu %s como admin", who, joinNames(params, r))
	case waWeb.WebMessageInfo_GROUP_PARTICIPANT_CHANGE_NUMBER:
		m.Text = fmt.Sprintf("%s mudou de número", who)
	case waWeb.WebMessageInfo_CALL_MISSED_VOICE, waWeb.WebMessageInfo_CALL_MISSED_GROUP_VOICE:
		m.Text = callText(false, true, 0)
	case waWeb.WebMessageInfo_CALL_MISSED_VIDEO, waWeb.WebMessageInfo_CALL_MISSED_GROUP_VIDEO:
		m.Text = callText(true, true, 0)
	default:
		return false
	}
	return true
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	r[0] = []rune(strings.ToUpper(string(r[0])))[0]
	return string(r)
}

// applyVote registra o voto de voter (hashes SHA-256 dos nomes escolhidos) no Extra da enquete.
func applyVote(extra, voter string, hashes [][]byte) (string, bool) {
	var pe pollExtra
	if err := json.Unmarshal([]byte(extra), &pe); err != nil {
		return extra, false
	}
	sel := make(map[[32]byte]bool, len(hashes))
	for _, h := range hashes {
		if len(h) == 32 {
			sel[[32]byte(h)] = true
		}
	}
	for i := range pe.Options {
		o := &pe.Options[i]
		voters := o.Voters[:0]
		for _, v := range o.Voters {
			if v != voter {
				voters = append(voters, v)
			}
		}
		if sel[sha256.Sum256([]byte(o.Name))] {
			voters = append(voters, voter)
		}
		if voters == nil {
			voters = []string{}
		}
		o.Voters = voters
	}
	return mustJSON(pe), true
}

// pollOptionNames lê as opções do Extra de uma enquete.
func pollOptionNames(extra string) []string {
	var pe pollExtra
	if json.Unmarshal([]byte(extra), &pe) != nil {
		return nil
	}
	out := make([]string, len(pe.Options))
	for i, o := range pe.Options {
		out[i] = o.Name
	}
	return out
}
