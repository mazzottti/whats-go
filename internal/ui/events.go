package ui

// Eventos: criação (botão + do compositor → Evento), cartão na conversa (folhinha, data,
// local, contagem de respostas, avatares e Vou / Talvez / Não vou), lista de quem respondeu
// e cancelamento pelo menu da mensagem.

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

const (
	eventAvatars    = 5  // avatares de quem vai no cartão
	eventAvatarSize = 24 // px
	eventDateFmt    = "02/01/2006 15:04"
)

// eventBE devolve o backend de eventos (nil se não houver).
func (a *App) eventBE() model.Events {
	ev, _ := a.be.(model.Events)
	return ev
}

// --- data e hora ---------------------------------------------------------------

// erros de parseWhen (traduzidos ao exibir)
var (
	errNoDate = errors.New("use dia/mês/ano e hora, ex.: 20/12/2026 12:00")
	errNoHour = errors.New("falta a hora, ex.: 12:00")
)

// parseWhen lê data e hora no fuso local: "20/12/2026 12:00", "20/12/26 12h30", "20/12 às 9h"
// (ou "20/12 at 9:00").
// Sem ano: o deste ano (ou o próximo, se o dia já passou). Com sameDay não zero, aceita só
// a hora ("18:00"), no mesmo dia (término do evento).
func parseWhen(s string, now, sameDay time.Time) (time.Time, error) {
	s = strings.NewReplacer(",", " ", " às ", " ", " as ", " ", " at ", " ").Replace(strings.ToLower(strings.TrimSpace(s))) // i18n: não traduz
	f := strings.Fields(s)
	if len(f) == 0 {
		return time.Time{}, errNoDate
	}
	y, mo, d := sameDay.Date()
	if strings.Contains(f[0], "/") {
		p := strings.Split(f[0], "/")
		if len(p) < 2 || len(p) > 3 {
			return time.Time{}, errNoDate
		}
		var err1, err2 error
		var mi int
		d, err1 = strconv.Atoi(p[0])
		mi, err2 = strconv.Atoi(p[1])
		mo = time.Month(mi)
		if err1 != nil || err2 != nil || d < 1 || d > 31 || mi < 1 || mi > 12 {
			return time.Time{}, errNoDate
		}
		y = now.Year()
		if len(p) == 3 {
			var err error
			if y, err = strconv.Atoi(p[2]); err != nil || y < 0 {
				return time.Time{}, errNoDate
			}
			if y < 100 {
				y += 2000
			}
		} else if time.Date(y, mo, d, 23, 59, 0, 0, time.Local).Before(now) {
			y++
		}
		f = f[1:]
	} else if sameDay.IsZero() {
		return time.Time{}, errNoDate
	}
	if len(f) != 1 {
		return time.Time{}, errNoHour
	}
	h, mi, ok := parseClock(f[0])
	if !ok {
		return time.Time{}, errNoHour
	}
	t := time.Date(y, mo, d, h, mi, 0, 0, time.Local)
	if t.Day() != d { // 31/02 e afins
		return time.Time{}, errors.New("essa data não existe")
	}
	return t, nil
}

// parseClock lê "12:00", "12h", "12h30" ou "12".
func parseClock(s string) (h, m int, ok bool) {
	s = strings.TrimSuffix(s, "h")
	hs, ms, found := strings.Cut(s, ":")
	if !found {
		hs, ms, _ = strings.Cut(s, "h")
	}
	h, err := strconv.Atoi(hs)
	if err != nil || h < 0 || h > 23 {
		return 0, 0, false
	}
	if ms != "" {
		if m, err = strconv.Atoi(ms); err != nil || m < 0 || m > 59 || len(ms) != 2 {
			return 0, 0, false
		}
	}
	return h, m, true
}

