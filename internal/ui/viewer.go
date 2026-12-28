package ui

import (
	"context"
	"fmt"
	"io/fs"
	"math"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

// viewer é a janela de mídia: navega entre as imagens/vídeos da conversa (setas),
// amplia (+/−/0, roda, pinça, duplo clique), arrasta a imagem ampliada, salva (Ctrl+S) e solta a textura ao trocar e ao fechar.
type viewer struct {
	a    *App
	win  *gtk.Window
	m    model.Message
	path string

	who, date, caption *gtk.Label
	prevB, nextB       *gtk.Button
	zoomL              *gtk.Label
	stage              *gtk.Stack
	scroll             *gtk.ScrolledWindow
	pic                *gtk.Picture
	vid                *gtk.Video
	msg                *gtk.Label
	retry              *gtk.Button
	spin               *gtk.Spinner
	saveB, openB       *gtk.Button
	voPath             string // visualização única aberta uma vez: apagar ao sair (viewonce.go)

	tex      *gdk.Texture
	zoom     float64 // pedido; 1 = cabe na janela
	shown    float64 // na tela, a caminho de zoom
	ax, ay   float64 // ponto da área que fica parado durante o zoom
	mx, my   float64 // cursor sobre a área
	tick     uint    // animação do zoom em curso
	lastTick int64
	seq      int // descarta resultados de navegação/download antigos
	prev     *model.Message
	next     *model.Message
	closed   bool
	textures int // texturas criadas (autoteste)
}

func isVisual(t model.MsgType) bool {
	switch t {
	case model.TypeImage, model.TypeVideo, model.TypeGIF, model.TypeSticker:
		return true
	}
	return false
}

// showMedia abre a mídia baixada no visualizador; o que não é imagem/vídeo vai para o
// aplicativo padrão.
func (a *App) showMedia(m *model.Message, path string) {
	if !isVisual(m.Type) {
		a.openExternal(path)
		return
	}
	if v := a.dlg.viewer; v != nil && !v.closed {
		v.show(*m, path)
		v.win.Present()
		return
	}
	v := &viewer{a: a, zoom: 1, shown: 1}
	a.dlg.viewer = v
	v.build()
	v.show(*m, path)
	v.win.Present()
}

func (v *viewer) build() {
	a := v.a
	win := gtk.NewWindow()
	v.win = win
	win.SetTransientFor(&a.win.Window)
	win.SetDestroyWithParent(true)
	win.SetDefaultSize(960, 720)
	win.SetTitle(fmt.Sprintf(i18n.T("Mídia — %s"), model.AppName))
	win.AddCSSClass("viewer")
	box := vbox(0, "viewer")
	head := hbox(6)
	head.SetMarginStart(14)
	head.SetMarginEnd(8)
	head.SetMarginTop(8)
	head.SetMarginBottom(8)
	col := vbox(1)
	col.SetHExpand(true)
	v.who = ellipsized("", "bold")
	v.date = label("", "dim")
	v.who.SetXAlign(0)
	v.date.SetXAlign(0)
	col.Append(v.who)
	col.Append(v.date)
	head.Append(col)
	v.zoomL = label("", "dim")
	head.Append(iconButton("zoom-out-symbolic", i18n.T("Diminuir (−)"), func() { v.setZoom(v.zoom / 1.25) }))
	head.Append(v.zoomL)
	head.Append(iconButton("zoom-in-symbolic", i18n.T("Ampliar (+)"), func() { v.setZoom(v.zoom * 1.25) }))
	head.Append(iconButton("zoom-fit-best-symbolic", i18n.T("Ajustar à janela (0)"), func() { v.setZoom(1) }))
	v.saveB = iconButton("document-save-as-symbolic", i18n.T("Salvar como… (Ctrl+S)"), v.save)
	v.openB = iconButton("document-open-symbolic", i18n.T("Abrir com o aplicativo padrão"), func() {
		if v.path != "" && !v.m.ViewOnce {
			a.openExternal(v.path)
		}
	})
	head.Append(v.saveB)
	head.Append(v.openB)
	head.Append(iconButton("window-close-symbolic", i18n.T("Fechar (Esc)"), v.close))
	box.Append(head)

	mid := hbox(0)
	mid.SetVExpand(true)
	v.prevB = iconButton("go-previous-symbolic", i18n.T("Anterior (←)"), func() { v.step(-1) })
	v.nextB = iconButton("go-next-symbolic", i18n.T("Próxima (→)"), func() { v.step(1) })
	for _, b := range []*gtk.Button{v.prevB, v.nextB} {
		b.AddCSSClass("viewer-nav")
		b.SetVAlign(gtk.AlignCenter)
		b.SetMarginStart(6)
		b.SetMarginEnd(6)
		b.SetSensitive(false)
	}
	v.stage = gtk.NewStack()
	v.stage.SetHExpand(true)
	v.stage.SetVExpand(true)
	v.scroll = gtk.NewScrolledWindow()
	v.scroll.SetPolicy(gtk.PolicyExternal, gtk.PolicyExternal) // rola sem barras
	v.pic = gtk.NewPicture()
	v.pic.SetContentFit(gtk.ContentFitContain)
	v.pic.SetCanShrink(true)
	v.scroll.SetChild(v.pic)
	v.stage.AddNamed(v.scroll, "pic")
	v.vid = gtk.NewVideo()
	v.vid.SetAutoplay(true)
	v.stage.AddNamed(v.vid, "vid")
	wait := vbox(10)
	wait.SetVAlign(gtk.AlignCenter)
	wait.SetHAlign(gtk.AlignCenter)
	v.spin = gtk.NewSpinner()
	v.spin.SetSizeRequest(32, 32)
	v.msg = wrapped("", "dim")
	v.msg.SetJustify(gtk.JustifyCenter)
	v.retry = gtk.NewButtonWithLabel(i18n.T("Tentar de novo"))
	v.retry.ConnectClicked(func() { v.show(v.m, "") })
	wait.Append(v.spin)
	wait.Append(v.msg)
	wait.Append(v.retry)
	v.stage.AddNamed(wait, "wait")
	mid.Append(v.prevB)
	mid.Append(v.stage)
	mid.Append(v.nextB)
	box.Append(mid)

	v.caption = wrapped("", "info-value")
	v.caption.SetXAlign(0.5)
	v.caption.SetJustify(gtk.JustifyCenter)
	v.caption.SetMarginTop(8)
	v.caption.SetMarginBottom(14)
	v.caption.SetMarginStart(20)
	v.caption.SetMarginEnd(20)
	box.Append(v.caption)
	win.SetChild(box)

	kc := gtk.NewEventControllerKey()
	kc.ConnectKeyPressed(func(keyval, keycode uint, state gdk.ModifierType) bool {
		return v.key(keyval, state)
	})
	win.AddController(kc)
	v.gestures()
	// Esc/botão (closeWindow) e o X da janela passam pelo mesmo gancho
	a.onWindowClosed(win, v.finish)
	win.ConnectCloseRequest(func() bool {
		a.runCloseHook(win)
		return false
	})
}

func (v *viewer) key(keyval uint, state gdk.ModifierType) bool {
	ctrl := state&gdk.ControlMask != 0
	switch keyval {
	case gdk.KEY_Escape:
		v.close()
	case gdk.KEY_Left:
		v.step(-1)
	case gdk.KEY_Right:
		v.step(1)
	case gdk.KEY_plus, gdk.KEY_equal, gdk.KEY_KP_Add:
		v.setZoom(v.zoom * 1.25)
	case gdk.KEY_minus, gdk.KEY_KP_Subtract:
		v.setZoom(v.zoom / 1.25)
	case gdk.KEY_0, gdk.KEY_KP_0:
		v.setZoom(1)
	case gdk.KEY_s, gdk.KEY_S:
		if !ctrl {
			return false
		}
		v.save()
	default:
		return false
	}
	return true
}

// finish solta a textura/vídeo ao fechar.
func (v *viewer) finish() {
	v.viewOnceLeave()
	v.release()
	v.closed = true
	v.seq++
	if v.a.dlg.viewer == v {
		v.a.dlg.viewer = nil
	}
	v.a.scheduleFreeMemory()
}

func (v *viewer) close() {
	if !v.closed {
		v.a.closeWindow(v.win)
	}
}

func (v *viewer) save() {
	if v.m.ID != "" && !v.m.ViewOnce {
		mm := v.m
		mm.MediaPath = v.path
		v.a.chat.saveMediaAs(&mm)
	}
}

// release solta a textura e o vídeo atuais.
func (v *viewer) release() {
	v.pic.SetPaintable(nil)
	v.tex = nil
	v.resetZoom()
	if s := v.vid.MediaStream(); s != nil {
		gtk.BaseMediaStream(s).Pause()
	}
	v.vid.SetFile(nil)
}

// show exibe m; sem arquivo (path vazio ou inexistente), baixa antes.
func (v *viewer) show(m model.Message, path string) {
	a := v.a
	v.seq++
	seq := v.seq
	v.viewOnceLeave()
	v.m = m
	v.release()
	// visualização única: sem salvar, abrir em outro programa nem navegar pelas vizinhas
	v.saveB.SetVisible(!m.ViewOnce)
	v.openB.SetVisible(!m.ViewOnce)
	who := a.senderName(m.SenderJID, m.SenderName)
	if m.FromMe {
		who = i18n.T("Você")
	}
	v.who.SetText(who)
	v.date.SetText(fullDate(m.TS))
	v.caption.SetText(m.Text)
	v.caption.SetVisible(m.Text != "")
	if m.ViewOnce {
		v.prev, v.next = nil, nil
		v.prevB.SetSensitive(false)
		v.nextB.SetSensitive(false)
	} else {
		v.findNeighbors(seq)
	}
	if path == "" {
		path = m.MediaPath
	}
	if !fileExists(path) && m.ChatJID == "" {
		v.path = "" // imagem local (anotação de tarefa): não há o que baixar
		v.wait(i18n.T("A imagem não está mais neste computador."), false, false)
		return
	}
	if !fileExists(path) {
		v.path = ""
		v.wait(i18n.T("Baixando…"), true, false)
		chat, id := m.ChatJID, m.ID
		inBackground(func() (string, error) {
			ctx, cancel := context.WithTimeout(a.ctx, 3*time.Minute)
			defer cancel()
			p, err := a.be.DownloadMedia(ctx, chat, id)
			if err == nil && !fileExists(p) {
				err = fs.ErrNotExist
			}
			return p, err
		}, func(p string, err error) {
			if v.closed || seq != v.seq {
				return
			}
			if err != nil {
				v.wait(fmt.Sprintf(i18n.T("Não foi possível baixar: %s"), friendlyErr(err)), false, true)
				return
			}
			v.display(p)
		})
		return
	}
	v.display(path)
}

func (v *viewer) wait(text string, busy, retry bool) {
	v.msg.SetText(text)
	v.spin.SetVisible(busy)
	if busy {
		v.spin.Start()
	} else {
		v.spin.Stop()
	}
	v.retry.SetVisible(retry)
	v.stage.SetVisibleChildName("wait")
	v.updateZoom()
}

func (v *viewer) display(path string) {
	v.path = path
	v.spin.Stop()
	switch v.m.Type {
	case model.TypeImage, model.TypeSticker:
		// limita a resolução carregada ao tamanho de uma tela grande
		t := fileTexture(path, 2560, 1600)
		if t == nil {
			v.wait(i18n.T("Não foi possível mostrar a imagem."), false, false)
			return
		}
		v.textures++
		v.tex = t
		v.pic.SetPaintable(t)
		v.stage.SetVisibleChildName("pic")
	default:
		v.vid.SetLoop(v.m.Type == model.TypeGIF)
		v.vid.SetFile(gio.NewFileForPath(path))
		v.stage.SetVisibleChildName("vid")
	}
	v.updateZoom()
	v.viewOnceShown(path)
}

// gestures liga mouse, touchpad e toque à área da imagem.
func (v *viewer) gestures() {
	mo := gtk.NewEventControllerMotion()
	mo.ConnectMotion(func(x, y float64) { v.mx, v.my = x, y })
	v.scroll.AddController(mo)

	// Roda do mouse amplia; dois dedos no touchpad movem a imagem (com Ctrl, ampliam).
	sc := gtk.NewEventControllerScroll(gtk.EventControllerScrollVertical)
	sc.SetPropagationPhase(gtk.PhaseCapture)
	sc.ConnectScroll(func(dx, dy float64) bool {
		wheel := sc.Unit() == gdk.ScrollUnitWheel
		if !wheel && sc.CurrentEventState()&gdk.ControlMask == 0 {
			return false
		}
		step := 1.25
		if !wheel {
			step = 1.01 // dy em pixels
		}
		v.zoomAt(v.zoom*math.Pow(step, -dy), v.mx, v.my)
		return true
	})
	v.scroll.AddController(sc)

	pinch := gtk.NewGestureZoom()
	base := 1.0
	pinch.ConnectBegin(func(*gdk.EventSequence) { base = v.zoom })
	pinch.ConnectScaleChanged(func(scale float64) {
		if x, y, ok := pinch.BoundingBoxCenter(); ok {
			v.zoomAt(base*scale, x, y)
		}
	})
	v.scroll.AddController(pinch)

	click := gtk.NewGestureClick()
	click.ConnectPressed(func(n int, x, y float64) {
		if n != 2 {
			return
		}
		if v.zoom > 1 {
			v.setZoom(1)
		} else {
			v.zoomAt(2.5, x, y)
		}
	})
	v.scroll.AddController(click)

	drag := gtk.NewGestureDrag()
	var x0, y0 float64
	drag.ConnectDragBegin(func(_, _ float64) {
		x0, y0 = v.scroll.HAdjustment().Value(), v.scroll.VAdjustment().Value()
		if v.zoom > 1 {
			v.scroll.SetCursorFromName("grabbing")
		}
	})
	drag.ConnectDragUpdate(func(dx, dy float64) { v.panTo(x0-dx, y0-dy) })
	drag.ConnectDragEnd(func(_, _ float64) { v.updateCursor() })
	v.scroll.AddController(drag)
}

// panTo põe o canto da área visível em (x, y) da imagem ampliada; o GTK limita às bordas.
func (v *viewer) panTo(x, y float64) {
	v.scroll.HAdjustment().SetValue(x)
	v.scroll.VAdjustment().SetValue(y)
}

func (v *viewer) updateCursor() {
	name := "default"
	if v.zoom > 1 {
		name = "grab"
	}
	v.scroll.SetCursorFromName(name)
}

// setZoom amplia em torno do centro da área.
func (v *viewer) setZoom(z float64) {
	v.zoomAt(z, float64(v.scroll.Width())/2, float64(v.scroll.Height())/2)
}

// zoomAt leva o zoom até z suavemente, mantendo parado o ponto (x, y) da área.
func (v *viewer) zoomAt(z, x, y float64) {
	if v.tex == nil {
		return
	}
	v.zoom = min(max(z, 1), 8)
	v.ax, v.ay = x, y
	v.updateZoom()
	v.updateCursor()
	if v.tick != 0 || v.shown == v.zoom {
		return
	}
	v.lastTick = 0
	v.tick = v.scroll.AddTickCallback(func(_ gtk.Widgetter, clock gdk.FrameClocker) bool {
		now := gdk.BaseFrameClock(clock).FrameTime()
		dt := 16e3
		if v.lastTick != 0 {
			dt = float64(now - v.lastTick)
		}
		v.lastTick = now
		next := v.shown + (v.zoom-v.shown)*(1-math.Exp(-dt/50e3))
		if math.Abs(v.zoom-next) < 0.004 {
			next = v.zoom
		}
		v.scale(next)
		if next == v.zoom {
			v.tick = 0
			return false
		}
		return true
	})
}

// resetZoom volta ao ajuste sem animação (troca de mídia e fechamento).
func (v *viewer) resetZoom() {
	if v.tick != 0 {
		v.scroll.RemoveTickCallback(v.tick)
		v.tick = 0
	}
	v.zoom, v.shown = 1, 1
	v.pic.SetSizeRequest(-1, -1)
	v.updateZoom()
	v.updateCursor()
}

// scale redimensiona a imagem e ajusta a rolagem para o ponto (ax, ay) não sair do lugar.
func (v *viewer) scale(z float64) {
	sw, sh := float64(v.scroll.Width()), float64(v.scroll.Height())
	tw, th := float64(v.tex.Width()), float64(v.tex.Height())
	fit := min(sw/tw, sh/th)
	axis := func(adj *gtk.Adjustment, view, size, anchor float64) {
		before, after := size*v.shown, size*z
		// a imagem menor que a área fica centralizada nela
		p := (adj.Value() + anchor - max(view-before, 0)/2) / before
		adj.Configure(p*after+max(view-after, 0)/2-anchor, 0, max(view, after), view/10, view, view)
	}
	axis(v.scroll.HAdjustment(), sw, tw*fit, v.ax)
	axis(v.scroll.VAdjustment(), sh, th*fit, v.ay)
	v.shown = z
	if z == 1 {
		v.pic.SetSizeRequest(-1, -1)
	} else {
		v.pic.SetSizeRequest(int(math.Ceil(tw*fit*z)), int(math.Ceil(th*fit*z)))
	}
}

func (v *viewer) updateZoom() {
	if v.tex == nil {
		v.zoomL.SetText("")
		return
	}
	v.zoomL.SetText(itoa(int(v.zoom*100+0.5)) + "%")
}

// step vai para a mídia anterior (-1) ou seguinte (+1) da conversa.
func (v *viewer) step(d int) {
	t := v.prev
	if d > 0 {
		t = v.next
	}
	if t != nil {
		v.show(*t, "")
	}
}

// findNeighbors procura, fora da thread principal, a mídia anterior e a seguinte.
func (v *viewer) findNeighbors(seq int) {
	v.prev, v.next = nil, nil
	v.prevB.SetSensitive(false)
	v.nextB.SetSensitive(false)
	st, m := v.a.st, v.m
	if m.ChatJID == "" {
		return // fora de conversa (imagem de anotação): sem vizinhas
	}
	type pair struct{ prev, next *model.Message }
	inBackground(func() (pair, error) {
		var p pair
		cur := model.Cursor{TS: m.TS, Seq: m.Seq}
		for page := 0; page < 20 && p.prev == nil; page++ {
			ms, err := st.MessagesBefore(m.ChatJID, &cur, 100)
			if err != nil || len(ms) == 0 {
				break
			}
			// MessagesBefore devolve em ordem crescente: a mais próxima é a última
			for i := len(ms) - 1; i >= 0; i-- {
				if isVisual(ms[i].Type) && !ms[i].ViewOnce {
					mm := ms[i]
					p.prev = &mm
					break
				}
			}
			cur = model.Cursor{TS: ms[0].TS, Seq: ms[0].Seq}
		}
		cur = model.Cursor{TS: m.TS, Seq: m.Seq}
		for page := 0; page < 20 && p.next == nil; page++ {
			ms, err := st.MessagesAfter(m.ChatJID, cur, 100)
			if err != nil || len(ms) == 0 {
				break
			}
			for i := range ms {
				if isVisual(ms[i].Type) && !ms[i].ViewOnce {
					mm := ms[i]
					p.next = &mm
					break
				}
			}
			cur = model.Cursor{TS: ms[len(ms)-1].TS, Seq: ms[len(ms)-1].Seq}
		}
		return p, nil
	}, func(p pair, _ error) {
		if v.closed || seq != v.seq {
			return
		}
		v.prev, v.next = p.prev, p.next
		v.prevB.SetSensitive(p.prev != nil)
		v.nextB.SetSensitive(p.next != nil)
	})
}
