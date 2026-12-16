package ui

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/diamondburned/gotk4/pkg/cairo"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

// Status (stories): lista de feeds, visualizador com avanço automático e publicação.

// statusList é o painel (coluna esquerda) com os feeds (meu status primeiro; não vistos com
// anel destacado). O visualizador e os editores continuam em janelas próprias.
type statusList struct {
	panel  *sidePanel
	box    *gtk.Box
	feeds  []model.StatusFeed
	closed bool
}

func (a *App) showStatus() {
	if a.ex() == nil {
		return
	}
	if l := a.dlg.status; l != nil && !l.closed {
		l.panel.raise()
		l.reload(a)
		return
	}
	l := &statusList{}
	l.panel = a.openPanel("status", i18n.T("Status"), false)
	body := l.panel.body
	head := hbox(8, "status-actions")
	t := gtk.NewButton()
	t.AddCSSClass("secondary")
	tr := hbox(8)
	tr.Append(icon("document-edit-symbolic", 16))
	tr.Append(label(i18n.T("Texto")))
	t.SetChild(tr)
	t.ConnectClicked(func() { a.showTextStatus() })
	m := gtk.NewButton()
	m.AddCSSClass("secondary")
	mr := hbox(8)
	mr.Append(icon("camera-photo-symbolic", 16))
	mr.Append(label(i18n.T("Foto ou vídeo")))
	m.SetChild(mr)
	m.ConnectClicked(func() { a.pickStatusMedia() })
	head.Append(label(i18n.T("Publicar:"), "dim"))
	head.Append(t)
	head.Append(m)
	body.Append(head)
	sc := gtk.NewScrolledWindow()
	sc.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	sc.SetVExpand(true)
	l.box = vbox(0, "status-list")
	sc.SetChild(l.box)
	body.Append(sc)
	l.panel.onClose(func() {
		l.closed = true
		if a.dlg.status == l {
			a.dlg.status = nil
		}
	})
	a.dlg.status = l
	l.reload(a)
}

// statusChanged (EvStatus) recarrega a lista aberta, com debounce.
func (a *App) statusChanged() {
	if a.statusT != 0 {
		return
	}
	a.statusT = coreglib.TimeoutAdd(200, func() {
		a.statusT = 0
		if l := a.dlg.status; l != nil && !l.closed {
			l.reload(a)
		}
	})
}

func feedUnseen(f *model.StatusFeed) bool {
	for _, it := range f.Items {
		if !it.Seen {
			return true
		}
	}
	return false
}

// relTime: "hoje às 14:32", "ontem às 09:10".
func relTime(ts int64) string {
	t := time.Unix(ts, 0).Format("15:04")
	if daysAgo(ts) <= 0 {
		return fmt.Sprintf(i18n.T("hoje às %s"), t)
	}
	return fmt.Sprintf(i18n.T("ontem às %s"), t)
}

