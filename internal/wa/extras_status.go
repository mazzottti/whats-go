package wa

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

// Status (stories) ficam fora da lista de conversas, num arquivo próprio em DataDir
// (status.json), lido e regravado sob demanda: nada fica em memória entre chamadas.
// Limites: 24 h, statusMaxPerSender por remetente, statusMaxSenders remetentes,
// miniatura até statusThumbMax e arquivo até statusFileMax (cortando os mais antigos).

const (
	statusFile         = "status.json"
	statusTTL          = 24 * time.Hour
	statusMaxPerSender = 30
	statusMaxSenders   = 300
	statusThumbMax     = 12 << 10
	statusTextMax      = 1000
	statusFileMax      = 2 << 20
	statusMaxTextPost  = 700  // limite do WhatsApp para status de texto
	statusMaxAudience  = 2000 // acima disso o envio pela whatsmeow não é confiável
)

var statusChatKey = types.StatusBroadcastJID.String()

type statusRec struct {
	ID     string        `json:"i"`
	TS     int64         `json:"t"`
	Type   model.MsgType `json:"y"`
	Text   string        `json:"x,omitempty"`
	Thumb  []byte        `json:"b,omitempty"`
	Meta   []byte        `json:"m,omitempty"` // mediaMeta (JSON) para baixar depois
	Mime   string        `json:"mt,omitempty"`
	Path   string        `json:"p,omitempty"`
	Seen   bool          `json:"s,omitempty"`
	Extra  string        `json:"e,omitempty"`
	Sender string        `json:"rs,omitempty"` // remetente como veio (LID ou número), para o recibo
}

type statusDoc struct {
	Feeds map[string][]statusRec `json:"f"` // remetente normalizado → itens em ordem cronológica
}

func (c *Client) statusPath() string { return filepath.Join(c.cfg.DataDir, statusFile) }

func (c *Client) loadStatus() *statusDoc {
	doc := &statusDoc{Feeds: map[string][]statusRec{}}
	b, err := os.ReadFile(c.statusPath())
	if err != nil {
		return doc
	}
	if err := json.Unmarshal(b, doc); err != nil {
		c.log.Warnf("status.json corrompido, recomeçando: %v", err)
		doc.Feeds = map[string][]statusRec{}
	}
	if doc.Feeds == nil {
		doc.Feeds = map[string][]statusRec{}
	}
	return doc
}

// prune tira o que passou de 24 h e aplica os tetos. true = algo mudou.
func (d *statusDoc) prune(now time.Time) bool {
	changed := false
	cut := now.Add(-statusTTL).Unix()
	for k, items := range d.Feeds {
		keep := items[:0]
		for _, it := range items {
			if it.TS >= cut {
				keep = append(keep, it)
			} else {
				changed = true // a mídia baixada fica no cache, que tem limpeza própria
			}
		}
		if len(keep) > statusMaxPerSender {
			keep = keep[len(keep)-statusMaxPerSender:]
			changed = true
		}
		if len(keep) == 0 {
			delete(d.Feeds, k)
			changed = true
		} else {
			d.Feeds[k] = keep
		}
	}
	for len(d.Feeds) > statusMaxSenders {
		// remove o remetente com a atualização mais antiga
		oldK, oldTS := "", int64(1<<62)
		for k, items := range d.Feeds {
			if last := items[len(items)-1].TS; last < oldTS {
				oldK, oldTS = k, last
			}
		}
		delete(d.Feeds, oldK)
		changed = true
	}
	return changed
}

// dropOldest remove o item mais antigo de todos (para caber no teto do arquivo).
func (d *statusDoc) dropOldest() bool {
	oldK, oldTS := "", int64(1<<62)
	for k, items := range d.Feeds {
		if len(items) > 0 && items[0].TS < oldTS {
			oldK, oldTS = k, items[0].TS
		}
	}
	if oldK == "" {
		return false
	}
	d.Feeds[oldK] = d.Feeds[oldK][1:]
	if len(d.Feeds[oldK]) == 0 {
		delete(d.Feeds, oldK)
	}
	return true
}

