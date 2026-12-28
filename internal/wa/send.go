package wa

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

// connectedWA devolve o cliente pronto para enviar.
func (c *Client) connectedWA() (*whatsmeow.Client, error) {
	cli := c.wa()
	if cli == nil || cli.Store.ID == nil || !cli.IsConnected() {
		return nil, errNotConnected
	}
	return cli, nil
}

// sendWA devolve o cliente para criar mensagens novas. Sem pareamento: nil. Pareado mas
// desconectado também devolve o cliente: a mensagem é gravada e marcada como erro no envio
// (em vez de sumir ou ficar pendente para sempre).
func (c *Client) sendWA() (*whatsmeow.Client, error) {
	cli := c.wa()
	if cli == nil || cli.Store.ID == nil {
		return nil, errNotConnected
	}
	return cli, nil
}

// chatJID interpreta e normaliza o JID de conversa vindo da UI.
func (c *Client) chatJID(s string) (types.JID, error) {
	j, err := parseJID(s)
	if err != nil {
		return j, err
	}
	return c.norm(j), nil
}

// senderOf devolve o JID do autor de uma mensagem gravada (o próprio, se FromMe).
func (c *Client) senderOf(m *model.Message) types.JID {
	if m.FromMe {
		return c.selfJID()
	}
	j, err := types.ParseJID(m.SenderJID)
	if err != nil || j.IsEmpty() {
		j, _ = types.ParseJID(m.ChatJID)
	}
	return j
}

// newOutgoing monta a mensagem do modelo (pendente) e o ContextInfo de resposta/menções.
func (c *Client) newOutgoing(cli *whatsmeow.Client, chat types.JID, o model.SendOpts) (*model.Message, *waE2E.ContextInfo) {
	m := &model.Message{
		ChatJID:   chat.String(),
		ID:        cli.GenerateMessageID(),
		SenderJID: c.SelfJID(),
		FromMe:    true,
		TS:        time.Now().Unix(),
		Status:    model.StatusPending,
	}
	var ci *waE2E.ContextInfo
	if o.QuotedID != "" {
		from := m.ChatJID
		if o.QuotedChat != "" {
			from = o.QuotedChat
		}
		if q, err := c.store.Message(from, o.QuotedID); err == nil && q != nil {
			ci = &waE2E.ContextInfo{StanzaID: proto.String(q.ID)}
			if from != m.ChatJID { // resposta em particular: o celular precisa saber o grupo de origem
				ci.RemoteJID = proto.String(from)
			}
			ci.Participant = proto.String(c.senderOf(q).String())
			if qm, err := c.buildContent(q, nil); err == nil {
				ci.QuotedMessage = qm
			} else {
				ci.QuotedMessage = &waE2E.Message{Conversation: proto.String(previewText(q))}
			}
			m.QuotedID, m.QuotedSender, m.QuotedPreview = q.ID, c.senderOf(q).String(), previewText(q)
		}
	}
	if len(o.Mentions) > 0 {
		if ci == nil {
			ci = &waE2E.ContextInfo{}
		}
		for _, s := range o.Mentions {
			if j, err := types.ParseJID(s); err == nil {
				j = c.norm(j)
				ci.MentionedJID = append(ci.MentionedJID, j.String())
				m.Mentions = append(m.Mentions, j.String())
			}
		}
	}
	return m, ci
}

// storePending grava a mensagem como pendente e avisa a UI.
func (c *Client) storePending(m *model.Message) error {
	ch := c.ensureChat(m.ChatJID)
	m.TS = ownTS(m.TS, ch)
	if _, err := c.store.PutMessage(m, true, false); err != nil {
		return err
	}
	c.emit(model.EvMessageNew{ChatJID: m.ChatJID, ID: m.ID})
	c.emit(evChat(m.ChatJID))
	return nil
}

// maxClockLag: até quanto o relógio local pode estar atrasado em relação à última mensagem
// da conversa (hora do servidor) para a mensagem própria herdar aquele horário. Mais que
// isso, o last_ts é tido como errado (histórico com data no futuro) e vale o relógio.
const maxClockLag = 10 * 60

