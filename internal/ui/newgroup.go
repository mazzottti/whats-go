package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

// newGroupUI: escolher participantes → nome → criar → abre a conversa.
type newGroupUI struct {
	win    *gtk.Window
	stack  *gtk.Stack
	pick   *pickUI
	next   *gtk.Button
	name   *gtk.Entry
	create *gtk.Button
	who    *gtk.Label
	busy   bool
}

func (a *App) showNewGroup() {
	ex := a.ex()
	if ex == nil {
		return
	}
	u := &newGroupUI{}
	win, body := a.newDialog(i18n.T("Novo grupo"), 440, 640)
	u.win = win
	u.stack = gtk.NewStack()
	u.stack.SetVExpand(true)
	u.stack.SetTransitionType(gtk.StackTransitionTypeSlideLeftRight)
	body.Append(u.stack)

	// passo 1: participantes
	step1 := vbox(0)
	join := infoRow("insert-link-symbolic", i18n.T("Entrar em um grupo com link de convite"), nil, nil, func() {
		a.closeWindow(win)
		a.showJoinLink()
	})
	join.AddCSSClass("dialog-row")
	step1.Append(join)
	step1.Append(label(i18n.T("Adicionar participantes"), "info-label", "dialog-sub"))
	u.stack.AddNamed(step1, "pick")

	// passo 2: nome
	step2 := vbox(16, "dialog-body")
	gav := newAvatar(120)
	gav.setIcon("system-users-symbolic")
	gav.box.AddCSSClass("group-new-avatar")
	step2.Append(gav.box)
	u.name = gtk.NewEntry()
	u.name.SetMaxLength(100)
	u.name.SetPlaceholderText(i18n.T("Nome do grupo"))
	u.name.AddCSSClass("wg-search")
	setAccessibleLabel(u.name, i18n.T("Nome do grupo"))
	step2.Append(u.name)
	u.who = wrapped("", "info-label")
	step2.Append(u.who)
	sp := vbox(0)
	sp.SetVExpand(true)
	step2.Append(sp)
	row := hbox(10)
	row.SetHAlign(gtk.AlignEnd)
	back := gtk.NewButtonWithLabel(i18n.T("Voltar"))
	back.AddCSSClass("secondary")
	back.ConnectClicked(func() { u.stack.SetVisibleChildName("pick") })
	u.create = gtk.NewButtonWithLabel(i18n.T("Criar grupo"))
	u.create.AddCSSClass("primary")
	u.create.SetSensitive(false)
	row.Append(back)
	row.Append(u.create)
	step2.Append(row)
	u.stack.AddNamed(step2, "name")
	u.name.ConnectChanged(func() { u.create.SetSensitive(strings.TrimSpace(u.name.Text()) != "" && !u.busy) })
	u.name.ConnectActivate(func() { u.doCreate(a) })
	u.create.ConnectClicked(func() { u.doCreate(a) })

	inBackground(func() ([]model.Contact, error) { return a.be.Contacts() }, func(cs []model.Contact, err error) {
		if a.dlg.newGroup != u {
			return
		}
		if err != nil {
			a.showError("listar os contatos", err)
			a.closeWindow(win)
			return
		}
		u.pick = a.pickList(step1, contactItems(a, cs, nil), true, nil)
		foot := hbox(10, "dialog-body")
		count := label(selectedText(0), "dim")
		count.SetHExpand(true)
		foot.Append(count)
		u.next = gtk.NewButtonWithLabel(i18n.T("Avançar"))
		u.next.AddCSSClass("primary")
		u.next.SetSensitive(false)
		for _, cb := range u.pick.checks {
			cb.ConnectToggled(func() {
				n := len(u.pick.selected())
				u.next.SetSensitive(n > 0)
				count.SetText(selectedText(n))
			})
		}
		u.next.ConnectClicked(func() { u.toName() })
		foot.Append(u.next)
		step1.Append(foot)
		u.pick.search.GrabFocus()
	})
	a.onWindowClosed(win, func() {
		if a.dlg.newGroup == u {
			a.dlg.newGroup = nil
		}
	})
	a.dlg.newGroup = u
	win.Present()
}

func (u *newGroupUI) toName() {
	sel := u.pick.selected()
	if len(sel) == 0 {
		return
	}
	names := make([]string, 0, len(sel))
	for _, it := range sel {
		names = append(names, firstName(it.name))
	}
	u.who.SetText(fmt.Sprintf(i18n.T("Participantes: %s e você"), strings.Join(names, ", ")))
	u.stack.SetVisibleChildName("name")
	u.name.GrabFocus()
}