func (l *statusList) reload(a *App) {
	fs, err := a.ex().StatusFeeds()
	removeAll(l.box)
	if err != nil {
		l.box.Append(wrapped(fmt.Sprintf(i18n.T("Não foi possível ler os status: %s"), friendlyErr(err)), "side-empty"))
		return
	}
	l.feeds = fs
	self := a.be.SelfJID()
	var mine *model.StatusFeed
	var unseen, seen []int
	for i := range fs {
		switch {
		case fs[i].SenderJID == self:
			mine = &fs[i]
		case feedUnseen(&fs[i]):
			unseen = append(unseen, i)
		default:
			seen = append(seen, i)
		}
	}
	// meu status
	myRow := hbox(14, "status-row")
	ring := vbox(0, "status-ring")
	if mine == nil {
		ring.AddCSSClass("none")
	} else {
		ring.AddCSSClass("seen")
	}
	av := newAvatar(46)
	av.set(a, self, i18n.T("Você"), "")
	ring.Append(av.box)
	myRow.Append(ring)
	col := vbox(2)
	col.SetVAlign(gtk.AlignCenter)
	col.SetHExpand(true)
	col.Append(label(i18n.T("Meu status"), "chat-name"))
	if mine != nil {
		n := len(mine.Items)
		col.Append(label(fmt.Sprintf(i18n.N(n, "%d atualização · %s", "%d atualizações · %s"), n, relTime(mine.Items[n-1].TS)), "chat-preview"))
		idx := 0
		for i := range fs {
			if fs[i].SenderJID == self {
				idx = i
			}
		}
		clickable(myRow, func() { a.openStatusViewer(l.feeds, idx, 0) })
	} else {
		col.Append(label(i18n.T("Toque em Texto ou Foto ou vídeo para publicar"), "chat-preview"))
	}
	myRow.Append(col)
	l.box.Append(myRow)

	section := func(title string, idxs []int, dim bool) {
		if len(idxs) == 0 {
			return
		}
		l.box.Append(label(title, "search-section"))
		for _, i := range idxs {
			f := &fs[i]
			row := hbox(14, "status-row")
			if dim {
				row.AddCSSClass("status-seen")
			}
			ring := vbox(0, "status-ring")
			if dim {
				ring.AddCSSClass("seen")
			}
			av := newAvatar(46)
			path := ""
			if ch, _ := a.st.Chat(f.SenderJID); ch != nil {
				path = existingPath(ch.AvatarPath)
			}
			name := orStr(f.Name, a.senderName(f.SenderJID, ""))
			av.set(a, f.SenderJID, name, path)
			ring.Append(av.box)
			row.Append(ring)
			col := vbox(2)
			col.SetVAlign(gtk.AlignCenter)
			col.SetHExpand(true)
			col.Append(ellipsized(name, "chat-name"))
			col.Append(label(relTime(f.Items[len(f.Items)-1].TS), "chat-preview"))
			row.Append(col)
			fi := i
			start := 0
			if !dim { // começa no primeiro não visto
				for k, it := range f.Items {
					if !it.Seen {
						start = k
						break
					}
				}
			}
			clickable(row, func() { a.openStatusViewer(l.feeds, fi, start) })
			l.box.Append(row)
		}
	}
	section(i18n.T("Recentes"), unseen, false)
	section(i18n.T("Vistos"), seen, true)
	if len(unseen)+len(seen) == 0 {
		e := wrapped(i18n.T("Nenhuma atualização de status dos seus contatos nas últimas 24 horas."), "side-empty")
		e.SetJustify(gtk.JustifyCenter)
		e.SetXAlign(0.5)
		l.box.Append(e)
	}
}

// --- visualizador ------------------------------------------------------------------

type statusViewer struct {
	a     *App
	win   *gtk.Window
	feeds []model.StatusFeed
	fi    int // feed atual
	ii    int // item atual

	segs       *gtk.Box
	bars       []*gtk.ProgressBar
	av         *avatar
	name, when *gtk.Label
	stage      *gtk.Stack
	pic        *gtk.Picture
	vid        *gtk.Video
	bgArea     *gtk.DrawingArea
	text       *gtk.Label
	msg        *gtk.Label
	spin       *gtk.Spinner
	caption    *gtk.Label
	reply      *gtk.Button
	pauseIcon  *gtk.Image

	tick      coreglib.SourceHandle
	elapsed   float64 // segundos no item atual
	dur       float64
	durKnown  bool
	paused    bool // espaço
	holding   bool // botão segurado
	loading   bool
	pressAt   time.Time
	pressX    float64
	seq       int
	closed    bool
	bg        [3]float64
	tex       *gdk.Texture
	stopAudio func()
	shown     int // itens exibidos (autoteste)
}

const (
	statusStill = 5.0  // texto/imagem: segundos
	statusMaxV  = 30.0 // vídeo/voz: teto
	statusTick  = 50   // ms
)

func (a *App) openStatusViewer(feeds []model.StatusFeed, fi, ii int) {
	if fi < 0 || fi >= len(feeds) || len(feeds[fi].Items) == 0 {
		return
	}
	if v := a.dlg.statusView; v != nil && !v.closed {
		v.close()
	}
	v := &statusViewer{a: a, feeds: feeds, fi: fi, ii: min(max(ii, 0), len(feeds[fi].Items)-1)}
	a.dlg.statusView = v
	v.build()
	v.win.Present()
	v.showItem()
	v.tick = coreglib.TimeoutAdd(statusTick, func() bool {
		v.onTick()
		return true
	})
}