// ownTS: a mensagem enviada agora nunca fica antes da última da conversa. Com o relógio do
// computador atrasado, time.Now() perderia para a mensagem recebida (hora do servidor): a
// prévia da lista não mudaria (PutMessage só troca com ts >= last_ts) e a conversa aberta
// descartaria a linha (anterior à última).
func ownTS(now int64, ch *model.Chat) int64 {
	if ch != nil && ch.LastTS > now && ch.LastTS-now <= maxClockLag {
		return ch.LastTS
	}
	return now
}

func (c *Client) setSendResult(m *model.Message, err error) error {
	st := model.StatusSent
	if err != nil {
		st = model.StatusError
	}
	if _, e := c.store.SetStatus(m.ChatJID, m.ID, st); e != nil {
		c.log.Warnf("SetStatus: %v", e)
	}
	c.emit(evChanged(m.ChatJID, m.ID))
	c.emit(evChat(m.ChatJID))
	return err
}

// sendTracked grava pendente, envia e registra o resultado.
func (c *Client) sendTracked(cli *whatsmeow.Client, chat types.JID, m *model.Message, msg *waE2E.Message) error {
	if err := c.storePending(m); err != nil {
		return err
	}
	return c.sendStored(cli, chat, m, msg)
}

func (c *Client) sendStored(cli *whatsmeow.Client, chat types.JID, m *model.Message, msg *waE2E.Message) error {
	msg = c.withExpiration(chat, msg) // mensagens temporárias (extras_ephemeral.go)
	observeSend(chat, msg)
	c.noteSentEphemeral(m, msg) // pins.go
	if !cli.IsConnected() {
		return c.setSendResult(m, errNotConnected)
	}
	ctx, cancel := c.opCtx()
	defer cancel()
	_, err := cli.SendMessage(ctx, chat, msg, whatsmeow.SendRequestExtra{ID: m.ID})
	return c.setSendResult(m, err)
}

// SendText envia texto (com resposta e menções).
func (c *Client) SendText(chatJID, text string, o model.SendOpts) error {
	cli, err := c.sendWA()
	if err != nil {
		return err
	}
	chat, err := c.chatJID(chatJID)
	if err != nil {
		return err
	}
	if strings.TrimSpace(text) == "" {
		return errors.New(i18n.T("texto vazio"))
	}
	m, ci := c.newOutgoing(cli, chat, o)
	m.Type, m.Text = model.TypeText, text
	// usa a prévia de link já buscada pela UI com LinkPreview, se houver (extras_link.go)
	return c.sendTracked(cli, chat, m, c.textWithCachedPreview(m, text, ci))
}

func textMessage(text string, ci *waE2E.ContextInfo) *waE2E.Message {
	if ci == nil {
		return &waE2E.Message{Conversation: proto.String(text)}
	}
	return &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String(text), ContextInfo: ci}}
}

func uploadType(kind model.MsgType) whatsmeow.MediaType {
	switch kind {
	case model.TypeImage, model.TypeSticker:
		return whatsmeow.MediaImage
	case model.TypeVideo, model.TypeGIF:
		return whatsmeow.MediaVideo
	case model.TypeAudio, model.TypeVoice:
		return whatsmeow.MediaAudio
	case model.TypeDocument:
		return whatsmeow.MediaDocument
	}
	return ""
}

func metaKind(kind model.MsgType) string {
	switch kind {
	case model.TypeImage:
		return "image"
	case model.TypeSticker:
		return "sticker"
	case model.TypeVideo, model.TypeGIF:
		return "video"
	case model.TypeAudio, model.TypeVoice:
		return "audio"
	case model.TypeDocument:
		return "document"
	}
	return ""
}

// detectMime adivinha o tipo pelo nome e, se preciso, pelo conteúdo.
func detectMime(path string) string {
	if t := mime.TypeByExtension(strings.ToLower(filepath.Ext(path))); t != "" {
		return t
	}
	f, err := os.Open(path)
	if err != nil {
		return "application/octet-stream"
	}
	defer f.Close()
	buf := make([]byte, 512)
	n, _ := io.ReadFull(f, buf)
	return http.DetectContentType(buf[:n])
}

func baseMime(s string) string { return strings.TrimSpace(strings.SplitN(s, ";", 2)[0]) }

