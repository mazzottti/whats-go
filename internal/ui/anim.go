package ui

// Figurinhas animadas (WebP animado; Lottie já convertido para WebP em cache).
//
// Um único animador por janela decide o que anima, com regras de leveza:
//   - só anima figurinha mapeada E dentro da área visível da rolagem (a conversa), ou sob o
//     mouse (seletor: animar a grade inteira custaria CPU à toa);
//   - nada anima com a janela sem foco, suspensa/minimizada, ou com animações desligadas no
//     GTK (gtk-enable-animations);
//   - no máximo maxAnimating ao mesmo tempo e maxAnimBytes de decodificadores abertos;
//   - um só temporizador, armado para o próximo quadro devido; sem animação, nenhum;
//   - nenhum quadro é guardado: cada passo decodifica o próximo (anim.Decoder) e a textura
//     é criada e solta em C (wm_set_frame), sem wrapper Go por quadro, para que a memória
//     nativa não espere o GC do Go;
//   - ao sair da tela (unmap: rolagem que descarta a linha, troca de conversa, seletor
//     fechado) o decodificador é fechado na hora. A figurinha fica no último quadro.
// Se o arquivo não abrir (corrompido, grande demais), fica o primeiro quadro estático.

// #cgo pkg-config: gtk4
// #include <gtk/gtk.h>
// #include <stdint.h>
//
// static void wm_set_frame(uintptr_t pic, const void *pix, int w, int h) {
//   GBytes *b = g_bytes_new(pix, (gsize)w * h * 4);
//   GdkTexture *t = gdk_memory_texture_new(w, h, GDK_MEMORY_R8G8B8A8_PREMULTIPLIED, b, (gsize)w * 4);
//   g_bytes_unref(b);
//   gtk_picture_set_paintable(GTK_PICTURE((void *)pic), GDK_PAINTABLE(t));
//   g_object_unref(t);
// }
import "C"

import (
	"errors"
	"log"
	"sort"
	"time"
	"unsafe"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"whats-go/internal/anim"
)

const (
	maxAnimating = 4        // figurinhas animando ao mesmo tempo
	maxAnimBytes = 16 << 20 // memória dos decodificadores abertos (arquivo + tela + quadro)
)

type animPic struct {
	key     uintptr
	pic     *gtk.Picture
	path    string        // WebP animado
	side    int           // lado lógico de exibição
	clip    gtk.Widgetter // área rolável que recorta (nil: basta estar mapeada)
	hover   bool          // só anima com o mouse em cima
	hovered bool
	dec     *anim.Decoder
	next    time.Time
	broken  bool // não abriu/decodificou: fica parada
	y       float32
	frames  int // quadros mostrados (autoteste)
}

type animator struct {
	a       *App
	pics    map[uintptr]*animPic // mapeadas
	active  map[uintptr]*animPic // com decodificador aberto
	timer   coreglib.SourceHandle
	due     time.Time
	queued  bool
	recheck bool // reavaliar depois do próximo desenho (posições só valem após o layout)
	enabled bool // gtk-enable-animations
	limit   int  // máximo simultâneo (maxAnimating; o autoteste mede com menos)
	// contadores (autoteste)
	opened, closed, frames int
}

func newAnimator(a *App) *animator {
	an := &animator{a: a, pics: map[uintptr]*animPic{}, active: map[uintptr]*animPic{}, enabled: true, limit: maxAnimating}
	if s := gtk.SettingsGetDefault(); s != nil {
		read := func() {
			v, ok := s.ObjectProperty("gtk-enable-animations").(bool)
			an.enabled = !ok || v
			an.queue()
		}
		read()
		s.NotifyProperty("gtk-enable-animations", read)
	}
	return an
}

// watchWindow liga o animador ao foco e à suspensão (minimizada/oculta) da janela.
func (an *animator) watchWindow(win *gtk.ApplicationWindow) {
	win.NotifyProperty("is-active", an.queue)
	win.NotifyProperty("suspended", an.queue)
}

