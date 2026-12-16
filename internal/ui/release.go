package ui

import (
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// Liberação explícita de widgets.
//
// O gotk4 mantém o wrapper Go de um objeto "forte" enquanto o GTK tem outras
// referências a ele (ex.: o pai). Se um sinal de um widget filho captura o
// wrapper de um ancestral (ou a própria linha da mensagem), forma-se um ciclo
// que passa pela posse nativa do GTK e o GC do Go nunca consegue quebrar: a
// árvore inteira vaza. releaseTree desconecta os closures e solta as
// referências do gotk4 de toda a subárvore, e o GTK libera tudo normalmente.
//
// Depois de releaseTree, nenhum wrapper daquela subárvore pode ser usado.

// releaseTree libera w e todos os descendentes (e seus controladores).
func releaseTree(w gtk.Widgetter) {
	if w == nil {
		return
	}
	releaseChildren(w)
	coreglib.Destroy(w)
}

// releaseChildren libera os descendentes e controladores de w, mas não o próprio w.
func releaseChildren(w gtk.Widgetter) {
	base := gtk.BaseWidget(w)
	for c := base.FirstChild(); c != nil; {
		next := gtk.BaseWidget(c).NextSibling()
		releaseTree(c)
		c = next
	}
	lm := base.ObserveControllers()
	if lm == nil {
		return
	}
	n := lm.NItems()
	objs := make([]*coreglib.Object, 0, n)
	for i := uint(0); i < n; i++ {
		if o := lm.Item(i); o != nil {
			objs = append(objs, o)
		}
	}
	coreglib.Destroy(lm)
	for _, o := range objs {
		coreglib.Destroy(o)
	}
}

// closeWindow esconde a janela e, fora do sinal atual, destrói e libera tudo.
func (a *App) closeWindow(win *gtk.Window) {
	a.runCloseHook(win)
	win.SetVisible(false)
	coreglib.IdleAdd(func() {
		releaseChildren(win)
		win.Destroy()
		coreglib.Destroy(win)
		a.scheduleFreeMemory()
	})
}

// releaseLater libera a subárvore na próxima volta do laço principal (seguro mesmo
// quando chamado de dentro de um sinal de um widget dessa subárvore).
func (a *App) releaseLater(w gtk.Widgetter) {
	a.trash = append(a.trash, w)
	if len(a.trash) == 1 {
		coreglib.IdleAdd(func() {
			t := a.trash
			a.trash = nil
			for _, w := range t {
				releaseTree(w)
			}
		})
	}
}

// dropFocus tira o foco do teclado de dentro de w. Chamar antes de esconder ou remover um
// widget com campo de texto: o GTK guarda o foco de uma árvore escondida e ela inteira vaza.
func (a *App) dropFocus(w gtk.Widgetter) {
	if gtk.BaseWidget(w).StateFlags()&gtk.StateFlagFocusWithin != 0 {
		a.win.SetFocus(nil)
	}
}

// removeAll tira e libera todos os filhos de uma Box.
func removeAll(b *gtk.Box) {
	for c := b.FirstChild(); c != nil; c = b.FirstChild() {
		b.Remove(c)
		releaseTree(c)
	}
}

// onWindowClosed registra fn para rodar uma vez quando win for fechada (botão, Esc ou X).
func (a *App) onWindowClosed(win *gtk.Window, fn func()) {
	if a.closeHooks == nil {
		a.closeHooks = map[uintptr]func(){}
	}
	a.closeHooks[objPtr(win)] = fn
}

func (a *App) runCloseHook(win *gtk.Window) {
	k := objPtr(win)
	if fn, ok := a.closeHooks[k]; ok {
		delete(a.closeHooks, k)
		fn()
	}
}
