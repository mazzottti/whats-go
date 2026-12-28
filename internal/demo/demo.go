// Package demo implementa um model.Backend falso, sem rede, para desenvolver e
// conferir a interface: popula o store com conversas realistas e simula envio,
// confirmações de leitura, respostas automáticas, "digitando" e presença.
package demo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"math/rand"
	"mime"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"whats-go/internal/model"
)

// Options ajusta o comportamento do demo.
type Options struct {
	// State: "" ou "connected" (padrão), "qr", "syncing", "reconnecting".
	State string
	// MediaDir: onde gravar mídias "baixadas" e avatares. Vazio = diretório temporário.
	MediaDir string
	// Live: mensagens recebidas espontaneamente de tempos em tempos.
	Live bool
	// Quiet: sem respostas automáticas nem eventos de presença aleatórios (para capturas e autoteste).
	Quiet bool
}

// Backend é o backend de demonstração.
type Backend struct {
	st       model.Store
	opts     Options
	mediaDir string

	mu      sync.Mutex
	subs    []func(model.Event)
	avatars map[string]string
	names   map[string]string
	r       *rand.Rand
	seq     int
	cancel  context.CancelFunc
	stopped bool

	// ganchos de teste
	fail     map[string]error // próxima chamada da operação devolve este erro
	calls    map[string]int
	inFlight map[string]int
	maxConc  map[string]int

	renew map[string]int // reenvio simulado de figurinhas (stickers.go)

	x  *extrasState // recursos extras (extras.go)
	hs *histState   // histórico sob demanda (history.go)

	upd *Updater // atualizador falso (update.go)
}

// New cria o backend demo com as opções padrão (conectado, com respostas automáticas).
func New(st model.Store) model.Backend {
	return NewWithOptions(st, Options{Live: true})
}

// NewWithOptions cria o backend demo e popula o store se estiver vazio.
func NewWithOptions(st model.Store, o Options) *Backend {
	b := &Backend{
		st:      st,
		opts:    o,
		avatars: map[string]string{},
		names:   map[string]string{selfJID: "Você"},
		fail:    map[string]error{}, calls: map[string]int{}, inFlight: map[string]int{}, maxConc: map[string]int{},
		r: rand.New(rand.NewSource(time.Now().UnixNano())),
	}
	b.mediaDir = o.MediaDir
	if b.mediaDir == "" {
		b.mediaDir, _ = os.MkdirTemp("", "whatsgo-demo-*")
	}
	_ = os.MkdirAll(b.mediaDir, 0o755)
	for _, p := range people {
		b.names[p.jid] = p.name
	}
	for _, g := range groups {
		b.names[g.jid] = g.name
	}
	b.initExtras()
	if cs, err := st.Chats(false); err == nil && len(cs) == 0 {
		s := &seeder{b: b, r: rand.New(rand.NewSource(42))}
		if err := s.run(); err != nil {
			fmt.Fprintln(os.Stderr, "demo: erro ao popular:", err)
		}
	}
	b.seedStickers()
	b.seedTasks()
	b.seedEvents() // events.go
	b.seedPins()   // pins.go
	b.seedLabels()
	return b
}

// --- ganchos de teste (usados pelo autoteste da interface) -------------------

// FailNext faz a próxima chamada de op devolver err. op: send, media, react, edit,
// revoke, delete, star, forward, vote, read, unread, pin, mute, archive, chatdel,
// download, transcribe, avatar, group, contacts. Extras (extras.go): profile, setname,
// setabout, setavatar, contactprofile, block, blocked, checkphone, creategroup, leave,
// groupname, grouptopic, groupavatar, participants, invite, join, groupsettings,
// ephemeral, clear, statusfeeds, statusdl, statusseen, statuspost, privacy, setprivacy,
// pairphone, linkpreview. Figurinhas (stickers.go): stickerfav, stickerfile. Fixar e
// guardar mensagens (pins.go): pinmsg, keep. Etiquetas (labels.go): label.
func (b *Backend) FailNext(op string, err error) {
	b.mu.Lock()
	b.fail[op] = err
	b.mu.Unlock()
}

// Calls devolve quantas vezes op foi chamada e o máximo de chamadas simultâneas.
func (b *Backend) Calls(op string) (n, maxConcurrent int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.calls[op], b.maxConc[op]
}

// Inject emite um evento como se viesse da rede.
func (b *Backend) Inject(ev model.Event) { b.emit(ev) }

