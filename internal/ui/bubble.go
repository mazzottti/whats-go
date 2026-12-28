package ui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

func sameDay(a, b int64) bool {
	ta, tb := time.Unix(a, 0), time.Unix(b, 0)
	return ta.YearDay() == tb.YearDay() && ta.Year() == tb.Year()
}

func senderClass(jid string) string { return fmt.Sprintf("sc%d", hashIndex(jid, 12)) }

// buildContent monta a linha da mensagem: separadores, balão e reações.
func (cv *chatView) buildContent(r *msgRow, prev *model.Message) gtk.Widgetter {
	m := &r.m
	r.tk, r.bubble, r.voice = nil, nil, nil
	r.cells, r.cellOpen = nil, nil
	outer := vbox(0)
	if r.albumHead != nil {
		return outer // membro de álbum: quem desenha é a linha líder (a linha fica oculta)
	}
	if prev == nil || !sameDay(prev.TS, m.TS) {
		pill := label(dateLabel(m.TS), "date-pill")
		pill.SetHAlign(gtk.AlignCenter)
		row := hbox(0, "date-row")
		row.SetHAlign(gtk.AlignCenter)
		row.Append(pill)
		outer.Append(row)
	}
	if r.unreadSep > 0 {
		sep := label(fmt.Sprintf(i18n.N(r.unreadSep, "%d MENSAGEM NÃO LIDA", "%d MENSAGENS NÃO LIDAS"), r.unreadSep), "unread-sep")
		sep.SetXAlign(0.5)
		outer.Append(sep)
	}
	if m.Type == model.TypeSystem {
		if strings.TrimSpace(m.Text) == "" {
			return outer // aviso vazio: nada a mostrar
		}
		pill := wrapped(i18n.Stored(m.Text), "system-pill")
		pill.SetJustify(gtk.JustifyCenter)
		pill.SetXAlign(0.5)
		pill.SetMaxWidthChars(60)
		row := hbox(0, "system-row")
		row.SetHAlign(gtk.AlignCenter)
		row.Append(pill)
		outer.Append(row)
		return outer
	}

	first := prev == nil || prev.Type == model.TypeSystem || prev.FromMe != m.FromMe ||
		prev.SenderJID != m.SenderJID || !sameDay(prev.TS, m.TS) || m.TS-prev.TS > 15*60
	dir := "in"
	if m.FromMe {
		dir = "out"
	}
	bubble := vbox(0, "bubble", dir)
	if first {
		bubble.AddCSSClass("tail")
	}
	r.bubble = bubble
	// setinha de opções (canto superior direito do balão): aparece ao passar o mouse,
	// só por CSS, e abre o mesmo menu do botão direito.
	wrap := gtk.NewOverlay()
	wrap.AddCSSClass("bubble-wrap")
	wrap.AddCSSClass(dir)
	wrap.SetChild(bubble)
	wrap.SetHExpand(false) // não herda o hexpand de filhos (ex.: espaçador do rodapé)
	arrow := gtk.NewButtonFromIconName("pan-down-symbolic")
	arrow.AddCSSClass("flat")
	arrow.AddCSSClass("msg-arrow")
	arrow.SetHAlign(gtk.AlignEnd)
	arrow.SetVAlign(gtk.AlignStart)
	arrow.SetFocusOnClick(false)
	arrow.SetCanFocus(false)
	setAccessibleLabel(arrow, i18n.T("Opções da mensagem"))
	arrow.ConnectClicked(func() {
		if r.dead {
			return
		}
		cv.messageMenu(bubble, float64(bubble.Width()-14), 22, r)
	})
	wrap.AddOverlay(arrow)
	// A linha é um GtkGrid, não um GtkBox alinhado: o GtkListBox aloca cada linha com a
	// altura MÍNIMA para a largura, e o GtkBox (ou um widget com halign Start/End) mede
	// essa mínima como se o balão ocupasse a largura toda; com a linha baixa, o GTK
	// alargava o balão além de max-width-chars até o texto caber. O GtkGrid mede o
	// balão na largura da coluna (a natural), então mínima = natural. O enviado vai
	// para a direita por um espaçador numa coluna que expande.
	line := gtk.NewGrid()
	line.AddCSSClass("msg-line")
	if first {
		line.AddCSSClass("first")
	}
	if m.FromMe {
		line.Attach(spacer(), 0, 0, 1, 1)
		line.Attach(wrap, 1, 0, 1, 1)
	} else {
		line.Attach(wrap, 0, 0, 1, 1)
	}
	outer.Append(line)

	group := cv.chat != nil && cv.chat.IsGroup
	media := m.Type == model.TypeImage || m.Type == model.TypeVideo || m.Type == model.TypeGIF
	if media {
		bubble.AddCSSClass("media")
	}
	bare := bareEmoji(m)
	if m.Type == model.TypeSticker || bare {
		// só emoji: sem balão, como a figurinha (emoji grande solto sobre o fundo)
		bubble.AddCSSClass("sticker")
	}
	if m.Type == model.TypeRevoked {
		bubble.AddCSSClass("revoked")
	}
	// cabeçalho do balão: nome (grupos), encaminhada, citação
	padded := func(w gtk.Widgetter) gtk.Widgetter {
		if media {
			gtk.BaseWidget(w).SetMarginStart(5)
			gtk.BaseWidget(w).SetMarginEnd(5)
			gtk.BaseWidget(w).SetMarginTop(3)
		}
		return w
	}
	if group && first && !m.FromMe && m.Type != model.TypeSticker && !bare {
		n := ellipsized(cv.a.senderName(m.SenderJID, m.SenderName), "sender", senderClass(m.SenderJID))
		n.SetHAlign(gtk.AlignStart) // só o nome é clicável, não a linha toda
		n.AddCSSClass("click")
		jid, name := m.SenderJID, m.SenderName
		clickable(n, func() { cv.a.showPerson(jid, name) })
		bubble.Append(padded(n))
	}
	if m.Forwarded && m.Type != model.TypeRevoked {
		f := hbox(4, "forwarded")
		f.Append(icon("mail-forward-symbolic", 12, "meta-icon"))
		f.Append(label(i18n.T("Encaminhada"), "forwarded"))
		bubble.Append(padded(f))
	}
	if m.QuotedID != "" && m.Type != model.TypeRevoked {
		bubble.Append(padded(cv.quoteBox(m.QuotedID, m.QuotedSender, m.QuotedPreview, true)))
	}
	// álbum: grade com as mídias; reações somadas de todas; botão direito numa célula
	// age sobre a mídia dela
	var cells []*gtk.Overlay
	rrows := []*msgRow{r}
	if len(r.album) >= albumMin {
		var grid gtk.Widgetter
		grid, cells = cv.albumGrid(r)
		r.cells = cells
		bubble.Append(grid)
		rrows = r.album
	} else {
		cv.fillContent(r, bubble)
	}

	// reações
	nr := 0
	for _, rr := range rrows {
		nr += countReactions(rr.m.Reactions)
	}
	if nr > 0 && m.Type != model.TypeRevoked {
		rl := hbox(0, "reaction-line")
		if m.FromMe {
			rl.SetHAlign(gtk.AlignEnd)
		} else {
			rl.SetHAlign(gtk.AlignStart)
		}
		rl.Append(cv.reactionsPill(rrows))
		outer.Append(rl)
	}

	onRightClick(bubble, func(x, y float64) {
		target := r
		if t := cellAt(bubble, cells, rrows, x, y); t != nil && !t.dead {
			target = t
		}
		cv.messageMenu(bubble, x, y, target)
	})
	return outer
}