func (c *Client) saveStatus(d *statusDoc) error {
	b, err := json.Marshal(d)
	if err != nil {
		return err
	}
	for len(b) > statusFileMax {
		// corta em lote, proporcional ao excesso (remarshal a cada item seria lento)
		n := 0
		for _, items := range d.Feeds {
			n += len(items)
		}
		drop := n*(len(b)-statusFileMax)/len(b) + 1
		for i := 0; i < drop; i++ {
			if !d.dropOldest() {
				break
			}
		}
		if b, err = json.Marshal(d); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(c.cfg.DataDir, 0o700); err != nil {
		return err
	}
	tmp := c.statusPath() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, c.statusPath())
}

// updateStatus aplica fn ao documento sob trava e grava se fn (ou a limpeza) mudou algo.
func (c *Client) updateStatus(fn func(d *statusDoc) bool) error {
	c.x.statusMu.Lock()
	defer c.x.statusMu.Unlock()
	d := c.loadStatus()
	changed := d.prune(time.Now())
	if fn != nil && fn(d) {
		changed = true
	}
	if !changed {
		return nil
	}
	return c.saveStatus(d)
}

// statusFromEvent converte uma mensagem de status@broadcast. ok=false: ignorar.
// revoke != "" indica a remoção de um item.
func (c *Client) statusFromEvent(evt *events.Message) (sender string, rec statusRec, revoke string, ok bool) {
	p := convertEvent(evt, c)
	m := p.msg
	sender = m.SenderJID
	if evt.Info.IsFromMe {
		sender = c.SelfJID()
	}
	if sender == "" {
		return "", rec, "", false
	}
	if p.kind == actRevoke {
		return sender, rec, p.targetID, true
	}
	if p.kind != actNew {
		return "", rec, "", false
	}
	rec = statusRec{ID: m.ID, TS: m.TS, Text: m.Text, Mime: m.Mime, Meta: m.MediaMeta, Seen: evt.Info.IsFromMe,
		Sender: evt.Info.Sender.ToNonAD().String()}
	switch m.Type {
	case model.TypeText:
		rec.Type = model.TypeText
		x := evt.Message.GetExtendedTextMessage()
		if x != nil && (x.BackgroundArgb != nil || x.Font != nil) {
			rec.Extra = mustJSON(map[string]any{
				"bg":   fmt.Sprintf("#%06x", x.GetBackgroundArgb()&0xFFFFFF),
				"font": int(x.GetFont()),
			})
		}
	case model.TypeImage:
		rec.Type = model.TypeImage
	case model.TypeVideo, model.TypeGIF:
		rec.Type = model.TypeVideo
	case model.TypeVoice, model.TypeAudio:
		rec.Type = model.TypeVoice
	default:
		return "", rec, "", false
	}
	if utf8.RuneCountInString(rec.Text) > statusTextMax {
		rec.Text = string([]rune(rec.Text)[:statusTextMax])
	}
	if len(m.Thumb) <= statusThumbMax {
		rec.Thumb = m.Thumb
	}
	return sender, rec, "", true
}

// addStatusRec insere (ou ignora repetido) o item no documento. true = mudou.
func addStatusRec(d *statusDoc, sender string, rec statusRec, now time.Time) bool {
	if rec.TS < now.Add(-statusTTL).Unix() || rec.ID == "" {
		return false
	}
	items := d.Feeds[sender]
	for _, it := range items {
		if it.ID == rec.ID {
			return false
		}
	}
	items = append(items, rec)
	sort.SliceStable(items, func(a, b int) bool { return items[a].TS < items[b].TS })
	d.Feeds[sender] = items
	return true
}