func (v *statusViewer) build() {
	a := v.a
	win := gtk.NewWindow()
	v.win = win
	win.SetTransientFor(&a.win.Window)
	win.SetDestroyWithParent(true)
	win.SetModal(true)
	win.SetDefaultSize(560, 820)
	win.SetTitle(i18n.T("Status") + " — " + model.AppName)
	win.AddCSSClass("viewer")
	win.AddCSSClass("status-viewer")
	box := vbox(0, "viewer")
	v.segs = hbox(4, "status-segs")
	box.Append(v.segs)
	head := hbox(10, "status-head")
	v.av = newAvatar(40)
	head.Append(v.av.box)
	col := vbox(1)
	col.SetHExpand(true)
	col.SetVAlign(gtk.AlignCenter)
	v.name = ellipsized("", "bold")
	v.when = label("", "dim")
	col.Append(v.name)
	col.Append(v.when)
	head.Append(col)
	v.pauseIcon = icon("media-playback-pause-symbolic", 18, "dim")
	v.pauseIcon.SetVisible(false)
	head.Append(v.pauseIcon)
	head.Append(iconButton("window-close-symbolic", i18n.T("Fechar (Esc)"), v.close))
	box.Append(head)

	mid := hbox(0)
	mid.SetVExpand(true)
	prev := iconButton("go-previous-symbolic", i18n.T("Anterior (←)"), func() { v.step(-1) })
	next := iconButton("go-next-symbolic", i18n.T("Próximo (→)"), func() { v.step(1) })
	for _, b := range []*gtk.Button{prev, next} {
		b.AddCSSClass("viewer-nav")
		b.SetVAlign(gtk.AlignCenter)
		b.SetMarginStart(6)
		b.SetMarginEnd(6)
	}
	v.stage = gtk.NewStack()
	v.stage.SetHExpand(true)
	v.stage.SetVExpand(true)
	v.pic = gtk.NewPicture()
	v.pic.SetContentFit(gtk.ContentFitContain)
	v.pic.SetCanShrink(true)
	v.stage.AddNamed(v.pic, "pic")
	v.vid = gtk.NewVideo()
	v.vid.SetAutoplay(true)
	v.stage.AddNamed(v.vid, "vid")
	tov := gtk.NewOverlay()
	v.bgArea = gtk.NewDrawingArea()
	v.bgArea.SetDrawFunc(func(_ *gtk.DrawingArea, cr *cairo.Context, w, h int) {
		cr.SetSourceRGB(v.bg[0], v.bg[1], v.bg[2])
		cr.Paint()
	})
	tov.SetChild(v.bgArea)
	v.text = wrapped("", "status-text")
	v.text.SetJustify(gtk.JustifyCenter)
	v.text.SetXAlign(0.5)
	v.text.SetHAlign(gtk.AlignCenter)
	v.text.SetVAlign(gtk.AlignCenter)
	v.text.SetMaxWidthChars(26)
	v.text.SetMarginStart(28)
	v.text.SetMarginEnd(28)
	tov.AddOverlay(v.text)
	v.stage.AddNamed(tov, "text")
	wait := vbox(10)
	wait.SetVAlign(gtk.AlignCenter)
	wait.SetHAlign(gtk.AlignCenter)
	v.spin = gtk.NewSpinner()
	v.spin.SetSizeRequest(32, 32)
	v.msg = wrapped("", "dim")
	v.msg.SetJustify(gtk.JustifyCenter)
	wait.Append(v.spin)
	wait.Append(v.msg)
	v.stage.AddNamed(wait, "wait")
	// clique: terço esquerdo volta, resto avança; segurar pausa
	g := gtk.NewGestureClick()
	g.SetButton(1)
	g.ConnectPressed(func(n int, x, y float64) {
		v.holding, v.pressAt, v.pressX = true, time.Now(), x
		v.syncPause()
	})
	g.ConnectReleased(func(n int, x, y float64) {
		v.holding = false
		short := time.Since(v.pressAt) < 300*time.Millisecond
		v.syncPause()
		if short {
			if w := v.stage.Width(); w > 0 && v.pressX < float64(w)/3 {
				v.step(-1)
			} else {
				v.step(1)
			}
		}
	})
	v.stage.AddController(g)
	mid.Append(prev)
	mid.Append(v.stage)
	mid.Append(next)
	box.Append(mid)

	foot := vbox(8, "status-foot")
	v.caption = wrapped("", "info-value")
	v.caption.SetJustify(gtk.JustifyCenter)
	v.caption.SetXAlign(0.5)
	foot.Append(v.caption)
	v.reply = gtk.NewButton()
	v.reply.AddCSSClass("secondary")
	v.reply.SetHAlign(gtk.AlignCenter)
	rr := hbox(8)
	rr.Append(icon("mail-reply-sender-symbolic", 16))
	rr.Append(label(i18n.T("Responder")))
	v.reply.SetChild(rr)
	v.reply.ConnectClicked(v.replyTo)
	foot.Append(v.reply)
	box.Append(foot)
	win.SetChild(box)

	kc := gtk.NewEventControllerKey()
	kc.ConnectKeyPressed(func(keyval, keycode uint, state gdk.ModifierType) bool { return v.key(keyval) })
	win.AddController(kc)
	a.onWindowClosed(win, v.finish)
	win.ConnectCloseRequest(func() bool {
		a.runCloseHook(win)
		return false
	})
}

