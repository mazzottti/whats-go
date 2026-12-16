package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

// newDialog cria uma janela modal com cabeçalho; Esc fecha. Ao fechar, é destruída.
func (a *App) newDialog(title string, w, h int) (*gtk.Window, *gtk.Box) {
	win := gtk.NewWindow()
	win.SetTitle(title)
	win.SetTransientFor(&a.win.Window)
	win.SetModal(true)
	win.SetDestroyWithParent(true)
	win.SetDefaultSize(w, h)
	win.AddCSSClass("wg-dialog")
	outer := vbox(0)
	head := hbox(12, "dialog-header")
	head.Append(iconButton("window-close-symbolic", i18n.T("Fechar"), func() { a.closeWindow(win) }))
	t := label(title, "dialog-title")
	t.SetVAlign(gtk.AlignCenter)
	head.Append(t)
	outer.Append(head)
	body := vbox(0)
	body.SetVExpand(true)
	outer.Append(body)
	win.SetChild(outer)
	kc := gtk.NewEventControllerKey()
	kc.ConnectKeyPressed(func(keyval, keycode uint, state gdk.ModifierType) bool {
		if keyval == gdk.KEY_Escape {
			a.closeWindow(win)
			return true
		}
		return false
	})
	win.AddController(kc)
	win.ConnectCloseRequest(func() bool {
		a.runCloseHook(win)
		a.scheduleFreeMemory()
		return false
	})
	return win, body
}

// dialogs guarda os últimos diálogos abertos (o autoteste aciona os botões por aqui).
type dialogs struct {
	confirmWin   *gtk.Window
	confirmOK    *gtk.Button
	confirmEntry *gtk.Entry // palavra a digitar (nil = confirmação comum)
	forward      *pickUI
	forwardWin   *gtk.Window
	forwardBtn   *gtk.Button
	newChat      *pickUI
	newChatWin   *gtk.Window
	contact      *pickUI
	starred      *gtk.ListBox
	starredPnl   *sidePanel
	starredN     int
	attach       *attachDialog
	viewer       *viewer

	// rodada 3
	newChatPhone *gtk.Entry
	newChatGo    *gtk.Button
	settings     *settingsUI
	profile      *profileUI
	newGroup     *newGroupUI
	join         *joinUI
	status       *statusList
	statusView   *statusViewer
	textStatus   *textStatusUI
	mediaStatus  *mediaStatusUI
	addPeople    *pickUI
	addPeopleBtn *gtk.Button
	invite       *inviteUI

	tasks    *tasksUI
	askEntry *gtk.Entry    // campo da última caixinha de texto (askText)
	taskCal  *gtk.Calendar // calendário do último seletor de prazo

	event        *eventDialog // formulário "Novo evento" aberto (events.go)
	eventReplies *gtk.Window  // lista de quem respondeu ao evento
}

// confirm pergunta antes de uma ação destrutiva.
func (a *App) confirm(title, text, action string, fn func()) {
	a.confirmWord(title, text, action, "", fn)
}

// confirmWord é o confirm que só libera o botão depois de digitar word (maiúsculas tanto
// faz), para o que não tem volta. Com word vazia, é a confirmação comum.
func (a *App) confirmWord(title, text, action, word string, fn func()) {
	win, body := a.newDialog(title, 420, -1)
	body.AddCSSClass("dialog-body")
	body.SetSpacing(18)
	l := wrapped(text, "info-value")
	l.SetMaxWidthChars(46)
	body.Append(l)
	ok := gtk.NewButtonWithLabel(action)
	ok.AddCSSClass("primary")
	a.dlg.confirmEntry = nil
	if word != "" {
		e := gtk.NewEntry()
		e.AddCSSClass("wg-search")
		e.SetPlaceholderText(fmt.Sprintf(i18n.T("Digite %s para confirmar"), word))
		setAccessibleLabel(e, fmt.Sprintf(i18n.T("Digite %s para confirmar"), word))
		ok.SetSensitive(false)
		e.ConnectChanged(func() { ok.SetSensitive(strings.EqualFold(strings.TrimSpace(e.Text()), word)) })
		e.ConnectActivate(func() {
			if ok.Sensitive() {
				ok.Activate()
			}
		})
		body.Append(e)
		a.dlg.confirmEntry = e
	}
	btns := hbox(10)
	btns.SetHAlign(gtk.AlignEnd)
	cancel := gtk.NewButtonWithLabel(i18n.T("Cancelar"))
	cancel.AddCSSClass("secondary")
	cancel.ConnectClicked(func() { a.closeWindow(win) })
	ok.ConnectClicked(func() {
		a.closeWindow(win)
		a.dlg.confirmOK, a.dlg.confirmWin, a.dlg.confirmEntry = nil, nil, nil
		fn()
	})
	btns.Append(cancel)
	btns.Append(ok)
	body.Append(btns)
	a.dlg.confirmOK, a.dlg.confirmWin = ok, win
	win.Present()
	if e := a.dlg.confirmEntry; e != nil {
		e.GrabFocus()
	} else {
		ok.GrabFocus()
	}
}