// meta é o rodapé do balão: estrela, "editada", horário e tiques.
func (cv *chatView) meta(r *msgRow) *gtk.Box {
	m := &r.m
	b := hbox(3)
	b.SetHAlign(gtk.AlignEnd)
	b.SetVAlign(gtk.AlignEnd)
	if m.Starred {
		b.Append(icon("starred-symbolic", 11, "meta-icon"))
	}
	if m.Edited {
		b.Append(label(i18n.T("editada"), "msg-meta"))
	}
	cv.keptMark(b, m)
	b.Append(label(clockTime(m.TS), "msg-meta"))
	if m.FromMe && m.Type != model.TypeRevoked {
		r.tk = newTicks()
		r.tk.set(m.Status)
		b.Append(r.tk.da)
	}
	return b
}

// metaSpace é o espaço invisível no fim do texto onde o rodapé se sobrepõe.
func metaSpace(m *model.Message) string {
	n := 6
	if m.FromMe {
		n += 3
	}
	if m.Edited {
		n += 6
	}
	if m.Starred {
		n += 2
	}
	return `<span size="small">` + strings.Repeat(" ", n) + `</span>`
}

// textLabel cria o rótulo selecionável do corpo, com formatação do WhatsApp.
func (cv *chatView) textLabel(m *model.Message, text string, withMeta bool) *gtk.Label {
	l := wrapped("", "msg-text")
	l.SetSelectable(true)
	l.SetCanFocus(false)
	l.SetMaxWidthChars(cv.maxChars)
	l.SetVAlign(gtk.AlignStart)
	if emojiOnly(text) && withMeta && m.Type == model.TypeText {
		l.AddCSSClass("big-emoji")
	}
	link := cv.a.theme.pal.Link
	if m.FromMe {
		link = cv.a.theme.pal.OutLink
	}
	markup := formatMarkup(text, cv.mentionName(m), link)
	if cv.find.re != nil {
		markup = highlightMarkup(markup, cv.find.re)
	}
	if withMeta {
		markup += metaSpace(m) + cv.keptSpace(m)
	}
	l.SetMarkup(markup)
	return l
}

