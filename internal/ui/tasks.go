package ui

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

// Tarefas: lista de afazeres local, criada pelo menu de uma mensagem ("Adicionar tarefa")
// ou avulsa (campo no topo do painel). Fica só no banco local; nada vai para o WhatsApp.

const (
	iconTasks  = "wm-tasks-symbolic"
	selfSender = "Você" // remetente gravado nas tarefas que vêm de mensagem própria
)

// tasksUI é o painel "Tarefas" da coluna esquerda. A lista é montada ao abrir, refeita a
// cada EvTasks e liberada junto com o painel. Enquanto ele está aberto, a área principal é
// das tarefas: o detalhe da tarefa escolhida (taskdetail.go) ou, sem ele, o aviso da página
// vazia (emptyView.setTasks). A conversa que estava aberta (prev) volta quando o painel fecha.
type tasksUI struct {
	p          *sidePanel
	entry      *gtk.Entry // nova tarefa avulsa
	list       *gtk.Box   // conteúdo refeito em reload
	pend, done []model.Task
	pendList   *gtk.ListBox
	doneList   *gtk.ListBox
	doneExp    *gtk.Expander
	doneOpen   bool        // seção de concluídas aberta (sobrevive ao reload)
	detail     *taskDetail // detalhe aberto na área principal (nil = nenhum)
	// conversa a reabrir quando o painel fechar ("" = nenhuma). Abrir uma conversa com o
	// painel aberto a zera (a aberta passa a ser a atual); abrir uma tarefa sobre uma
	// conversa a guarda.
	prev string
}

// showTasks abre o painel de tarefas e, na área principal, a primeira tarefa pendente (ou
// o aviso, sem pendentes). A conversa aberta fecha e volta quando o painel fechar.
func (a *App) showTasks() {
	// clicar de novo em Tarefas troca o painel: o novo herda a conversa a reabrir, e o
	// antigo, ao fechar, não a reabre no meio do caminho
	prev := a.chat.jid
	if old := a.dlg.tasks; old != nil {
		if prev == "" {
			prev = old.prev
		}
		old.prev = ""
	}
	p := a.openPanel("tasks", i18n.T("Tarefas"), false)
	u := &tasksUI{p: p, prev: prev}
	a.dlg.tasks = u
	p.onClose(func() { u.finish(a) })
	u.entry = gtk.NewEntry()
	u.entry.AddCSSClass("wm-search")
	u.entry.AddCSSClass("task-new")
	u.entry.SetPlaceholderText(i18n.T("Nova tarefa…"))
	setAccessibleLabel(u.entry, i18n.T("Nova tarefa"))
	u.entry.ConnectActivate(func() {
		txt := strings.TrimSpace(u.entry.Text())
		if txt != "" && a.saveTask(&model.Task{Comment: txt, Created: time.Now().Unix()}) {
			u.entry.SetText("")
		}
	})
	p.body.Append(u.entry)
	u.list = vbox(0)
	sc := gtk.NewScrolledWindow()
	sc.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	sc.SetChild(u.list)
	sc.SetVExpand(true)
	p.body.Append(sc)
	if a.chat.jid != "" {
		a.closeChat()
	}
	u.reload(a)
	if len(u.pend) > 0 {
		u.openDetail(a, u.pend[0])
	}
}

// finish roda quando o painel fecha (trilho, Esc, outro painel, logout): libera o detalhe,
// devolve a página vazia de boas-vindas e reabre a conversa guardada, se nenhuma outra
// foi aberta nesse meio tempo.
func (u *tasksUI) finish(a *App) {
	if a.dlg.tasks == u {
		a.dlg.tasks = nil
	}
	u.closeDetail(a)
	a.empty.setTasks(false, false)
	prev := u.prev
	u.prev = ""
	if prev != "" && a.chat.jid == "" {
		if c, _ := a.st.Chat(prev); c != nil {
			a.openChat(prev, nil)
		}
	}
}