// pickItem é um item de lista filtrável (conversas ou contatos).
type pickItem struct {
	jid, name, sub, avatar string
}

// pickUI é uma lista filtrável de itens, com marcação múltipla opcional.
type pickUI struct {
	search *gtk.SearchEntry
	list   *gtk.ListBox
	items  []pickItem
	checks []*gtk.CheckButton
	onPick func(sel []pickItem)
}

func (p *pickUI) selected() []pickItem {
	var out []pickItem
	for i, c := range p.checks {
		if c != nil && c.Active() {
			out = append(out, p.items[i])
		}
	}
	return out
}

// index devolve a posição do JID na lista (-1 se não há).
func (p *pickUI) index(jid string) int {
	for i, it := range p.items {
		if it.jid == jid {
			return i
		}
	}
	return -1
}

// activate age como um clique na linha i.
func (p *pickUI) activate(i int) {
	if i < 0 || i >= len(p.items) {
		return
	}
	if p.checks[i] != nil {
		p.checks[i].SetActive(!p.checks[i].Active())
		return
	}
	if p.onPick != nil {
		p.onPick([]pickItem{p.items[i]})
	}
}

func (a *App) pickList(body *gtk.Box, items []pickItem, multi bool, onPick func(sel []pickItem)) *pickUI {
	p := &pickUI{items: items, checks: make([]*gtk.CheckButton, len(items)), onPick: onPick}
	search := gtk.NewSearchEntry()
	search.AddCSSClass("wg-search")
	search.SetMarginStart(12)
	search.SetMarginEnd(12)
	search.SetMarginTop(10)
	search.SetMarginBottom(6)
	setAccessibleLabel(search, i18n.T("Pesquisar"))
	body.Append(search)
	list := gtk.NewListBox()
	list.AddCSSClass("pick-list")
	list.SetSelectionMode(gtk.SelectionNone)
	rows := make([]*gtk.Box, len(items))
	for i, it := range items {
		row := hbox(12)
		row.SetMarginTop(2)
		row.SetMarginBottom(2)
		if multi {
			cb := gtk.NewCheckButton()
			cb.SetCanTarget(false)
			p.checks[i] = cb
			row.Append(cb)
		}
		av := newAvatar(40)
		av.set(a, it.jid, it.name, it.avatar)
		row.Append(av.box)
		col := vbox(1)
		col.SetVAlign(gtk.AlignCenter)
		col.Append(ellipsized(it.name, "chat-name"))
		if it.sub != "" {
			col.Append(ellipsized(it.sub, "chat-preview"))
		}
		row.Append(col)
		list.Append(row)
		rows[i] = row
	}
	sc := gtk.NewScrolledWindow()
	sc.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	sc.SetChild(list)
	sc.SetVExpand(true)
	sc.SetMarginStart(6)
	sc.SetMarginEnd(6)
	body.Append(sc)
	// filtro manual (SetFilterFunc criaria um ciclo entre widgets no registro do gotk4)
	search.ConnectSearchChanged(func() {
		q := strings.ToLower(strings.TrimSpace(search.Text()))
		for i, it := range items {
			ok := q == "" || strings.Contains(strings.ToLower(it.name), q) || strings.Contains(it.sub, q)
			if p := rows[i].Parent(); p != nil {
				gtk.BaseWidget(p).SetVisible(ok)
			}
		}
	})
	// Enter na busca escolhe o primeiro visível
	search.ConnectActivate(func() {
		for i := range items {
			if pr := rows[i].Parent(); pr != nil && gtk.BaseWidget(pr).Visible() {
				p.activate(i)
				return
			}
		}
	})
	list.ConnectRowActivated(func(row *gtk.ListBoxRow) { p.activate(row.Index()) })
	p.search, p.list = search, list
	return p
}