// mentionName resolve "@número" para o nome do contato mencionado.
func (cv *chatView) mentionName(m *model.Message) func(string) string {
	return func(num string) string {
		for _, j := range m.Mentions {
			if strings.HasPrefix(j, num+"@") {
				if j == cv.a.be.SelfJID() {
					return i18n.T("Você")
				}
				n := cv.a.senderName(j, "")
				if strings.HasSuffix(j, "@lid") && strings.TrimPrefix(n, "+") == num {
					cv.learnMentions(m.ID)
				}
				return n
			}
		}
		if num+"@s.whatsapp.net" == cv.a.be.SelfJID() {
			return i18n.T("Você")
		}
		// mensagem gravada com o identificador oculto (LID) no texto: o backend o resolve
		if len(m.Mentions) > 0 {
			if n := cv.a.be.DisplayName(num + "@lid"); n != "" && strings.TrimPrefix(n, "+") != num && !strings.HasSuffix(n, "@lid") {
				return n
			}
		}
		return ""
	}
}

// learnMentions trata a marcação feita por identificador oculto (LID) que o app ainda não
// sabe de quem é: pede ao servidor os participantes do grupo, que trazem essa correspondência,
// e redesenha as mensagens que ficaram com o número. Uma vez por grupo a cada sessão.
func (cv *chatView) learnMentions(id string) {
	a, jid := cv.a, cv.jid
	wait, asked := a.lidWait[jid]
	if !isGroupJID(jid) || (asked && wait == nil) {
		return
	}
	if a.lidWait == nil {
		a.lidWait = map[string][]string{}
	}
	a.lidWait[jid] = append(wait, id)
	if asked {
		return
	}
	inBackground(func() (*model.GroupInfo, error) {
		ctx, cancel := a.opCtx(30 * time.Second)
		defer cancel()
		return a.be.GroupInfo(ctx, jid)
	}, func(_ *model.GroupInfo, err error) {
		ids := a.lidWait[jid]
		if err != nil {
			delete(a.lidWait, jid) // sem conexão: tenta de novo na próxima vez
			return
		}
		a.lidWait[jid] = nil
		if cv.jid != jid {
			return
		}
		for _, id := range ids {
			if i := cv.indexOf(id); i >= 0 {
				cv.rebuild(i)
			}
		}
	})
}

// textWithMeta sobrepõe o rodapé no canto inferior direito do texto. Texto muito
// longo aparece cortado com "Ler mais" (o rótulo inteiro custaria layout e memória).
func (cv *chatView) textWithMeta(r *msgRow, text string) gtk.Widgetter {
	if short, cut := cutLong(text); cut && !cv.expanded[r.m.ID] {
		box := vbox(2)
		box.Append(cv.textLabel(&r.m, short, false))
		more := gtk.NewButtonWithLabel(i18n.T("Ler mais"))
		more.AddCSSClass("flat")
		more.AddCSSClass("link-btn")
		more.SetHAlign(gtk.AlignStart)
		id := r.m.ID
		more.ConnectClicked(func() {
			cv.expanded[id] = true
			cv.rebuildID(id)
		})
		box.Append(more)
		box.Append(metaRow(cv.meta(r)))
		return box
	}
	if bareEmoji(&r.m) {
		box := vbox(0)
		l := cv.textLabel(&r.m, text, false)
		l.AddCSSClass("big-emoji")
		box.Append(l)
		foot := cv.meta(r)
		foot.AddCSSClass("sticker-footer")
		box.Append(foot)
		return box
	}
	ov := gtk.NewOverlay()
	ov.SetChild(cv.textLabel(&r.m, text, true))
	ov.AddOverlay(cv.meta(r))
	return ov
}

