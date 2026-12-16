package ui

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

// Nota sobre o contato (ou grupo), só local: seção "Sua nota" nos dados da conversa e uma
// linha "Nota: …" logo abaixo do cabeçalho da conversa. A linha só é montada quando há nota
// e não foi fechada; o editor só existe enquanto a nota está sendo editada.

const (
	noteHint       = "Só aparece para você."
	noteBarTooltip = "Abrir a nota nos dados da conversa"
)

// --- linha na conversa -------------------------------------------------------------

type noteBar struct {
	cv   *chatView
	box  *gtk.Box // nil = não montada
	text *gtk.Label
	jid  string
}

// load mostra (ou tira) a linha da nota da conversa jid ("" = conversa fechada).
func (nb *noteBar) load(jid string) {
	var n *model.ContactNote
	if jid != "" {
		n, _ = nb.cv.a.st.ContactNote(jid)
	}
	if n == nil || n.Hidden {
		nb.unmount()
		return
	}
	nb.jid = jid
	if nb.box == nil {
		nb.mount()
	}
	nb.text.SetText(oneLine(n.Text))
}

func (nb *noteBar) mount() {
	a := nb.cv.a
	nb.box = hbox(8, "cnote-bar")
	key := label(i18n.T("Nota:"), "cnote-bar-key")
	key.SetVAlign(gtk.AlignCenter)
	nb.box.Append(key)
	nb.text = ellipsized("", "cnote-bar-text")
	nb.text.SetHExpand(true)
	nb.text.SetVAlign(gtk.AlignCenter)
	nb.box.Append(nb.text)
	nb.box.SetTooltipText(i18n.T(noteBarTooltip))
	clickable(nb.box, func() { a.showContactNote(nb.jid) })
	x := iconButton("window-close-symbolic", i18n.T("Esconder a nota nesta conversa"), func() {
		jid := nb.jid
		if err := a.st.HideContactNoteBar(jid); err != nil {
			a.showError("esconder a nota", err)
			return
		}
		nb.load(jid)
	})
	x.AddCSSClass("cnote-bar-close")
	nb.box.Append(x)
	nb.cv.topBars.Append(nb.box)
}

func (nb *noteBar) unmount() {
	nb.jid = ""
	if nb.box == nil {
		return
	}
	nb.cv.topBars.Remove(nb.box)
	nb.cv.a.releaseLater(nb.box) // pode vir do clique no próprio ×
	nb.box, nb.text = nil, nil
}

// --- seção "Sua nota" nos dados da conversa -------------------------------------

type noteSection struct {
	p    *infoPanel
	jid  string
	box  *gtk.Box
	acts *gtk.Box // "Apagar" e "Editar" no título (só com nota e fora do editor)
	body *gtk.Box // vazio (Adicionar nota), nota ou editor
	hint *gtk.Label
	// editor (só enquanto edita)
	tv    *gtk.TextView
	count *gtk.Label
	save  *gtk.Button
}

// appendNote põe a seção da nota no painel (depois do topo).
func (p *infoPanel) appendNote(jid string) {
	s := &noteSection{p: p, jid: jid, box: vbox(8, "info-section", "cnote-section")}
	head := hbox(8)
	t := label(i18n.T("Sua nota"), "cnote-title")
	t.SetHExpand(true)
	t.SetVAlign(gtk.AlignCenter)
	head.Append(t)
	s.acts = hbox(4)
	for _, b := range []struct {
		label string
		fn    func()
	}{{"Apagar", s.askDelete}, {"Editar", s.startEdit}} {
		btn := gtk.NewButtonWithLabel(i18n.T(b.label))
		btn.AddCSSClass("flat")
		btn.AddCSSClass("cnote-link")
		btn.SetVAlign(gtk.AlignCenter)
		btn.ConnectClicked(b.fn)
		s.acts.Append(btn)
	}
	head.Append(s.acts)
	s.box.Append(head)
	s.body = vbox(8)
	s.box.Append(s.body)
	s.hint = label(i18n.T(noteHint), "cnote-hint")
	s.box.Append(s.hint)
	p.note = s
	s.show()
	p.body.Append(s.box)
}

// show mostra a nota gravada (ou "Adicionar nota"), descartando o editor.
func (s *noteSection) show() {
	a := s.p.a
	if s.tv != nil {
		a.dropFocus(s.body)
	}
	s.tv, s.count, s.save = nil, nil, nil
	s.clearBody()
	n, err := a.st.ContactNote(s.jid)
	if err != nil || n == nil {
		add := gtk.NewButtonWithLabel(i18n.T("Adicionar nota"))
		add.AddCSSClass("flat")
		add.AddCSSClass("cnote-add")
		add.SetHAlign(gtk.AlignStart)
		add.ConnectClicked(s.startEdit)
		s.body.Append(add)
		s.acts.SetVisible(false)
		s.hint.SetVisible(false)
		return
	}
	v := wrapped(n.Text, "cnote-text")
	v.SetSelectable(true)
	box := vbox(0, "cnote-box")
	box.Append(v)
	s.body.Append(box)
	s.acts.SetVisible(true)
	s.hint.SetVisible(true)
}

// clearBody tira o conteúdo; libera na próxima volta do laço (pode vir do clique num botão dele).
func (s *noteSection) clearBody() {
	for c := s.body.FirstChild(); c != nil; c = s.body.FirstChild() {
		s.body.Remove(c)
		s.p.a.releaseLater(c)
	}
}