func (v *statusViewer) key(keyval uint) bool {
	switch keyval {
	case gdk.KEY_Escape:
		v.close()
	case gdk.KEY_Left:
		v.step(-1)
	case gdk.KEY_Right:
		v.step(1)
	case gdk.KEY_space:
		v.paused = !v.paused
		v.syncPause()
	default:
		return false
	}
	return true
}

func (v *statusViewer) cur() (*model.StatusFeed, *model.StatusItem) {
	f := &v.feeds[v.fi]
	return f, &f.Items[v.ii]
}

// syncPause aplica a pausa (espaço ou botão segurado) ao vídeo.
func (v *statusViewer) syncPause() {
	p := v.paused || v.holding
	v.pauseIcon.SetVisible(p)
	if s := v.vid.MediaStream(); s != nil && v.stage.VisibleChildName() == "vid" {
		if p {
			gtk.BaseMediaStream(s).Pause()
		} else {
			gtk.BaseMediaStream(s).Play()
		}
	}
}

// step: -1 anterior, +1 próximo (atravessa feeds; depois do último, fecha).
func (v *statusViewer) step(d int) {
	if v.closed {
		return
	}
	if d > 0 {
		if v.ii+1 < len(v.feeds[v.fi].Items) {
			v.ii++
		} else if v.fi+1 < len(v.feeds) {
			v.fi, v.ii = v.fi+1, 0
		} else {
			v.close()
			return
		}
	} else {
		if v.ii > 0 {
			v.ii--
		} else if v.fi > 0 {
			v.fi--
			v.ii = len(v.feeds[v.fi].Items) - 1
		} else {
			v.elapsed = 0
			return
		}
	}
	v.showItem()
}

func (v *statusViewer) onTick() {
	if v.closed || v.loading || v.paused || v.holding {
		return
	}
	if v.stage.VisibleChildName() == "vid" {
		if s := v.vid.MediaStream(); s != nil {
			ms := gtk.BaseMediaStream(s)
			if !v.durKnown && ms.IsPrepared() && ms.Duration() > 0 {
				v.dur, v.durKnown = min(float64(ms.Duration())/1e6, statusMaxV), true
			}
			if ms.Ended() {
				v.step(1)
				return
			}
		}
	}
	v.elapsed += float64(statusTick) / 1000
	if v.ii < len(v.bars) {
		v.bars[v.ii].SetFraction(min(v.elapsed/v.dur, 1))
	}
	if v.elapsed >= v.dur {
		v.step(1)
	}
}