func removeStatusRec(d *statusDoc, sender, id string) bool {
	items := d.Feeds[sender]
	for i, it := range items {
		if it.ID == id {
			d.Feeds[sender] = append(items[:i:i], items[i+1:]...)
			if len(d.Feeds[sender]) == 0 {
				delete(d.Feeds, sender)
			}
			return true
		}
	}
	return false
}

// onStatusMessage grava uma atualização de status recebida (ao vivo ou do histórico).
func (c *Client) onStatusMessage(evt *events.Message, emit bool) {
	sender, rec, revoke, ok := c.statusFromEvent(evt)
	if !ok {
		return
	}
	changed := false
	err := c.updateStatus(func(d *statusDoc) bool {
		if revoke != "" {
			changed = removeStatusRec(d, sender, revoke)
		} else {
			changed = addStatusRec(d, sender, rec, time.Now())
		}
		return changed
	})
	if err != nil {
		c.log.Warnf("gravando status: %v", err)
		return
	}
	if changed && emit {
		c.emit(model.EvStatus{SenderJID: sender})
	}
}

// importStatusHistory grava os status recentes que vêm no histórico. true = conversa de status.
func (c *Client) importStatusHistory(cli *whatsmeow.Client, conv *waHistorySync.Conversation) bool {
	raw, err := types.ParseJID(conv.GetID())
	if err != nil || raw != types.StatusBroadcastJID {
		return false
	}
	senders := map[string]bool{}
	now := time.Now()
	err = c.updateStatus(func(d *statusDoc) bool {
		changed := false
		for _, hm := range conv.GetMessages() {
			web := hm.GetMessage()
			if web == nil {
				continue
			}
			evt, err := cli.ParseWebMessage(raw, web)
			if err != nil {
				continue
			}
			sender, rec, revoke, ok := c.statusFromEvent(evt)
			if !ok || revoke != "" {
				continue
			}
			if addStatusRec(d, sender, rec, now) {
				changed = true
				senders[sender] = true
			}
		}
		return changed
	})
	conv.Messages = nil
	if err != nil {
		c.log.Warnf("gravando status do histórico: %v", err)
	}
	for s := range senders {
		c.emit(model.EvStatus{SenderJID: s})
	}
	return true
}

// StatusFeeds devolve os status das últimas 24 h (local). Os próprios vêm primeiro; os demais com
// algo não visto antes, depois pelo mais recente.
func (c *Client) StatusFeeds() ([]model.StatusFeed, error) {
	c.x.statusMu.Lock()
	d := c.loadStatus()
	if d.prune(time.Now()) {
		if err := c.saveStatus(d); err != nil {
			c.log.Warnf("gravando status: %v", err)
		}
	}
	c.x.statusMu.Unlock()
	self := c.SelfJID()
	out := make([]model.StatusFeed, 0, len(d.Feeds))
	for sender, items := range d.Feeds {
		f := model.StatusFeed{SenderJID: sender, Name: c.DisplayName(sender)}
		if sender == self {
			f.Name = i18n.T("Meu status")
		}
		for _, it := range items {
			path := it.Path
			if path != "" && !fileExists(path) {
				path = ""
			}
			f.Items = append(f.Items, model.StatusItem{
				ID: it.ID, SenderJID: sender, TS: it.TS, Type: it.Type, Text: it.Text, Thumb: it.Thumb,
				MediaPath: path, Seen: it.Seen, Extra: it.Extra,
			})
		}
		out = append(out, f)
	}
	unseen := func(f *model.StatusFeed) bool {
		for _, it := range f.Items {
			if !it.Seen {
				return true
			}
		}
		return false
	}
	sort.SliceStable(out, func(a, b int) bool {
		fa, fb := &out[a], &out[b]
		if (fa.SenderJID == self) != (fb.SenderJID == self) {
			return fa.SenderJID == self
		}
		if ua, ub := unseen(fa), unseen(fb); ua != ub {
			return ua
		}
		return fa.Items[len(fa.Items)-1].TS > fb.Items[len(fb.Items)-1].TS
	})
	return out, nil
}