// SendMedia envia um arquivo local. A mensagem fica pendente no store durante conversão e upload.
func (c *Client) SendMedia(chatJID, path string, kind model.MsgType, caption string, o model.SendOpts) error {
	cli, err := c.sendWA()
	if err != nil {
		return err
	}
	chat, err := c.chatJID(chatJID)
	if err != nil {
		return err
	}
	if uploadType(kind) == "" {
		return fmt.Errorf(i18n.T("tipo de mídia não suportado: %s"), kind)
	}
	if o.ViewOnce && kind != model.TypeImage && kind != model.TypeVideo {
		return errors.New(i18n.T("visualização única só vale para foto ou vídeo"))
	}
	st, err := os.Stat(path)
	if err != nil {
		return err
	}
	m, ci := c.newOutgoing(cli, chat, o)
	m.Type, m.Text = kind, caption
	m.MediaPath, m.FileName, m.FileSize, m.Mime = path, filepath.Base(path), st.Size(), detectMime(path)
	if kind == model.TypeVoice || kind == model.TypeSticker {
		m.Text = ""
	}
	m.ViewOnce = o.ViewOnce
	// visualização única: sem miniatura (nem no proto, nem no banco)
	if c.media != nil && !o.ViewOnce && (kind == model.TypeImage || kind == model.TypeVideo || kind == model.TypeGIF || kind == model.TypeSticker) {
		if th, err := c.media.Thumbnail(path); err == nil {
			m.Thumb = smallThumb(th)
		}
	}
	if err := c.storePending(m); err != nil {
		return err
	}
	msg, err := c.prepareMedia(cli, m, ci)
	if o.ViewOnce {
		c.forgetViewOnceMedia(m, path)
		msg = viewOnceMessage(msg)
	}
	if err != nil {
		return c.setSendResult(m, err)
	}
	return c.sendStored(cli, chat, m, msg)
}

// forgetViewOnceMedia tira da mensagem de visualização única tudo que permitiria vê-la de
// novo: caminho, miniatura e dados para baixar. O convertido (vídeo que virou MP4 no cache)
// é apagado; o arquivo escolhido pelo usuário (orig) fica onde está.
func (c *Client) forgetViewOnceMedia(m *model.Message, orig string) {
	if m.MediaPath != "" && m.MediaPath != orig {
		_ = os.Remove(m.MediaPath)
	}
	m.MediaPath, m.Thumb, m.MediaMeta = "", nil, nil
	if err := c.store.UpdateMessage(m); err != nil {
		c.log.Warnf("UpdateMessage %s: %v", m.ID, err)
	}
	c.emit(evChanged(m.ChatJID, m.ID))
}

// viewOnceMessage marca a foto ou o vídeo como visualização única do jeito que os celulares
// mandam: viewOnce no próprio conteúdo e o conteúdo dentro de ViewOnceMessageV2. Outros
// conteúdos (e nil) voltam como estão.
func viewOnceMessage(msg *waE2E.Message) *waE2E.Message {
	switch {
	case msg.GetImageMessage() != nil:
		msg.ImageMessage.ViewOnce = proto.Bool(true)
	case msg.GetVideoMessage() != nil:
		msg.VideoMessage.ViewOnce = proto.Bool(true)
	default:
		return msg
	}
	return &waE2E.Message{ViewOnceMessageV2: &waE2E.FutureProofMessage{Message: msg}}
}

// viewOnceInner devolve o conteúdo de dentro do invólucro de visualização única (nil se a
// mensagem não tem nenhum).
func viewOnceInner(msg *waE2E.Message) *waE2E.Message {
	for _, w := range []*waE2E.FutureProofMessage{msg.GetViewOnceMessage(), msg.GetViewOnceMessageV2(), msg.GetViewOnceMessageV2Extension()} {
		if in := w.GetMessage(); in != nil {
			return in
		}
	}
	return nil
}