func parseBG(extra string) [3]float64 {
	var e struct {
		BG string `json:"bg"`
	}
	_ = json.Unmarshal([]byte(extra), &e)
	c := gdk.NewRGBA(0.14, 0.21, 0.25, 1)
	if e.BG != "" {
		c.Parse(e.BG)
	}
	return [3]float64{float64(c.Red()), float64(c.Green()), float64(c.Blue())}
}

// release solta textura, vídeo e áudio do item atual.
func (v *statusViewer) release() {
	v.pic.SetPaintable(nil)
	v.tex = nil
	if s := v.vid.MediaStream(); s != nil {
		gtk.BaseMediaStream(s).Pause()
	}
	v.vid.SetFile(nil)
	if v.stopAudio != nil {
		v.stopAudio()
		v.stopAudio = nil
	}
}

func (v *statusViewer) showItem() {
	a := v.a
	v.seq++
	seq := v.seq
	v.release()
	f, it := v.cur()
	v.shown++
	// barras de progresso: uma por item do feed
	if len(v.bars) != len(f.Items) || v.segs.FirstChild() == nil {
		removeAll(v.segs)
		v.bars = v.bars[:0]
		for range f.Items {
			b := gtk.NewProgressBar()
			b.SetHExpand(true)
			b.AddCSSClass("status-seg")
			v.segs.Append(b)
			v.bars = append(v.bars, b)
		}
	}
	for i, b := range v.bars {
		switch {
		case i < v.ii:
			b.SetFraction(1)
		default:
			b.SetFraction(0)
		}
	}
	self := a.be.SelfJID()
	name := orStr(f.Name, a.senderName(f.SenderJID, ""))
	if f.SenderJID == self {
		name = i18n.T("Meu status")
	}
	path := ""
	if ch, _ := a.st.Chat(f.SenderJID); ch != nil {
		path = existingPath(ch.AvatarPath)
	}
	v.av.set(a, f.SenderJID, name, path)
	v.name.SetText(name)
	v.when.SetText(relTime(it.TS))
	v.caption.SetText(it.Text)
	v.caption.SetVisible(it.Text != "" && it.Type != model.TypeText)
	v.reply.SetVisible(f.SenderJID != self)
	v.elapsed, v.dur, v.durKnown, v.loading = 0, statusStill, false, false
	if it.Type == model.TypeVideo || it.Type == model.TypeVoice {
		v.dur = 15 // até o vídeo informar a duração
	}

	// visto (ação automática: sem aviso)
	if f.SenderJID != self && !it.Seen {
		it.Seen = true
		sender, id := f.SenderJID, it.ID
		ex := a.ex()
		a.runQuiet(func() error {
			ctx, cancel := a.opCtx(30 * time.Second)
			defer cancel()
			return ex.MarkStatusSeen(ctx, sender, id)
		})
	}

	switch it.Type {
	case model.TypeText:
		v.bg = parseBG(it.Extra)
		v.text.SetText(it.Text)
		v.bgArea.QueueDraw()
		v.stage.SetVisibleChildName("text")
		return
	case model.TypeImage, model.TypeVideo, model.TypeGIF, model.TypeVoice:
	default:
		v.waitMsg(i18n.T("Este tipo de status não é suportado aqui."), false)
		return
	}
	if fileExists(it.MediaPath) {
		v.display(it.MediaPath)
		return
	}
	// mostra a miniatura borrada enquanto baixa
	if t := thumbTexture(it.Thumb, true); t != nil {
		v.pic.SetPaintable(t)
		v.stage.SetVisibleChildName("pic")
	} else {
		v.waitMsg(i18n.T("Baixando…"), true)
	}
	v.loading = true
	v.spin.Start()
	sender, id := f.SenderJID, it.ID
	ex := a.ex()
	inBackground(func() (string, error) {
		ctx, cancel := a.opCtx(5 * time.Minute)
		defer cancel()
		return ex.DownloadStatus(ctx, sender, id)
	}, func(p string, err error) {
		if v.closed || seq != v.seq {
			return
		}
		v.loading = false
		if err != nil || !fileExists(p) {
			v.waitMsg(fmt.Sprintf(i18n.T("Não foi possível baixar: %s"), friendlyErr(err)), false)
			v.loading = true // fica parado até o usuário avançar
			return
		}
		if _, it := v.cur(); it.ID == id {
			it.MediaPath = p
		}
		v.display(p)
	})
}