// findStatus devolve uma cópia do item (sem trava ao retornar).
func (c *Client) findStatus(sender, id string) (string, statusRec, bool) {
	c.x.statusMu.Lock()
	defer c.x.statusMu.Unlock()
	d := c.loadStatus()
	key := c.normStr(sender)
	for _, k := range []string{key, sender} {
		for _, it := range d.Feeds[k] {
			if it.ID == id {
				return k, it, true
			}
		}
	}
	return "", statusRec{}, false
}

var errStatusNotFound = errors.New("status não encontrado (pode ter expirado)")

// DownloadStatus baixa a mídia do status para o cache e devolve o caminho.
func (c *Client) DownloadStatus(ctx context.Context, senderJID, id string) (string, error) {
	key, it, ok := c.findStatus(senderJID, id)
	if !ok {
		return "", errStatusNotFound
	}
	if it.Path != "" && fileExists(it.Path) {
		if c.media != nil {
			c.media.Touch(it.Path)
		}
		return it.Path, nil
	}
	meta, err := decodeMeta(it.Meta)
	if err != nil {
		return "", errors.New(i18n.T("este status não tem mídia para baixar"))
	}
	cli, err := c.readyWA()
	if err != nil {
		return "", err
	}
	ext := extFor(firstNonEmpty(it.Mime, meta.Mime), "")
	var path string
	if c.media != nil {
		path = c.media.CachePath(statusChatKey, sanitize(key)+"_"+sanitize(id), ext)
	} else {
		path = filepath.Join(c.cfg.DataDir, "media", "status", sanitize(key)+"_"+sanitize(id)+ext)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return "", err
		}
	}
	ctx, cancel := c.ctxOp(ctx, 5*time.Minute)
	defer cancel()
	if err := downloadTo(ctx, cli, meta, path); err != nil {
		return "", ptErr("baixando o status", err)
	}
	if c.media != nil {
		c.media.Touch(path)
	}
	_ = c.updateStatus(func(d *statusDoc) bool {
		for i := range d.Feeds[key] {
			if d.Feeds[key][i].ID == id {
				d.Feeds[key][i].Path = path
				return true
			}
		}
		return false
	})
	c.emit(model.EvStatus{SenderJID: key})
	return path, nil
}

// MarkStatusSeen marca o status como visto aqui e envia o recibo de leitura ao autor (com
// "confirmações de leitura" desligadas no app, nada é enviado, como no celular).
func (c *Client) MarkStatusSeen(ctx context.Context, senderJID, id string) error {
	key, it, ok := c.findStatus(senderJID, id)
	if !ok {
		return errStatusNotFound
	}
	if it.Seen {
		return nil
	}
	_ = c.updateStatus(func(d *statusDoc) bool {
		for i := range d.Feeds[key] {
			if d.Feeds[key][i].ID == id {
				d.Feeds[key][i].Seen = true
				return true
			}
		}
		return false
	})
	c.emit(model.EvStatus{SenderJID: key})
	if key == c.SelfJID() || c.setting(model.SetReadReceipts) == "0" {
		return nil
	}
	cli, err := c.readyWA()
	if err != nil {
		return fmt.Errorf(i18n.T("status marcado como visto, mas o recibo não foi enviado: %w"), err)
	}
	sender, err := types.ParseJID(firstNonEmpty(it.Sender, key))
	if err != nil {
		return err
	}
	ctx, cancel := c.ctxOp(ctx, 30*time.Second)
	defer cancel()
	if err := cli.MarkRead(ctx, []types.MessageID{id}, time.Now(), types.StatusBroadcastJID, sender); err != nil {
		return ptErr("enviando o recibo do status", err)
	}
	return nil
}