// prepareMedia converte (se preciso), faz upload em streaming e monta o proto.
func (c *Client) prepareMedia(cli *whatsmeow.Client, m *model.Message, ci *waE2E.ContextInfo) (*waE2E.Message, error) {
	ctx, cancel := context.WithTimeout(c.baseCtx, 10*time.Minute)
	defer cancel()
	src := m.MediaPath
	converted := false
	switch m.Type {
	case model.TypeVoice:
		if c.media != nil {
			dst, wf, dur, err := c.media.ToVoiceNote(ctx, src)
			if err != nil {
				return nil, fmt.Errorf(i18n.T("convertendo áudio: %w"), err)
			}
			src, converted = dst, true
			m.Waveform, m.Duration = wf, dur
		}
		m.Mime = "audio/ogg; codecs=opus"
	case model.TypeGIF:
		if c.media != nil {
			dst, err := c.media.ToMP4(ctx, src)
			if err != nil {
				return nil, fmt.Errorf(i18n.T("convertendo GIF: %w"), err)
			}
			src, converted = dst, true
		}
		m.Mime = "video/mp4"
	case model.TypeVideo:
		if c.media != nil && baseMime(m.Mime) != "video/mp4" {
			dst, err := c.media.ToMP4(ctx, src)
			if err != nil {
				return nil, fmt.Errorf(i18n.T("convertendo vídeo: %w"), err)
			}
			src, converted = dst, true
			m.Mime = "video/mp4"
		}
	case model.TypeSticker:
		if c.media != nil && baseMime(m.Mime) != "image/webp" {
			dst, err := c.media.ToSticker(ctx, src)
			if err != nil {
				return nil, fmt.Errorf(i18n.T("convertendo figurinha: %w"), err)
			}
			src, converted = dst, true
		}
		m.Mime = "image/webp"
	}
	if c.media != nil {
		if info, err := c.media.Probe(src); err == nil {
			if info.Width > 0 {
				m.Width, m.Height = info.Width, info.Height
			}
			if info.Duration > 0 && m.Duration == 0 {
				m.Duration = info.Duration
			}
			if info.Mime != "" && m.Type == model.TypeDocument {
				m.Mime = info.Mime
			}
		}
	}
	if converted {
		// o convertido vai já para o cache da mensagem: não fica órfão em tmp/ se o envio falhar
		if c.media != nil {
			dst := c.media.CachePath(m.ChatJID, m.ID, extFor(m.Mime, ""))
			if err := moveFile(src, dst); err == nil {
				src = dst
			}
		}
		m.MediaPath = src
	}
	if st, err := os.Stat(src); err == nil {
		m.FileSize = st.Size()
	}
	// grava dimensões, duração, waveform e mime antes do upload (ficam certos mesmo se ele falhar)
	if err := c.store.UpdateMessage(m); err != nil {
		c.log.Warnf("UpdateMessage %s: %v", m.ID, err)
	}
	c.emit(evChanged(m.ChatJID, m.ID))
	if !cli.IsConnected() {
		return nil, errNotConnected
	}
	up, err := c.upload(ctx, cli, m, src)
	if err != nil {
		return nil, fmt.Errorf("upload: %w", err)
	}
	meta := &mediaMeta{
		Kind: metaKind(m.Type), DirectPath: up.DirectPath, URL: up.URL, MediaKey: up.MediaKey,
		FileSHA256: up.FileSHA256, FileEncSHA256: up.FileEncSHA256, FileLength: up.FileLength,
		Mime: m.Mime, KeyTimestamp: time.Now().Unix(), Sidecar: up.StreamingSidecar,
		GIF: m.Type == model.TypeGIF, PTT: m.Type == model.TypeVoice,
		// figurinha WebP enviada como está (favorita/recente reenviada): mantém a animação
		Animated: m.Type == model.TypeSticker && webpAnimated(src),
	}
	m.MediaMeta = encodeMeta(meta)
	if err := c.store.UpdateMessage(m); err != nil {
		c.log.Warnf("UpdateMessage %s: %v", m.ID, err)
	}
	c.emit(evChanged(m.ChatJID, m.ID))
	return protoFromMeta(meta, m, ci), nil
}

// upload cifra e envia src. O arquivo cifrado temporário fica no disco do cache, e não em
// /tmp (que costuma ser tmpfs: um vídeo grande ocuparia a RAM durante o envio).
func (c *Client) upload(ctx context.Context, cli *whatsmeow.Client, m *model.Message, src string) (whatsmeow.UploadResponse, error) {
	f, err := os.Open(src)
	if err != nil {
		return whatsmeow.UploadResponse{}, err
	}
	defer f.Close()
	tmp, err := os.CreateTemp(filepath.Dir(c.cachePath(m)), "upload-*.enc")
	if err != nil {
		return cli.UploadReader(ctx, f, nil, uploadType(m.Type))
	}
	defer func() {
		tmp.Close()
		os.Remove(tmp.Name())
	}()
	return cli.UploadReader(ctx, f, tmp, uploadType(m.Type))
}