func (v *statusViewer) waitMsg(text string, busy bool) {
	v.msg.SetText(text)
	v.spin.SetVisible(busy)
	if busy {
		v.spin.Start()
	} else {
		v.spin.Stop()
	}
	v.stage.SetVisibleChildName("wait")
}

func (v *statusViewer) display(path string) {
	_, it := v.cur()
	v.spin.Stop()
	v.release()
	switch {
	case it.Type == model.TypeVoice:
		v.waitMsg(i18n.T("🎤 Status de voz"), false)
		if v.a.o.Media != nil {
			v.dur = statusMaxV
			seq := v.seq
			stop, err := v.a.o.Media.Play(path, 0, 1, func() {
				coreglib.IdleAdd(func() {
					if !v.closed && seq == v.seq {
						v.step(1)
					}
				})
			})
			if err == nil {
				v.stopAudio = stop
			}
		}
	case it.Type == model.TypeImage || strings.EqualFold(filepath.Ext(path), ".gif"):
		// GIF (vídeo do demo) é mostrado como imagem
		t := fileTexture(path, 1440, 1440)
		if t == nil {
			v.waitMsg(i18n.T("Não foi possível mostrar a imagem."), false)
			return
		}
		v.tex = t
		v.pic.SetPaintable(t)
		v.stage.SetVisibleChildName("pic")
	default:
		v.vid.SetFile(gio.NewFileForPath(path))
		v.stage.SetVisibleChildName("vid")
		v.syncPause()
	}
}

// replyTo fecha o visualizador e abre a conversa com o autor, com a citação em texto.
func (v *statusViewer) replyTo() {
	a := v.a
	f, it := v.cur()
	q := it.Text
	switch it.Type {
	case model.TypeImage:
		q = withCaption("📷 ", i18n.T("Foto"), it.Text)
	case model.TypeVideo, model.TypeGIF:
		q = withCaption("🎥 ", i18n.T("Vídeo"), it.Text)
	case model.TypeVoice:
		q = i18n.T("🎤 Áudio")
	}
	q = oneLine(q)
	if utf8.RuneCountInString(q) > 80 {
		q = string([]rune(q)[:80]) + "…"
	}
	jid, name := f.SenderJID, f.Name
	v.close()
	if l := a.dlg.status; l != nil && !l.closed {
		l.panel.close()
	}
	a.openOrCreate(jid, name, false)
	if a.chat.jid == jid {
		a.chat.composer.setText("> Status: " + q + "\n")
		a.chat.composer.buf.PlaceCursor(a.chat.composer.buf.EndIter())
		a.chat.composer.focus()
	}
}

func (v *statusViewer) finish() {
	if v.tick != 0 {
		coreglib.SourceRemove(v.tick)
		v.tick = 0
	}
	v.release()
	v.closed = true
	v.seq++
	if v.a.dlg.statusView == v {
		v.a.dlg.statusView = nil
	}
	v.a.scheduleFreeMemory()
}

func (v *statusViewer) close() {
	if !v.closed {
		v.a.closeWindow(v.win)
	}
}

// --- publicar ------------------------------------------------------------------------

var statusColors = []string{"#7acba5", "#6e257e", "#5696ff", "#c1a03f", "#ff8a8c", "#243640", "#8294ca"}

type textStatusUI struct {
	win     *gtk.Window
	buf     *gtk.TextBuffer
	color   int
	publish func()
	busy    bool
	closed  bool
}