// Incoming grava uma mensagem recebida agora e devolve o ID.
func (b *Backend) Incoming(chat, sender, text string) string {
	return b.incoming(chat, sender, text)
}

// enter registra a chamada e devolve o erro injetado (se houver); leave fecha a contagem.
func (b *Backend) enter(op string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.calls[op]++
	b.inFlight[op]++
	if b.inFlight[op] > b.maxConc[op] {
		b.maxConc[op] = b.inFlight[op]
	}
	if err, ok := b.fail[op]; ok {
		delete(b.fail, op)
		return err
	}
	return nil
}

func (b *Backend) leave(op string) {
	b.mu.Lock()
	b.inFlight[op]--
	b.mu.Unlock()
}

// check registra a chamada (sem simultaneidade) e devolve o erro injetado.
func (b *Backend) check(op string) error {
	defer b.leave(op)
	return b.enter(op)
}

func (b *Backend) emit(ev model.Event) {
	b.mu.Lock()
	subs := append([]func(model.Event){}, b.subs...)
	stopped := b.stopped
	b.mu.Unlock()
	if stopped {
		return
	}
	for _, fn := range subs {
		fn(ev)
	}
}

// after executa fn depois de d, a menos que o backend tenha parado.
func (b *Backend) after(d time.Duration, fn func()) {
	time.AfterFunc(d, func() {
		b.mu.Lock()
		stopped := b.stopped
		b.mu.Unlock()
		if !stopped {
			fn()
		}
	})
}

func (b *Backend) Subscribe(fn func(model.Event)) {
	b.mu.Lock()
	b.subs = append(b.subs, fn)
	b.mu.Unlock()
}

func (b *Backend) Start(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	b.cancel = cancel
	go func() {
		b.emit(model.EvConn{State: model.ConnConnecting})
		time.Sleep(150 * time.Millisecond)
		switch b.opts.State {
		case "qr":
			for i := 0; ctx.Err() == nil; i++ {
				b.emit(model.EvConn{State: model.ConnQR, QR: fmt.Sprintf("2@DEMO%08d,Zm9vYmFyYmF6cXV4,UXVlIHRhbCBvIFdoYXRzLU1henoh,%d", b.r.Intn(1e8), i)})
				select {
				case <-ctx.Done():
				case <-time.After(20 * time.Second):
				}
			}
		case "syncing":
			b.emit(model.EvConn{State: model.ConnSyncing})
		case "reconnecting":
			b.emit(model.EvConn{State: model.ConnConnected})
			time.Sleep(300 * time.Millisecond)
			b.emit(model.EvConn{State: model.ConnDisconnected, Err: "sem conexão com a internet"})
		default:
			b.emit(model.EvConn{State: model.ConnConnected})
			if b.opts.Live && !b.opts.Quiet {
				go b.liveLoop(ctx)
			}
		}
	}()
	return nil
}

func (b *Backend) Stop() {
	b.mu.Lock()
	b.stopped = true
	b.mu.Unlock()
	if b.cancel != nil {
		b.cancel()
	}
}

func (b *Backend) Logout() error {
	b.emit(model.EvConn{State: model.ConnLoggedOut})
	return nil
}

func (b *Backend) SelfJID() string { return selfJID }

func (b *Backend) DisplayName(jid string) string {
	b.mu.Lock()
	n, ok := b.names[jid]
	b.mu.Unlock()
	if ok {
		return n
	}
	if i := strings.IndexByte(jid, '@'); i > 0 {
		return "+" + jid[:i]
	}
	return jid
}

// --- envio ---------------------------------------------------------------

func (b *Backend) newID() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.seq++
	return fmt.Sprintf("3EB0LIVE%06X%04X", time.Now().UnixNano()&0xFFFFFF, b.seq)
}

func (b *Backend) mine(chat string, t model.MsgType, text string, o model.SendOpts) *model.Message {
	m := &model.Message{
		ChatJID: chat, ID: b.newID(), SenderJID: selfJID, SenderName: "Você", FromMe: true,
		TS: time.Now().Unix(), Type: t, Text: text, Status: model.StatusPending, Mentions: o.Mentions,
	}
	if o.QuotedID != "" {
		from := chat
		if o.QuotedChat != "" {
			from = o.QuotedChat
		}
		if q, _ := b.st.Message(from, o.QuotedID); q != nil {
			m.QuotedID, m.QuotedSender, m.QuotedPreview = q.ID, q.SenderJID, previewOf(q)
		}
	}
	return m
}