// statusAudience confere a quem o status iria (a whatsmeow envia para contatos salvos ou para a
// lista de privacidade). Recusa com erro claro quando o envio não seria confiável.
func (c *Client) statusAudience(ctx context.Context, cli *whatsmeow.Client) error {
	priv, err := cli.GetStatusPrivacy(ctx)
	if err != nil {
		return ptErr("lendo a privacidade do status", err)
	}
	n := 0
	if len(priv) > 0 && priv[0].Type == types.StatusPrivacyTypeWhitelist {
		n = len(priv[0].List)
	} else {
		all, err := cli.Store.Contacts.GetAllContacts(ctx)
		if err != nil {
			return err
		}
		for _, ct := range all {
			if ct.FullName != "" {
				n++
			}
		}
	}
	if n == 0 {
		return errors.New(i18n.T("ninguém receberia este status: a biblioteca só envia para contatos salvos na agenda (ou para a lista escolhida na privacidade do status)"))
	}
	if n > statusMaxAudience {
		return fmt.Errorf(i18n.T("publicar status para %d contatos não é confiável neste aplicativo (limite %d); publique pelo celular"), n, statusMaxAudience)
	}
	return nil
}

// cores de fundo usadas pelo WhatsApp em status de texto
var statusColors = []uint32{0xFF7ACBA5, 0xFF6E257E, 0xFF5696FF, 0xFFC1A03F, 0xFFFF8A8C, 0xFF243640, 0xFF8294CA}

// PostTextStatus publica um status de texto.
func (c *Client) PostTextStatus(ctx context.Context, text string) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return errors.New(i18n.T("o status não pode ficar vazio"))
	}
	if utf8.RuneCountInString(text) > statusMaxTextPost {
		return errors.New(i18n.T("o status de texto pode ter no máximo 700 caracteres"))
	}
	cli, err := c.readyWA()
	if err != nil {
		return err
	}
	ctx, cancel := c.ctxOp(ctx, 90*time.Second)
	defer cancel()
	if err := c.statusAudience(ctx, cli); err != nil {
		return err
	}
	bg := statusColors[time.Now().UnixNano()%int64(len(statusColors))]
	msg := &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
		Text: proto.String(text), BackgroundArgb: proto.Uint32(bg), TextArgb: proto.Uint32(0xFFFFFFFF),
		Font: waE2E.ExtendedTextMessage_SYSTEM.Enum(),
	}}
	id := cli.GenerateMessageID()
	if _, err := cli.SendMessage(ctx, types.StatusBroadcastJID, msg, whatsmeow.SendRequestExtra{ID: id}); err != nil {
		return ptErr("publicando o status", err)
	}
	c.addOwnStatus(statusRec{ID: id, TS: time.Now().Unix(), Type: model.TypeText, Text: text, Seen: true,
		Extra: mustJSON(map[string]any{"bg": fmt.Sprintf("#%06x", bg&0xFFFFFF), "font": 0})})
	return nil
}

func (c *Client) addOwnStatus(rec statusRec) {
	self := c.SelfJID()
	if err := c.updateStatus(func(d *statusDoc) bool { return addStatusRec(d, self, rec, time.Now()) }); err != nil {
		c.log.Warnf("gravando status próprio: %v", err)
	}
	c.emit(model.EvStatus{SenderJID: self})
}