func (a *App) chatItems() []pickItem {
	cs, _ := a.st.Chats(false)
	out := make([]pickItem, 0, len(cs))
	for _, c := range cs {
		sub := ""
		if c.IsGroup {
			sub = i18n.T("Grupo")
		} else {
			sub = phoneOf(c.JID)
		}
		out = append(out, pickItem{jid: c.JID, name: c.Name, sub: sub, avatar: existingPath(c.AvatarPath)})
	}
	return out
}

// showForward escolhe conversas para encaminhar a mensagem.
func (a *App) showForward(chat, id string) {
	win, body := a.newDialog(i18n.T("Encaminhar mensagem para"), 440, 600)
	p := a.pickList(body, a.chatItems(), true, nil)
	foot := hbox(0, "dialog-body")
	foot.Append(spacer())
	send := gtk.NewButtonWithLabel(i18n.T("Encaminhar"))
	send.AddCSSClass("primary")
	send.ConnectClicked(func() {
		sel := p.selected()
		if len(sel) == 0 {
			a.toast.show(i18n.T("Escolha pelo menos uma conversa"))
			return
		}
		a.closeWindow(win)
		a.dlg.forward, a.dlg.forwardWin, a.dlg.forwardBtn = nil, nil, nil
		be := a.be
		a.run("encaminhar", func() error {
			for _, it := range sel {
				if err := be.ForwardMessage(chat, id, it.jid); err != nil {
					return err
				}
			}
			coreglib.IdleAdd(func() { a.toast.show(i18n.T("Mensagem encaminhada")) })
			return nil
		})
	})
	foot.Append(send)
	body.Append(foot)
	a.dlg.forward, a.dlg.forwardWin, a.dlg.forwardBtn = p, win, send
	win.Present()
	p.search.GrabFocus()
}