func moveFile(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(dst)
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Remove(src)
}

// protoFromMeta monta o proto de mídia a partir dos metadados guardados (envio e reencaminhamento).
func protoFromMeta(meta *mediaMeta, m *model.Message, ci *waE2E.ContextInfo) *waE2E.Message {
	str := func(s string) *string {
		if s == "" {
			return nil
		}
		return proto.String(s)
	}
	u32 := func(v int) *uint32 {
		if v <= 0 {
			return nil
		}
		return proto.Uint32(uint32(v))
	}
	mimeType := m.Mime
	if mimeType == "" {
		mimeType = meta.Mime
	}
	var keyTS *int64
	if meta.KeyTimestamp != 0 {
		keyTS = proto.Int64(meta.KeyTimestamp)
	}
	switch m.Type {
	case model.TypeImage:
		return &waE2E.Message{ImageMessage: &waE2E.ImageMessage{
			URL: str(meta.URL), DirectPath: str(meta.DirectPath), MediaKey: meta.MediaKey,
			FileSHA256: meta.FileSHA256, FileEncSHA256: meta.FileEncSHA256, FileLength: proto.Uint64(meta.FileLength),
			MediaKeyTimestamp: keyTS, Mimetype: str(mimeType), Caption: str(m.Text),
			Width: u32(m.Width), Height: u32(m.Height), JPEGThumbnail: m.Thumb, ContextInfo: ci,
		}}
	case model.TypeVideo, model.TypeGIF:
		return &waE2E.Message{VideoMessage: &waE2E.VideoMessage{
			URL: str(meta.URL), DirectPath: str(meta.DirectPath), MediaKey: meta.MediaKey,
			FileSHA256: meta.FileSHA256, FileEncSHA256: meta.FileEncSHA256, FileLength: proto.Uint64(meta.FileLength),
			MediaKeyTimestamp: keyTS, Mimetype: str(mimeType), Caption: str(m.Text),
			Seconds: u32(m.Duration), Width: u32(m.Width), Height: u32(m.Height), JPEGThumbnail: m.Thumb,
			GifPlayback: proto.Bool(m.Type == model.TypeGIF), StreamingSidecar: meta.Sidecar, ContextInfo: ci,
		}}
	case model.TypeAudio, model.TypeVoice:
		return &waE2E.Message{AudioMessage: &waE2E.AudioMessage{
			URL: str(meta.URL), DirectPath: str(meta.DirectPath), MediaKey: meta.MediaKey,
			FileSHA256: meta.FileSHA256, FileEncSHA256: meta.FileEncSHA256, FileLength: proto.Uint64(meta.FileLength),
			MediaKeyTimestamp: keyTS, Mimetype: str(mimeType), Seconds: u32(m.Duration),
			PTT: proto.Bool(m.Type == model.TypeVoice), Waveform: m.Waveform, ContextInfo: ci,
		}}
	case model.TypeDocument:
		name := m.FileName
		if name == "" {
			name = "arquivo" + extFor(mimeType, "")
		}
		return &waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{
			URL: str(meta.URL), DirectPath: str(meta.DirectPath), MediaKey: meta.MediaKey,
			FileSHA256: meta.FileSHA256, FileEncSHA256: meta.FileEncSHA256, FileLength: proto.Uint64(meta.FileLength),
			MediaKeyTimestamp: keyTS, Mimetype: str(mimeType), FileName: proto.String(name), Title: proto.String(name),
			Caption: str(m.Text), JPEGThumbnail: m.Thumb, ContextInfo: ci,
		}}
	case model.TypeSticker:
		return &waE2E.Message{StickerMessage: &waE2E.StickerMessage{
			URL: str(meta.URL), DirectPath: str(meta.DirectPath), MediaKey: meta.MediaKey,
			FileSHA256: meta.FileSHA256, FileEncSHA256: meta.FileEncSHA256, FileLength: proto.Uint64(meta.FileLength),
			MediaKeyTimestamp: keyTS, Mimetype: proto.String("image/webp"),
			Width: u32(m.Width), Height: u32(m.Height), IsAnimated: proto.Bool(meta.Animated), ContextInfo: ci,
		}}
	}
	return nil
}

