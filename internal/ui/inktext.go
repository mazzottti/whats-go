package ui

import (
	"math"

	"github.com/diamondburned/gotk4/pkg/cairo"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"
	"github.com/diamondburned/gotk4/pkg/pangocairo"
)

// inkText é um texto curto (contador, iniciais, sigla) centrado pela TINTA: a caixa dos
// traços que o Pango desenha, e não a caixa lógica da linha, que é o que o GtkLabel centra.
// Na caixa lógica entra o espaço do descendente, que dígitos e maiúsculas não usam: o texto
// ficava ~0,1 em acima do centro, e glifos assimétricos ("1", "J") ficavam de lado.
// Fundo, borda, cor e fonte vêm do CSS do próprio widget (como num GtkLabel).
// A função de desenho não captura o DrawingArea (ver ticks.go): usa o parâmetro.
type inkText struct {
	da     *gtk.DrawingArea
	markup *string
}

func newInkText(classes ...string) *inkText {
	t := &inkText{da: gtk.NewDrawingArea(), markup: new(string)}
	for _, c := range classes {
		t.da.AddCSSClass(c)
	}
	m := t.markup
	t.da.SetDrawFunc(func(da *gtk.DrawingArea, cr *cairo.Context, w, h int) {
		if *m == "" {
			return
		}
		l := da.CreatePangoLayout("")
		l.SetMarkup(*m)
		ink, logical := l.Extents()
		// confere a largura com o estilo já aplicado (ao trocar o texto o widget pode
		// ainda não ter o CSS); se mudou, corrige no próximo ciclo
		if lw := ceilPU(logical.Width()); lw != da.ContentWidth() {
			coreglib.IdleAdd(func() { da.SetContentWidth(lw) })
		}
		c := da.Color()
		cr.SetSourceRGBA(float64(c.Red()), float64(c.Green()), float64(c.Blue()), float64(c.Alpha()))
		cr.MoveTo((float64(w)-pu(ink.Width()))/2-pu(ink.X()), (float64(h)-pu(ink.Height()))/2-pu(ink.Y()))
		pangocairo.ShowLayout(cr, l)
	})
	return t
}

// pu converte unidades do Pango em pixels lógicos.
func pu(v int) float64 { return float64(v) / pango.SCALE }

func ceilPU(v int) int { return int(math.Ceil(pu(v))) }

// setMarkup troca o texto (marcação Pango).
func (t *inkText) setMarkup(m string) {
	if *t.markup == m {
		return
	}
	*t.markup = m
	w := 0
	if m != "" { // largura mínima = largura lógica do texto (o CSS soma o padding)
		l := t.da.CreatePangoLayout("")
		l.SetMarkup(m)
		_, logical := l.Extents()
		w = ceilPU(logical.Width())
	}
	t.da.SetContentWidth(w)
	t.da.QueueDraw()
}

func (t *inkText) setText(s string) { t.setMarkup(escape(s)) }

// text devolve o texto sem marcação (para o autoteste).
func (t *inkText) text() string {
	_, s, _, _ := pango.ParseMarkup(*t.markup, 0)
	return s
}