func (u *newGroupUI) doCreate(a *App) {
	ex := a.ex()
	name := strings.TrimSpace(u.name.Text())
	if name == "" || u.busy || u.pick == nil {
		return
	}
	sel := u.pick.selected()
	jids := make([]string, len(sel))
	for i, it := range sel {
		jids[i] = it.jid
	}
	u.busy = true
	u.create.SetSensitive(false)
	u.create.SetLabel(i18n.T("Criando…"))
	inBackground(func() (string, error) {
		ctx, cancel := a.opCtx(60 * time.Second)
		defer cancel()
		return ex.CreateGroup(ctx, name, jids)
	}, func(jid string, err error) {
		closed := a.dlg.newGroup != u
		if jid == "" {
			a.showError("criar o grupo", err)
			if !closed {
				u.busy = false
				u.create.SetLabel(i18n.T("Criar grupo"))
				u.create.SetSensitive(true)
			}
			return
		}
		if err != nil { // criado, mas com aviso (ex.: alguém não pôde ser adicionado)
			a.showError("adicionar todos os participantes", err)
		}
		if !closed {
			a.closeWindow(u.win)
			a.dlg.newGroup = nil
		}
		a.openOrCreate(jid, name, true)
	})
}

// joinUI: entrar em grupo colando o link de convite.
type joinUI struct {
	win   *gtk.Window
	entry *gtk.Entry
	btn   *gtk.Button
	busy  bool
}

func (a *App) showJoinLink() {
	ex := a.ex()
	if ex == nil {
		return
	}
	u := &joinUI{}
	win, body := a.newDialog(i18n.T("Entrar em um grupo"), 460, -1)
	u.win = win
	body.AddCSSClass("dialog-body")
	body.SetSpacing(14)
	body.Append(wrapped(i18n.T("Cole o link de convite que você recebeu (https://chat.whatsapp.com/…)."), "info-value"))
	u.entry = gtk.NewEntry()
	u.entry.SetPlaceholderText("https://chat.whatsapp.com/…")
	u.entry.AddCSSClass("wg-search")
	setAccessibleLabel(u.entry, i18n.T("Link de convite"))
	body.Append(u.entry)
	row := hbox(10)
	row.SetHAlign(gtk.AlignEnd)
	u.btn = gtk.NewButtonWithLabel(i18n.T("Entrar no grupo"))
	u.btn.AddCSSClass("primary")
	row.Append(u.btn)
	body.Append(row)
	do := func() {
		link := strings.TrimSpace(u.entry.Text())
		if link == "" || u.busy {
			return
		}
		u.busy = true
		u.btn.SetSensitive(false)
		inBackground(func() (string, error) {
			ctx, cancel := a.opCtx(60 * time.Second)
			defer cancel()
			return ex.JoinGroupLink(ctx, link)
		}, func(jid string, err error) {
			closed := a.dlg.join != u
			if err != nil {
				a.showError("entrar no grupo", err)
				if !closed {
					u.busy = false
					u.btn.SetSensitive(true)
				}
				return
			}
			if !closed {
				a.closeWindow(win)
				a.dlg.join = nil
			}
			a.openOrCreate(jid, "", true)
		})
	}
	u.entry.ConnectActivate(do)
	u.btn.ConnectClicked(do)
	a.onWindowClosed(win, func() {
		if a.dlg.join == u {
			a.dlg.join = nil
		}
	})
	a.dlg.join = u
	win.Present()
	u.entry.GrabFocus()
}

// --- nova conversa por número ------------------------------------------------------

// checkPhoneChat consulta o número (CheckPhone) e abre a conversa, ou avisa que não tem WhatsApp.
func (a *App) checkPhoneChat(num string, win *gtk.Window, btn *gtk.Button) {
	ex := a.ex()
	num = strings.TrimSpace(num)
	if ex == nil || num == "" {
		return
	}
	btn.SetSensitive(false)
	type res struct {
		jid string
		ok  bool
	}
	inBackground(func() (res, error) {
		ctx, cancel := a.opCtx(30 * time.Second)
		defer cancel()
		j, ok, err := ex.CheckPhone(ctx, num)
		return res{j, ok}, err
	}, func(r res, err error) {
		open := a.dlg.newChatWin == win
		if open {
			btn.SetSensitive(true)
		}
		if err != nil {
			a.showError("consultar o número", err)
			return
		}
		if !r.ok || r.jid == "" {
			a.toast.show(fmt.Sprintf(i18n.T("O número %s não está no WhatsApp"), num))
			return
		}
		if open {
			a.closeWindow(win)
			a.dlg.newChat, a.dlg.newChatWin, a.dlg.newChatPhone, a.dlg.newChatGo = nil, nil, nil, nil
		}
		a.openOrCreate(r.jid, a.nameForJID(r.jid), false)
	})
}

// nameForJID: nome conhecido pelo backend ou o número formatado.
func (a *App) nameForJID(jid string) string {
	if n := a.be.DisplayName(jid); n != "" && n != jid && !strings.HasPrefix(n, "+") {
		return n
	}
	return phoneOf(jid)
}