type locExtra struct {
	Lat     float64 `json:"lat"`
	Lng     float64 `json:"lng"`
	Name    string  `json:"name"`
	Address string  `json:"address"`
}

type contactsExtra struct {
	Contacts []struct {
		Name  string `json:"name"`
		VCard string `json:"vcard"`
	} `json:"contacts"`
}

// buildContent reconstrói o proto de uma mensagem gravada (reencaminhar, citar, editar legenda).
func (c *Client) buildContent(m *model.Message, ci *waE2E.ContextInfo) (*waE2E.Message, error) {
	switch m.Type {
	case model.TypeText:
		if ci == nil {
			return &waE2E.Message{Conversation: proto.String(m.Text)}, nil
		}
		return textMessage(m.Text, ci), nil
	case model.TypeImage, model.TypeVideo, model.TypeGIF, model.TypeAudio, model.TypeVoice,
		model.TypeDocument, model.TypeSticker:
		meta, err := decodeMeta(m.MediaMeta)
		if err != nil {
			return nil, err
		}
		return protoFromMeta(meta, m, ci), nil
	case model.TypeLocation:
		var l locExtra
		if err := json.Unmarshal([]byte(m.Extra), &l); err != nil {
			return nil, err
		}
		return &waE2E.Message{LocationMessage: &waE2E.LocationMessage{
			DegreesLatitude: proto.Float64(l.Lat), DegreesLongitude: proto.Float64(l.Lng),
			Name: nilIfEmpty(l.Name), Address: nilIfEmpty(l.Address), JPEGThumbnail: m.Thumb, ContextInfo: ci,
		}}, nil
	case model.TypeContact:
		var ce contactsExtra
		if err := json.Unmarshal([]byte(m.Extra), &ce); err != nil || len(ce.Contacts) == 0 {
			return nil, errors.New(i18n.T("contato sem vCard"))
		}
		if len(ce.Contacts) == 1 {
			return &waE2E.Message{ContactMessage: &waE2E.ContactMessage{
				DisplayName: proto.String(ce.Contacts[0].Name), Vcard: proto.String(ce.Contacts[0].VCard), ContextInfo: ci,
			}}, nil
		}
		arr := &waE2E.ContactsArrayMessage{DisplayName: proto.String(m.Text), ContextInfo: ci}
		for _, ct := range ce.Contacts {
			arr.Contacts = append(arr.Contacts, &waE2E.ContactMessage{DisplayName: proto.String(ct.Name), Vcard: proto.String(ct.VCard)})
		}
		return &waE2E.Message{ContactsArrayMessage: arr}, nil
	}
	return nil, fmt.Errorf(i18n.T("tipo %s não pode ser reenviado"), m.Type)
}

func nilIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return proto.String(s)
}

// SendLocation envia uma localização fixa.
func (c *Client) SendLocation(chatJID string, lat, lng float64, name string, o model.SendOpts) error {
	cli, err := c.sendWA()
	if err != nil {
		return err
	}
	chat, err := c.chatJID(chatJID)
	if err != nil {
		return err
	}
	m, ci := c.newOutgoing(cli, chat, o)
	m.Type = model.TypeLocation
	m.Extra = mustJSON(map[string]any{"lat": lat, "lng": lng, "name": name, "address": "", "live": false})
	msg := &waE2E.Message{LocationMessage: &waE2E.LocationMessage{
		DegreesLatitude: proto.Float64(lat), DegreesLongitude: proto.Float64(lng), Name: nilIfEmpty(name), ContextInfo: ci,
	}}
	return c.sendTracked(cli, chat, m, msg)
}

// buildVCard monta um vCard 3.0 simples com o número do WhatsApp.
func buildVCard(ct model.Contact) string {
	digits := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, ct.Phone)
	if digits == "" {
		if j, err := types.ParseJID(ct.JID); err == nil && j.Server == types.DefaultUserServer {
			digits = j.User
		}
	}
	name := strings.NewReplacer("\n", " ", "\r", " ", ";", ",").Replace(ct.Name)
	if name == "" {
		name = formatPhone(digits)
	}
	var b strings.Builder
	b.WriteString("BEGIN:VCARD\nVERSION:3.0\n")
	b.WriteString("N:;" + name + ";;;\n")
	b.WriteString("FN:" + name + "\n")
	if digits != "" {
		b.WriteString("TEL;type=CELL;type=VOICE;waid=" + digits + ":" + formatPhone(digits) + "\n")
	}
	b.WriteString("END:VCARD")
	return b.String()
}