// showNewChat lista os contatos para começar uma conversa.
func (a *App) showNewChat() {
	win, body := a.newDialog(i18n.T("Nova conversa"), 420, 620)
	if a.ex() != nil {
		// número de telefone (CheckPhone) e atalhos para grupos
		ph := hbox(8, "newchat-phone")
		e := gtk.NewEntry()
		e.SetHExpand(true)
		e.SetPlaceholderText(i18n.T("Número de telefone com DDD"))
		e.SetInputPurpose(gtk.InputPurposePhone)
		e.AddCSSClass("wg-search")
		setAccessibleLabel(e, i18n.T("Número de telefone"))
		ph.Append(e)
		gob := gtk.NewButtonWithLabel(i18n.T("Conversar"))
		gob.AddCSSClass("primary")
		ph.Append(gob)
		do := func() { a.checkPhoneChat(e.Text(), win, gob) }
		e.ConnectActivate(do)
		gob.ConnectClicked(do)
		body.Append(ph)
		ng := infoRow("system-users-symbolic", i18n.T("Novo grupo"), nil, nil, func() {
			a.closeWindow(win)
			a.dlg.newChat, a.dlg.newChatWin, a.dlg.newChatPhone, a.dlg.newChatGo = nil, nil, nil, nil
			a.showNewGroup()
		})
		ng.AddCSSClass("dialog-row")
		body.Append(ng)
		body.Append(label(i18n.T("Contatos"), "info-label", "dialog-sub"))
		a.dlg.newChatPhone, a.dlg.newChatGo = e, gob
	}
	inBackground(func() ([]model.Contact, error) { return a.be.Contacts() }, func(cs []model.Contact, err error) {
		if err != nil {
			a.showError("listar os contatos", err)
			a.closeWindow(win)
			return
		}
		sort.Slice(cs, func(i, j int) bool { return strings.ToLower(cs[i].Name) < strings.ToLower(cs[j].Name) })
		items := make([]pickItem, 0, len(cs))
		for _, c := range cs {
			path := ""
			if ch, _ := a.st.Chat(c.JID); ch != nil {
				path = existingPath(ch.AvatarPath)
			}
			items = append(items, pickItem{jid: c.JID, name: orStr(c.Name, phoneOf(c.JID)), sub: c.Phone, avatar: path})
		}
		p := a.pickList(body, items, false, func(sel []pickItem) {
			a.closeWindow(win)
			a.dlg.newChat, a.dlg.newChatWin, a.dlg.newChatPhone, a.dlg.newChatGo = nil, nil, nil, nil
			it := sel[0]
			if err := a.st.EnsureChat(it.jid, it.name, false); err != nil {
				a.showError("abrir a conversa", err)
				return
			}
			a.sidebar.chatChanged(it.jid, false)
			a.openChat(it.jid, nil)
		})
		a.dlg.newChat = p
		if a.dlg.newChatPhone == nil {
			p.search.GrabFocus()
		}
	})
	a.dlg.newChatWin = win
	a.onWindowClosed(win, func() {
		if a.dlg.newChatWin == win {
			a.dlg.newChat, a.dlg.newChatWin, a.dlg.newChatPhone, a.dlg.newChatGo = nil, nil, nil, nil
		}
	})
	win.Present()
	if a.dlg.newChatPhone != nil {
		a.dlg.newChatPhone.GrabFocus()
	}
}

// showSendContact envia um contato como cartão.
func (a *App) showSendContact(chat string) {
	if chat == "" {
		return
	}
	win, body := a.newDialog(i18n.T("Enviar contato"), 420, 620)
	inBackground(func() ([]model.Contact, error) { return a.be.Contacts() }, func(cs []model.Contact, err error) {
		if err != nil {
			a.showError("listar os contatos", err)
			a.closeWindow(win)
			return
		}
		items := make([]pickItem, 0, len(cs))
		byJID := map[string]model.Contact{}
		for _, c := range cs {
			items = append(items, pickItem{jid: c.JID, name: orStr(c.Name, phoneOf(c.JID)), sub: c.Phone})
			byJID[c.JID] = c
		}
		a.dlg.contact = a.pickList(body, items, false, func(sel []pickItem) {
			a.closeWindow(win)
			a.dlg.contact = nil
			c := byJID[sel[0].jid]
			a.run("enviar o contato", func() error { return a.be.SendContact(chat, c, model.SendOpts{}) })
		})
	})
	win.Present()
}

// starredPreview devolve a imagem pequena de uma favorita (figurinha, foto, vídeo ou GIF),
// ou nil se não houver nada para mostrar.
func starredPreview(m *model.Message) gtk.Widgetter {
	var tex gdk.Paintabler
	side := 96
	switch m.Type {
	case model.TypeSticker:
		p := m.MediaPath
		if parseExtra(m.Extra).Lottie {
			p = animWebPFor(p, true) // Lottie: o primeiro quadro da conversão em cache
		}
		if fileExists(p) {
			if t := fileTexture(p, side, side); t != nil {
				tex = t
			}
		}
		if tex == nil {
			if t := thumbTexture(m.Thumb, false); t != nil {
				tex = t
			}
		}
	case model.TypeImage, model.TypeVideo, model.TypeGIF:
		side = 72
		if t := thumbTexture(m.Thumb, false); t != nil {
			tex = t
		}
	}
	if tex == nil {
		return nil
	}
	// Image com tamanho fixo: Picture cresceria até o tamanho natural da textura.
	pic := gtk.NewImageFromPaintable(tex)
	pic.SetPixelSize(side)
	pic.SetHAlign(gtk.AlignStart)
	if m.Type != model.TypeSticker {
		pic.AddCSSClass("media-pic")
	}
	return pic
}

