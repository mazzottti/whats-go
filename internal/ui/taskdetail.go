package ui

import (
	"fmt"
	"os"
	"strings"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

// Detalhe da tarefa: página "task" da área principal (a.chatStack), no lugar da conversa.
// Mostra a mensagem de origem e as anotações, e tem um campo para anotar (texto com itens de
// checklist "* item" e blocos ``` de código, e uma imagem opcional). As anotações ficam só no banco local: nada daqui
// chama o envio do Backend.
//
// O detalhe é montado ao abrir e liberado ao fechar (texturas, imagem pendente e o
// temporário colado vão junto). A conversa que estava aberta fica guardada no painel
// (tasksUI.prev) e volta quando o painel fecha.

// Textos e medidas das anotações (os textos são traduzidos no ponto de uso).
const (
	noteImageSide   = 280 // lado máximo da miniatura da imagem no balão
	notePreviewSide = 64  // lado da prévia da imagem pendente, acima do campo
	tipNoteImage    = "Anexar imagem (ou cole com Ctrl+V)"
	tipNoteCheck    = "Item de checklist (Ctrl+L, ou comece a linha com * )"
	tipNoteCode     = "Bloco de código (```)"
	tipCopyCode     = "Copiar código"
	tipDropImage    = "Remover a imagem"
	notePrompt      = "Escreva uma anotação…"
	noteImagePrompt = "Comente a imagem (opcional)…"
	noteImageLabel  = "📷 Imagem"
)

type taskDetail struct {
	a *App
	t model.Task

	box    *gtk.Box
	check  *gtk.CheckButton
	title  *gtk.Label
	sub    *gtk.Label
	due    *gtk.Label
	cal    *gtk.Button
	trash  *gtk.Button
	more   *gtk.Button
	goBtn  *gtk.Button // "Ir para a conversa" (nil em tarefa avulsa)
	scroll *gtk.ScrolledWindow
	notes  *gtk.Box // anotações, refeitas a cada atualização
	shown  []model.TaskNote
	pics   []*gtk.Picture // miniaturas das anotações (texturas soltas ao refazer e ao fechar)
	grow   *growBox
	ph     *gtk.Label
	add    *gtk.Button
	list   *gtk.Button
	code   *gtk.Button
	image  *gtk.Button

	pend    string // imagem escolhida para a próxima anotação ("" = nenhuma)
	pendBox *gtk.Box
	pendPic *gtk.Picture
	closed  bool
}

// openDetail abre (ou troca) o detalhe da tarefa t. Uma conversa aberta fecha e fica
// guardada no painel para voltar quando ele fechar.
func (u *tasksUI) openDetail(a *App, t model.Task) {
	if d := u.detail; d != nil {
		if d.t.ID == t.ID {
			return
		}
		u.closeDetail(a)
	}
	if a.chat.jid != "" {
		u.prev = a.chat.jid
		a.closeChat()
	}
	d := newTaskDetail(a, t)
	u.detail = d
	a.chatStack.AddNamed(d.box, "task")
	a.chatStack.SetVisibleChildName("task")
	u.syncDetail(a)
	d.grow.tv.GrabFocus()
}

// closeDetail fecha o detalhe aberto e mostra a página vazia (o aviso das tarefas, com o
// painel aberto); quem vai abrir outra coisa (openChat) troca a página depois.
func (u *tasksUI) closeDetail(a *App) {
	d := u.detail
	if d == nil {
		return
	}
	u.detail = nil
	d.closed, d.grow.closed = true, true
	d.setPending("") // cancela a imagem pendente (e apaga o temporário colado)
	d.releasePics()
	a.closePopup() // menu ou calendário presos ao cabeçalho
	a.dropFocus(d.box)
	a.chatStack.SetVisibleChildName("empty")
	a.chatStack.Remove(d.box)
	a.releaseLater(d.box)
	// o buffer não é widget: solta a referência (e o sinal) dele à parte
	buf := d.grow.buf
	coreglib.IdleAdd(func() { coreglib.Destroy(buf) })
	for _, l := range []*gtk.ListBox{u.pendList, u.doneList} {
		if l != nil {
			l.UnselectAll()
		}
	}
	a.scheduleFreeMemory()
}

// closeTaskDetail fecha o detalhe aberto, se houver (openChat e closeChat).
func (a *App) closeTaskDetail() {
	if u := a.dlg.tasks; u != nil {
		u.closeDetail(a)
	}
}

func newTaskDetail(a *App, t model.Task) *taskDetail {
	d := &taskDetail{a: a, t: t}
	d.box = vbox(0, "chat-view", "task-detail")
	d.box.SetHExpand(true)

	// cabeçalho: concluir | título e origem | prazo, calendário, excluir, menu, fechar
	head := hbox(12, "chat-header")
	d.check = a.taskCheck(&t)
	head.Append(d.check)
	ht := vbox(1)
	ht.SetVAlign(gtk.AlignCenter)
	ht.SetHExpand(true)
	d.title = ellipsized("", "chat-title")
	d.sub = ellipsized("", "chat-subtitle")
	ht.Append(d.title)
	ht.Append(d.sub)
	head.Append(ht)
	d.due = label("", "task-due")
	d.due.SetVAlign(gtk.AlignCenter)
	head.Append(d.due)
	d.cal = iconButton("x-office-calendar-symbolic", i18n.T("Prazo"), func() { a.pickDue(d.cal, d.t) })
	setAccessibleLabel(d.cal, i18n.T("Prazo"))
	head.Append(d.cal)
	d.trash = iconButton("user-trash-symbolic", i18n.T("Excluir tarefa"), func() { a.deleteTask(d.t) })
	setAccessibleLabel(d.trash, i18n.T("Excluir tarefa"))
	head.Append(d.trash)
	d.more = iconButton("view-more-symbolic", i18n.T("Mais opções"), func() {
		x, y := below(d.more)
		a.popup(d.more, x, y, nil, a.taskItems(d.more, d.t))
	})
	setAccessibleLabel(d.more, i18n.T("Mais opções"))
	head.Append(d.more)
	cls := iconButton("window-close-symbolic", i18n.T("Fechar (Esc)"), func() {
		if u := a.dlg.tasks; u != nil {
			u.closeDetail(a)
		}
	})
	setAccessibleLabel(cls, i18n.T("Fechar a tarefa"))
	head.Append(cls)
	d.box.Append(head)

	// corpo: mensagem de origem e anotações
	col := vbox(0, "task-body")
	col.SetVAlign(gtk.AlignEnd)
	col.Append(d.source())
	d.notes = vbox(0)
	col.Append(d.notes)
	d.scroll = gtk.NewScrolledWindow()
	d.scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	d.scroll.SetChild(col)
	d.scroll.SetVExpand(true)
	d.scroll.AddCSSClass("messages")
	d.box.Append(d.scroll)

	// imagem pendente: prévia pequena acima do campo, com botão de remover
	d.pendBox = hbox(10, "note-attach")
	d.pendPic = gtk.NewPicture()
	d.pendPic.SetContentFit(gtk.ContentFitCover)
	d.pendPic.SetCanShrink(true)
	d.pendPic.SetVAlign(gtk.AlignCenter)
	d.pendPic.SetOverflow(gtk.OverflowHidden)
	d.pendPic.AddCSSClass("note-attach-pic")
	d.pendBox.Append(d.pendPic)
	pl := label(i18n.T("Imagem anexada"), "note-attach-text")
	pl.SetVAlign(gtk.AlignCenter)
	pl.SetHExpand(true)
	d.pendBox.Append(pl)
	drop := iconButton("window-close-symbolic", i18n.T(tipDropImage), func() { d.setPending("") })
	setAccessibleLabel(drop, i18n.T(tipDropImage))
	d.pendBox.Append(drop)
	clickable(d.pendBox, func() { d.grow.tv.GrabFocus() })
	d.pendBox.SetVisible(false)
	d.box.Append(d.pendBox)

	// campo da anotação: lápis | texto | checklist, código, imagem, gravar (sem figurinha, emoji nem áudio)
	bar := hbox(4, "composer", "note-bar")
	pen := icon("document-edit-symbolic", 18, "note-pen")
	pen.SetVAlign(gtk.AlignCenter)
	bar.Append(pen)
	entry := gtk.NewOverlay()
	entry.AddCSSClass("composer-entry")
	entry.SetHExpand(true)
	d.grow = newGrowBox(i18n.T("Anotação"))
	entry.SetChild(d.grow.sc)
	d.ph = label(i18n.T(notePrompt), "composer-placeholder")
	d.ph.SetCanTarget(false)
	d.ph.SetVAlign(gtk.AlignCenter)
	entry.AddOverlay(d.ph)
	bar.Append(entry)
	d.list = iconButton(iconCheck, i18n.T(tipNoteCheck), d.toggleList)
	d.code = iconButton(iconCode, i18n.T(tipNoteCode), d.insertCode)
	d.image = iconButton(iconImage, i18n.T(tipNoteImage), d.pickImage)
	for _, b := range []*gtk.Button{d.list, d.code, d.image} {
		setAccessibleLabel(b, b.TooltipText())
		b.SetVAlign(gtk.AlignEnd)
		b.SetFocusOnClick(false) // o cursor fica no campo
		bar.Append(b)
	}
	d.add = gtk.NewButton()
	d.add.AddCSSClass("flat")
	d.add.AddCSSClass("send-btn")
	d.add.SetVAlign(gtk.AlignEnd)
	d.add.SetChild(icon(iconSend, 20))
	d.add.SetTooltipText(i18n.T("Gravar anotação"))
	setAccessibleLabel(d.add, i18n.T("Gravar anotação"))
	d.add.SetFocusOnClick(false)
	d.add.SetSensitive(false)
	d.add.ConnectClicked(d.addNote)
	bar.Append(d.add)
	d.box.Append(bar)

	d.grow.buf.ConnectChanged(func() {
		d.grow.fit()
		d.ph.SetVisible(d.grow.text() == "")
		d.updateAdd()
	})
	kc := gtk.NewEventControllerKey()
	kc.SetPropagationPhase(gtk.PhaseCapture)
	kc.ConnectKeyPressed(func(keyval, keycode uint, state gdk.ModifierType) bool {
		return d.onKey(keyval, state)
	})
	d.grow.tv.AddController(kc)
	d.update(t)
	return d
}

// onKey: Enter grava (como no compositor), mas dentro de um bloco ``` ainda aberto quebra
// a linha e num item de checklist começa o próximo; num item vazio, encerra a lista e grava.
// O Ctrl+V com imagem é da janela (App.pasteFile).
func (d *taskDetail) onKey(keyval uint, state gdk.ModifierType) bool {
	switch keyval {
	case gdk.KEY_Return, gdk.KEY_KP_Enter:
		if state&(gdk.ShiftMask|gdk.ControlMask) == 0 {
			before := d.beforeCursor()
			if openFence(before) {
				d.grow.buf.InsertAtCursor("\n")
				return true
			}
			if item, empty := checkLine(before); empty {
				d.toggleList()
			} else if item {
				d.grow.buf.InsertAtCursor("\n" + checkMark)
				return true
			}
		}
		return d.a.enterKey(d.grow.buf, state, d.addNote)
	case gdk.KEY_l, gdk.KEY_L:
		if state&gdk.ControlMask != 0 {
			d.toggleList()
			return true
		}
	}
	return false
}

// beforeCursor é o texto do campo até o cursor.
func (d *taskDetail) beforeCursor() string {
	buf := d.grow.buf
	return buf.Text(buf.StartIter(), buf.IterAtMark(buf.GetInsert()), false)
}

// toggleList transforma a linha do cursor (ou as selecionadas) em itens de checklist; se
// todas já são, volta ao texto comum.
func (d *taskDetail) toggleList() {
	if d.closed {
		return
	}
	buf := d.grow.buf
	s, e, ok := buf.SelectionBounds()
	if !ok {
		s = buf.IterAtMark(buf.GetInsert())
		e = s
	}
	first, last := s.Line(), e.Line()
	lines := strings.Split(d.grow.text(), "\n")
	all := true
	for _, l := range lines[first : last+1] {
		all = all && strings.HasPrefix(l, checkMark)
	}
	buf.BeginUserAction()
	defer buf.EndUserAction()
	for n := first; n <= last; n++ {
		at, _ := buf.IterAtLine(n)
		switch {
		case all:
			end, _ := buf.IterAtLine(n)
			end.ForwardChars(len(checkMark))
			buf.Delete(at, end)
		case !strings.HasPrefix(lines[n], checkMark) && (first == last || lines[n] != ""):
			buf.Insert(at, checkMark)
		}
	}
	d.grow.tv.GrabFocus()
}

// insertCode envolve a seleção num bloco ``` ou, sem seleção, insere um bloco vazio com o
// cursor dentro. O bloco começa numa linha própria.
func (d *taskDetail) insertCode() {
	if d.closed {
		return
	}
	buf := d.grow.buf
	buf.BeginUserAction()
	defer buf.EndUserAction()
	sel := ""
	if s, e, ok := buf.SelectionBounds(); ok {
		sel = strings.Trim(buf.Text(s, e, false), "\n")
		buf.Delete(s, e)
	}
	open := "```\n"
	if b := d.beforeCursor(); b != "" && !strings.HasSuffix(b, "\n") {
		open = "\n" + open
	}
	buf.InsertAtCursor(open + sel)
	inside := buf.IterAtMark(buf.GetInsert()).Offset()
	buf.InsertAtCursor("\n```")
	if sel == "" {
		buf.PlaceCursor(buf.IterAtOffset(inside))
	}
	d.grow.tv.GrabFocus()
}

// pickImage abre o seletor de imagens para a próxima anotação.
func (d *taskDetail) pickImage() {
	d.a.chooseFile(i18n.T("Anexar imagem"), []string{"image/*"}, d.attach)
}

// attach deixa a imagem escolhida ou colada pendente e põe o cursor no campo para o
// comentário. Com o detalhe já fechado, só apaga o temporário.
func (d *taskDetail) attach(path string) {
	if d.closed {
		d.a.dropTempFile(path)
		return
	}
	d.setPending(path)
	d.grow.tv.GrabFocus()
}

// setPending troca a imagem pendente (path "" remove). O temporário colado que sai é
// apagado; arquivo grande demais ou que não abre como imagem é recusado com aviso.
func (d *taskDetail) setPending(path string) {
	if d.pend != "" && d.pend != path {
		d.a.dropTempFile(d.pend)
	}
	d.pend = ""
	d.pendPic.SetPaintable(nil)
	if path != "" {
		var tex *gdk.Texture
		if fi, err := os.Stat(path); err == nil && fi.Size() > model.MaxNoteImage {
			d.a.toast.show(fmt.Sprintf(i18n.T("A imagem passa de %d MB"), model.MaxNoteImage>>20))
		} else if tex = fileTexture(path, notePreviewSide, notePreviewSide); tex == nil {
			d.a.toast.show(i18n.T("Não foi possível abrir a imagem"))
		}
		if tex == nil {
			d.a.dropTempFile(path)
		} else {
			d.pend = path
			d.pendPic.SetPaintable(tex)
			d.pendPic.SetSizeRequest(tex.Width(), tex.Height()) // já reduzida; sem isso a foto em pé estica a faixa
		}
	}
	d.pendBox.SetVisible(d.pend != "")
	if d.pend != "" {
		d.ph.SetText(i18n.T(noteImagePrompt))
	} else {
		d.ph.SetText(i18n.T(notePrompt))
	}
	d.updateAdd()
}

// updateAdd ativa o botão de gravar com texto ou imagem.
func (d *taskDetail) updateAdd() {
	on := strings.TrimSpace(d.grow.text()) != "" || d.pend != ""
	d.add.SetSensitive(on)
	if on {
		d.add.AddCSSClass("active")
	} else {
		d.add.RemoveCSSClass("active")
	}
}

// source é a mensagem de origem num balão, com "Ir para a conversa"; numa tarefa avulsa,
// só um aviso com a data de criação.
func (d *taskDetail) source() gtk.Widgetter {
	t := &d.t
	if t.ChatJID == "" {
		p := label(fmt.Sprintf(i18n.T("Tarefa avulsa criada em %s"), fullDate(t.Created)), "system-pill")
		p.SetHAlign(gtk.AlignCenter)
		p.SetMarginTop(14)
		return p
	}
	line := hbox(0, "msg-line", "first")
	line.SetHAlign(gtk.AlignStart)
	b := vbox(2, "bubble", "in", "tail", "task-source")
	b.Append(ellipsized(taskSender(t), "sender", senderClass(t.Sender)))
	pic := starredPreview(&model.Message{Type: t.MsgType, Thumb: t.Thumb})
	if pic != nil {
		b.Append(pic)
	}
	if pic == nil || t.MsgType != model.TypeSticker {
		l := wrapped(t.Preview, "msg-text")
		l.SetMaxWidthChars(d.a.chat.maxChars)
		l.SetSelectable(true)
		b.Append(l)
	}
	meta := label(dateLabel(t.MsgTS)+", "+clockTime(t.MsgTS), "msg-meta")
	meta.SetHAlign(gtk.AlignEnd)
	b.Append(meta)
	b.Append(vbox(0, "card-sep"))
	d.goBtn = gtk.NewButtonWithLabel(i18n.T("Ir para a conversa"))
	d.goBtn.AddCSSClass("flat")
	d.goBtn.AddCSSClass("card-btn")
	d.goBtn.ConnectClicked(func() { d.a.openTask(&d.t) })
	b.Append(d.goBtn)
	line.Append(b)
	return line
}

// update mostra a tarefa t (relida do banco) e refaz as anotações se mudaram.
func (d *taskDetail) update(t model.Task) {
	d.t = t
	if d.check.Active() != (t.Done > 0) {
		d.check.SetActive(t.Done > 0) // o toggled vê que já está assim e não grava
	}
	d.title.SetText(taskTitle(&t))
	d.title.SetTooltipText(t.Comment)
	sub := taskOrigin(&t)
	if t.ChatJID != "" {
		sub += " · " + dateLabel(t.MsgTS) + ", " + clockTime(t.MsgTS)
	}
	d.sub.SetText(sub)
	d.box.RemoveCSSClass("task-done")
	d.due.RemoveCSSClass("overdue")
	switch {
	case t.Done > 0:
		d.box.AddCSSClass("task-done")
		d.due.SetText(fmt.Sprintf(i18n.T("Concluída em %s"), fullDate(t.Done)))
	case t.Due > 0:
		d.due.SetText(fmt.Sprintf(i18n.T("Prazo: %s"), dueText(t.Due, false)))
		if t.Due < dayStart(time.Now()).Unix() {
			d.due.AddCSSClass("overdue")
		}
	default:
		d.due.SetText("")
	}
	d.due.SetVisible(d.due.Text() != "")
	d.cal.SetVisible(t.Done == 0)
	d.loadNotes()
}

// loadNotes relê as anotações e refaz a lista se algo mudou (rola até a última).
func (d *taskDetail) loadNotes() {
	ns, err := d.a.st.TaskNotes(d.t.ID)
	if err != nil {
		d.a.showError("ler as anotações", err)
		return
	}
	if sameNotes(ns, d.shown) && d.notes.FirstChild() != nil {
		return
	}
	d.shown = ns
	d.releasePics()
	for c := d.notes.FirstChild(); c != nil; c = d.notes.FirstChild() {
		d.notes.Remove(c)
		d.a.releaseLater(c)
	}
	if len(ns) == 0 {
		p := wrapped(i18n.T("Escreva abaixo para anotar o andamento desta tarefa. As anotações ficam só neste computador; nada é enviado."), "system-pill", "task-hint")
		p.SetJustify(gtk.JustifyCenter)
		p.SetXAlign(0.5)
		p.SetHAlign(gtk.AlignCenter)
		p.SetMaxWidthChars(48)
		d.notes.Append(p)
		return
	}
	pill := label(i18n.T("Anotações"), "date-pill")
	pill.SetHAlign(gtk.AlignCenter)
	d.notes.Append(pill)
	for _, n := range ns {
		d.notes.Append(d.noteRow(n))
	}
	d.toBottom()
}

// releasePics solta as texturas das miniaturas (o GTK libera os widgets depois).
func (d *taskDetail) releasePics() {
	for _, p := range d.pics {
		p.SetPaintable(nil)
	}
	d.pics = nil
}

func sameNotes(a, b []model.TaskNote) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// noteRow é uma anotação num balão à direita: imagem, texto e blocos de código;
// botão direito: Copiar (com texto), Excluir.
func (d *taskDetail) noteRow(n model.TaskNote) gtk.Widgetter {
	a := d.a
	line := hbox(0, "msg-line", "first")
	line.SetHAlign(gtk.AlignEnd)
	b := vbox(4, "bubble", "out", "tail", "task-note")
	if n.Image != "" {
		b.Append(d.noteImage(n))
	}
	k := 0
	for _, p := range splitNote(n.Text) {
		switch {
		case p.code:
			b.Append(d.codeBlock(p))
		case p.check:
			b.Append(d.checkItem(&n, k, p))
			k++
		default:
			b.Append(d.noteText(p.text))
		}
	}
	meta := label(dateLabel(n.TS)+", "+clockTime(n.TS), "msg-meta")
	meta.SetHAlign(gtk.AlignEnd)
	b.Append(meta)
	line.Append(b)
	onRightClick(b, func(x, y float64) { a.popup(b, x, y, nil, a.noteItems(n)) })
	return line
}

// checkItem é o k-ésimo item de checklist da anotação n: caixinha e texto, riscado quando
// feito. Marcar grava na hora e muda só este item, sem refazer a lista nem rolar.
func (d *taskDetail) checkItem(n *model.TaskNote, k int, p textPart) gtk.Widgetter {
	row := hbox(8, "note-check")
	chk := gtk.NewCheckButton()
	chk.SetVAlign(gtk.AlignStart)
	chk.SetFocusOnClick(false)
	chk.SetActive(p.done)
	setAccessibleLabel(chk, plainStyles(p.text))
	l := d.noteText(p.text)
	l.SetHExpand(true)
	paint := func() {
		if chk.Active() {
			row.AddCSSClass("checked")
		} else {
			row.RemoveCSSClass("checked")
		}
	}
	paint()
	chk.ConnectToggled(func() {
		if d.closed {
			return
		}
		text := setCheck(n.Text, k, chk.Active())
		if text == n.Text {
			return // volta de uma gravação que falhou
		}
		if err := d.a.st.SetTaskNoteText(n.ID, text); err != nil {
			d.a.showError("marcar o item", err)
			chk.SetActive(!chk.Active())
			return
		}
		n.Text = text
		for i := range d.shown {
			if d.shown[i].ID == n.ID {
				d.shown[i].Text = text
			}
		}
		paint()
		d.a.handleEvent(model.EvTasks{})
	})
	row.Append(chk)
	row.Append(l)
	return row
}

// noteText é um trecho comum da anotação, com os estilos e links das mensagens.
func (d *taskDetail) noteText(text string) *gtk.Label {
	l := wrapped("", "msg-text")
	l.SetSelectable(true)
	l.SetCanFocus(false)
	l.SetMaxWidthChars(d.a.chat.maxChars)
	link := d.a.theme.pal.OutLink
	l.SetMarkup(formatMarkup(text, nil, link))
	return l
}

// codeBlock é um bloco ``` numa caixa própria: legenda da linguagem (se houver), botão de
// copiar só o código e o texto em fonte monoespaçada, com espaços e quebras preservados.
// Linhas longas quebram em qualquer caractere para não alargar o balão.
func (d *taskDetail) codeBlock(p textPart) gtk.Widgetter {
	box := vbox(0, "code-block")
	head := hbox(4, "code-head")
	lang := label(p.lang, "code-lang")
	lang.SetHExpand(true)
	lang.SetVAlign(gtk.AlignCenter)
	head.Append(lang)
	code := p.text
	cp := iconButton("edit-copy-symbolic", i18n.T(tipCopyCode), func() {
		gdk.DisplayGetDefault().Clipboard().SetText(code)
		d.a.toast.show(i18n.T("Código copiado"))
	})
	cp.AddCSSClass("code-copy")
	setAccessibleLabel(cp, i18n.T(tipCopyCode))
	head.Append(cp)
	box.Append(head)
	l := label(code, "code-text")
	l.SetWrap(true)
	l.SetWrapMode(pango.WrapChar)
	l.SetSelectable(true)
	l.SetCanFocus(false)
	l.SetMaxWidthChars(d.a.chat.maxChars)
	box.Append(l)
	return box
}

// noteImage é a miniatura da imagem (decodificada já reduzida); clicar abre o visualizador.
// Arquivo sumido ou ilegível vira um aviso discreto.
func (d *taskDetail) noteImage(n model.TaskNote) gtk.Widgetter {
	tex := fileTexture(n.Image, noteImageSide, noteImageSide)
	if tex == nil {
		box := hbox(6, "note-missing")
		box.Append(icon("image-missing-symbolic", 16))
		box.Append(label(i18n.T("Imagem não encontrada neste computador")))
		return box
	}
	pic := gtk.NewPictureForPaintable(tex)
	pic.SetContentFit(gtk.ContentFitCover)
	pic.SetCanShrink(true)
	pic.SetSizeRequest(tex.Width(), tex.Height())
	pic.SetHAlign(gtk.AlignStart)
	pic.SetOverflow(gtk.OverflowHidden)
	pic.AddCSSClass("media-pic")
	pic.SetTooltipText(i18n.T("Abrir a imagem"))
	setAccessibleLabel(pic, i18n.T("Imagem da anotação"))
	d.pics = append(d.pics, pic)
	clickable(pic, func() { d.a.showNoteImage(n) })
	return pic
}

// showNoteImage abre a imagem da anotação no visualizador de mídia (sem conversa: sem
// vizinhas nem download).
func (a *App) showNoteImage(n model.TaskNote) {
	if !fileExists(n.Image) {
		a.toast.show(i18n.T("A imagem não está mais neste computador"))
		return
	}
	m := model.Message{ID: fmt.Sprintf("anotacao-%d", n.ID), Type: model.TypeImage, FromMe: true, TS: n.TS, MediaPath: n.Image}
	a.showMedia(&m, n.Image)
}

// noteItems são as ações de uma anotação ("Copiar" só se houver texto).
func (a *App) noteItems(n model.TaskNote) []menuItem {
	var items []menuItem
	if n.Text != "" {
		items = append(items, menuItem{label: i18n.T("Copiar"), icon: "edit-copy-symbolic", fn: func() { gdk.DisplayGetDefault().Clipboard().SetText(n.Text) }}, menuItem{})
	}
	return append(items, menuItem{label: i18n.T("Excluir anotação"), icon: "user-trash-symbolic", danger: true, fn: func() {
		a.confirm(i18n.T("Excluir anotação?"), i18n.T("A anotação será apagada deste computador."), i18n.T("Excluir"), func() {
			if err := a.st.DeleteTaskNote(n.ID); err != nil {
				a.showError("excluir a anotação", err)
				return
			}
			a.handleEvent(model.EvTasks{})
		})
	}})
}

// addNote grava o texto e a imagem do campo como anotação (só no banco local; o store
// guarda a cópia da imagem) e limpa o campo.
func (d *taskDetail) addNote() {
	txt := strings.TrimSpace(d.grow.text())
	if (txt == "" && d.pend == "") || d.closed {
		return
	}
	n := model.TaskNote{TaskID: d.t.ID, Text: txt, TS: time.Now().Unix(), Image: d.pend}
	if err := d.a.st.AddTaskNote(&n); err != nil {
		d.a.showError("gravar a anotação", err)
		return
	}
	d.grow.buf.SetText("")
	d.setPending("")
	d.grow.tv.GrabFocus()
	d.a.handleEvent(model.EvTasks{})
}

// toBottom rola até a última anotação depois que o GTK refizer o tamanho da lista.
func (d *taskDetail) toBottom() {
	n := 0
	coreglib.TimeoutAdd(40, func() bool {
		if d.closed {
			return false
		}
		adj := d.scroll.VAdjustment()
		adj.SetValue(adj.Upper() - adj.PageSize())
		n++
		return n < 4
	})
}
