package ui

import (
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// menuItem é uma entrada de menu de contexto. label vazio = separador.
type menuItem struct {
	label  string
	icon   string
	danger bool
	fn     func()
}

// popup abre um menu de contexto apontando para (x, y) em anchor. top é um widget
// opcional acima das entradas (ex.: fileira de reações). O popover é desmontado ao fechar.
func (a *App) popup(anchor gtk.Widgetter, x, y float64, top gtk.Widgetter, items []menuItem) *gtk.Popover {
	a.closePopup()
	pop := gtk.NewPopover()
	pop.AddCSSClass("wm-pop")
	pop.SetHasArrow(false)
	pop.SetPosition(gtk.PosBottom)
	box := vbox(0)
	box.SetSizeRequest(190, -1)
	if top != nil {
		box.Append(top)
	}
	for _, it := range items {
		if it.label == "" {
			sep := gtk.NewBox(gtk.OrientationHorizontal, 0)
			sep.AddCSSClass("menu-sep")
			box.Append(sep)
			continue
		}
		b := gtk.NewButton()
		b.AddCSSClass("flat")
		b.AddCSSClass("menu-item")
		if it.danger {
			b.AddCSSClass("danger")
		}
		row := hbox(10)
		if it.icon != "" {
			row.Append(icon(it.icon, 15))
		}
		row.Append(label(it.label))
		b.SetChild(row)
		fn := it.fn
		b.ConnectClicked(func() {
			pop.Popdown()
			if fn != nil {
				fn()
			}
		})
		box.Append(b)
	}
	pop.SetChild(box)
	pop.SetParent(anchor)
	r := gdk.NewRectangle(int(x), int(y), 1, 1)
	pop.SetPointingTo(&r)
	released := false
	pop.ConnectClosed(func() {
		coreglib.IdleAdd(func() {
			if released {
				return
			}
			released = true
			if a.curPop == pop {
				a.curPop = nil
			}
			a.dropFocus(pop)
			pop.Unparent()
			releaseTree(pop)
		})
	})
	a.curPop = pop
	pop.Popup()
	return pop
}

// closePopup fecha o menu aberto (antes de destruir linhas, por exemplo).
func (a *App) closePopup() {
	if a.curPop != nil {
		p := a.curPop
		a.curPop = nil
		p.Popdown() // o sinal "closed" desmonta e libera
	}
}