// attach registra a figurinha animada mostrada em pic (que já exibe o primeiro quadro).
// hoverOn recebe o controlador de mouse (célula do seletor); nil = anima quando visível.
func (an *animator) attach(pic *gtk.Picture, path string, side int, clip gtk.Widgetter, hoverOn gtk.Widgetter) *animPic {
	ap := &animPic{key: objPtr(pic), pic: pic, path: path, side: side, clip: clip, hover: hoverOn != nil}
	pic.ConnectMap(func() {
		an.pics[ap.key] = ap
		an.queue()
	})
	pic.ConnectUnmap(func() { an.drop(ap) })
	if hoverOn != nil {
		mc := gtk.NewEventControllerMotion()
		mc.ConnectEnter(func(x, y float64) { an.setHover(ap, true) })
		mc.ConnectLeave(func() { an.setHover(ap, false) })
		gtk.BaseWidget(hoverOn).AddController(mc)
	}
	if pic.Mapped() {
		an.pics[ap.key] = ap
		an.queue()
	}
	return ap
}

func (an *animator) setHover(ap *animPic, on bool) {
	if ap.hovered != on {
		ap.hovered = on
		an.queue()
	}
}

// retarget troca a figurinha de uma célula reciclada do seletor ("" = nada a animar).
func (an *animator) retarget(ap *animPic, path string) {
	if ap.path == path {
		return
	}
	an.stop(ap)
	if an.active[ap.key] == ap {
		delete(an.active, ap.key)
	}
	ap.path, ap.broken = path, false
	an.queue()
}

// drop: a figurinha saiu da tela; fecha o decodificador já.
func (an *animator) drop(ap *animPic) {
	if an.pics[ap.key] != ap {
		return
	}
	delete(an.pics, ap.key)
	if an.active[ap.key] == ap {
		an.stop(ap)
		delete(an.active, ap.key)
	}
	an.queue()
}

// queue reavalia o que anima na próxima volta do laço (junta vários avisos em um) e de
// novo depois do próximo desenho: rolagem e mapa mudam a posição só no layout seguinte.
func (an *animator) queue() {
	an.recheck = true
	an.later()
}

func (an *animator) later() {
	if an.queued {
		return
	}
	an.queued = true
	coreglib.IdleAdd(func() {
		an.queued = false
		an.refresh()
	})
}

// afterPaint: depois de um quadro desenhado o layout está em dia; reavalia uma vez se houve
// mudança (mapa, rolagem) ou figurinha mapeada ainda sem tamanho.
func (an *animator) afterPaint() {
	if an.recheck {
		an.recheck = false
		an.later()
	}
}

// running: a janela permite animar agora.
func (an *animator) running() bool {
	w := an.a.win
	return an.enabled && w != nil && w.Visible() && !w.IsSuspended() && an.a.isActive()
}

// visible: mapeada e com alguma parte dentro da área da rolagem.
func (an *animator) visible(ap *animPic) bool {
	if !ap.pic.Mapped() {
		return false
	}
	if ap.pic.Width() == 0 {
		an.recheck = true // ainda sem alocação
		return false
	}
	if ap.clip == nil {
		return true
	}
	r, ok := ap.pic.ComputeBounds(ap.clip)
	if !ok {
		return false
	}
	cw, ch := float32(gtk.BaseWidget(ap.clip).Width()), float32(gtk.BaseWidget(ap.clip).Height())
	ap.y = r.Y()
	return r.X() < cw && r.X()+r.Width() > 0 && r.Y() < ch && r.Y()+r.Height() > 0
}

// refresh escolhe o que anima: o que está sob o mouse primeiro, depois as mais de baixo
// (as mensagens mais novas), até os tetos de quantidade e de memória.
func (an *animator) refresh() {
	var cand []*animPic
	if an.running() {
		for _, ap := range an.pics {
			if !ap.broken && ap.path != "" && (!ap.hover || ap.hovered) && an.visible(ap) {
				cand = append(cand, ap)
			}
		}
	}
	sort.Slice(cand, func(i, j int) bool {
		if cand[i].hover != cand[j].hover {
			return cand[i].hover
		}
		return cand[i].y > cand[j].y
	})
	keep := map[uintptr]*animPic{}
	bytes := 0
	now := time.Now()
	for _, ap := range cand {
		if len(keep) >= an.limit {
			break
		}
		if ap.dec == nil {
			sc := max(1, ap.pic.ScaleFactor())
			d, err := anim.Open(ap.path, ap.side*sc, ap.side*sc)
			if err != nil {
				ap.broken = true
				log.Printf("figurinha animada %s: %v (fica parada)", ap.path, err)
				continue
			}
			ap.dec, ap.next = d, now
			an.opened++
		}
		if bytes+ap.dec.Bytes() > maxAnimBytes {
			if an.active[ap.key] == nil {
				an.stop(ap)
			}
			continue
		}
		bytes += ap.dec.Bytes()
		keep[ap.key] = ap
	}
	for k, ap := range an.active {
		if keep[k] == nil {
			an.stop(ap)
		}
	}
	an.active = keep
	an.schedule()
}