// showTextStatus abre o editor de status de texto (com cor de fundo).
func (a *App) showTextStatus() {
	ex := a.ex()
	if ex == nil {
		return
	}
	u := &textStatusUI{color: int(time.Now().UnixNano() % int64(len(statusColors)))}
	win, body := a.newDialog(i18n.T("Status de texto"), 460, 620)
	u.win = win
	// fundo colorido por classe CSS (status-bg-N)
	area := vbox(0, "status-compose-area", "status-bg-0")
	area.SetVExpand(true)
	setBG := func(old int) {
		area.RemoveCSSClass(fmt.Sprintf("status-bg-%d", old))
		area.AddCSSClass(fmt.Sprintf("status-bg-%d", u.color))
	}
	setBG(0)
	sp := vbox(0)
	sp.SetVExpand(true)
	area.Append(sp)
	tv := gtk.NewTextView()
	tv.AddCSSClass("status-compose")
	tv.SetWrapMode(gtk.WrapWordChar)
	tv.SetJustification(gtk.JustifyCenter)
	tv.SetMarginStart(28)
	tv.SetMarginEnd(28)
	setAccessibleLabel(tv, i18n.T("Texto do status"))
	u.buf = tv.Buffer()
	// rolagem com altura natural: o TextView sozinho pode medir 0 de altura
	tsc := gtk.NewScrolledWindow()
	tsc.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	tsc.SetPropagateNaturalHeight(true)
	tsc.SetMaxContentHeight(380)
	tsc.SetChild(tv)
	area.Append(tsc)
	ph := label(i18n.T("Digite um status"), "status-compose-ph")
	ph.SetCanTarget(false)
	area.Append(ph)
	sp2 := vbox(0)
	sp2.SetVExpand(true)
	area.Append(sp2)
	clickable(area, func() { tv.GrabFocus() })
	body.Append(area)
	bar := hbox(10, "dialog-body")
	cb := iconButton("color-select-symbolic", i18n.T("Trocar a cor de fundo"), func() {
		old := u.color
		u.color = (u.color + 1) % len(statusColors)
		setBG(old)
	})
	bar.Append(cb)
	count := label("0/700", "dim3", "char-count")
	count.SetHExpand(true)
	bar.Append(count)
	pub := gtk.NewButtonWithLabel(i18n.T("Publicar"))
	pub.AddCSSClass("primary")
	pub.SetSensitive(false)
	bar.Append(pub)
	body.Append(bar)
	if _, ok := a.be.(textStatusBG); !ok {
		body.Append(wrapped(i18n.T("A cor de fundo final é escolhida ao publicar."), "info-label", "dialog-note"))
	}
	u.buf.ConnectChanged(func() {
		s, e := u.buf.Bounds()
		t := u.buf.Text(s, e, false)
		n := utf8.RuneCountInString(t)
		count.SetText(fmt.Sprintf("%d/700", n))
		ph.SetVisible(t == "")
		pub.SetSensitive(strings.TrimSpace(t) != "" && n <= 700 && !u.busy)
	})
	u.publish = func() {
		s, e := u.buf.Bounds()
		text := strings.TrimSpace(u.buf.Text(s, e, false))
		if text == "" || u.busy {
			return
		}
		u.busy = true
		pub.SetSensitive(false)
		pub.SetLabel(i18n.T("Publicando…"))
		color := statusColors[u.color]
		inBackground(func() (struct{}, error) {
			ctx, cancel := a.opCtx(2 * time.Minute)
			defer cancel()
			if b, ok := a.be.(textStatusBG); ok {
				return struct{}{}, b.PostTextStatusBG(ctx, text, color)
			}
			return struct{}{}, ex.PostTextStatus(ctx, text)
		}, func(_ struct{}, err error) {
			if err != nil {
				a.showError("publicar o status", err)
				if !u.closed {
					u.busy = false
					pub.SetLabel(i18n.T("Publicar"))
					pub.SetSensitive(true)
				}
				return
			}
			a.toast.show(i18n.T("Status publicado"))
			if !u.closed {
				a.closeWindow(win)
			}
		})
	}
	pub.ConnectClicked(u.publish)
	a.onWindowClosed(win, func() {
		u.closed = true
		if a.dlg.textStatus == u {
			a.dlg.textStatus = nil
		}
	})
	a.dlg.textStatus = u
	win.Present()
	tv.GrabFocus()
}

type mediaStatusUI struct {
	win     *gtk.Window
	caption *gtk.Entry
	publish func()
	closed  bool
}