// eventWhen descreve o horário: "domingo, 12:00 às 18:00" ("Sunday, 12:00 to 18:00"), com a
// data se não for este ano ou se termina em outro dia.
func eventWhen(e *model.EventInfo) string {
	if e.Start <= 0 {
		return ""
	}
	st := time.Unix(e.Start, 0)
	day := weekdayName(st.Weekday())
	if st.Year() != time.Now().Year() {
		day += ", " + yearDate(st)
	}
	start := st.Format("15:04")
	if e.End <= 0 {
		return day + ", " + start
	}
	en := time.Unix(e.End, 0)
	if dayStart(en).Equal(dayStart(st)) {
		return fmt.Sprintf(i18n.T("%s, %s às %s"), day, start, en.Format("15:04"))
	}
	end := en.Format("02/01 15:04")
	if i18n.English() {
		end = en.Format("Jan 2, 15:04")
	}
	return fmt.Sprintf(i18n.T("%s, %s até %s"), day, start, end)
}

// --- criar -----------------------------------------------------------------------

// eventDialog é o formulário "Novo evento".
type eventDialog struct {
	win                       *gtk.Window
	chat                      string
	name, start, end, loc     *gtk.Entry
	desc                      *gtk.Entry
	guests, remind            *gtk.CheckButton
	errName, errStart, errEnd *gtk.Label
	send                      *gtk.Button
	cal                       *gtk.Calendar // calendário aberto pelo ícone de um campo de data
	busy                      bool
}

// eventField acrescenta rótulo, campo e o aviso de erro (escondido) logo abaixo.
func eventField(box *gtk.Box, title, placeholder string) (*gtk.Entry, *gtk.Label) {
	col := vbox(4)
	col.SetHExpand(true)
	col.Append(label(title, "event-field-title"))
	e := gtk.NewEntry()
	e.AddCSSClass("wm-search")
	e.SetPlaceholderText(placeholder)
	setAccessibleLabel(e, title)
	col.Append(e)
	er := wrapped("", "event-error")
	er.SetVisible(false)
	col.Append(er)
	box.Append(col)
	return e, er
}

// showNewEvent abre o formulário de evento para a conversa chat.
func (a *App) showNewEvent(chat string) {
	if a.eventBE() == nil || chat == "" {
		return
	}
	d := &eventDialog{chat: chat}
	win, body := a.newDialog(i18n.T("Novo evento"), 440, -1)
	d.win = win
	body.AddCSSClass("dialog-body")
	body.SetSpacing(12)
	d.name, d.errName = eventField(body, i18n.T("Nome"), i18n.T("Nome do evento"))
	d.name.SetMaxLength(100)
	when := hbox(12)
	when.SetHomogeneous(true)
	d.start, d.errStart = eventField(when, i18n.T("Começa"), i18n.T("dd/mm/aaaa hh:mm"))
	d.end, d.errEnd = eventField(when, i18n.T("Termina (opcional)"), i18n.T("dd/mm/aaaa hh:mm"))
	body.Append(when)
	d.loc, _ = eventField(body, i18n.T("Local"), i18n.T("Endereço ou lugar"))
	d.desc, _ = eventField(body, i18n.T("Descrição"), i18n.T("Detalhes para os convidados"))
	d.desc.SetMaxLength(2048)
	// começa: a próxima hora cheia de amanhã (fácil de ajustar)
	d.start.SetText(time.Now().Add(24 * time.Hour).Truncate(time.Hour).Add(time.Hour).Format(eventDateFmt))
	for _, e := range []*gtk.Entry{d.start, d.end} {
		e.SetIconFromIconName(gtk.EntryIconSecondary, "x-office-calendar-symbolic")
		e.SetIconTooltipText(gtk.EntryIconSecondary, i18n.T("Escolher o dia"))
		ent := e
		e.ConnectIconPress(func(gtk.EntryIconPosition) { a.pickEventDay(d, ent) })
	}
	d.guests = gtk.NewCheckButtonWithLabel(i18n.T("Permitir levar acompanhante"))
	d.remind = gtk.NewCheckButtonWithLabel(i18n.T("Lembrar 1 hora antes (aviso no celular)"))
	body.Append(d.guests)
	body.Append(d.remind)
	btns := hbox(10)
	btns.SetHAlign(gtk.AlignEnd)
	btns.SetMarginTop(6)
	cancel := gtk.NewButtonWithLabel(i18n.T("Cancelar"))
	cancel.AddCSSClass("secondary")
	cancel.ConnectClicked(func() { a.closeWindow(win) })
	d.send = gtk.NewButtonWithLabel(i18n.T("Enviar"))
	d.send.AddCSSClass("primary")
	d.send.ConnectClicked(func() { a.submitEvent(d) })
	btns.Append(cancel)
	btns.Append(d.send)
	body.Append(btns)
	for _, e := range []*gtk.Entry{d.name, d.start, d.end, d.loc, d.desc} {
		e.ConnectActivate(func() { a.submitEvent(d) })
	}
	a.onWindowClosed(win, func() {
		if a.dlg.event == d {
			a.dlg.event = nil
		}
	})
	a.dlg.event = d
	win.Present()
	d.name.GrabFocus()
}