// bareEmoji: mensagem de texto só com emojis, sem citação nem marca de encaminhada —
// aparece sem balão.
func bareEmoji(m *model.Message) bool {
	return m.Type == model.TypeText && m.QuotedID == "" && !m.Forwarded && emojiOnly(m.Text)
}

func (cv *chatView) quoteBox(id, sender, preview string, clickableQ bool) *gtk.Box {
	q := hbox(0, "quote")
	inner := vbox(1)
	inner.SetHExpand(true)
	name := i18n.T("Você")
	cls := "accent"
	if sender == "" && preview == "" {
		// a mensagem citada não chegou ou foi apagada
		name, preview, clickableQ = i18n.T("Mensagem"), i18n.T("Mensagem original indisponível"), false
	} else if sender != "" && sender != cv.a.be.SelfJID() {
		name = cv.a.senderName(sender, "")
		cls = senderClass(sender)
	}
	q.AddCSSClass("qb" + strings.TrimPrefix(cls, "sc"))
	inner.Append(ellipsized(name, "quote-name", cls))
	pl := wrapped(oneLine(i18n.StoredLabel(preview)), "quote-text")
	pl.SetLines(2)
	pl.SetEllipsize(pango.EllipsizeEnd)
	pl.SetMaxWidthChars(min(40, cv.maxChars-6))
	pl.SetWidthChars(1)
	inner.Append(pl)
	q.Append(inner)
	if clickableQ && id != "" {
		clickable(q, func() { cv.scrollToMessage(id) })
	}
	return q
}

// countReactions conta só reações válidas (emoji vazio = removida).
func countReactions(rs []model.Reaction) int {
	n := 0
	for _, r := range rs {
		if r.Emoji != "" {
			n++
		}
	}
	return n
}

// reactionsPill mostra as reações de rows (uma mensagem ou todas as de um álbum, somadas).
func (cv *chatView) reactionsPill(rows []*msgRow) gtk.Widgetter {
	type item struct {
		re model.Reaction
		r  *msgRow
	}
	var all []item
	for _, r := range rows {
		for _, re := range r.m.Reactions {
			if re.Emoji != "" {
				all = append(all, item{re, r})
			}
		}
	}
	counts := map[string]int{}
	var order []string
	mine := false
	self := cv.a.be.SelfJID()
	for _, it := range all {
		re := it.re
		if counts[re.Emoji] == 0 {
			order = append(order, re.Emoji)
		}
		counts[re.Emoji]++
		if re.SenderJID == self {
			mine = true
		}
	}
	sort.SliceStable(order, func(i, j int) bool { return counts[order[i]] > counts[order[j]] })
	if len(order) > 3 {
		order = order[:3]
	}
	b := hbox(2, "reactions")
	if mine {
		b.AddCSSClass("mine")
	}
	b.Append(label(strings.Join(order, "")))
	if n := len(all); n > 1 {
		c := label(fmt.Sprint(n), "reaction-count")
		c.SetVAlign(gtk.AlignCenter)
		b.Append(c)
	}
	clickable(b, func() {
		var items []menuItem
		for _, it := range all {
			re, r := it.re, it.r
			who := cv.a.senderName(re.SenderJID, "")
			if re.SenderJID == self {
				items = append(items, menuItem{label: re.Emoji + "  " + i18n.T("Você — clique para remover"), fn: func() {
					cv.react(&r.m, "")
				}})
			} else {
				items = append(items, menuItem{label: re.Emoji + "  " + who})
			}
		}
		cv.a.popup(b, 0, float64(b.Height()), nil, items)
	})
	return b
}

// --- ações de mensagem -----------------------------------------------------

var quickReactions = []string{"👍", "❤️", "😂", "😮", "😢", "🙏"}