// reload relê as tarefas, refaz a lista e atualiza o detalhe aberto (seguro dentro de um
// sinal de um item dela).
func (u *tasksUI) reload(a *App) {
	ts, err := a.st.Tasks()
	if err != nil {
		a.showError("ler as tarefas", err)
		return
	}
	for c := u.list.FirstChild(); c != nil; c = u.list.FirstChild() {
		u.list.Remove(c)
		a.releaseLater(c)
	}
	u.pend, u.done, u.pendList, u.doneList, u.doneExp = nil, nil, nil, nil, nil
	for _, t := range ts {
		if t.Done > 0 {
			u.done = append(u.done, t)
		} else {
			u.pend = append(u.pend, t)
		}
	}
	defer u.syncDetail(a)
	if len(ts) == 0 {
		l := wrapped(i18n.T("Nenhuma tarefa.\nClique com o botão direito numa mensagem e escolha \"Adicionar tarefa\", ou digite uma acima."), "side-empty")
		l.SetJustify(gtk.JustifyCenter)
		l.SetXAlign(0.5)
		u.list.Append(l)
		return
	}
	if len(u.pend) > 0 {
		u.pendList = u.taskList(a, u.pend)
		u.list.Append(u.pendList)
	}
	if len(u.done) > 0 {
		u.doneList = u.taskList(a, u.done)
		u.doneExp = gtk.NewExpander(fmt.Sprintf(i18n.T("Concluídas (%d)"), len(u.done)))
		u.doneExp.AddCSSClass("task-done-exp")
		u.doneExp.SetExpanded(u.doneOpen)
		u.doneExp.SetChild(u.doneList)
		exp := u.doneExp
		exp.NotifyProperty("expanded", func() { u.doneOpen = exp.Expanded() })
		u.list.Append(exp)
	}
}

// task devolve a tarefa id da lista atual (nil se não existe mais).
func (u *tasksUI) task(id int64) *model.Task {
	for _, ts := range [][]model.Task{u.pend, u.done} {
		for i := range ts {
			if ts[i].ID == id {
				return &ts[i]
			}
		}
	}
	return nil
}

// syncDetail destaca na lista a tarefa do detalhe e atualiza (ou fecha, se ela sumiu) o detalhe.
func (u *tasksUI) syncDetail(a *App) {
	var id int64
	if d := u.detail; d != nil {
		if t := u.task(d.t.ID); t != nil {
			d.update(*t)
			id = t.ID
		} else {
			u.closeDetail(a)
		}
	}
	if a.dlg.tasks == u {
		a.empty.setTasks(true, len(u.pend) == 0)
	}
	for _, l := range []struct {
		list *gtk.ListBox
		ts   []model.Task
	}{{u.pendList, u.pend}, {u.doneList, u.done}} {
		if l.list == nil {
			continue
		}
		l.list.UnselectAll()
		for i := range l.ts {
			if l.ts[i].ID == id {
				l.list.SelectRow(l.list.RowAtIndex(i))
			}
		}
	}
}

// taskList monta a lista de itens; clicar abre o detalhe, o botão direito abre o menu.
func (u *tasksUI) taskList(a *App, ts []model.Task) *gtk.ListBox {
	list := gtk.NewListBox()
	list.AddCSSClass("task-list")
	list.SetSelectionMode(gtk.SelectionSingle)
	for i := range ts {
		list.Append(a.taskRow(&ts[i]))
	}
	list.ConnectRowActivated(func(row *gtk.ListBoxRow) {
		if i := row.Index(); i >= 0 && i < len(ts) {
			u.openDetail(a, ts[i])
		}
	})
	return list
}