// showStarred lista as mensagens favoritas num painel da coluna esquerda; clicar abre a
// conversa na mensagem (o painel continua aberto, como no WhatsApp).
// chatJID "" lista as de todas as conversas; senão, só as daquela conversa.
func (a *App) showStarred(chatJID string) {
	ms, err := a.st.Starred(chatJID, 200)
	if err != nil {
		a.showError("ler as favoritas", err)
		return
	}
	title := i18n.T("Mensagens favoritas")
	if chatJID != "" {
		title = i18n.T("Favoritas da conversa")
	}
	p := a.openPanel("starred", title, false)
	body := p.body
	p.onClose(func() {
		if a.dlg.starredPnl == p {
			a.dlg.starredPnl, a.dlg.starred = nil, nil
		}
	})
	a.dlg.starredPnl, a.dlg.starred, a.dlg.starredN = p, nil, len(ms)
	if len(ms) == 0 {
		txt := i18n.T("Nenhuma mensagem favorita.")
		if chatJID != "" {
			txt = i18n.T("Nenhuma mensagem favorita nesta conversa.")
		}
		l := wrapped(txt+"\n"+i18n.T("Passe o mouse numa mensagem, clique na setinha e escolha \"Favoritar\"."), "side-empty")
		l.SetJustify(gtk.JustifyCenter)
		l.SetXAlign(0.5)
		body.Append(l)
		return
	}
	list := gtk.NewListBox()
	list.AddCSSClass("pick-list")
	list.AddCSSClass("starred-list")
	list.SetSelectionMode(gtk.SelectionNone)
	for i := range ms {
		m := ms[i]
		box := vbox(3)
		box.SetMarginTop(6)
		box.SetMarginBottom(6)
		l1 := hbox(6)
		who := a.senderName(m.SenderJID, m.SenderName)
		if m.FromMe {
			who = i18n.T("Você")
		}
		head := who + " ▸ " + a.chatName(m.ChatJID)
		if chatJID != "" {
			head = who
		}
		l1.Append(ellipsized(head, "chat-name"))
		l1.Append(spacer())
		l1.Append(label(listTime(m.TS), "chat-time"))
		box.Append(l1)
		// figurinha e mídia com miniatura aparecem como imagem, não só como texto
		pic := starredPreview(&m)
		if pic != nil {
			box.Append(pic)
		}
		if pic == nil || m.Type != model.TypeSticker {
			t := wrapped(previewText(&m), "search-hit-text")
			t.SetLines(3)
			t.SetEllipsize(pango.EllipsizeEnd)
			box.Append(t)
		}
		list.Append(box)
	}
	list.ConnectRowActivated(func(row *gtk.ListBoxRow) {
		i := row.Index()
		if i < 0 || i >= len(ms) {
			return
		}
		m := ms[i]
		a.openChat(m.ChatJID, &m)
	})
	a.dlg.starred = list
	sc := gtk.NewScrolledWindow()
	sc.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	sc.SetChild(list)
	sc.SetVExpand(true)
	body.Append(sc)
}

// attachDialog é a pré-visualização de um anexo antes do envio.
type attachDialog struct {
	win       *gtk.Window
	caption   *gtk.Entry
	asSticker *gtk.CheckButton
	send      func()
}