func (cv *chatView) react(m *model.Message, emoji string) {
	chat, id := m.ChatJID, m.ID
	cv.a.run("reagir", func() error { return cv.a.be.SendReaction(chat, id, emoji) })
}

func (cv *chatView) myReaction(m *model.Message) string {
	for _, r := range m.Reactions {
		if r.SenderJID == cv.a.be.SelfJID() {
			return r.Emoji
		}
	}
	return ""
}

// messageMenu é o menu de contexto do balão: fileira de reações + ações.
func (cv *chatView) messageMenu(anchor *gtk.Box, x, y float64, r *msgRow) {
	m := r.m
	a := cv.a
	var top gtk.Widgetter
	if m.Type != model.TypeRevoked {
		row := hbox(2, "reaction-quick")
		mine := cv.myReaction(&m)
		for _, e := range quickReactions {
			b := gtk.NewButtonWithLabel(e)
			b.AddCSSClass("flat")
			b.AddCSSClass("reaction-btn")
			b.SetTooltipText(fmt.Sprintf(i18n.T("Reagir com %s"), e))
			if e == mine {
				b.AddCSSClass("mine")
			}
			emoji := e
			b.ConnectClicked(func() {
				a.closePopup()
				if emoji == mine {
					emoji = ""
				}
				cv.react(&m, emoji)
			})
			row.Append(b)
		}
		more := gtk.NewButtonFromIconName("list-add-symbolic")
		more.AddCSSClass("flat")
		more.AddCSSClass("reaction-btn")
		more.SetTooltipText(i18n.T("Mais reações"))
		setAccessibleLabel(more, i18n.T("Mais reações"))
		more.ConnectClicked(func() {
			a.closePopup()
			cv.pickEmoji(anchor, x, y, func(e string) { cv.react(&m, e) })
		})
		row.Append(more)
		top = row
	}
	a.popup(anchor, x, y, top, cv.messageActions(&m, selectionIn(r.bubble)))
}

// selectionIn devolve o trecho selecionado com o mouse dentro de w ("" se não houver).
func selectionIn(w gtk.Widgetter) string {
	if l, ok := w.(*gtk.Label); ok {
		if a, b, ok := l.SelectionBounds(); ok && b > a {
			return string([]rune(l.Text())[a:b])
		}
		return ""
	}
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if s := selectionIn(c); s != "" {
			return s
		}
	}
	return ""
}

// copySelection copia o trecho selecionado numa mensagem (os textos não recebem foco, então o
// Ctrl+C chega ao compositor). false = nada selecionado nas mensagens: o compositor trata.
// Selecionar no compositor desfaz a seleção da mensagem (o GTK mantém uma seleção por vez).
func (cv *chatView) copySelection() bool {
	for _, r := range cv.rows {
		if r.bubble == nil {
			continue
		}
		if s := selectionIn(r.bubble); s != "" {
			cv.a.copyExcerpt(s)
			return true
		}
	}
	return false
}

func (a *App) copyExcerpt(s string) {
	gdk.DisplayGetDefault().Clipboard().SetText(s)
	a.toast.show(i18n.T("Trecho copiado"))
}

