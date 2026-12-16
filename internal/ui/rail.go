package ui

import (
	"fmt"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

// Ícones próprios do trilho (icons/*.svg).
const (
	iconChats   = "wm-chats-symbolic"
	iconNewChat = "wm-new-chat-symbolic"
	iconStatus  = "wm-status-symbolic"
	iconArchive = "wm-archive-symbolic"
)

// rail é o trilho de navegação à esquerda, só com ícones: Conversas, Status e Arquivadas,
// um divisor e Tarefas em cima; Configurações e a foto do próprio usuário embaixo. Ele não
// cria nem destrói a lista de conversas: só troca o que a coluna esquerda (a.left) mostra.
type rail struct {
	a      *App
	box    *gtk.Box
	btns   map[string]*gtk.Button
	me     *gtk.Button
	meAv   *avatar
	meGen  int
	active string
}

func newRail(a *App) *rail {
	r := &rail{a: a, btns: map[string]*gtk.Button{}}
	r.box = vbox(6, "rail")
	ex := a.ex() != nil
	add := func(key, iconName, tip string, fn func()) {
		tip = i18n.T(tip)
		b := iconButton(iconName, tip, fn)
		b.AddCSSClass("rail-btn")
		b.SetHAlign(gtk.AlignCenter)
		setAccessibleLabel(b, tip)
		r.btns[key] = b
		r.box.Append(b)
	}
	add("chats", iconChats, "Conversas", func() {
		a.closePanels()
		a.sidebar.setArchived(false)
	})
	if ex {
		add("status", iconStatus, "Status", func() { a.showStatus() })
	}
	add("archived", iconArchive, "Arquivadas", func() {
		a.closePanels()
		a.sidebar.setArchived(true)
	})
	r.box.Append(vbox(0, "rail-sep")) // acima, o mensageiro; abaixo, o que é só deste computador
	add("tasks", iconTasks, "Tarefas", a.showTasks)
	r.box.Append(vbox(0, "rail-fill"))
	gtk.BaseWidget(r.box.LastChild()).SetVExpand(true)
	add("settings", "wm-settings-symbolic", "Configurações (Ctrl+,)", func() { a.showSettings("") })

	// foto do próprio usuário: abre o perfil
	r.meAv = newAvatar(30)
	r.me = gtk.NewButton()
	r.me.AddCSSClass("flat")
	r.me.AddCSSClass("rail-btn")
	r.me.AddCSSClass("rail-me")
	r.me.SetHAlign(gtk.AlignCenter)
	r.me.SetChild(r.meAv.box)
	r.me.SetTooltipText(i18n.T("Perfil"))
	setAccessibleLabel(r.me, i18n.T("Perfil"))
	r.me.ConnectClicked(func() {
		if a.ex() != nil {
			a.showProfile()
		} else {
			a.showSettings("account")
		}
	})
	r.btns["me"] = r.me
	r.box.Append(r.me)
	r.loadMe()
	r.sync()
	return r
}

// sync destaca o item ativo: o painel de baixo da pilha ou, sem painel, a lista mostrada.
func (r *rail) sync() {
	a := r.a
	key := "chats"
	if len(a.panels) > 0 {
		key = a.panels[0].kind
		if key == "profile" {
			key = "me"
		}
	} else if a.sidebar != nil && a.sidebar.archived {
		key = "archived"
	}
	if r.btns[key] == nil { // painel sem botão próprio (favoritas) abre pelo menu das conversas
		key = "chats"
	}
	if key == r.active {
		return
	}
	r.active = key
	for k, b := range r.btns {
		if k == key {
			b.AddCSSClass("active")
		} else {
			b.RemoveCSSClass("active")
		}
	}
}

// loadMe (re)lê o perfil próprio fora da thread principal e atualiza a foto do trilho.
// Falha em silêncio: sem conexão, fica o que já estava na tela.
func (r *rail) loadMe() {
	a := r.a
	jid := a.be.SelfJID()
	if jid == "" {
		r.me.SetVisible(false)
		return
	}
	r.me.SetVisible(true)
	if r.meAv.jid != jid {
		r.meAv.set(a, jid, i18n.T("Você"), "")
		r.me.SetTooltipText(fmt.Sprintf(i18n.T("Perfil — %s"), phoneOf(jid)))
	}
	ex := a.ex()
	if ex == nil {
		return
	}
	r.meGen++
	gen := r.meGen
	inBackground(func() (*model.Profile, error) {
		ctx, cancel := a.opCtx(30 * time.Second)
		defer cancel()
		return ex.MyProfile(ctx)
	}, func(p *model.Profile, err error) {
		if err != nil || p == nil || gen != r.meGen {
			return
		}
		name := orStr(p.Name, i18n.T("Você"))
		r.me.SetTooltipText(fmt.Sprintf(i18n.T("Perfil — %s"), name))
		r.meAv.set(a, orStr(p.JID, jid), name, existingPath(p.Avatar))
		if s := a.dlg.settings; s != nil && !s.closed {
			s.setMe(a, p)
		}
	})
}

// --- painéis da coluna esquerda ------------------------------------------------------

// sidePanel é uma tela que ocupa a coluna esquerda no lugar da lista de conversas
// (configurações, perfil, status, favoritas). A lista não é recriada: fica escondida na
// pilha a.left. Os painéis formam uma pilha (ex.: Configurações → Perfil); ao fechar, a
// subárvore do painel é liberada com releaseLater (closures de gestos não vazam).
type sidePanel struct {
	a      *App
	kind   string
	name   string // nome na pilha a.left
	box    *gtk.Box
	title  *gtk.Label
	back   *gtk.Button
	tools  *gtk.Box // botões à direita do título
	body   *gtk.Box
	onBack func() bool // navegação interna: devolve true se tratou o "voltar"
	hooks  []func()
	closed bool
}

// openPanel abre um painel na coluna esquerda. nested=false fecha os painéis abertos antes
// (veio do trilho); nested=true empilha sobre o atual, com seta de voltar.
func (a *App) openPanel(kind, title string, nested bool) *sidePanel {
	if !nested {
		a.closePanels()
	}
	a.panelSeq++
	p := &sidePanel{a: a, kind: kind, name: fmt.Sprintf("panel%d", a.panelSeq)}
	p.box = vbox(0, "side-panel")
	head := hbox(4, "side-header", "panel-header")
	p.back = iconButton("go-previous-symbolic", i18n.T("Voltar (Esc)"), func() { p.goBack() })
	setAccessibleLabel(p.back, i18n.T("Voltar"))
	p.back.SetVAlign(gtk.AlignCenter)
	head.Append(p.back)
	p.title = label(title, "side-title")
	p.title.SetHExpand(true)
	p.title.SetXAlign(0)
	p.title.SetVAlign(gtk.AlignCenter)
	p.title.SetEllipsize(pango.EllipsizeEnd)
	head.Append(p.title)
	p.setBack(nested)
	p.tools = hbox(4)
	p.tools.SetVAlign(gtk.AlignCenter)
	head.Append(p.tools)
	p.box.Append(head)
	p.body = vbox(0)
	p.body.SetVExpand(true)
	p.box.Append(p.body)
	a.left.AddNamed(p.box, p.name)
	a.left.SetVisibleChildName(p.name)
	a.panels = append(a.panels, p)
	a.rail.sync()
	return p
}

// setBack mostra ou esconde a seta de voltar (sem ela, o título alinha com o de Conversas).
func (p *sidePanel) setBack(on bool) {
	p.back.SetVisible(on)
	if on {
		p.title.SetMarginStart(0)
	} else {
		p.title.SetMarginStart(8)
	}
}

// onClose registra fn para rodar quando o painel fechar (voltar, Esc, trilho ou logout).
func (p *sidePanel) onClose(fn func()) { p.hooks = append(p.hooks, fn) }

// goBack volta um nível: dentro do painel (onBack) ou fecha o painel.
func (p *sidePanel) goBack() {
	if p.closed {
		return
	}
	if p.onBack != nil && p.onBack() {
		return
	}
	p.close()
}

// close fecha este painel e os que estiverem empilhados sobre ele.
func (p *sidePanel) close() {
	if p.closed {
		return
	}
	a := p.a
	idx := -1
	for i, q := range a.panels {
		if q == p {
			idx = i
			break
		}
	}
	if idx < 0 {
		return
	}
	a.truncatePanels(idx)
}

// raise fecha os painéis empilhados sobre p e mostra p.
func (p *sidePanel) raise() {
	a := p.a
	for i, q := range a.panels {
		if q == p {
			a.truncatePanels(i + 1)
			return
		}
	}
}

// truncatePanels fecha os painéis a partir da posição n e mostra o que ficou no topo.
func (a *App) truncatePanels(n int) {
	if n >= len(a.panels) {
		if n > 0 && n == len(a.panels) {
			a.left.SetVisibleChildName(a.panels[n-1].name)
		}
		return
	}
	gone := append([]*sidePanel(nil), a.panels[n:]...)
	a.panels = a.panels[:n]
	if n > 0 {
		a.left.SetVisibleChildName(a.panels[n-1].name)
	} else {
		a.left.SetVisibleChildName("chats")
	}
	for i := len(gone) - 1; i >= 0; i-- {
		gone[i].finish()
	}
	a.rail.sync()
	a.scheduleFreeMemory()
}

func (p *sidePanel) finish() {
	a := p.a
	p.closed = true
	hooks := p.hooks
	p.hooks, p.onBack = nil, nil
	for _, fn := range hooks {
		fn()
	}
	a.left.Remove(p.box)
	a.releaseLater(p.box)
}

// closePanels fecha todos os painéis e volta à lista de conversas.
func (a *App) closePanels() {
	if a.left != nil {
		a.truncatePanels(0)
	}
}

// topPanel devolve o painel visível (nil se a lista de conversas está à mostra).
func (a *App) topPanel() *sidePanel {
	if n := len(a.panels); n > 0 {
		return a.panels[n-1]
	}
	return nil
}