// showAttachPreview mostra o anexo com legenda antes de enviar. temp: arquivo temporário
// do app, apagado ao cancelar e tratado por finishTempSend depois do envio.
func (a *App) showAttachPreview(chat, path string, kind model.MsgType, reply *model.Message, temp bool) *attachDialog {
	title := "Enviar arquivo"
	switch kind {
	case model.TypeImage, model.TypeGIF:
		title = "Enviar imagem"
	case model.TypeVideo:
		title = "Enviar vídeo"
	case model.TypeAudio:
		title = "Enviar áudio"
	case model.TypeSticker:
		title = "Enviar figurinha"
	}
	win, body := a.newDialog(i18n.T(title), 560, 600)
	body.AddCSSClass("dialog-body")
	body.SetSpacing(12)
	prev := vbox(8, "attach-preview")
	prev.SetVExpand(true)
	var pic *gtk.Picture
	switch kind {
	case model.TypeImage, model.TypeSticker, model.TypeGIF:
		pic = gtk.NewPicture()
		pic.SetContentFit(gtk.ContentFitContain)
		pic.SetCanShrink(true)
		pic.SetVExpand(true)
		if t := fileTexture(path, 900, 700); t != nil {
			pic.SetPaintable(t)
		} else {
			pic.SetVisible(false)
			l := label(i18n.T("Não foi possível mostrar a imagem"), "dim")
			l.SetXAlign(0.5)
			l.SetVExpand(true)
			prev.Append(l)
		}
		prev.Append(pic)
	default:
		ic := "x-office-document-symbolic"
		switch kind {
		case model.TypeVideo:
			ic = "video-x-generic-symbolic"
		case model.TypeAudio:
			ic = "audio-x-generic-symbolic"
		}
		im := icon(ic, 96, "dim")
		im.SetVExpand(true)
		im.SetVAlign(gtk.AlignEnd)
		prev.Append(im)
		size := ""
		if fi, err := os.Stat(path); err == nil {
			size = humanSize(fi.Size())
		}
		n := label(filepath.Base(path), "info-value")
		n.SetXAlign(0.5)
		n.SetEllipsize(pango.EllipsizeMiddle)
		prev.Append(n)
		s := label(size, "dim")
		s.SetXAlign(0.5)
		s.SetVExpand(true)
		s.SetVAlign(gtk.AlignStart)
		prev.Append(s)
	}
	body.Append(prev)

	d := &attachDialog{win: win}
	if kind == model.TypeImage {
		d.asSticker = gtk.NewCheckButtonWithLabel(i18n.T("Enviar como figurinha"))
		body.Append(d.asSticker)
	}
	caption := gtk.NewEntry()
	caption.SetPlaceholderText(i18n.T("Adicione uma legenda…"))
	caption.AddCSSClass("wg-search")
	setAccessibleLabel(caption, i18n.T("Legenda"))
	if kind == model.TypeSticker || kind == model.TypeAudio {
		caption.SetVisible(false)
	}
	d.caption = caption
	row := hbox(10)
	caption.SetHExpand(true)
	row.Append(caption)
	send := gtk.NewButtonWithLabel(i18n.T("Enviar"))
	send.AddCSSClass("primary")
	row.Append(send)
	body.Append(row)
	opts := model.SendOpts{}
	quoteOpts(&opts, reply, chat)
	sent := false
	d.send = func() {
		if sent {
			return
		}
		sent = true
		k := kind
		if d.asSticker != nil && d.asSticker.Active() {
			k = model.TypeSticker
		}
		capt := strings.TrimSpace(caption.Text())
		if k == model.TypeSticker || k == model.TypeAudio {
			capt = ""
		}
		if pic != nil {
			pic.SetPaintable(nil) // solta a textura da pré-visualização
		}
		a.closeWindow(win)
		a.dlg.attach = nil
		if a.chat.jid == chat {
			a.chat.stick = true
		}
		// conversões (figurinha, GIF→MP4, voz) são feitas pelo backend
		a.run("enviar o arquivo", func() error {
			err := a.be.SendMedia(chat, path, k, capt, opts)
			if err == nil && temp {
				a.finishTempSend(chat, path)
			}
			return err
		})
	}
	send.ConnectClicked(d.send)
	caption.ConnectActivate(d.send)
	a.onWindowClosed(win, func() {
		if !sent && temp {
			_ = os.Remove(path)
			delete(a.tempFiles, path)
		}
		if a.dlg.attach == d {
			a.dlg.attach = nil
		}
	})
	a.dlg.attach = d
	win.Present()
	caption.GrabFocus()
	return d
}

// --- aviso flutuante -----------------------------------------------------------

type toast struct {
	rev   *gtk.Revealer
	lbl   *gtk.Label
	timer coreglib.SourceHandle
}