// taskRow tem duas linhas, como as conversas da lista: caixa de marcar, título e prazo
// curto; embaixo, a última anotação ou a origem ("Remetente ▸ Conversa"). O ⋮ abre o mesmo
// menu do botão direito.
func (a *App) taskRow(t *model.Task) gtk.Widgetter {
	tk := *t
	box := hbox(10, "task-row")
	if tk.Done > 0 {
		box.AddCSSClass("task-done")
	}
	box.Append(a.taskCheck(&tk))

	body := vbox(2)
	body.SetHExpand(true)
	body.SetVAlign(gtk.AlignCenter)
	top := hbox(8)
	title := ellipsized(taskTitle(&tk), "task-main")
	title.SetHExpand(true)
	top.Append(title)
	if tk.Done == 0 && tk.Due > 0 {
		due := label(dueText(tk.Due, true), "task-due")
		if tk.Due < dayStart(time.Now()).Unix() {
			due.AddCSSClass("overdue")
		}
		top.Append(due)
	}
	body.Append(top)
	sub := hbox(4)
	if note := noteLine(&tk); note != "" {
		sub.Append(icon("document-edit-symbolic", 12, "task-sub"))
		sub.Append(ellipsized(note, "task-sub"))
	} else {
		sub.Append(ellipsized(taskOrigin(&tk), "task-sub"))
	}
	body.Append(sub)
	box.Append(body)
	var more *gtk.Button
	more = iconButton("view-more-symbolic", i18n.T("Opções da tarefa"), func() {
		x, y := below(more)
		a.popup(more, x, y, nil, a.taskRowItems(more, tk))
	})
	more.AddCSSClass("task-more")
	setAccessibleLabel(more, i18n.T("Opções da tarefa"))
	box.Append(more)
	onRightClick(box, func(x, y float64) { a.popup(box, x, y, nil, a.taskRowItems(box, tk)) })
	return box
}

// taskCheck é a caixa de concluir (lista e cabeçalho do detalhe).
func (a *App) taskCheck(t *model.Task) *gtk.CheckButton {
	chk := gtk.NewCheckButton()
	chk.SetActive(t.Done > 0)
	chk.SetVAlign(gtk.AlignCenter)
	tip := i18n.T("Marcar como concluída")
	if t.Done > 0 {
		tip = i18n.T("Marcar como pendente")
	}
	chk.SetTooltipText(tip)
	setAccessibleLabel(chk, tip)
	id := t.ID
	chk.ConnectToggled(func() {
		u := a.dlg.tasks
		var cur *model.Task
		if u != nil {
			cur = u.task(id)
		}
		if cur == nil || (cur.Done > 0) == chk.Active() {
			return // já está assim (atualização vinda do reload)
		}
		tk := *cur
		tk.Done = 0
		if chk.Active() {
			tk.Done = time.Now().Unix()
		}
		a.saveTask(&tk)
	})
	return chk
}

// noteLine é a última anotação numa linha (sem marcadores de estilo nem ```); com imagem,
// "📷 " antes do texto ou só "📷 Imagem".
func noteLine(t *model.Task) string {
	s := noteSummary(t.LastNote)
	switch {
	case !t.LastImage:
		return s
	case s == "":
		return i18n.T(noteImageLabel)
	}
	return "📷 " + s
}

// taskTitle é o comentário ou, sem ele, a prévia da mensagem.
func taskTitle(t *model.Task) string {
	return oneLine(orStr(t.Comment, orStr(t.Preview, i18n.T("Tarefa sem título"))))
}

// taskOrigin é "Remetente ▸ Conversa" (só a conversa se forem iguais).
func taskOrigin(t *model.Task) string {
	switch {
	case t.ChatJID == "":
		return i18n.T("Tarefa avulsa")
	case t.Sender != "" && t.Sender != t.ChatName:
		return taskSender(t) + " ▸ " + t.ChatName
	}
	return t.ChatName
}

// taskSender é o remetente da tarefa; "Você" fica gravado em português e só a exibição é traduzida.
func taskSender(t *model.Task) string {
	if t.Sender == selfSender {
		return i18n.T(selfSender)
	}
	return t.Sender
}

// yearDate é a data com ano: "15/12/2027" ou "Dec 15, 2027".
func yearDate(t time.Time) string {
	if i18n.English() {
		return t.Format("Jan 2, 2006")
	}
	return t.Format("02/01/2006")
}