// SendContact envia um cartão de contato (vCard).
func (c *Client) SendContact(chatJID string, ct model.Contact, o model.SendOpts) error {
	cli, err := c.sendWA()
	if err != nil {
		return err
	}
	chat, err := c.chatJID(chatJID)
	if err != nil {
		return err
	}
	m, ci := c.newOutgoing(cli, chat, o)
	vc := buildVCard(ct)
	name := ct.Name
	if name == "" {
		name = formatPhone(ct.Phone)
	}
	m.Type, m.Text = model.TypeContact, name
	m.Extra = mustJSON(map[string]any{"contacts": []map[string]string{{"name": name, "vcard": vc}}})
	msg := &waE2E.Message{ContactMessage: &waE2E.ContactMessage{DisplayName: proto.String(name), Vcard: proto.String(vc), ContextInfo: ci}}
	return c.sendTracked(cli, chat, m, msg)
}

// SendPoll cria uma enquete.
func (c *Client) SendPoll(chatJID, question string, options []string, maxSelect int) error {
	cli, err := c.sendWA()
	if err != nil {
		return err
	}
	chat, err := c.chatJID(chatJID)
	if err != nil {
		return err
	}
	if len(options) < 2 {
		return errors.New(i18n.T("a enquete precisa de pelo menos 2 opções"))
	}
	m, _ := c.newOutgoing(cli, chat, model.SendOpts{})
	msg := cli.BuildPollCreation(question, options, maxSelect)
	pe := pollExtra{Max: int(msg.GetPollCreationMessage().GetSelectableOptionsCount())}
	for _, o := range options {
		pe.Options = append(pe.Options, pollOption{Name: o, Voters: []string{}})
	}
	m.Type, m.Text, m.Extra = model.TypePoll, question, mustJSON(pe)
	return c.sendTracked(cli, chat, m, msg)
}

// pollInfo reconstrói o MessageInfo de uma enquete gravada.
func (c *Client) msgInfo(chat types.JID, m *model.Message) *types.MessageInfo {
	return &types.MessageInfo{
		MessageSource: types.MessageSource{
			Chat: chat, Sender: c.senderOf(m), IsFromMe: m.FromMe, IsGroup: chat.Server == types.GroupServer,
		},
		ID:        m.ID,
		Timestamp: time.Unix(m.TS, 0),
	}
}

// VotePoll vota nas opções (por nome); lista vazia retira o voto.
func (c *Client) VotePoll(chatJID, msgID string, options []string) error {
	cli, err := c.connectedWA()
	if err != nil {
		return err
	}
	chat, err := c.chatJID(chatJID)
	if err != nil {
		return err
	}
	poll, err := c.store.Message(chat.String(), msgID)
	if err != nil {
		return err
	}
	if poll == nil || poll.Type != model.TypePoll {
		return errNotFound
	}
	ctx, cancel := c.opCtx()
	defer cancel()
	msg, err := cli.BuildPollVote(ctx, c.msgInfo(chat, poll), options)
	if err != nil {
		return err
	}
	if _, err := cli.SendMessage(ctx, chat, msg); err != nil {
		return err
	}
	c.applyPollVote(chat.String(), msgID, c.SelfJID(), whatsmeow.HashPollOptions(options), true)
	return nil
}

// SendReaction reage a uma mensagem ("" remove).
func (c *Client) SendReaction(chatJID, msgID, emoji string) error {
	cli, err := c.connectedWA()
	if err != nil {
		return err
	}
	chat, err := c.chatJID(chatJID)
	if err != nil {
		return err
	}
	target, err := c.store.Message(chat.String(), msgID)
	if err != nil {
		return err
	}
	if target == nil {
		return errNotFound
	}
	ctx, cancel := c.opCtx()
	defer cancel()
	if _, err := cli.SendMessage(ctx, chat, cli.BuildReaction(chat, c.senderOf(target), msgID, emoji)); err != nil {
		return err
	}
	c.applyReaction(chat.String(), msgID, c.SelfJID(), emoji, true)
	return nil
}

// editWindow é o prazo do WhatsApp para editar uma mensagem enviada.
const editWindow = 15 * time.Minute