// pickEventDay abre o calendário (o mesmo das tarefas) e troca o dia do campo, mantendo a hora.
func (a *App) pickEventDay(d *eventDialog, e *gtk.Entry) {
	now := time.Now()
	t, err := parseWhen(e.Text(), now, time.Time{})
	if err != nil {
		if t, err = parseWhen(d.start.Text(), now, time.Time{}); err != nil {
			t = now
		}
	}
	cal := gtk.NewCalendar()
	cal.AddCSSClass("task-cal")
	cal.SelectDay(glib.NewDateTimeLocal(t.Year(), int(t.Month()), t.Day(), 12, 0, 0))
	x, y := below(e)
	a.popup(e, x, y, cal, []menuItem{{label: i18n.T("Usar este dia"), icon: "x-office-calendar-symbolic", fn: func() {
		h, m := t.Hour(), t.Minute()
		if strings.TrimSpace(e.Text()) == "" && e != d.start {
			h, m = t.Add(time.Hour).Hour(), t.Minute() // término: uma hora depois do início
		}
		day := time.Date(cal.Year(), time.Month(cal.Month()+1), cal.Day(), h, m, 0, 0, time.Local)
		e.SetText(day.Format(eventDateFmt))
	}}})
	d.cal = cal
}

// eventFromForm lê e valida o formulário; os erros vão para o aviso de cada campo.
func (d *eventDialog) eventFromForm(now time.Time) (model.EventInfo, bool) {
	e := model.EventInfo{
		Name: strings.TrimSpace(d.name.Text()), Location: strings.TrimSpace(d.loc.Text()),
		Description: strings.TrimSpace(d.desc.Text()), Guests: d.guests.Active(), Reminder: d.remind.Active(),
	}
	show := func(l *gtk.Label, err string) bool {
		l.SetText(err)
		l.SetVisible(err != "")
		return err == ""
	}
	ok := show(d.errName, map[bool]string{true: i18n.T("Dê um nome ao evento"), false: ""}[e.Name == ""])
	startErr := ""
	st, err := parseWhen(d.start.Text(), now, time.Time{})
	switch {
	case strings.TrimSpace(d.start.Text()) == "":
		startErr = i18n.T("Informe quando começa")
	case err != nil:
		startErr = eventCap(i18n.T(err.Error()))
	case st.Before(now.Add(-time.Minute)):
		startErr = i18n.T("Esse horário já passou")
	default:
		e.Start = st.Unix()
	}
	ok = show(d.errStart, startErr) && ok
	endErr := ""
	if txt := strings.TrimSpace(d.end.Text()); txt != "" {
		en, err := parseWhen(txt, now, st)
		switch {
		case err != nil:
			endErr = eventCap(i18n.T(err.Error()))
		case e.Start != 0 && !en.After(st):
			endErr = i18n.T("O término precisa ser depois do início")
		default:
			e.End = en.Unix()
		}
	}
	ok = show(d.errEnd, endErr) && ok
	return e, ok && e.Validate() == nil
}