// PostMediaStatus publica foto, vídeo (ou GIF) ou áudio como status.
func (c *Client) PostMediaStatus(ctx context.Context, path string, kind model.MsgType, caption string) error {
	switch kind {
	case model.TypeImage, model.TypeVideo, model.TypeGIF, model.TypeVoice:
	default:
		return fmt.Errorf(i18n.T("tipo de status não suportado: %s (use imagem, vídeo ou voz)"), kind)
	}
	st, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf(i18n.T("arquivo não encontrado: %w"), err)
	}
	if !st.Mode().IsRegular() {
		return errors.New(i18n.T("arquivo inválido"))
	}
	if kind == model.TypeVoice {
		caption = ""
	}
	if utf8.RuneCountInString(caption) > statusMaxTextPost {
		return errors.New(i18n.T("a legenda pode ter no máximo 700 caracteres"))
	}
	cli, err := c.readyWA()
	if err != nil {
		return err
	}
	ctx, cancel := c.ctxOp(ctx, 10*time.Minute)
	defer cancel()
	if err := c.statusAudience(ctx, cli); err != nil {
		return err
	}
	m := &model.Message{ChatJID: statusChatKey, ID: cli.GenerateMessageID(), Type: kind, Text: caption,
		MediaPath: path, FileName: filepath.Base(path), Mime: detectMime(path)}
	src := path
	var cleanup []string
	defer func() {
		for _, f := range cleanup {
			os.Remove(f)
		}
	}()
	if c.media != nil {
		switch kind {
		case model.TypeVoice:
			dst, wf, dur, err := c.media.ToVoiceNote(ctx, src)
			if err != nil {
				return fmt.Errorf(i18n.T("convertendo áudio: %w"), err)
			}
			src, m.Waveform, m.Duration = dst, wf, dur
			cleanup = append(cleanup, dst)
		case model.TypeGIF:
			dst, err := c.media.ToMP4(ctx, src)
			if err != nil {
				return fmt.Errorf(i18n.T("convertendo GIF: %w"), err)
			}
			src = dst
			cleanup = append(cleanup, dst)
		case model.TypeVideo:
			if baseMime(m.Mime) != "video/mp4" {
				dst, err := c.media.ToMP4(ctx, src)
				if err != nil {
					return fmt.Errorf(i18n.T("convertendo vídeo: %w"), err)
				}
				src = dst
				cleanup = append(cleanup, dst)
			}
		}
		if kind != model.TypeVoice {
			if th, err := c.media.Thumbnail(src); err == nil {
				m.Thumb = smallThumb(th)
			}
		}
		if info, err := c.media.Probe(src); err == nil {
			m.Width, m.Height = info.Width, info.Height
			if m.Duration == 0 {
				m.Duration = info.Duration
			}
		}
	}
	switch kind {
	case model.TypeVoice:
		m.Mime = "audio/ogg; codecs=opus"
	case model.TypeGIF, model.TypeVideo:
		if src != path {
			m.Mime = "video/mp4"
		}
	}
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	tmp, err := os.CreateTemp(c.cfg.DataDir, "status-upload-*.enc")
	if err != nil {
		return err
	}
	defer func() { tmp.Close(); os.Remove(tmp.Name()) }()
	up, err := cli.UploadReader(ctx, f, tmp, uploadType(kind))
	if err != nil {
		return ptErr("enviando a mídia do status", err)
	}
	meta := &mediaMeta{
		Kind: metaKind(kind), DirectPath: up.DirectPath, URL: up.URL, MediaKey: up.MediaKey,
		FileSHA256: up.FileSHA256, FileEncSHA256: up.FileEncSHA256, FileLength: up.FileLength,
		Mime: m.Mime, KeyTimestamp: time.Now().Unix(), Sidecar: up.StreamingSidecar,
		GIF: kind == model.TypeGIF, PTT: kind == model.TypeVoice,
	}
	msg := protoFromMeta(meta, m, nil)
	if _, err := cli.SendMessage(ctx, types.StatusBroadcastJID, msg, whatsmeow.SendRequestExtra{ID: m.ID}); err != nil {
		return ptErr("publicando o status", err)
	}
	t := kind
	if t == model.TypeGIF {
		t = model.TypeVideo
	}
	rec := statusRec{ID: m.ID, TS: time.Now().Unix(), Type: t, Text: caption, Mime: m.Mime, Meta: encodeMeta(meta), Seen: true}
	if len(m.Thumb) <= statusThumbMax {
		rec.Thumb = m.Thumb
	}
	if src == path {
		rec.Path = path // arquivo original do usuário (não é apagado na limpeza)
	}
	c.addOwnStatus(rec)
	return nil
}