// dueText formata o prazo: "hoje", "amanhã", "ontem", "15 de dezembro" (curto: "15 dez")
// ou "15/12/2027" (em inglês, "today", "Dec 15", "December 15", "Dec 15, 2027").
func dueText(due int64, short bool) string {
	d := time.Unix(due, 0)
	now := time.Now()
	switch int(math.Round(dayStart(d).Sub(dayStart(now)).Hours() / 24)) {
	case 0:
		return i18n.T("hoje")
	case 1:
		return i18n.T("amanhã")
	case -1:
		return i18n.T("ontem")
	}
	switch {
	case d.Year() != now.Year():
		return yearDate(d)
	case short && i18n.English():
		return d.Format("Jan 2")
	case short:
		return fmt.Sprintf("%d %s", d.Day(), string([]rune(monthName(d.Month()))[:3]))
	}
	return dayMonth(d)
}

// taskRowItems é o menu do botão direito numa linha da lista.
func (a *App) taskRowItems(anchor gtk.Widgetter, t model.Task) []menuItem {
	var items []menuItem
	if t.Done == 0 {
		items = append(items, menuItem{label: i18n.T("Definir prazo…"), icon: "x-office-calendar-symbolic", fn: func() { a.pickDue(anchor, t) }})
		if t.Due > 0 {
			items = append(items, menuItem{label: i18n.T("Remover prazo"), icon: "edit-clear-symbolic", fn: func() {
				t.Due = 0
				a.saveTask(&t)
			}})
		}
	}
	if t.ChatJID != "" {
		items = append(items, menuItem{label: i18n.T("Ir para a conversa"), icon: "go-jump-symbolic", fn: func() { a.openTask(&t) }})
	}
	return append(items, a.taskItems(anchor, t)...)
}

// taskItems são as ações do menu ⋮ do detalhe (e o fim do menu da linha).
func (a *App) taskItems(anchor gtk.Widgetter, t model.Task) []menuItem {
	return []menuItem{
		{label: i18n.T("Editar comentário"), icon: "document-edit-symbolic", fn: func() {
			a.askText(anchor, i18n.T("Comentário"), t.Comment, i18n.T("Salvar"), func(c string) {
				t.Comment = c
				a.saveTask(&t)
			})
		}},
		{},
		{label: i18n.T("Excluir tarefa…"), icon: "user-trash-symbolic", danger: true, fn: func() { a.deleteTask(t) }},
	}
}

// deleteTask exclui a tarefa e as anotações dela, depois de digitar "excluir".
func (a *App) deleteTask(t model.Task) {
	a.confirmWord(i18n.T("Excluir tarefa?"), fmt.Sprintf(i18n.T("“%s” e as anotações dela serão apagadas deste computador e não voltam. A mensagem original não é afetada."), taskTitle(&t)),
		i18n.T("Excluir"), i18n.T("excluir"), func() {
			if err := a.st.DeleteTask(t.ID); err != nil {
				a.showError("excluir a tarefa", err)
				return
			}
			a.handleEvent(model.EvTasks{})
			a.toast.show(i18n.T("Tarefa excluída"))
		})
}

// below é o ponto logo abaixo do centro de w (onde as caixinhas apontam).
func below(w gtk.Widgetter) (x, y float64) {
	b := gtk.BaseWidget(w)
	return float64(b.Width()) / 2, float64(b.Height())
}

// pickDue abre o calendário do prazo, com "Definir prazo" e, se houver, "Remover prazo".
func (a *App) pickDue(anchor gtk.Widgetter, t model.Task) {
	cal := gtk.NewCalendar()
	cal.AddCSSClass("task-cal")
	d := time.Now()
	if t.Due > 0 {
		d = time.Unix(t.Due, 0)
	}
	cal.SelectDay(glib.NewDateTimeLocal(d.Year(), int(d.Month()), d.Day(), 12, 0, 0))
	x, y := below(anchor)
	a.popup(anchor, x, y, cal, a.dueItems(cal, t))
	a.dlg.taskCal = cal
}