func eventCap(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	return strings.ToUpper(string(r[0])) + string(r[1:])
}

// submitEvent valida e envia; com erro, o formulário fica aberto com os avisos.
func (a *App) submitEvent(d *eventDialog) {
	if d.busy {
		return
	}
	e, ok := d.eventFromForm(time.Now())
	if !ok {
		return
	}
	be := a.eventBE()
	if be == nil {
		return
	}
	d.busy = true
	d.send.SetSensitive(false)
	chat := d.chat
	inBackground(func() (struct{}, error) { return struct{}{}, be.SendEvent(chat, e) }, func(_ struct{}, err error) {
		d.busy = false
		if a.dlg.event != d {
			if err != nil {
				a.showError("enviar o evento", err)
			}
			return
		}
		if err != nil {
			d.send.SetSensitive(true)
			a.showError("enviar o evento", err)
			return
		}
		a.closeWindow(d.win)
	})
}

// --- cartão na conversa ------------------------------------------------------------

// eventCounts é "5 vão · 2 talvez · 1 não vai" (só o que tiver resposta).
func eventCounts(e *model.EventInfo) string {
	var parts []string
	plural := func(n int, one, many string) {
		if n > 0 {
			parts = append(parts, fmt.Sprintf(i18n.N(n, one, many), n))
		}
	}
	plural(e.Count(model.EventGoing), "%d vai", "%d vão")
	plural(e.Count(model.EventMaybe), "%d talvez", "%d talvez")
	plural(e.Count(model.EventNotGoing), "%d não vai", "%d não vão")
	if guests := eventGuests(e); guests > 0 {
		parts[0] += fmt.Sprintf(" (+%d)", guests)
	}
	if len(parts) == 0 {
		return i18n.T("Ninguém respondeu ainda")
	}
	return strings.Join(parts, " · ")
}

func eventGuests(e *model.EventInfo) int {
	n := 0
	for _, r := range e.Responses {
		if r.R == model.EventGoing {
			n += r.Guests
		}
	}
	return n
}

// eventPeople devolve quem deu a resposta r, por ordem de resposta (a mais antiga primeiro).
func eventPeople(e *model.EventInfo, r model.EventResponse) []string {
	var out []string
	for j, v := range e.Responses {
		if v.R == r {
			out = append(out, j)
		}
	}
	sort.Slice(out, func(i, k int) bool {
		a, b := e.Responses[out[i]], e.Responses[out[k]]
		return a.TS < b.TS || (a.TS == b.TS && out[i] < out[k])
	})
	return out
}

// rótulos traduzidos na exibição
var eventChoices = []struct {
	r     model.EventResponse
	label string
}{{model.EventGoing, "Vou"}, {model.EventMaybe, "Talvez"}, {model.EventNotGoing, "Não vou"}}