// deliver grava a mensagem e simula pendente → enviado → entregue → lido.
func (b *Backend) deliver(m *model.Message) error {
	if _, err := b.st.PutMessage(m, true, false); err != nil {
		return err
	}
	b.emit(model.EvMessageNew{ChatJID: m.ChatJID, ID: m.ID})
	b.emit(model.EvChat{JID: m.ChatJID})
	chat, id := m.ChatJID, m.ID
	step := func(st model.Status) func() {
		return func() {
			if ch, _ := b.st.SetStatus(chat, id, st); ch {
				b.emit(model.EvMessageChanged{ChatJID: chat, ID: id})
				b.emit(model.EvChat{JID: chat})
			}
		}
	}
	b.after(500*time.Millisecond, step(model.StatusSent))
	b.after(1300*time.Millisecond, step(model.StatusDelivered))
	if !b.opts.Quiet {
		b.after(3500*time.Millisecond, step(model.StatusRead))
		if !strings.HasSuffix(chat, "@g.us") && b.r.Intn(100) < 60 {
			b.autoReply(chat)
		}
	}
	return nil
}

func (b *Backend) autoReply(chat string) {
	b.after(2*time.Second, func() {
		b.emit(model.EvTyping{ChatJID: chat, SenderJID: chat, Typing: true})
	})
	b.after(5*time.Second, func() {
		b.emit(model.EvTyping{ChatJID: chat, SenderJID: chat, Typing: false})
		b.incoming(chat, chat, replies[b.r.Intn(len(replies))])
	})
}

// incoming grava uma mensagem recebida "ao vivo".
func (b *Backend) incoming(chat, sender, text string) string {
	m := &model.Message{
		ChatJID: chat, ID: b.newID(), SenderJID: sender, SenderName: b.DisplayName(sender),
		TS: time.Now().Unix(), Type: model.TypeText, Text: text,
	}
	ins, err := b.st.PutMessage(m, true, true)
	if err != nil || !ins {
		return ""
	}
	notify := true
	if c, _ := b.st.Chat(chat); c != nil && (c.MutedUntil == -1 || c.MutedUntil > time.Now().Unix()) {
		notify = false
	}
	b.emit(model.EvMessageNew{ChatJID: chat, ID: m.ID, Notify: notify})
	b.emit(model.EvChat{JID: chat})
	return m.ID
}

func (b *Backend) liveLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Duration(40+b.r.Intn(50)) * time.Second):
		}
		cs, err := b.st.Chats(false)
		if err != nil || len(cs) == 0 {
			continue
		}
		c := cs[b.r.Intn(min(8, len(cs)))]
		sender := c.JID
		if c.IsGroup {
			for _, g := range groups {
				if g.jid == c.JID {
					sender = people[g.members[b.r.Intn(len(g.members))]].jid
				}
			}
		}
		b.emit(model.EvTyping{ChatJID: c.JID, SenderJID: sender, Typing: true})
		time.Sleep(2 * time.Second)
		b.emit(model.EvTyping{ChatJID: c.JID, SenderJID: sender, Typing: false})
		b.incoming(c.JID, sender, phrases[b.r.Intn(len(phrases))])
	}
}

func (b *Backend) SendText(chatJID, text string, o model.SendOpts) error {
	if err := b.check("send"); err != nil {
		return err
	}
	return b.deliver(b.mine(chatJID, model.TypeText, text, o))
}

func (b *Backend) SendMedia(chatJID, path string, kind model.MsgType, caption string, o model.SendOpts) error {
	if err := b.check("media"); err != nil {
		return err
	}
	fi, err := os.Stat(path)
	if err != nil {
		return err
	}
	m := b.mine(chatJID, kind, caption, o)
	m.MediaPath = path
	m.FileSize = fi.Size()
	m.FileName = filepath.Base(path)
	m.Mime = mime.TypeByExtension(strings.ToLower(filepath.Ext(path)))
	switch kind {
	case model.TypeImage, model.TypeSticker:
		if f, err := os.Open(path); err == nil {
			if img, _, err := image.Decode(f); err == nil {
				m.Thumb, m.Width, m.Height = thumbFromImage(img)
			}
			f.Close()
		}
		if kind == model.TypeSticker {
			m.Text = ""
		}
	case model.TypeVideo, model.TypeGIF:
		m.Width, m.Height, m.Duration = 1280, 720, 10
		m.Thumb = sceneThumb(1280, 720, fi.Size())
	case model.TypeVoice, model.TypeAudio:
		// WAV 16 kHz mono 16 bits (gravador demo) → duração pelo tamanho.
		m.Duration = int(max(1, (fi.Size()-44)/32000))
		m.Waveform = waveform(fi.Size())
		m.Text = ""
	}
	if o.ViewOnce {
		if kind != model.TypeImage && kind != model.TypeVideo {
			return errors.New("visualização única só vale para foto ou vídeo")
		}
		// como no envio real: nada da mídia fica guardado
		m.ViewOnce, m.MediaPath, m.Thumb, m.MediaMeta = true, "", nil, nil
	}
	return b.deliver(m)
}