// messageActions são as entradas do menu de contexto de uma mensagem; sel é o trecho
// selecionado no balão: havendo seleção, "Copiar" copia só ela.
func (cv *chatView) messageActions(mp *model.Message, sel string) []menuItem {
	m := *mp
	a := cv.a
	be := a.be
	chat, id := m.ChatJID, m.ID
	revoked := m.Type == model.TypeRevoked
	pending := parseExtra(m.Extra).Pending
	vo := m.ViewOnce // visualização única: sem copiar, encaminhar, favoritar, salvar nem tarefa
	var items []menuItem
	if !revoked && !pending {
		items = append(items, menuItem{label: i18n.T("Responder"), icon: "mail-reply-sender-symbolic", fn: func() { cv.composer.setReply(&m) }})
		if isGroupJID(chat) && !m.FromMe && m.SenderJID != "" {
			items = append(items, menuItem{label: i18n.T("Responder em particular"), icon: "mail-reply-sender-symbolic", fn: func() {
				a.openOrCreate(m.SenderJID, m.SenderName, false)
				if a.chat.jid == m.SenderJID { // a conversa abriu: cita a mensagem do grupo nela
					a.chat.composer.setReply(&m)
				}
			}})
		}
	}
	if sel != "" {
		items = append(items, menuItem{label: i18n.T("Copiar seleção"), icon: "edit-copy-symbolic", fn: func() { a.copyExcerpt(sel) }})
	} else if m.Text != "" && !revoked && !pending && !vo {
		items = append(items, menuItem{label: i18n.T("Copiar"), icon: "edit-copy-symbolic", fn: func() {
			gdk.DisplayGetDefault().Clipboard().SetText(m.Text)
			a.toast.show(i18n.T("Mensagem copiada"))
		}})
	}
	if !revoked && !pending && !vo && m.Type != model.TypeUnsupported {
		items = append(items, menuItem{label: i18n.T("Encaminhar"), icon: "mail-forward-symbolic", fn: func() { a.showForward(chat, id) }})
	}
	if !revoked && !pending && (!vo || m.Starred) {
		if m.Starred {
			items = append(items, menuItem{label: i18n.T("Desfavoritar"), icon: "non-starred-symbolic", fn: func() {
				a.run("desfavoritar", func() error { return be.StarMessage(chat, id, false) })
			}})
		} else {
			items = append(items, menuItem{label: i18n.T("Favoritar"), icon: "starred-symbolic", fn: func() {
				a.run("favoritar", func() error { return be.StarMessage(chat, id, true) })
			}})
		}
	}
	if !revoked && !pending {
		if it := cv.stickerFavItem(&m); it != nil {
			items = append(items, *it)
		}
		if !vo {
			items = append(items, menuItem{label: i18n.T("Adicionar tarefa"), icon: iconTasks, fn: func() { cv.addTask(&m) }})
		}
		items = append(items, cv.eventItems(&m)...) // events.go: cancelar o meu evento
		items = cv.pins.menuItems(&m, items)
	}
	if m.FromMe && m.Type == model.TypeText && time.Since(time.Unix(m.TS, 0)) < 15*time.Minute {
		items = append(items, menuItem{label: i18n.T("Editar"), icon: "document-edit-symbolic", fn: func() { cv.composer.setEdit(&m) }})
	}
	if hasMedia(&m) && !revoked && !vo {
		items = append(items, menuItem{label: i18n.T("Salvar como…"), icon: "document-save-as-symbolic", fn: func() { cv.saveMediaAs(&m) }})
	}
	items = append(items, menuItem{})
	items = append(items, menuItem{label: i18n.T("Apagar para mim"), icon: "user-trash-symbolic", danger: true, fn: func() {
		a.confirm(i18n.T("Apagar mensagem?"), i18n.T("A mensagem será apagada só neste aparelho."), i18n.T("Apagar para mim"), func() {
			a.run("apagar a mensagem", func() error { return be.DeleteForMe(chat, id) })
		})
	}})
	if m.FromMe && !revoked && time.Since(time.Unix(m.TS, 0)) < 48*time.Hour {
		items = append(items, menuItem{label: i18n.T("Apagar para todos"), icon: "edit-delete-symbolic", danger: true, fn: func() {
			a.confirm(i18n.T("Apagar para todos?"), i18n.T("A mensagem será apagada para todos nesta conversa."), i18n.T("Apagar para todos"), func() {
				a.run("apagar a mensagem para todos", func() error { return be.RevokeMessage(chat, id) })
			})
		}})
	}
	return items
}

func hasMedia(m *model.Message) bool {
	switch m.Type {
	case model.TypeImage, model.TypeVideo, model.TypeGIF, model.TypeAudio, model.TypeVoice, model.TypeDocument, model.TypeSticker:
		return true
	}
	return false
}

// pickEmoji abre o seletor de emoji do GTK apontando para (x, y) em anchor.
func (cv *chatView) pickEmoji(anchor gtk.Widgetter, x, y float64, fn func(string)) {
	ch := gtk.NewEmojiChooser()
	ch.SetParent(anchor)
	r := gdk.NewRectangle(int(x), int(y), 1, 1)
	ch.SetPointingTo(&r)
	ch.ConnectEmojiPicked(fn)
	done := false
	ch.ConnectClosed(func() {
		coreglib.IdleAdd(func() {
			if !done {
				done = true
				ch.Unparent()
				releaseTree(ch)
			}
		})
	})
	ch.Popup()
}
