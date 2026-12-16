package ui

import (
	"fmt"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

// Mensagens fixadas no topo da conversa e mensagens temporárias guardadas.
//
// A linha das fixadas fica num gancho próprio logo abaixo do cabeçalho: sem fixadas o gancho
// fica vazio (nada montado). Um único temporizador, só da conversa aberta, tira a fixada que
// vence primeiro. As guardadas da conversa aberta ficam num mapa pequeno (marca no balão).

const (
	iconPin  = "wg-pin-symbolic"
	iconKeep = "wg-keep-symbolic"
)

// pinDurationNames são os nomes dos prazos de model.PinDurations, na mesma ordem.
var pinDurationNames = []string{"24 horas", "7 dias", "30 dias"}

type pinsUI struct {
	cv   *chatView
	slot *gtk.Box // gancho sob o cabeçalho

	// linha das fixadas (nil = desmontada)
	bar  *gtk.Box
	segs *gtk.Box
	text *gtk.Label

	jid   string
	pins  []model.Pin
	cur   int // fixada mostrada
	timer coreglib.SourceHandle
	kept  map[string]bool // guardadas da conversa aberta

	// diálogo do prazo (o autoteste aciona por aqui)
	durWin    *gtk.Window
	durChecks []*gtk.CheckButton
	durOK     *gtk.Button
}

func newPinsUI(cv *chatView) *pinsUI {
	p := &pinsUI{cv: cv, slot: vbox(0), kept: map[string]bool{}}
	return p
}

func (p *pinsUI) backend() model.Pins {
	b, _ := p.cv.a.be.(model.Pins)
	return b
}

// load relê fixadas e guardadas da conversa aberta.
func (p *pinsUI) load() {
	jid := p.cv.jid
	if jid != p.jid {
		p.jid, p.cur = jid, 0
	}
	b := p.backend()
	if b == nil || jid == "" {
		p.drop()
		return
	}
	clear(p.kept)
	if ids, err := b.KeptIDs(jid); err == nil {
		for _, id := range ids {
			p.kept[id] = true
		}
	}
	p.reload()
}

// reload relê só as fixadas (eventos e vencimento).
func (p *pinsUI) reload() {
	p.stopTimer()
	b := p.backend()
	if b == nil || p.jid == "" {
		p.unmount()
		return
	}
	pins, _ := b.PinnedMessages(p.jid)
	p.pins = pins
	if len(pins) == 0 {
		p.unmount()
		return
	}
	if p.cur >= len(pins) {
		p.cur = 0
	}
	p.mount()
	p.show()
	// um só temporizador: a próxima a vencer (no máximo um dia por vez)
	next := pins[0].Until
	for _, x := range pins[1:] {
		next = min(next, x.Until)
	}
	secs := min(max(next-time.Now().Unix(), 0)+1, 86400)
	p.timer = coreglib.TimeoutSecondsAdd(uint(secs), func() {
		p.timer = 0
		p.reload()
	})
}

func (p *pinsUI) stopTimer() {
	if p.timer != 0 {
		coreglib.SourceRemove(p.timer)
		p.timer = 0
	}
}

// drop solta tudo ao fechar a conversa.
func (p *pinsUI) drop() {
	p.stopTimer()
	p.unmount()
	p.pins, p.jid, p.cur = nil, "", 0
	clear(p.kept)
}

func (p *pinsUI) mount() {
	if p.bar != nil {
		return
	}
	p.bar = hbox(10, "pin-bar")
	p.segs = vbox(2, "pin-segs")
	p.segs.SetVAlign(gtk.AlignCenter)
	p.bar.Append(p.segs)
	ic := icon(iconPin, 16, "pin-icon")
	ic.SetVAlign(gtk.AlignCenter)
	p.bar.Append(ic)
	p.text = ellipsized("", "pin-text")
	p.text.SetHExpand(true)
	p.text.SetXAlign(0)
	p.bar.Append(p.text)
	clickable(p.bar, p.activate)
	onRightClick(p.bar, func(x, y float64) {
		if items := p.barMenu(); p.bar != nil && items != nil {
			p.cv.a.popup(p.bar, x, y, nil, items)
		}
	})
	p.slot.Append(p.bar)
}

// barMenu é o menu do botão direito na linha: vale para a fixada mostrada.
func (p *pinsUI) barMenu() []menuItem {
	if p.cur >= len(p.pins) {
		return nil
	}
	id := p.pins[p.cur].MsgID
	return []menuItem{
		{label: i18n.T("Ir para a mensagem"), icon: "go-jump-symbolic", fn: func() { p.cv.scrollToMessage(id) }},
		{label: i18n.T("Desafixar"), icon: iconPin, fn: func() { p.unpin(id) }},
	}
}

func (p *pinsUI) unmount() {
	if p.bar == nil {
		return
	}
	p.cv.a.dropFocus(p.slot)
	removeAll(p.slot)
	p.bar, p.segs, p.text = nil, nil, nil
}

// show mostra a fixada atual e os segmentos (um por fixada, o atual em destaque).
func (p *pinsUI) show() {
	pin := p.pins[p.cur]
	txt := i18n.T("Mensagem fixada")
	if m, _ := p.cv.a.st.Message(p.jid, pin.MsgID); m != nil {
		txt = oneLine(previewText(m))
		if isGroupJID(p.jid) {
			who := i18n.T("Você")
			if !m.FromMe {
				who = firstName(p.cv.a.senderName(m.SenderJID, m.SenderName))
			}
			txt = who + ": " + txt
		}
	}
	p.text.SetText(txt)
	removeAll(p.segs)
	if len(p.pins) > 1 {
		for i := range p.pins {
			s := vbox(0, "pin-seg")
			if i == p.cur {
				s.AddCSSClass("on")
			}
			p.segs.Append(s)
		}
	}
	tip := i18n.T("Mensagem fixada")
	if len(p.pins) > 1 {
		tip = fmt.Sprintf(i18n.T("Mensagem fixada %d de %d"), p.cur+1, len(p.pins))
	}
	p.bar.SetTooltipText(fmt.Sprintf(i18n.T("%s · clique para ver"), tip))
	setAccessibleLabel(p.bar, tip)
}

// activate leva à fixada mostrada e passa para a próxima.
func (p *pinsUI) activate() {
	if len(p.pins) == 0 {
		return
	}
	id := p.pins[p.cur].MsgID
	p.cur = (p.cur + 1) % len(p.pins)
	p.show()
	p.cv.scrollToMessage(id)
}

func (p *pinsUI) pinned(id string) bool {
	for _, x := range p.pins {
		if x.MsgID == id {
			return true
		}
	}
	return false
}

// messageChanged: a mensagem mudou (guardada, apagada, revogada); atualiza marca e linha.
func (p *pinsUI) messageChanged(id string) {
	b := p.backend()
	if b == nil || p.jid == "" {
		return
	}
	k, _ := b.KeepOf(p.jid, id)
	kept := k != nil && k.Kept
	if kept != p.kept[id] {
		if kept {
			p.kept[id] = true
		} else {
			delete(p.kept, id)
		}
		// só a marca mudou: a mensagem é a mesma, então o balão é refeito aqui
		if p.cv.byID[id] != nil {
			p.cv.rebuildID(id)
		}
	}
	if p.pinned(id) {
		p.reload()
	}
}

// keptSpace é o espaço extra no fim do texto para a marca de guardada no rodapé.
func (cv *chatView) keptSpace(m *model.Message) string {
	if cv.pins.kept[m.ID] {
		return `<span size="small">  </span>`
	}
	return ""
}

// keptMark põe a marca de guardada no rodapé do balão.
func (cv *chatView) keptMark(b *gtk.Box, m *model.Message) {
	if cv.pins.kept[m.ID] {
		ic := icon(iconKeep, 11, "meta-icon")
		ic.SetTooltipText(i18n.T("Guardada"))
		b.Append(ic)
	}
}

// --- menu da mensagem ----------------------------------------------------------------

// menuItems acrescenta Fixar/Desafixar e, em mensagem temporária, Guardar/Não guardar mais.
func (p *pinsUI) menuItems(m *model.Message, items []menuItem) []menuItem {
	b := p.backend()
	if b == nil || m.Type == model.TypeRevoked || m.Type == model.TypeSystem {
		return items
	}
	id := m.ID
	if p.pinned(id) {
		items = append(items, menuItem{label: i18n.T("Desafixar"), icon: iconPin, fn: func() { p.unpin(id) }})
	} else {
		items = append(items, menuItem{label: i18n.T("Fixar"), icon: iconPin, fn: func() { p.askPin(id) }})
	}
	if k, _ := b.KeepOf(m.ChatJID, id); k != nil {
		if k.Kept {
			items = append(items, menuItem{label: i18n.T("Não guardar mais"), icon: iconKeep, fn: func() { p.keep(id, false) }})
		} else {
			items = append(items, menuItem{label: i18n.T("Guardar"), icon: iconKeep, fn: func() { p.keep(id, true) }})
		}
	}
	return items
}

// askPin pergunta o prazo; com 3 fixadas, avisa antes que a mais antiga será substituída.
func (p *pinsUI) askPin(id string) {
	if len(p.pins) >= model.MaxPins {
		p.cv.a.confirm(i18n.T("Substituir a mensagem fixada mais antiga?"),
			i18n.T("Só 3 mensagens podem ficar fixadas. A nova vai substituir a fixada há mais tempo."), i18n.T("Continuar"),
			func() { p.pickDuration(id) })
		return
	}
	p.pickDuration(id)
}

func (p *pinsUI) pickDuration(id string) {
	a := p.cv.a
	jid := p.jid
	win, body := a.newDialog(i18n.T("Fixar mensagem"), 360, -1)
	body.AddCSSClass("dialog-body")
	body.SetSpacing(12)
	l := wrapped(i18n.T("Por quanto tempo a mensagem vai ficar fixada? Dá para desafixar a qualquer momento."), "info-value")
	l.SetMaxWidthChars(40)
	body.Append(l)
	p.durChecks = p.durChecks[:0]
	opts := vbox(4)
	for i, name := range pinDurationNames {
		c := gtk.NewCheckButtonWithLabel(i18n.T(name))
		if i > 0 {
			c.SetGroup(p.durChecks[0])
		}
		c.SetActive(i == 1) // 7 dias, como no WhatsApp
		p.durChecks = append(p.durChecks, c)
		opts.Append(c)
	}
	body.Append(opts)
	btns := hbox(10)
	btns.SetHAlign(gtk.AlignEnd)
	cancel := gtk.NewButtonWithLabel(i18n.T("Cancelar"))
	cancel.AddCSSClass("secondary")
	cancel.ConnectClicked(func() { a.closeWindow(win) })
	ok := gtk.NewButtonWithLabel(i18n.T("Fixar"))
	ok.AddCSSClass("primary")
	ok.ConnectClicked(func() {
		secs := model.PinDurations[1]
		for i, c := range p.durChecks {
			if c.Active() {
				secs = model.PinDurations[i]
			}
		}
		a.closeWindow(win)
		be := p.backend()
		a.run("fixar a mensagem", func() error { return be.PinMessage(jid, id, secs) })
	})
	btns.Append(cancel)
	btns.Append(ok)
	body.Append(btns)
	p.durWin, p.durOK = win, ok
	a.onWindowClosed(win, func() { p.durWin, p.durOK, p.durChecks = nil, nil, nil })
	win.Present()
	ok.GrabFocus()
}

func (p *pinsUI) unpin(id string) {
	jid, be := p.jid, p.backend()
	if be == nil {
		return
	}
	p.cv.a.run("desafixar a mensagem", func() error { return be.UnpinMessage(jid, id) })
}

func (p *pinsUI) keep(id string, keep bool) {
	jid, be := p.jid, p.backend()
	if be == nil {
		return
	}
	action := "deixar de guardar a mensagem"
	if keep {
		action = "guardar a mensagem"
	}
	p.cv.a.run(action, func() error { return be.KeepMessage(jid, id, keep) })
}
