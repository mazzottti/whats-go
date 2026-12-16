package ui

/*
#cgo pkg-config: gobject-2.0
#include <glib-object.h>
#include <stdint.h>

static int wm_alive;
static void wm_gone(gpointer data, GObject *o) { wm_alive--; }
static void wm_watch(uintptr_t p) { wm_alive++; g_object_weak_ref((GObject *)p, wm_gone, NULL); }
static int wm_alive_count(void) { return wm_alive; }
*/
import "C"

import (
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"whats-go/internal/model"
)

// watchAlive acompanha a destruição de w pelo GTK (aliveCount desconta quando ele some).
func watchAlive(w gtk.Widgetter) { C.wm_watch(C.uintptr_t(objPtr(w))) }

func aliveCount() int { return int(C.wm_alive_count()) }

// release confere que o GTK destrói mesmo o que foi fechado com o foco do teclado dentro:
// um foco esquecido prende a árvore inteira, e o RSS só mostra isso depois de muitas vezes.
func (t *uiTest) release() {
	a := t.a
	focused := func(w gtk.Widgetter) bool { return gtk.BaseWidget(w).StateFlags()&gtk.StateFlagFocusWithin != 0 }
	// one abre algo com foco, observa o widget devolvido por open e fecha.
	one := func(name string, open func() gtk.Widgetter, close func()) {
		var w gtk.Widgetter
		var base C.int // presos de casos anteriores, já acusados
		t.do("liberação com foco: "+name, func() { w = open() })
		t.wait(name+": sem foco no campo", 2000, func() bool { return w != nil && focused(w) })
		t.do("", func() {
			base = C.wm_alive_count()
			if w != nil {
				C.wm_watch(C.uintptr_t(objPtr(w)))
			}
			w = nil
			close()
		})
		t.wait(name+": fechou com o foco dentro e não foi liberado", 6000, func() bool { return C.wm_alive_count() <= base })
	}
	t.do("", a.closePanels)
	one("detalhe da tarefa", func() gtk.Widgetter {
		a.showTasks()
		d := a.dlg.tasks.detail
		d.grow.tv.GrabFocus()
		return d.box
	}, func() { a.dlg.tasks.closeDetail(a) })
	one("painel de tarefas", func() gtk.Widgetter {
		a.showTasks()
		a.dlg.tasks.entry.GrabFocus()
		return a.dlg.tasks.p.box
	}, a.closePanels)
	one("linha da lista de tarefas", func() gtk.Widgetter {
		a.showTasks()
		row := a.dlg.tasks.pendList.RowAtIndex(0)
		row.GrabFocus()
		return row
	}, func() { a.handleEvent(model.EvTasks{}) })
	t.do("", a.closePanels)
	one("caixinha de texto", func() gtk.Widgetter {
		a.askText(a.sidebar.box, "Teste", "", "Salvar", func(string) {})
		return a.dlg.askEntry
	}, a.closePopup)
	one("nome do grupo", func() gtk.Widgetter {
		a.openChat(stFamilia, nil)
		a.info.show(a.chat.chat)
		a.info.nameStk.SetVisibleChildName("edit")
		a.info.nameEntry.GrabFocus()
		return a.info.nameEntry
	}, a.info.hide)
	one("nova conversa", func() gtk.Widgetter {
		a.showNewChat()
		a.dlg.newChatPhone.GrabFocus()
		return a.dlg.newChatPhone
	}, func() { a.closeWindow(a.dlg.newChatWin) })
	one("seletor de figurinhas", func() gtk.Widgetter {
		a.openChat(stFamilia, nil)
		c := a.chat.composer
		c.openStickers()
		c.picker.catBtns[catTop].GrabFocus()
		return c.picker.pop
	}, func() { a.chat.composer.closePickers() })
	t.do("", a.closeChat)
}