// dueItems são as ações sob o calendário do prazo.
func (a *App) dueItems(cal *gtk.Calendar, t model.Task) []menuItem {
	set := func(due int64) {
		t.Due = due
		a.saveTask(&t)
	}
	items := []menuItem{{label: i18n.T("Definir prazo"), icon: "x-office-calendar-symbolic", fn: func() {
		set(time.Date(cal.Year(), time.Month(cal.Month()+1), cal.Day(), 0, 0, 0, 0, time.Local).Unix())
	}}}
	if t.Due > 0 {
		items = append(items, menuItem{label: i18n.T("Remover prazo"), icon: "edit-clear-symbolic", danger: true, fn: func() { set(0) }})
	}
	return items
}

// askText abre uma caixinha (o popover dos menus) com um campo de texto e um botão. Enter
// ou o botão confirmam, mesmo com o campo vazio; Esc fecha sem fazer nada.
func (a *App) askText(anchor gtk.Widgetter, placeholder, text, action string, fn func(string)) {
	box := vbox(8, "ask-box")
	e := gtk.NewEntry()
	e.AddCSSClass("wm-search")
	e.SetPlaceholderText(placeholder)
	e.SetText(text)
	e.SetWidthChars(30)
	setAccessibleLabel(e, placeholder)
	btn := gtk.NewButtonWithLabel(action)
	btn.AddCSSClass("primary")
	btn.SetHAlign(gtk.AlignEnd)
	box.Append(e)
	box.Append(btn)
	ok := func() {
		txt := strings.TrimSpace(e.Text())
		a.closePopup()
		fn(txt)
	}
	e.ConnectActivate(ok)
	btn.ConnectClicked(ok)
	x, y := below(anchor)
	a.popup(anchor, x, y, box, nil)
	e.GrabFocus()
	a.dlg.askEntry = e
}

// addTask pergunta o comentário (opcional) e cria a tarefa com o retrato da mensagem.
func (cv *chatView) addTask(m *model.Message) {
	a := cv.a
	var anchor gtk.Widgetter = cv.box
	if r := cv.byID[m.ID]; r != nil && !r.dead {
		if h := r.albumHead; h != nil && !h.dead {
			r = h
		}
		if r.bubble != nil {
			anchor = r.bubble
		}
	}
	sender := selfSender
	if !m.FromMe {
		sender = a.senderName(m.SenderJID, m.SenderName)
	}
	t := model.Task{ChatJID: m.ChatJID, MsgID: m.ID, MsgType: m.Type, Preview: oneLine(previewText(m)),
		Sender: sender, ChatName: a.chatName(m.ChatJID), MsgTS: m.TS, Thumb: m.Thumb}
	a.askText(anchor, i18n.T("Comentário (opcional)"), "", i18n.T("Adicionar"), func(c string) {
		t.Comment, t.Created = c, time.Now().Unix()
		if a.saveTask(&t) {
			a.toast.show(i18n.T("Tarefa adicionada"))
		}
	})
}

// saveTask grava a tarefa e avisa o painel aberto (EvTasks).
func (a *App) saveTask(t *model.Task) bool {
	if err := a.st.PutTask(t); err != nil {
		a.showError("gravar a tarefa", err)
		return false
	}
	a.handleEvent(model.EvTasks{})
	return true
}

// openTask abre a conversa de origem na mensagem; se ela não existe mais, abre a conversa
// e avisa.
func (a *App) openTask(t *model.Task) {
	if t.ChatJID == "" {
		return
	}
	m, _ := a.st.Message(t.ChatJID, t.MsgID)
	a.openChat(t.ChatJID, m)
	if m == nil && a.chat.jid == t.ChatJID {
		a.toast.show(i18n.T("A mensagem original não está mais neste computador"))
	}
}