func (cv *chatView) eventBox(r *msgRow, bubble *gtk.Box) {
	m := &r.m
	a := cv.a
	e, valid := model.ParseEvent(m) // evento quebrado: mostra o que der, sem respostas
	box := vbox(8, "event-card")
	box.SetSizeRequest(270, -1)

	top := hbox(12)
	leaf := vbox(0, "event-leaf")
	leafText := func(text, class string) {
		l := label(text, class)
		l.SetXAlign(0.5)
		leaf.Append(l)
	}
	leaf.SetVAlign(gtk.AlignStart)
	if e.Start > 0 {
		st := time.Unix(e.Start, 0)
		leafText(strings.ToUpper(string([]rune(monthName(st.Month()))[:3])), "event-leaf-month")
		leafText(strconv.Itoa(st.Day()), "event-leaf-day")
	} else {
		leafText("—", "event-leaf-month")
		leafText("?", "event-leaf-day")
	}
	top.Append(leaf)
	titles := vbox(2)
	titles.SetVAlign(gtk.AlignCenter)
	title := wrapped("", "event-title")
	title.SetMaxWidthChars(30)
	name := orStr(e.Name, i18n.T("Evento"))
	if e.Canceled {
		title.SetMarkup("<s>" + escape(name) + "</s>")
	} else {
		title.SetText(name)
	}
	titles.Append(title)
	if w := eventWhen(&e); w != "" {
		titles.Append(wrapped(w, "event-when"))
	}
	top.Append(titles)
	box.Append(top)

	now := time.Now()
	past := e.Past(now)
	switch {
	case e.Canceled:
		box.Append(label(i18n.T("Evento cancelado"), "event-tag", "canceled"))
	case past:
		box.Append(label(i18n.T("Este evento já aconteceu"), "event-tag"))
	}
	if e.Location != "" {
		l := wrapped(e.Location, "event-loc")
		l.SetMaxWidthChars(40)
		box.Append(l)
	}
	if e.Description != "" {
		l := wrapped(e.Description, "event-desc")
		l.SetMaxWidthChars(40)
		box.Append(l)
	}
	if e.Guests {
		box.Append(label(i18n.T("Pode levar acompanhante"), "event-desc"))
	}
	box.Append(hbox(0, "card-sep"))

	count := label(eventCounts(&e), "event-count")
	count.SetXAlign(0)
	if len(e.Responses) > 0 {
		count.AddCSSClass("click")
		count.SetTooltipText(i18n.T("Ver quem respondeu"))
		mm := *m
		clickable(count, func() { a.showEventReplies(&mm) })
	}
	box.Append(count)
	if going := eventPeople(&e, model.EventGoing); len(going) > 0 {
		avs := hbox(3, "event-avatars")
		for i, j := range going {
			if i == eventAvatars {
				break
			}
			av := newAvatar(eventAvatarSize)
			path := ""
			if c, _ := a.st.Chat(j); c != nil {
				path = c.AvatarPath
			}
			av.set(a, j, a.senderName(j, ""), path)
			avs.Append(av.box)
		}
		if n := len(going) - eventAvatars; n > 0 {
			more := label(fmt.Sprintf("+%d", n), "event-more")
			more.SetMarginStart(6)
			avs.Append(more)
		}
		box.Append(avs)
	}

	if !e.Canceled && !past && a.eventBE() != nil && valid {
		mine := e.Responses[a.be.SelfJID()].R
		btns := hbox(8)
		btns.SetHomogeneous(true)
		btns.SetMarginTop(4)
		for _, ch := range eventChoices {
			b := gtk.NewButtonWithLabel(i18n.T(ch.label))
			b.AddCSSClass("event-btn")
			b.SetFocusOnClick(false) // o cartão é refeito ao responder: o foco não pode ficar preso nele
			if ch.r == mine {
				b.AddCSSClass("on")
				b.SetLabel("✓ " + i18n.T(ch.label))
			}
			resp, chat, id := ch.r, m.ChatJID, m.ID
			b.ConnectClicked(func() { cv.respondEvent(chat, id, resp) })
			btns.Append(b)
		}
		box.Append(btns)
	}
	box.Append(metaRow(cv.meta(r)))
	bubble.Append(box)
}

func (cv *chatView) respondEvent(chat, id string, r model.EventResponse) {
	be := cv.a.eventBE()
	if be == nil {
		return
	}
	cv.a.run("responder ao evento", func() error { return be.RespondEvent(chat, id, r) })
}

// --- quem respondeu ---------------------------------------------------------------