func (b *Backend) SendLocation(chatJID string, lat, lng float64, name string, o model.SendOpts) error {
	m := b.mine(chatJID, model.TypeLocation, "", o)
	m.Extra = extraJSON(map[string]any{"lat": lat, "lng": lng, "name": name})
	m.Thumb = encJPEG(mapImage(96, 96, int64(lat*1000)), 60)
	return b.deliver(m)
}

func (b *Backend) SendContact(chatJID string, c model.Contact, o model.SendOpts) error {
	m := b.mine(chatJID, model.TypeContact, "", o)
	vc := fmt.Sprintf("BEGIN:VCARD\nVERSION:3.0\nFN:%s\nTEL;type=CELL:%s\nEND:VCARD", c.Name, c.Phone)
	m.Extra = extraJSON(map[string]any{"contacts": []map[string]string{{"name": c.Name, "vcard": vc}}})
	return b.deliver(m)
}

func (b *Backend) SendPoll(chatJID, question string, options []string, maxSelect int) error {
	m := b.mine(chatJID, model.TypePoll, question, model.SendOpts{})
	var opts []map[string]any
	for _, o := range options {
		opts = append(opts, map[string]any{"name": o, "voters": []string{}})
	}
	m.Extra = extraJSON(map[string]any{"max": maxSelect, "options": opts})
	return b.deliver(m)
}

type pollExtra struct {
	Options []struct {
		Name   string   `json:"name"`
		Voters []string `json:"voters"`
	} `json:"options"`
	Max int `json:"max"`
}

func (b *Backend) VotePoll(chatJID, msgID string, options []string) error {
	if err := b.check("vote"); err != nil {
		return err
	}
	m, err := b.st.Message(chatJID, msgID)
	if err != nil || m == nil {
		return errors.New("enquete não encontrada")
	}
	var p pollExtra
	if err := json.Unmarshal([]byte(m.Extra), &p); err != nil {
		return err
	}
	chosen := map[string]bool{}
	for _, o := range options {
		chosen[o] = true
	}
	for i := range p.Options {
		v := p.Options[i].Voters[:0:0]
		for _, j := range p.Options[i].Voters {
			if j != selfJID {
				v = append(v, j)
			}
		}
		if chosen[p.Options[i].Name] {
			v = append(v, selfJID)
		}
		p.Options[i].Voters = v
	}
	m.Extra = extraJSON(p)
	if err := b.st.UpdateMessage(m); err != nil {
		return err
	}
	b.emit(model.EvMessageChanged{ChatJID: chatJID, ID: msgID})
	return nil
}

func (b *Backend) SendReaction(chatJID, msgID, emoji string) error {
	if err := b.check("react"); err != nil {
		return err
	}
	if err := b.st.SetReaction(chatJID, msgID, selfJID, emoji); err != nil {
		return err
	}
	b.emit(model.EvMessageChanged{ChatJID: chatJID, ID: msgID})
	return nil
}

func (b *Backend) EditMessage(chatJID, msgID, newText string) error {
	if err := b.check("edit"); err != nil {
		return err
	}
	m, err := b.st.Message(chatJID, msgID)
	if err != nil || m == nil {
		return errors.New("mensagem não encontrada")
	}
	m.Text, m.Edited = newText, true
	if err := b.st.UpdateMessage(m); err != nil {
		return err
	}
	_ = b.st.RecalcChat(chatJID)
	b.emit(model.EvMessageChanged{ChatJID: chatJID, ID: msgID})
	b.emit(model.EvChat{JID: chatJID})
	return nil
}

func (b *Backend) RevokeMessage(chatJID, msgID string) error {
	if err := b.check("revoke"); err != nil {
		return err
	}
	m, err := b.st.Message(chatJID, msgID)
	if err != nil || m == nil {
		return errors.New("mensagem não encontrada")
	}
	m.Type, m.Text, m.Thumb, m.Reactions, m.Extra = model.TypeRevoked, "", nil, nil, ""
	if err := b.st.UpdateMessage(m); err != nil {
		return err
	}
	_ = b.st.RecalcChat(chatJID)
	b.emit(model.EvMessageChanged{ChatJID: chatJID, ID: msgID})
	b.emit(model.EvChat{JID: chatJID})
	return nil
}