// pickStatusMedia escolhe uma foto ou vídeo para publicar como status.
func (a *App) pickStatusMedia() {
	d := gtk.NewFileDialog()
	d.SetTitle(i18n.T("Foto ou vídeo para o status"))
	f := gtk.NewFileFilter()
	f.SetName(i18n.T("Fotos e vídeos"))
	f.AddMIMEType("image/*")
	f.AddMIMEType("video/*")
	d.SetDefaultFilter(f)
	d.Open(a.ctx, &a.win.Window, func(res gio.AsyncResulter) {
		file, err := d.OpenFinish(res)
		if err != nil || file == nil || file.Path() == "" {
			return
		}
		a.showMediaStatus(file.Path())
	})
}

// showMediaStatus mostra a prévia com legenda antes de publicar.
func (a *App) showMediaStatus(path string) *mediaStatusUI {
	ex := a.ex()
	kind := kindFor(path)
	switch kind {
	case model.TypeImage, model.TypeVideo, model.TypeGIF:
	default:
		a.toast.show(i18n.T("Escolha uma foto ou um vídeo"))
		return nil
	}
	u := &mediaStatusUI{}
	win, body := a.newDialog(i18n.T("Publicar status"), 520, 640)
	u.win = win
	body.AddCSSClass("dialog-body")
	body.SetSpacing(12)
	prev := vbox(8, "attach-preview")
	prev.SetVExpand(true)
	var pic *gtk.Picture
	if kind == model.TypeImage {
		pic = gtk.NewPicture()
		pic.SetContentFit(gtk.ContentFitContain)
		pic.SetCanShrink(true)
		pic.SetVExpand(true)
		if t := fileTexture(path, 900, 900); t != nil {
			pic.SetPaintable(t)
		}
		prev.Append(pic)
	} else {
		im := icon("video-x-generic-symbolic", 96, "dim")
		im.SetVExpand(true)
		prev.Append(im)
		size := ""
		if fi, err := os.Stat(path); err == nil {
			size = humanSize(fi.Size())
		}
		n := label(filepath.Base(path)+"  "+size, "info-value")
		n.SetXAlign(0.5)
		n.SetEllipsize(pango.EllipsizeMiddle)
		prev.Append(n)
	}
	body.Append(prev)
	row := hbox(10)
	u.caption = gtk.NewEntry()
	u.caption.SetPlaceholderText(i18n.T("Adicione uma legenda…"))
	u.caption.SetHExpand(true)
	u.caption.SetMaxLength(700)
	u.caption.AddCSSClass("wm-search")
	setAccessibleLabel(u.caption, i18n.T("Legenda"))
	row.Append(u.caption)
	pub := gtk.NewButtonWithLabel(i18n.T("Publicar"))
	pub.AddCSSClass("primary")
	row.Append(pub)
	body.Append(row)
	busy := false
	u.publish = func() {
		if busy {
			return
		}
		busy = true
		pub.SetSensitive(false)
		pub.SetLabel(i18n.T("Publicando…"))
		capt := strings.TrimSpace(u.caption.Text())
		inBackground(func() (struct{}, error) {
			ctx, cancel := a.opCtx(10 * time.Minute)
			defer cancel()
			return struct{}{}, ex.PostMediaStatus(ctx, path, kind, capt)
		}, func(_ struct{}, err error) {
			if err != nil {
				a.showError("publicar o status", err)
				if !u.closed {
					busy = false
					pub.SetLabel(i18n.T("Publicar"))
					pub.SetSensitive(true)
				}
				return
			}
			a.toast.show(i18n.T("Status publicado"))
			if !u.closed {
				a.closeWindow(win)
			}
		})
	}
	pub.ConnectClicked(u.publish)
	u.caption.ConnectActivate(u.publish)
	a.onWindowClosed(win, func() {
		u.closed = true
		if pic != nil {
			pic.SetPaintable(nil)
		}
		if a.dlg.mediaStatus == u {
			a.dlg.mediaStatus = nil
		}
	})
	a.dlg.mediaStatus = u
	win.Present()
	u.caption.GrabFocus()
	return u
}