func (an *animator) stop(ap *animPic) {
	if ap.dec != nil {
		ap.dec.Close()
		ap.dec = nil
		an.closed++
	}
}

// schedule arma o temporizador para o próximo quadro devido (nenhum se nada anima).
func (an *animator) schedule() {
	if len(an.active) == 0 {
		an.cancel()
		return
	}
	var due time.Time
	for _, ap := range an.active {
		if due.IsZero() || ap.next.Before(due) {
			due = ap.next
		}
	}
	if an.timer != 0 && !due.Before(an.due) {
		return
	}
	an.cancel()
	an.due = due
	ms := max(0, time.Until(due).Milliseconds())
	an.timer = coreglib.TimeoutAdd(uint(ms), func() bool {
		an.timer = 0
		an.tick()
		return false
	})
}

func (an *animator) cancel() {
	if an.timer != 0 {
		coreglib.SourceRemove(an.timer)
		an.timer = 0
	}
}

func (an *animator) tick() {
	now := time.Now()
	for k, ap := range an.active {
		if ap.next.After(now.Add(2 * time.Millisecond)) {
			continue
		}
		pix, delay, err := ap.dec.Next()
		if err != nil {
			log.Printf("figurinha animada %s: %v (fica parada)", ap.path, err)
			ap.broken = true
			an.stop(ap)
			delete(an.active, k)
			continue
		}
		w, h := ap.dec.Size()
		C.wm_set_frame(C.uintptr_t(ap.key), pix, C.int(w), C.int(h))
		ap.frames++
		an.frames++
		d := time.Duration(delay) * time.Millisecond
		if ap.next = ap.next.Add(d); ap.next.Before(now) {
			ap.next = now.Add(d) // atrasou (laço ocupado): não tenta recuperar quadros
		}
	}
	an.schedule()
}

// animWebPFor devolve o WebP animado a tocar para o arquivo da figurinha ("" se não anima):
// o próprio arquivo, ou a conversão em cache de um Lottie.
func animWebPFor(path string, lottie bool) string {
	if path == "" {
		return ""
	}
	if lottie {
		if p := anim.WebPPath(path); fileExists(p) {
			return p
		}
		return ""
	}
	if anim.IsAnimatedWebP(path) {
		return path
	}
	return ""
}

// convertLottie converte o .was para WebP animado em segundo plano (uma tentativa por arquivo
// na sessão; a conversão em si roda num processo filho, uma por vez). done roda na thread
// principal quando der certo; fail (pode ser nil), quando não der.
func (a *App) convertLottie(src string, done func(), fail func(error)) {
	if a.lottieTried == nil {
		a.lottieTried = map[string]error{}
	}
	err, tried := a.lottieTried[src]
	if !tried && anim.RendererMissing() {
		err, tried = anim.ErrNoRenderer, true
	}
	if tried {
		if err != nil && fail != nil {
			fail(err) // falha já conhecida: quem pede de novo (seletor reaberto) também sabe
		}
		return
	}
	a.lottieTried[src] = nil
	a.bg.Add(1)
	go func() {
		defer a.bg.Done()
		_, err := anim.ConvertLottie(a.ctx, src)
		coreglib.IdleAdd(func() {
			switch {
			case err == nil:
				done()
				return
			case errors.Is(err, anim.ErrNoRenderer):
				log.Printf("figurinha Lottie parada: %v", err)
			case a.ctx.Err() == nil:
				log.Printf("figurinha Lottie %s: %v", src, err)
			}
			a.lottieTried[src] = err
			if fail != nil {
				fail(err)
			}
		})
	}()
}

// firstFrameTexture: textura estática com o primeiro quadro do WebP animado em w×h (nil se
// o arquivo não abrir: corrompido, grande demais).
func firstFrameTexture(path string, w, h int) *gdk.Texture {
	d, err := anim.Open(path, w, h)
	if err != nil {
		return nil
	}
	defer d.Close()
	pix, _, err := d.Next()
	if err != nil {
		return nil
	}
	dw, dh := d.Size()
	b := append([]byte(nil), unsafe.Slice((*byte)(pix), dw*dh*4)...)
	mt := gdk.NewMemoryTexture(dw, dh, gdk.MemoryR8G8B8A8Premultiplied, glib.NewBytes(b), uint(dw*4))
	return &mt.Texture
}