func (b *Backend) DeleteForMe(chatJID, msgID string) error {
	if err := b.check("delete"); err != nil {
		return err
	}
	if err := b.st.DeleteMessage(chatJID, msgID); err != nil {
		return err
	}
	_ = b.st.RecalcChat(chatJID)
	b.emit(model.EvMessageChanged{ChatJID: chatJID, ID: msgID, Deleted: true})
	b.emit(model.EvChat{JID: chatJID})
	return nil
}

func (b *Backend) StarMessage(chatJID, msgID string, starred bool) error {
	if err := b.check("star"); err != nil {
		return err
	}
	if err := b.st.SetStarred(chatJID, msgID, starred); err != nil {
		return err
	}
	b.emit(model.EvMessageChanged{ChatJID: chatJID, ID: msgID})
	return nil
}

func (b *Backend) ForwardMessage(fromChatJID, msgID, toChatJID string) error {
	if err := b.check("forward"); err != nil {
		return err
	}
	m, err := b.st.Message(fromChatJID, msgID)
	if err != nil || m == nil {
		return errors.New("mensagem não encontrada")
	}
	n := *m
	n.Seq = 0
	n.ChatJID, n.ID = toChatJID, b.newID()
	n.SenderJID, n.SenderName, n.FromMe = selfJID, "Você", true
	n.TS, n.Status = time.Now().Unix(), model.StatusPending
	n.Forwarded, n.Starred, n.Reactions = true, false, nil
	n.QuotedID, n.QuotedSender, n.QuotedPreview = "", "", ""
	if n.Type == model.TypeEvent { // segue como texto, sem as respostas
		n.Type, n.Text, n.Extra = model.TypeText, model.EventText(m), ""
	}
	return b.deliver(&n)
}

// --- conversas -----------------------------------------------------------

func (b *Backend) MarkRead(chatJID string) error {
	if err := b.check("read"); err != nil {
		return err
	}
	if err := b.st.SetUnread(chatJID, 0); err != nil {
		return err
	}
	b.emit(model.EvChat{JID: chatJID})
	return nil
}

func (b *Backend) MarkUnread(chatJID string) error {
	if err := b.check("unread"); err != nil {
		return err
	}
	if err := b.st.SetUnread(chatJID, -1); err != nil {
		return err
	}
	b.emit(model.EvChat{JID: chatJID})
	return nil
}

func (b *Backend) SetTyping(chatJID string, typing, audio bool) {}

func (b *Backend) SubscribePresence(jid string) {
	if strings.HasSuffix(jid, "@g.us") {
		return
	}
	sum := 0
	for _, c := range jid {
		sum += int(c)
	}
	online := sum%3 == 0
	ev := model.EvPresence{JID: jid, Online: online}
	if !online {
		ev.LastSeen = time.Now().Add(-time.Duration(len(jid)*7) * time.Minute).Unix()
	}
	go b.emit(ev)
}

func (b *Backend) flags(jid string, pinned *bool, muted *int64, archived *bool) error {
	op := "pin"
	switch {
	case muted != nil:
		op = "mute"
	case archived != nil:
		op = "archive"
	}
	if err := b.check(op); err != nil {
		return err
	}
	if err := b.st.SetChatFlags(jid, pinned, muted, archived); err != nil {
		return err
	}
	b.emit(model.EvChat{JID: jid})
	return nil
}

func (b *Backend) PinChat(jid string, pinned bool) error { return b.flags(jid, &pinned, nil, nil) }
func (b *Backend) MuteChat(jid string, until int64) error {
	return b.flags(jid, nil, &until, nil)
}
func (b *Backend) ArchiveChat(jid string, archived bool) error {
	return b.flags(jid, nil, nil, &archived)
}

func (b *Backend) DeleteChat(jid string) error {
	if err := b.check("chatdel"); err != nil {
		return err
	}
	if err := b.st.DeleteChat(jid); err != nil {
		return err
	}
	b.emit(model.EvChat{JID: jid, Deleted: true})
	return nil
}

// --- mídia ----------------------------------------------------------------