// showEventReplies lista quem respondeu, por resposta.
func (a *App) showEventReplies(m *model.Message) {
	e, _ := model.ParseEvent(m)
	win, body := a.newDialog(fmt.Sprintf(i18n.T("Respostas: %s"), orStr(e.Name, i18n.T("Evento"))), 380, 460)
	sc := gtk.NewScrolledWindow()
	sc.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	sc.SetVExpand(true)
	list := vbox(0, "dialog-body")
	sc.SetChild(list)
	body.Append(sc)
	self := a.be.SelfJID()
	for _, sec := range []struct {
		r     model.EventResponse
		title string
	}{{model.EventGoing, "Vão"}, {model.EventMaybe, "Talvez"}, {model.EventNotGoing, "Não vão"}} {
		people := eventPeople(&e, sec.r)
		if len(people) == 0 {
			continue
		}
		list.Append(label(fmt.Sprintf("%s (%d)", i18n.T(sec.title), len(people)), "info-label", "event-section"))
		for _, j := range people {
			row := hbox(12, "person-row")
			av := newAvatar(36)
			path := ""
			if c, _ := a.st.Chat(j); c != nil {
				path = c.AvatarPath
			}
			name := a.senderName(j, "")
			av.set(a, j, name, path)
			row.Append(av.box)
			col := vbox(1)
			col.SetVAlign(gtk.AlignCenter)
			col.Append(ellipsized(name, "info-value"))
			if g := e.Responses[j].Guests; g > 0 {
				col.Append(label(fmt.Sprintf(i18n.T("+%d acompanhante(s)"), g), "info-label"))
			}
			if j == self {
				row.AddCSSClass("event-me")
			}
			row.Append(col)
			list.Append(row)
		}
	}
	a.onWindowClosed(win, func() {
		if a.dlg.eventReplies == win {
			a.dlg.eventReplies = nil
		}
	})
	a.dlg.eventReplies = win
	win.Present()
}

// --- menu da mensagem ---------------------------------------------------------------

// eventItems: "Cancelar evento" para quem criou (evento ainda válido).
func (cv *chatView) eventItems(m *model.Message) []menuItem {
	a := cv.a
	be := a.eventBE()
	if m.Type != model.TypeEvent || !m.FromMe || be == nil {
		return nil
	}
	e, ok := model.ParseEvent(m)
	if !ok || e.Canceled || e.Past(time.Now()) {
		return nil
	}
	chat, id := m.ChatJID, m.ID
	return []menuItem{{label: i18n.T("Cancelar evento"), icon: "x-office-calendar-symbolic", danger: true, fn: func() {
		a.confirm(i18n.T("Cancelar evento?"), i18n.T("O evento será marcado como cancelado para todos na conversa."), i18n.T("Cancelar evento"), func() {
			a.run("cancelar o evento", func() error { return be.CancelEvent(chat, id) })
		})
	}}}
}

// --- capturas ------------------------------------------------------------------------

// shotEvent abre o formulário (preenchido como na prévia, ou com erros) ou a lista de respostas.
func (a *App) shotEvent(name string) {
	if name == "event-replies" {
		for _, r := range a.chat.rows {
			if e, ok := model.ParseEvent(&r.m); ok && len(e.Responses) > 0 {
				a.showEventReplies(&r.m)
				return
			}
		}
		return
	}
	a.showNewEvent(a.chat.jid)
	d := a.dlg.event
	if d == nil {
		return
	}
	if name == "event-invalid" {
		d.start.SetText("31/02/2027 12:00")
		d.end.SetText("10:00")
		a.submitEvent(d)
		return
	}
	st := time.Now().AddDate(0, 0, 5).Truncate(time.Hour)
	d.name.SetText("Churrasco da turma") // i18n: não traduz (captura)
	d.start.SetText(time.Date(st.Year(), st.Month(), st.Day(), 12, 0, 0, 0, time.Local).Format(eventDateFmt))
	d.end.SetText(time.Date(st.Year(), st.Month(), st.Day(), 18, 0, 0, 0, time.Local).Format(eventDateFmt))
	d.loc.SetText("Rua das Flores, 100")      // i18n: não traduz (captura)
	d.desc.SetText("Cada um leva uma bebida") // i18n: não traduz (captura)
	d.guests.SetActive(true)
}

// eventShotWindow é o diálogo de evento aberto para a captura (nil = a janela principal).
func (a *App) eventShotWindow() *gtk.Window {
	if d := a.dlg.event; d != nil {
		return d.win
	}
	return a.dlg.eventReplies
}
