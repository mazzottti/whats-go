package ui

import (
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

const (
	maxMyName  = 25  // limite do WhatsApp para o nome
	maxMyAbout = 139 // limite do recado
)

// profileUI é o painel do perfil próprio (coluna esquerda).
type profileUI struct {
	panel             *sidePanel
	av                *avatar
	name, about       *gtk.Entry
	nameN, aboutN     *gtk.Label
	phone             *gtk.Label
	rmPhoto           *gtk.Button
	prof              *model.Profile
	loaded            bool
	closed            bool
	saveName, saveAbt func()
}

func (a *App) showProfile() {
	ex := a.ex()
	if ex == nil {
		return
	}
	if u := a.dlg.profile; u != nil && !u.closed {
		u.panel.raise()
		return
	}
	u := &profileUI{}
	// aberto a partir das configurações: empilha (seta de voltar leva de volta a elas)
	nested := a.topPanel() != nil && a.topPanel().kind == "settings"
	u.panel = a.openPanel("profile", i18n.T("Perfil"), nested)
	body := u.panel.body
	sc := gtk.NewScrolledWindow()
	sc.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	sc.SetVExpand(true)
	col := vbox(0)
	sc.SetChild(col)
	body.Append(sc)

	top := vbox(12, "info-section", "info-top")
	u.av = newAvatar(160)
	u.av.box.SetHAlign(gtk.AlignCenter)
	u.av.set(a, a.be.SelfJID(), "", "")
	top.Append(u.av.box)
	pb := hbox(10)
	pb.SetHAlign(gtk.AlignCenter)
	ch := gtk.NewButtonWithLabel(i18n.T("Trocar foto"))
	ch.AddCSSClass("secondary")
	ch.ConnectClicked(func() { a.pickImage(i18n.T("Foto do perfil"), func(p string) { u.setPhoto(a, p) }) })
	u.rmPhoto = gtk.NewButtonWithLabel(i18n.T("Remover"))
	u.rmPhoto.AddCSSClass("secondary")
	u.rmPhoto.SetVisible(false)
	u.rmPhoto.ConnectClicked(func() {
		a.confirm(i18n.T("Remover a foto do perfil?"), "", i18n.T("Remover"), func() { u.setPhoto(a, "") })
	})
	pb.Append(ch)
	pb.Append(u.rmPhoto)
	top.Append(pb)
	col.Append(top)

	field := func(title, hint string, max int, save func(string)) (*gtk.Entry, *gtk.Label, func()) {
		title = i18n.T(title)
		sec := vbox(6, "info-section")
		sec.Append(label(title, "info-label", "accent"))
		row := hbox(8)
		e := gtk.NewEntry()
		e.SetMaxLength(max)
		e.SetHExpand(true)
		e.AddCSSClass("wm-search")
		e.SetSensitive(false)
		setAccessibleLabel(e, title)
		row.Append(e)
		n := label(fmt.Sprintf("0/%d", max), "dim3", "char-count")
		n.SetVAlign(gtk.AlignCenter)
		row.Append(n)
		do := func() { save(e.Text()) }
		ok := iconButton("object-select-symbolic", i18n.T("Salvar"), do)
		row.Append(ok)
		sec.Append(row)
		if hint != "" {
			sec.Append(wrapped(i18n.T(hint), "info-label"))
		}
		e.ConnectChanged(func() { n.SetText(fmt.Sprintf("%d/%d", utf8.RuneCountInString(e.Text()), max)) })
		e.ConnectActivate(do)
		col.Append(sec)
		return e, n, do
	}
	u.name, u.nameN, u.saveName = field("Seu nome", "Esse nome aparece para quem não tem você na agenda.", maxMyName, func(v string) { u.save(a, "name", v) })
	u.about, u.aboutN, u.saveAbt = field("Recado", "", maxMyAbout, func(v string) { u.save(a, "about", v) })
	ps := vbox(6, "info-section")
	ps.Append(label(i18n.T("Telefone"), "info-label", "accent"))
	u.phone = label(phoneOf(a.be.SelfJID()), "info-value")
	u.phone.SetSelectable(true)
	ps.Append(u.phone)
	col.Append(ps)

	u.panel.onClose(func() {
		u.closed = true
		if a.dlg.profile == u {
			a.dlg.profile = nil
		}
	})
	a.dlg.profile = u
	u.load(a)
}

// load lê o perfil próprio (fora da thread principal) e preenche os campos.
func (u *profileUI) load(a *App) {
	ex := a.ex()
	inBackground(func() (*model.Profile, error) {
		ctx, cancel := a.opCtx(30 * time.Second)
		defer cancel()
		return ex.MyProfile(ctx)
	}, func(p *model.Profile, err error) {
		if u.closed {
			return
		}
		if err != nil || p == nil {
			a.showError("ler o perfil", err)
			return
		}
		u.prof, u.loaded = p, true
		u.name.SetText(p.Name)
		u.about.SetText(p.About)
		u.name.SetSensitive(true)
		u.about.SetSensitive(true)
		if p.Phone != "" {
			u.phone.SetText(p.Phone)
		}
		path := existingPath(p.Avatar)
		u.av.set(a, p.JID, orStr(p.Name, i18n.T("Você")), path)
		u.rmPhoto.SetVisible(path != "")
	})
}

func (u *profileUI) save(a *App, what, v string) {
	ex := a.ex()
	if what == "name" && utf8.RuneCountInString(v) == 0 {
		a.toast.show(i18n.T("O nome não pode ficar vazio"))
		return
	}
	act, done := "trocar o nome", "Nome atualizado"
	if what == "about" {
		act, done = "trocar o recado", "Recado atualizado"
	}
	a.runThen(act, func() error {
		ctx, cancel := a.opCtx(60 * time.Second)
		defer cancel()
		if what == "name" {
			return ex.SetMyName(ctx, v)
		}
		return ex.SetMyAbout(ctx, v)
	}, func() {
		a.toast.show(i18n.T(done))
		a.rail.loadMe()
		if !u.closed && u.prof != nil {
			if what == "name" {
				u.prof.Name = v
			} else {
				u.prof.About = v
			}
		}
	})
}

func (u *profileUI) setPhoto(a *App, path string) {
	ex := a.ex()
	a.runThen("trocar a foto do perfil", func() error {
		ctx, cancel := a.opCtx(60 * time.Second)
		defer cancel()
		return ex.SetMyAvatar(ctx, path)
	}, func() {
		if path == "" {
			a.toast.show(i18n.T("Foto removida"))
		} else {
			a.toast.show(i18n.T("Foto do perfil atualizada"))
		}
		a.rail.loadMe()
		if !u.closed {
			u.load(a)
		}
	})
}