func newToast() *toast {
	t := &toast{rev: gtk.NewRevealer()}
	t.rev.SetTransitionType(gtk.RevealerTransitionTypeSlideUp)
	t.rev.SetHAlign(gtk.AlignCenter)
	t.rev.SetVAlign(gtk.AlignEnd)
	t.rev.SetCanTarget(false)
	t.lbl = wrapped("", "toast")
	t.lbl.SetMaxWidthChars(70)
	t.rev.SetChild(t.lbl)
	return t
}

func (t *toast) show(msg string) {
	t.lbl.SetText(msg)
	t.rev.SetRevealChild(true)
	if t.timer != 0 {
		coreglib.SourceRemove(t.timer)
	}
	t.timer = coreglib.TimeoutSecondsAdd(3, func() {
		t.timer = 0
		t.rev.SetRevealChild(false)
	})
}

// --- estado vazio ----------------------------------------------------------------

// Textos da página vazia: a de boas-vindas e o aviso do painel de tarefas (tasks.go).
const (
	emptyTitle      = "Whats-Go para Linux"
	emptyText       = "Envie e receba mensagens sem precisar manter o navegador aberto.\nEscolha uma conversa à esquerda para começar."
	emptyTasksTitle = "Selecione uma tarefa"
	emptyTasksText  = "Escolha uma tarefa à esquerda para ver a origem e as anotações dela."
	emptyNoneTitle  = "Nenhuma tarefa pendente"
	emptyNoneText   = "Digite uma no campo à esquerda ou clique com o botão direito numa mensagem e escolha \"Adicionar tarefa\"."
)

// emptyView é a página "empty" da área principal. Com o painel de tarefas aberto ela vira
// o aviso das tarefas (setTasks), em vez de existir uma segunda página para isso.
type emptyView struct {
	box         *gtk.Box
	art         *gtk.Image
	title, text *gtk.Label
	foot        *gtk.Box
	tasks       bool
}

func newEmptyView() *emptyView {
	e := &emptyView{box: vbox(18, "empty-view")}
	e.box.SetHExpand(true)
	e.box.SetVExpand(true)
	center := vbox(14)
	center.SetVAlign(gtk.AlignCenter)
	center.SetHAlign(gtk.AlignCenter)
	center.SetVExpand(true)
	e.art = icon(model.AppID, 120)
	center.Append(e.art)
	e.title = label(i18n.T(emptyTitle), "empty-title")
	e.title.SetXAlign(0.5)
	center.Append(e.title)
	e.text = wrapped(i18n.T(emptyText), "empty-text")
	e.text.SetJustify(gtk.JustifyCenter)
	e.text.SetXAlign(0.5)
	e.text.SetMaxWidthChars(56)
	center.Append(e.text)
	e.box.Append(center)
	e.foot = hbox(6)
	e.foot.SetHAlign(gtk.AlignCenter)
	e.foot.Append(icon("system-lock-screen-symbolic", 13, "empty-foot"))
	fl := wrapped(i18n.T("Suas mensagens pessoais são protegidas com a criptografia de ponta a ponta"), "empty-foot")
	fl.SetJustify(gtk.JustifyCenter)
	fl.SetMaxWidthChars(70)
	e.foot.Append(fl)
	e.foot.SetMarginStart(16)
	e.foot.SetMarginEnd(16)
	e.box.Append(e.foot)
	return e
}

// setTasks troca a página para o aviso das tarefas (on; none: não há nenhuma pendente) ou
// volta à de boas-vindas.
func (e *emptyView) setTasks(on, none bool) {
	title, text, art, size := emptyTitle, emptyText, model.AppID, 120
	if on {
		title, text, art, size = emptyTasksTitle, emptyTasksText, iconTasks, 96
		if none {
			title, text = emptyNoneTitle, emptyNoneText
		}
	}
	e.tasks = on
	e.box.RemoveCSSClass("tasks")
	if on {
		e.box.AddCSSClass("tasks")
	}
	e.art.SetFromIconName(art)
	e.art.SetPixelSize(size)
	e.title.SetText(i18n.T(title))
	e.text.SetText(i18n.T(text))
	e.foot.SetVisible(!on)
}