func (b *Backend) DownloadMedia(ctx context.Context, chatJID, msgID string) (string, error) {
	if err := b.enter("download"); err != nil {
		b.leave("download")
		return "", err
	}
	defer b.leave("download")
	m, err := b.st.Message(chatJID, msgID)
	if err != nil || m == nil {
		return "", errors.New("mensagem não encontrada")
	}
	if m.ViewOnceOpened() && !m.FromMe {
		return "", errViewOnceOpened
	}
	if m.MediaPath != "" {
		if _, err := os.Stat(m.MediaPath); err == nil {
			return m.MediaPath, nil
		}
	}
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-time.After(700 * time.Millisecond):
	}
	seed := int64(len(msgID)) * int64(msgID[len(msgID)-1])
	var data []byte
	ext := ".bin"
	switch m.Type {
	case model.TypeImage:
		w, h := m.Width, m.Height
		if w <= 0 || h <= 0 {
			w, h = 1280, 960
		}
		for w > 1600 || h > 1600 {
			w, h = w/2, h/2
		}
		data, ext = encJPEG(scene(w, h, seed, 0), 85), ".jpg"
	case model.TypeVideo, model.TypeGIF:
		data, ext = animatedGIF(320, 180, seed, 12), ".gif"
	case model.TypeVoice, model.TypeAudio:
		data, ext = wavTone(min(max(m.Duration, 2), 20), seed), ".wav"
	case model.TypeSticker:
		data, ext = stickerData(m, seed)
	case model.TypeDocument:
		ext = filepath.Ext(m.FileName)
		if ext == ".pdf" {
			data = minimalPDF(strings.TrimSuffix(m.FileName, ext))
		} else {
			data = []byte("Arquivo de demonstração: " + m.FileName + "\n")
		}
	default:
		return "", errors.New("mensagem sem mídia")
	}
	dir := filepath.Join(b.mediaDir, "media")
	_ = os.MkdirAll(dir, 0o755)
	name := msgID + ext
	if m.Type == model.TypeDocument && m.FileName != "" {
		name = msgID + "_" + m.FileName
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return "", err
	}
	_ = b.st.SetMediaPath(chatJID, msgID, path)
	b.emit(model.EvMessageChanged{ChatJID: chatJID, ID: msgID})
	return path, nil
}

func (b *Backend) Transcribe(ctx context.Context, chatJID, msgID string) (string, error) {
	// enter/leave: conta as transcrições simultâneas (a transcrição automática faz uma por vez)
	err := b.enter("transcribe")
	defer b.leave("transcribe")
	if err != nil {
		return "", err
	}
	m, err := b.st.Message(chatJID, msgID)
	if err != nil || m == nil {
		return "", errors.New("mensagem não encontrada")
	}
	if m.Transcript != "" {
		return m.Transcript, nil
	}
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-time.After(1500 * time.Millisecond):
	}
	t := transcripts[int(m.Seq)%len(transcripts)]
	if err := b.st.SetTranscript(chatJID, msgID, t); err != nil {
		return "", err
	}
	b.emit(model.EvMessageChanged{ChatJID: chatJID, ID: msgID})
	return t, nil
}

func (b *Backend) Avatar(ctx context.Context, jid string) (string, error) {
	if err := b.enter("avatar"); err != nil {
		b.leave("avatar")
		return "", err
	}
	defer b.leave("avatar")
	// simula a latência de rede (o autoteste mede a simultaneidade)
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-time.After(120 * time.Millisecond):
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.avatars[jid], nil
}

// hiddenJID é um participante marcado pelo identificador oculto (LID), cujo nome o app só
// descobre ao consultar o grupo.
const (
	hiddenJID  = "99887766554433@lid"
	hiddenName = "Tiago Nunes"
)

func (b *Backend) GroupInfo(ctx context.Context, jid string) (*model.GroupInfo, error) {
	if err := b.check("group"); err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	g := b.x.groups[jid]
	if g == nil {
		return nil, errors.New("grupo não encontrado")
	}
	b.names[hiddenJID] = hiddenName // como no servidor: os participantes revelam o dono do identificador
	return &model.GroupInfo{JID: jid, Name: g.name, Topic: g.topic,
		Participants: append([]model.Participant(nil), g.members...)}, nil
}

func (b *Backend) Contacts() ([]model.Contact, error) {
	if err := b.check("contacts"); err != nil {
		return nil, err
	}
	out := make([]model.Contact, 0, len(people))
	for _, p := range people {
		out = append(out, model.Contact{JID: p.jid, Name: p.name, Phone: p.phone})
	}
	return out, nil
}

var _ model.Backend = (*Backend)(nil)