// startEdit troca a nota pelo editor (texto atual, salvar e cancelar).
func (s *noteSection) startEdit() {
	a := s.p.a
	cur := ""
	if n, _ := a.st.ContactNote(s.jid); n != nil {
		cur = n.Text
	}
	s.clearBody()
	s.acts.SetVisible(false)
	s.hint.SetVisible(true)
	s.tv = gtk.NewTextView()
	s.tv.SetWrapMode(gtk.WrapWordChar)
	s.tv.SetAcceptsTab(false)
	s.tv.AddCSSClass("cnote-edit")
	setAccessibleLabel(s.tv, i18n.T("Sua nota"))
	buf := s.tv.Buffer()
	buf.SetText(cur)
	s.body.Append(s.tv)
	row := hbox(8)
	s.count = label("", "cnote-count")
	s.count.SetHExpand(true)
	s.count.SetVAlign(gtk.AlignCenter)
	row.Append(s.count)
	cancel := gtk.NewButtonWithLabel(i18n.T("Cancelar"))
	cancel.AddCSSClass("secondary")
	cancel.ConnectClicked(s.show)
	row.Append(cancel)
	s.save = gtk.NewButtonWithLabel(i18n.T("Salvar"))
	s.save.AddCSSClass("primary")
	s.save.ConnectClicked(s.commit)
	row.Append(s.save)
	s.body.Append(row)
	buf.ConnectChanged(s.updateCount)
	s.updateCount()
	kc := gtk.NewEventControllerKey()
	kc.ConnectKeyPressed(func(keyval, _ uint, state gdk.ModifierType) bool {
		switch {
		case keyval == gdk.KEY_Escape:
			s.show()
			return true
		case (keyval == gdk.KEY_Return || keyval == gdk.KEY_KP_Enter) && state&gdk.ControlMask != 0:
			s.commit()
			return true
		}
		return false
	})
	s.tv.AddController(kc)
	s.tv.GrabFocus()
}

func (s *noteSection) text() string {
	buf := s.tv.Buffer()
	st, en := buf.Bounds()
	return buf.Text(st, en, false)
}

// updateCount mostra quantos caracteres restam e bloqueia salvar acima do limite.
func (s *noteSection) updateCount() {
	if s.tv == nil {
		return
	}
	n := utf8.RuneCountInString(strings.TrimSpace(s.text()))
	s.count.SetText(fmt.Sprintf("%d/%d", n, model.MaxContactNote))
	over := n > model.MaxContactNote
	if over {
		s.count.AddCSSClass("over")
	} else {
		s.count.RemoveCSSClass("over")
	}
	s.save.SetSensitive(!over)
}

// commit grava (vazio apaga) e volta a mostrar a nota.
func (s *noteSection) commit() {
	if s.tv == nil || !s.save.Sensitive() {
		return
	}
	s.put(model.CleanContactNote(s.text()))
}

// askDelete apaga a nota depois de confirmar.
func (s *noteSection) askDelete() {
	s.p.a.confirm(i18n.T("Apagar nota"), i18n.T("A nota será apagada deste computador. Não dá para desfazer."), i18n.T("Apagar"),
		func() { s.put("") })
}

// put grava text ("" apaga) e atualiza a seção e a linha da conversa.
func (s *noteSection) put(text string) {
	a := s.p.a
	changed, err := a.st.SetContactNote(s.jid, text, time.Now().Unix())
	if err != nil {
		a.showError("salvar a nota", err)
		return
	}
	if a.info.note == s { // o painel pode ter fechado durante a confirmação
		s.show()
	}
	if changed {
		if text == "" {
			a.toast.show(i18n.T("Nota apagada"))
		}
		a.contactNoteChanged(s.jid)
	}
}

// --- ligações ----------------------------------------------------------------------

// contactNoteChanged atualiza a linha da conversa e a seção do painel (jid "" = todas).
func (a *App) contactNoteChanged(jid string) {
	if a.chat.jid != "" && (jid == "" || jid == a.chat.jid) {
		a.chat.note.load(a.chat.jid)
	}
	if s := a.info.note; s != nil && s.tv == nil && (jid == "" || jid == s.jid) {
		s.show() // não atrapalha uma edição em curso
	}
}

// showContactNote abre os dados da conversa jid com a nota à vista.
func (a *App) showContactNote(jid string) {
	if jid == "" || jid != a.chat.jid || a.chat.chat == nil {
		return
	}
	if !a.info.visible() || a.info.jid != jid || a.info.note == nil {
		a.info.show(a.chat.chat)
	}
	s := a.info.note
	if s == nil {
		return
	}
	coreglib.IdleAdd(func() {
		if a.info.note != s {
			return
		}
		if vp, ok := a.info.body.Parent().(*gtk.Viewport); ok {
			// nil = rolagem padrão; um gtk.NewScrollInfo() aqui seria liberado duas vezes (pelo GTK,
			// que fica com ele, e pelo finalizador da gotk4) e derrubaria o app
			vp.ScrollTo(s.box, nil)
		}
	})
}

// shotNote grava uma nota de exemplo na conversa aberta e abre os dados nela (capturas).
func (a *App) shotNote(edit bool) {
	jid := a.chat.jid
	if jid == "" {
		return
	}
	_, _ = a.st.SetContactNote(jid, "Dono da Oficina Central.\nPrefere falar de manhã.\nFilha se chama Júlia.", time.Now().Unix()) // i18n: não traduz
	a.contactNoteChanged(jid)
	a.showContactNote(jid)
	if s := a.info.note; edit && s != nil {
		s.startEdit()
	}
}