// EditMessage edita texto ou legenda de uma mensagem própria.
func (c *Client) EditMessage(chatJID, msgID, newText string) error {
	cli, err := c.connectedWA()
	if err != nil {
		return err
	}
	chat, err := c.chatJID(chatJID)
	if err != nil {
		return err
	}
	old, err := c.store.Message(chat.String(), msgID)
	if err != nil {
		return err
	}
	if old == nil {
		return errNotFound
	}
	if !old.FromMe {
		return errors.New(i18n.T("só é possível editar mensagens próprias"))
	}
	switch old.Type {
	case model.TypeText, model.TypeImage, model.TypeVideo, model.TypeGIF, model.TypeDocument:
	default:
		return errors.New(i18n.T("este tipo de mensagem não pode ser editado"))
	}
	if time.Since(time.Unix(old.TS, 0)) > editWindow {
		return errors.New(i18n.T("o prazo para editar esta mensagem (15 minutos) já passou"))
	}
	if strings.TrimSpace(newText) == "" && old.Type == model.TypeText {
		return errors.New(i18n.T("texto vazio"))
	}
	edited := *old
	edited.Text = newText
	var content *waE2E.Message
	if old.Type == model.TypeText {
		content = &waE2E.Message{Conversation: proto.String(newText)}
	} else if content, err = c.buildContent(&edited, nil); err != nil {
		return fmt.Errorf(i18n.T("esta mensagem não pode ser editada: %w"), err)
	}
	ctx, cancel := c.opCtx()
	defer cancel()
	if _, err := cli.SendMessage(ctx, chat, cli.BuildEdit(chat, msgID, content)); err != nil {
		return err
	}
	c.applyEdit(chat.String(), msgID, &edited, true)
	return nil
}

// RevokeMessage apaga para todos (própria, ou de outro se você for admin do grupo).
func (c *Client) RevokeMessage(chatJID, msgID string) error {
	cli, err := c.connectedWA()
	if err != nil {
		return err
	}
	chat, err := c.chatJID(chatJID)
	if err != nil {
		return err
	}
	old, err := c.store.Message(chat.String(), msgID)
	if err != nil {
		return err
	}
	if old == nil {
		return errNotFound
	}
	sender := types.EmptyJID
	if !old.FromMe {
		sender = c.senderOf(old)
	}
	ctx, cancel := c.opCtx()
	defer cancel()
	if _, err := cli.SendMessage(ctx, chat, cli.BuildRevoke(chat, sender, msgID)); err != nil {
		return err
	}
	c.applyRevoke(chat.String(), msgID, true)
	return nil
}

// ForwardMessage reencaminha reutilizando a mídia já no servidor (sem novo upload).
func (c *Client) ForwardMessage(fromChatJID, msgID, toChatJID string) error {
	cli, err := c.sendWA()
	if err != nil {
		return err
	}
	from, err := c.chatJID(fromChatJID)
	if err != nil {
		return err
	}
	to, err := c.chatJID(toChatJID)
	if err != nil {
		return err
	}
	src, err := c.store.Message(from.String(), msgID)
	if err != nil {
		return err
	}
	if src == nil {
		return errNotFound
	}
	if src.Type == model.TypeEvent { // o evento segue como texto (sem as respostas): "Evento: nome…"
		src = &model.Message{Type: model.TypeText, Text: model.EventText(src)}
	}
	ci := &waE2E.ContextInfo{IsForwarded: proto.Bool(true), ForwardingScore: proto.Uint32(1)}
	msg, err := c.buildContent(src, ci)
	if err != nil {
		return err
	}
	m, _ := c.newOutgoing(cli, to, model.SendOpts{})
	id := m.ID
	*m = *src
	m.Seq, m.ID, m.ChatJID, m.SenderJID, m.SenderName = 0, id, to.String(), c.SelfJID(), ""
	m.FromMe, m.TS, m.Status, m.Forwarded = true, time.Now().Unix(), model.StatusPending, true
	m.QuotedID, m.QuotedSender, m.QuotedPreview = "", "", ""
	m.Reactions, m.Starred, m.Edited, m.Transcript, m.Mentions = nil, false, false, "", nil
	if m.Type == model.TypePoll {
		return errors.New(i18n.T("enquetes não podem ser reencaminhadas"))
	}
	return c.sendTracked(cli, to, m, msg)
}
