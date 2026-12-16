package ui

import (
	"math"

	"github.com/diamondburned/gotk4/pkg/cairo"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"whats-go/internal/model"
)

// ticks desenha o status da mensagem: relógio, ✓, ✓✓, ✓✓ azul ou erro.
// Desenho próprio em cairo (sem ícones oficiais), na cor do CSS (.tick / .tick.read).
// A função de desenho não pode capturar o próprio DrawingArea (o gotk4 guarda a
// função num registro global até o widget ser finalizado: seria um ciclo e vazaria).
type ticks struct {
	da *gtk.DrawingArea
	st *model.Status
}

func newTicks() *ticks {
	st := new(model.Status)
	t := &ticks{da: gtk.NewDrawingArea(), st: st}
	t.da.SetContentWidth(17)
	t.da.SetContentHeight(11)
	t.da.SetVAlign(gtk.AlignCenter)
	t.da.AddCSSClass("tick")
	t.da.SetDrawFunc(func(da *gtk.DrawingArea, cr *cairo.Context, w, h int) {
		c := da.Color()
		cr.SetSourceRGBA(float64(c.Red()), float64(c.Green()), float64(c.Blue()), float64(c.Alpha()))
		cr.SetLineWidth(1.45)
		cr.SetLineCap(cairo.LineCapRound)
		cr.SetLineJoin(cairo.LineJoinRound)
		switch *st {
		case model.StatusPending:
			// relógio
			cx, cy, r := 8.0, 5.5, 4.6
			cr.Arc(cx, cy, r, 0, 2*math.Pi)
			cr.Stroke()
			cr.MoveTo(cx, cy-2.8)
			cr.LineTo(cx, cy)
			cr.LineTo(cx+2, cy+1)
			cr.Stroke()
		case model.StatusError:
			cx, cy, r := 8.0, 5.5, 5.0
			cr.Arc(cx, cy, r, 0, 2*math.Pi)
			cr.Fill()
			cr.SetSourceRGBA(1, 1, 1, 1)
			cr.MoveTo(cx, cy-2.8)
			cr.LineTo(cx, cy+0.6)
			cr.Stroke()
			cr.Arc(cx, cy+2.4, 0.7, 0, 2*math.Pi)
			cr.Fill()
		case model.StatusSent:
			check(cr, 3.5)
		default: // entregue, lido, ouvido
			check(cr, 0.5)
			// segundo tique (só a perna longa e parte da curta)
			cr.MoveTo(8.2, 8.6)
			cr.LineTo(9.4, 9.6)
			cr.LineTo(16.0, 1.6)
			cr.Stroke()
		}
	})
	return t
}

func check(cr *cairo.Context, x float64) {
	cr.MoveTo(x+0.5, 5.6)
	cr.LineTo(x+3.9, 9.3)
	cr.LineTo(x+10.5, 1.6)
	cr.Stroke()
}

func (t *ticks) set(st model.Status) {
	*t.st = st
	t.da.RemoveCSSClass("read")
	t.da.RemoveCSSClass("error")
	switch st {
	case model.StatusRead, model.StatusPlayed:
		t.da.AddCSSClass("read")
	case model.StatusError:
		t.da.AddCSSClass("error")
	}
	t.da.QueueDraw()
}
