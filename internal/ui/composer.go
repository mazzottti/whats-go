package ui

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

const maxDrafts = 32

// composer é a área de digitação: anexar, emoji, texto multilinha e enviar/microfone.
type composer struct {
	a  *App
	cv *chatView

	box      *gtk.Box
	grow     *growBox // rolagem da caixa de texto
	replyRev *gtk.Revealer
	replyBox *gtk.Box
	stack    *gtk.Stack

	attach   *gtk.MenuButton
	emojiBtn *gtk.Button // abre o seletor de emojis e figurinhas (stickers.go)
	tv       *gtk.TextView
	buf      *gtk.TextBuffer
	ph       *gtk.Label
	sendBtn  *gtk.Button
	sendIcon *gtk.Image
	recTime  *gtk.Label
	recTimer coreglib.SourceHandle
	recStop  func(cancel bool) (string, error)
	recStart time.Time

	jid       string
	replyTo   *model.Message
	editing   *model.Message
	drafts    map[string]string
	draftOrd  []string // ordem de uso, para descartar o mais antigo
	typingAt  time.Time
	typingOff coreglib.SourceHandle

	// menções (@ em grupos)
	mPop     *gtk.Popover
	mList    *gtk.ListBox
	mItems   []model.Participant
	mStart   int               // offset (em caracteres) do "@" no buffer
	mentions map[string]string // "Nome" inserido → JID

	lp    linkPrev // prévia de link (linkprev.go)
	spell *speller // corretor ortográfico (spellcheck.go)

	// seletor de emojis e figurinhas (stickers.go)
	pickerTab string
	picker    *stickerPicker
	emojiPop  *gtk.EmojiChooser
	emojiTabs map[string]*gtk.Button
	// última categoria de figurinhas e as que o celular ainda não reenviou (na sessão)
	stickerCat string
	stkMiss    map[string]int8
}

func newComposer(a *App, cv *chatView) *composer {
	c := &composer{a: a, cv: cv, drafts: map[string]string{}, mentions: map[string]string{}}
	c.box = vbox(0)

	c.replyRev = gtk.NewRevealer()
	c.replyRev.SetTransitionType(gtk.RevealerTransitionTypeSlideUp)
	c.replyBox = hbox(8, "reply-bar")
	c.replyRev.SetChild(c.replyBox)
	c.box.Append(c.replyRev)
	c.buildLinkPrev()
	c.box.Append(c.lp.rev)

	c.stack = gtk.NewStack()
	c.stack.SetTransitionType(gtk.StackTransitionTypeCrossfade)

	// linha de digitação
	row := hbox(4, "composer")
	c.attach = gtk.NewMenuButton()
	c.attach.SetIconName(iconAdd)
	c.attach.AddCSSClass("flat")
	c.attach.AddCSSClass("icon-btn")
	c.attach.SetTooltipText(i18n.T("Anexar"))
	setAccessibleLabel(c.attach, i18n.T("Anexar"))
	c.attach.SetVAlign(gtk.AlignEnd)
	c.attach.SetDirection(gtk.ArrowUp)
	c.installAttachMenu()
	row.Append(c.attach)
	c.emojiBtn = iconButton(iconSticker, i18n.T("Emojis e figurinhas"), nil)
	setAccessibleLabel(c.emojiBtn, i18n.T("Emojis e figurinhas"))
	c.emojiBtn.SetVAlign(gtk.AlignEnd)
	c.emojiBtn.ConnectClicked(c.openPicker)
	row.Append(c.emojiBtn)

	entry := gtk.NewOverlay()
	entry.AddCSSClass("composer-entry")
	entry.SetHExpand(true)
	c.grow = newGrowBox(i18n.T("Mensagem"))
	c.tv, c.buf = c.grow.tv, c.grow.buf
	entry.SetChild(c.grow.sc)
	c.ph = label(i18n.T("Digite uma mensagem"), "composer-placeholder")
	c.ph.SetCanTarget(false)
	c.ph.SetVAlign(gtk.AlignCenter)
	entry.AddOverlay(c.ph)
	row.Append(entry)

	c.sendBtn = gtk.NewButton()
	c.sendBtn.AddCSSClass("flat")
	c.sendBtn.AddCSSClass("send-btn")
	c.sendBtn.SetVAlign(gtk.AlignEnd)
	c.sendIcon = icon(iconMic, 20)
	c.sendBtn.SetChild(c.sendIcon)
	c.sendBtn.SetTooltipText(i18n.T("Gravar mensagem de voz"))
	setAccessibleLabel(c.sendBtn, i18n.T("Gravar mensagem de voz"))
	c.sendBtn.ConnectClicked(c.onSendClicked)
	row.Append(c.sendBtn)
	c.stack.AddNamed(row, "input")

	// gravação de voz
	rec := hbox(12, "composer", "recording")
	rec.Append(spacer())
	rec.Append(iconButton("user-trash-symbolic", i18n.T("Cancelar gravação"), func() { c.stopRecording(true) }))
	dot := vbox(0, "rec-dot")
	dot.SetVAlign(gtk.AlignCenter)
	rec.Append(dot)
	c.recTime = label("0:00", "rec-time")
	rec.Append(c.recTime)
	sb := gtk.NewButton()
	sb.AddCSSClass("flat")
	sb.AddCSSClass("send-btn")
	sb.AddCSSClass("active")
	sb.SetChild(icon("mail-send-symbolic", 20))
	sb.SetTooltipText(i18n.T("Enviar mensagem de voz"))
	setAccessibleLabel(sb, i18n.T("Enviar mensagem de voz"))
	sb.ConnectClicked(func() { c.stopRecording(false) })
	rec.Append(sb)
	c.stack.AddNamed(rec, "recording")
	c.box.Append(c.stack)

	c.buf.ConnectChanged(c.onChanged)
	c.spell = newSpeller(c)

	kc := gtk.NewEventControllerKey()
	kc.SetPropagationPhase(gtk.PhaseCapture)
	kc.ConnectKeyPressed(func(keyval, keycode uint, state gdk.ModifierType) bool {
		return c.onKey(keyval, state)
	})
	c.tv.AddController(kc)
	c.buildMentionPopover()
	return c
}

// onKey trata Enter (envia ou quebra linha, conforme a configuração) e seta para cima.
func (c *composer) onKey(keyval uint, state gdk.ModifierType) bool {
	if c.mentionKey(keyval) {
		return true
	}
	switch keyval {
	case gdk.KEY_Return, gdk.KEY_KP_Enter:
		return c.a.enterKey(c.buf, state, c.send)
	case gdk.KEY_Up:
		// seta para cima com o campo vazio edita a última mensagem minha (como no WhatsApp)
		if c.text() == "" && c.editing == nil {
			return c.editLast()
		}
	}
	return false
}

func (c *composer) installAttachMenu() {
	grp := gio.NewSimpleActionGroup()
	add := func(name string, fn func()) {
		act := gio.NewSimpleAction(name, nil)
		act.ConnectActivate(func(*glib.Variant) { fn() })
		grp.AddAction(act)
	}
	add("media", func() { c.pickFile(i18n.T("Fotos e vídeos"), []string{"image/*", "video/*"}, "") })
	add("doc", func() { c.pickFile(i18n.T("Documento"), nil, string(model.TypeDocument)) })
	add("audio", func() { c.pickFile(i18n.T("Áudio"), []string{"audio/*"}, string(model.TypeAudio)) })
	add("sticker", func() { c.pickFile(i18n.T("Nova figurinha"), []string{"image/*"}, string(model.TypeSticker)) })
	add("contact", func() { c.a.showSendContact(c.jid) })
	add("event", func() { c.a.showNewEvent(c.jid) }) // events.go
	c.attach.InsertActionGroup("att", grp)
	m := gio.NewMenu()
	m.Append(i18n.T("Fotos e vídeos"), "att.media")
	m.Append(i18n.T("Documento"), "att.doc")
	m.Append(i18n.T("Áudio"), "att.audio")
	m.Append(i18n.T("Figurinha a partir de imagem"), "att.sticker")
	m.Append(i18n.T("Contato"), "att.contact")
	if c.a.eventBE() != nil {
		m.Append(i18n.T("Evento"), "att.event")
	}
	c.attach.SetMenuModel(m)
}

func (c *composer) text() string { return c.grow.text() }

func (c *composer) setText(t string) {
	c.buf.SetText(t)
}

func (c *composer) focus() {
	c.tv.GrabFocus()
}

// enterKey aplica a regra do Enter das caixas de várias linhas (compositor e anotação de
// tarefa): Shift+Enter quebra a linha; com "Enter envia" desligado, Enter quebra e
// Ctrl+Enter envia. Devolve se o evento foi tratado.
func (a *App) enterKey(buf *gtk.TextBuffer, state gdk.ModifierType, send func()) bool {
	if state&gdk.ShiftMask != 0 {
		return false
	}
	if !a.settingOn(model.SetEnterSends, true) && state&gdk.ControlMask == 0 {
		buf.InsertAtCursor("\n")
		return true
	}
	send()
	return true
}

// composerMaxLines é quantas linhas a caixa de texto mostra antes de rolar: a primeira e
// mais quatro quebras, como no WhatsApp.
const composerMaxLines = 5

// growBox é uma caixa de texto que cresce com o conteúdo até composerMaxLines linhas e
// depois rola (compositor e campo de anotação das tarefas).
type growBox struct {
	sc     *gtk.ScrolledWindow
	tv     *gtk.TextView
	buf    *gtk.TextBuffer
	queued bool
	closed bool // a caixa foi liberada: o ajuste pendente não roda
}

func newGrowBox(name string) *growBox {
	g := &growBox{sc: gtk.NewScrolledWindow(), tv: gtk.NewTextView()}
	// Sem barra de rolagem enquanto o texto cabe: com a política "automática" o GTK reserva
	// a altura mínima da barra e a caixa fica mais alta que uma linha, com o cursor no topo.
	// fit liga a rolagem só quando o texto passa do teto. Centralizada na vertical: cursor e
	// texto ficam alinhados com a dica sobreposta.
	g.sc.SetPolicy(gtk.PolicyNever, gtk.PolicyNever)
	g.sc.SetPropagateNaturalHeight(true)
	g.sc.SetVAlign(gtk.AlignCenter)
	g.tv.SetWrapMode(gtk.WrapWordChar)
	g.tv.SetAcceptsTab(false)
	g.tv.SetHExpand(true)
	setAccessibleLabel(g.tv, name)
	g.buf = g.tv.Buffer()
	g.sc.SetChild(g.tv)
	return g
}

func (g *growBox) text() string {
	s, e := g.buf.Bounds()
	return g.buf.Text(s, e, false)
}

// maxHeight é a altura da caixa com composerMaxLines linhas na fonte atual.
func (g *growBox) maxHeight() int {
	_, h := g.tv.LineYrange(g.buf.StartIter())
	if h <= 0 {
		h = 21
	}
	return composerMaxLines*h + g.tv.TopMargin() + g.tv.BottomMargin()
}

// limit fixa a altura no teto e liga a rolagem.
func (g *growBox) limit(maxH int) {
	g.sc.SetMaxContentHeight(maxH)
	g.sc.SetMinContentHeight(maxH)
	g.sc.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
}

// growLongText é o tamanho de texto que passa do teto em qualquer largura comum de janela.
const growLongText = 2000

// fit ajusta a rolagem à altura do conteúdo (chamar a cada mudança do texto).
func (g *growBox) fit() {
	// Sem rolagem a caixa exige a altura do texto inteiro: um texto enorme colado esticaria a
	// janela antes do ajuste abaixo (memória de sobra, e no X11 o app caía com BadAlloc).
	if g.buf.LineCount() > composerMaxLines || g.buf.CharCount() > growLongText {
		g.limit(g.maxHeight())
	}
	if g.queued {
		return
	}
	g.queued = true
	coreglib.IdleAdd(func() {
		g.queued = false
		if g.closed {
			return
		}
		w := g.tv.Width()
		if w <= 0 {
			w = -1
		}
		_, nat, _, _ := g.tv.Measure(gtk.OrientationVertical, w)
		if maxH := g.maxHeight(); nat > maxH {
			g.limit(maxH)
		} else {
			g.sc.SetPolicy(gtk.PolicyNever, gtk.PolicyNever)
			g.sc.SetMinContentHeight(-1)
			g.sc.SetMaxContentHeight(-1)
		}
	})
}

func (c *composer) onChanged() {
	c.grow.fit()
	empty := strings.TrimSpace(c.text()) == ""
	c.ph.SetVisible(c.text() == "")
	if empty && c.editing == nil {
		c.sendIcon.SetFromIconName(iconMic)
		c.sendBtn.RemoveCSSClass("active")
		c.sendBtn.SetTooltipText(i18n.T("Gravar mensagem de voz"))
		setAccessibleLabel(c.sendBtn, i18n.T("Gravar mensagem de voz"))
	} else {
		c.sendIcon.SetFromIconName("mail-send-symbolic")
		c.sendBtn.AddCSSClass("active")
		c.sendBtn.SetTooltipText(i18n.T("Enviar"))
		setAccessibleLabel(c.sendBtn, i18n.T("Enviar"))
	}
	// avisa "digitando" no máximo a cada 4 s
	if !empty && c.jid != "" && time.Since(c.typingAt) > 4*time.Second {
		c.typingAt = time.Now()
		jid := c.jid
		go c.a.be.SetTyping(jid, true, false)
	}
	if c.typingOff != 0 {
		coreglib.SourceRemove(c.typingOff)
		c.typingOff = 0
	}
	if c.jid != "" && !c.typingAt.IsZero() {
		jid := c.jid
		c.typingOff = coreglib.TimeoutSecondsAdd(5, func() {
			c.typingOff = 0
			c.typingAt = time.Time{}
			go c.a.be.SetTyping(jid, false, false)
		})
	}
	c.updateMentions()
	c.checkLink()
}

func (c *composer) onSendClicked() {
	if strings.TrimSpace(c.text()) == "" && c.editing == nil {
		c.startRecording()
		return
	}
	c.send()
}

// send envia o texto (ou aplica a edição) fora da thread principal.
func (c *composer) send() {
	txt := strings.TrimSpace(c.text())
	if txt == "" || c.jid == "" {
		return
	}
	jid := c.jid
	a := c.a
	c.closeMentions()
	if c.editing != nil {
		id := c.editing.ID
		c.cancelReply()
		c.setText("")
		a.run("editar a mensagem", func() error { return a.be.EditMessage(jid, id, txt) })
		return
	}
	txt, mentions := c.resolveMentions(txt)
	opts := model.SendOpts{Mentions: mentions}
	quoteOpts(&opts, c.replyTo, c.jid)
	c.cancelReply()
	c.setText("")
	c.hideLink()
	c.lp.dismissed = ""
	clear(c.mentions)
	c.dropDraft(jid)
	c.cv.stick = true
	a.run("enviar a mensagem", func() error { return a.be.SendText(jid, txt, opts) })
}

// mentionsIn extrai "@número" do texto como JIDs mencionados.
func mentionsIn(txt string) []string {
	var out []string
	for _, m := range reMention.FindAllStringSubmatch(txt, -1) {
		out = append(out, m[1]+"@s.whatsapp.net")
	}
	return out
}

// resolveMentions troca "@Nome" escolhido na lista por "@número" e junta os JIDs.
func (c *composer) resolveMentions(txt string) (string, []string) {
	// nomes mais longos primeiro ("Ana Clara" antes de "Ana")
	names := make([]string, 0, len(c.mentions))
	for n := range c.mentions {
		names = append(names, n)
	}
	sort.Slice(names, func(i, j int) bool { return len(names[i]) > len(names[j]) })
	for _, n := range names {
		jid := c.mentions[n]
		if i := strings.IndexByte(jid, '@'); i > 0 {
			txt = strings.ReplaceAll(txt, "@"+n, "@"+jid[:i])
		}
	}
	seen := map[string]bool{}
	var out []string
	for _, j := range mentionsIn(txt) {
		if !seen[j] {
			seen[j] = true
			out = append(out, j)
		}
	}
	return txt, out
}

func (c *composer) editLast() bool {
	for i := len(c.cv.rows) - 1; i >= 0 && i >= len(c.cv.rows)-20; i-- {
		m := c.cv.rows[i].m
		if m.FromMe && m.Type == model.TypeText && time.Since(time.Unix(m.TS, 0)) < 15*time.Minute {
			c.setEdit(&m)
			return true
		}
	}
	return false
}

// --- responder / editar ----------------------------------------------------------

func (c *composer) clearReplyBox() {
	removeAll(c.replyBox)
}

// quoteOpts preenche em o a mensagem citada; QuotedChat só quando ela é de outra conversa
// (responder em particular).
func quoteOpts(o *model.SendOpts, reply *model.Message, chat string) {
	if reply == nil {
		return
	}
	o.QuotedID = reply.ID
	if reply.ChatJID != chat {
		o.QuotedChat = reply.ChatJID
	}
}

func (c *composer) setReply(m *model.Message) {
	c.editing = nil
	mm := *m
	c.replyTo = &mm
	c.clearReplyBox()
	sender := m.SenderJID
	if m.FromMe {
		sender = c.a.be.SelfJID()
	}
	q := c.cv.quoteBox("", sender, previewText(m), false)
	q.SetHExpand(true)
	c.replyBox.Append(q)
	c.replyBox.Append(iconButton("window-close-symbolic", i18n.T("Cancelar resposta"), func() { c.cancelReply() }))
	c.replyRev.SetRevealChild(true)
	c.focus()
}

func (c *composer) setEdit(m *model.Message) {
	c.replyTo = nil
	mm := *m
	c.editing = &mm
	c.clearReplyBox()
	q := vbox(1, "quote")
	q.SetHExpand(true)
	q.Append(label(i18n.T("Editando mensagem"), "quote-name", "accent"))
	pl := ellipsized(oneLine(m.Text), "quote-text")
	q.Append(pl)
	c.replyBox.Append(q)
	c.replyBox.Append(iconButton("window-close-symbolic", i18n.T("Cancelar edição"), func() {
		c.cancelReply()
		c.setText("")
	}))
	c.replyRev.SetRevealChild(true)
	c.setText(m.Text)
	c.focus()
}

// cancelReply fecha a barra de resposta/edição. Devolve true se havia algo aberto.
func (c *composer) cancelReply() bool {
	open := c.replyTo != nil || c.editing != nil
	c.replyTo, c.editing = nil, nil
	c.replyRev.SetRevealChild(false)
	c.onChanged()
	return open
}

// reset prepara o compositor para outra conversa (com rascunho, se houver).
func (c *composer) reset(jid string) {
	if c.recStop != nil {
		c.stopRecording(true)
	}
	c.closeMentions()
	c.closePickers()
	c.replyTo, c.editing = nil, nil
	c.replyRev.SetRevealChild(false)
	c.clearReplyBox()
	if c.typingOff != 0 {
		coreglib.SourceRemove(c.typingOff)
		c.typingOff = 0
	}
	if c.jid != "" && c.jid != jid && !c.typingAt.IsZero() {
		old := c.jid
		go c.a.be.SetTyping(old, false, false)
	}
	c.hideLink()
	c.lp.dismissed = ""
	c.jid = jid
	c.typingAt = time.Time{}
	clear(c.mentions)
	c.setText(c.drafts[jid])
	c.typingAt = time.Time{} // o rascunho restaurado não é "digitando"
	if c.typingOff != 0 {
		coreglib.SourceRemove(c.typingOff)
		c.typingOff = 0
	}
	c.stack.SetVisibleChildName("input")
}

// saveDraft guarda o texto não enviado (em memória; no máximo maxDrafts conversas).
func (c *composer) saveDraft() {
	if c.jid == "" {
		return
	}
	if t := c.text(); strings.TrimSpace(t) != "" && c.editing == nil {
		if utf8.RuneCountInString(t) > 20000 {
			t = string([]rune(t)[:20000])
		}
		c.dropDraft(c.jid)
		c.drafts[c.jid] = t
		c.draftOrd = append(c.draftOrd, c.jid)
		for len(c.draftOrd) > maxDrafts {
			delete(c.drafts, c.draftOrd[0])
			c.draftOrd = c.draftOrd[1:]
		}
	} else {
		c.dropDraft(c.jid)
	}
}

func (c *composer) dropDraft(jid string) {
	delete(c.drafts, jid)
	for i, j := range c.draftOrd {
		if j == jid {
			c.draftOrd = append(c.draftOrd[:i], c.draftOrd[i+1:]...)
			break
		}
	}
}

// --- gravação de voz ---------------------------------------------------------------

func (c *composer) startRecording() {
	if c.a.o.Media == nil {
		c.a.toast.show(i18n.T("Gravação de voz indisponível nesta versão"))
		return
	}
	if c.jid == "" || c.recStop != nil {
		return
	}
	stop, err := c.a.o.Media.StartRecording()
	if err != nil {
		c.a.showError("usar o microfone", err)
		return
	}
	c.recStop = stop
	c.recStart = time.Now()
	c.recTime.SetText("0:00")
	c.stack.SetVisibleChildName("recording")
	jid := c.jid
	go c.a.be.SetTyping(jid, true, true)
	c.recTimer = coreglib.TimeoutAdd(250, func() bool {
		c.recTime.SetText(duration(int(time.Since(c.recStart).Seconds())))
		return true
	})
}

// discardRecording descarta uma gravação em andamento (ao sair).
func (c *composer) discardRecording() {
	if c.recStop != nil {
		c.stopRecording(true)
	}
}

func (c *composer) stopRecording(cancel bool) {
	if c.recTimer != 0 {
		coreglib.SourceRemove(c.recTimer)
		c.recTimer = 0
	}
	stop := c.recStop
	c.recStop = nil
	c.stack.SetVisibleChildName("input")
	if stop == nil {
		return
	}
	jid := c.jid
	go c.a.be.SetTyping(jid, false, true)
	if cancel {
		go func() {
			if p, _ := stop(true); p != "" {
				_ = os.Remove(p)
			}
		}()
		return
	}
	opts := model.SendOpts{}
	quoteOpts(&opts, c.replyTo, c.jid)
	c.cancelReply()
	c.cv.stick = true
	a := c.a
	// a conversão para ogg/opus é feita pelo backend; aqui só envia e limpa a gravação
	a.run("enviar a mensagem de voz", func() error {
		path, err := stop(false)
		if err != nil {
			return err
		}
		if err := a.be.SendMedia(jid, path, model.TypeVoice, "", opts); err != nil {
			return err
		}
		a.finishTempSend(jid, path)
		return nil
	})
}

// --- anexos ---------------------------------------------------------------------

func (c *composer) pickFile(title string, mimes []string, kind string) {
	if c.jid == "" {
		return
	}
	jid := c.jid
	c.a.chooseFiles(title, mimes, func(paths []string) {
		if jid == c.jid {
			c.attachFiles(paths, model.MsgType(kind))
		}
	})
}

// chooseFiles é o chooseFile com escolha de vários arquivos (anexos da conversa).
func (a *App) chooseFiles(title string, mimes []string, fn func(paths []string)) {
	d := fileDialog(title, mimes)
	d.OpenMultiple(context.Background(), &a.win.Window, func(res gio.AsyncResulter) {
		list, err := d.OpenMultipleFinish(res)
		if err != nil || list == nil {
			return
		}
		var paths []string
		for i := uint(0); i < list.NItems(); i++ {
			if o := list.Item(i); o != nil {
				if p := (&gio.File{Object: o}).Path(); p != "" {
					paths = append(paths, p)
				}
			}
		}
		if len(paths) > 0 {
			fn(paths)
		}
	})
}

// fileDialog monta o seletor de arquivo com o filtro de tipos MIME, se houver.
func fileDialog(title string, mimes []string) *gtk.FileDialog {
	d := gtk.NewFileDialog()
	d.SetTitle(title)
	if len(mimes) > 0 {
		f := gtk.NewFileFilter()
		f.SetName(title)
		for _, m := range mimes {
			f.AddMIMEType(m)
		}
		d.SetDefaultFilter(f)
	}
	return d
}

// chooseFile abre o seletor de arquivo (com filtro de tipos MIME, se houver) e chama fn
// com o caminho escolhido; cancelar não chama nada (compositor e anotações das tarefas).
func (a *App) chooseFile(title string, mimes []string, fn func(path string)) {
	d := fileDialog(title, mimes)
	d.Open(context.Background(), &a.win.Window, func(res gio.AsyncResulter) {
		if file, err := d.OpenFinish(res); err == nil && file != nil && file.Path() != "" {
			fn(file.Path())
		}
	})
}

// kindFor deduz o tipo de envio pela extensão.
func kindFor(path string) model.MsgType {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".jpg", ".jpeg", ".png", ".webp", ".bmp":
		return model.TypeImage
	case ".gif":
		return model.TypeGIF
	case ".mp4", ".mkv", ".webm", ".mov", ".avi", ".3gp":
		return model.TypeVideo
	case ".mp3", ".ogg", ".oga", ".opus", ".m4a", ".wav", ".flac", ".aac":
		return model.TypeAudio
	}
	return model.TypeDocument
}

// attachFile abre a pré-visualização com legenda antes de enviar. temp: o arquivo é
// temporário do app (colado) e é apagado depois do envio ou do cancelamento.
func (c *composer) attachFile(path string, kind model.MsgType, temp bool) *attachDialog {
	if path == "" || c.jid == "" {
		return nil
	}
	if kind == "" {
		kind = kindFor(path)
	}
	d := c.a.showAttachPreview(c.jid, path, kind, c.replyTo, temp)
	c.cancelReply()
	return d
}

// attachFiles abre a pré-visualização de vários arquivos de uma vez (seletor, colar,
// arrastar). kind "" deduz o tipo de cada um; temporários do app (colados) são apagados
// depois do envio ou do cancelamento.
func (c *composer) attachFiles(paths []string, kind model.MsgType) *attachDialog {
	if len(paths) == 0 || c.jid == "" {
		return nil
	}
	items := make([]*attachItem, 0, len(paths))
	for _, p := range paths {
		k := kind
		if k == "" {
			k = kindFor(p)
		}
		items = append(items, &attachItem{path: p, kind: k, temp: c.a.tempFiles[p]})
	}
	d := c.a.showAttachFiles(c.jid, items, c.replyTo)
	c.cancelReply()
	return d
}

// tmpDirForPaste: o tmp/ do cache de mídia (limpo por idade) ou o diretório temporário do app.
func (a *App) tmpDirForPaste() string {
	if t, ok := a.o.Tools.(interface{ TmpDir() string }); ok && a.o.Tools != nil {
		if d := t.TmpDir(); d != "" {
			if err := os.MkdirAll(d, 0o700); err == nil {
				return d
			}
		}
	}
	return a.tempDir()
}

// pasteTarget devolve quem recebe o que foi colado agora: a anotação da tarefa aberta (só o
// primeiro arquivo) ou a conversa (todos, com pré-visualização); nil se não há nenhuma.
func (a *App) pasteTarget() func(paths []string) {
	if u := a.dlg.tasks; u != nil && u.detail != nil {
		return func(paths []string) { u.detail.attach(paths[0]) }
	}
	c := a.chat.composer
	jid := c.jid
	if jid == "" {
		return nil
	}
	return func(paths []string) {
		if jid != c.jid {
			for _, p := range paths {
				a.dropTempFile(p)
			}
			return
		}
		c.attachFiles(paths, "")
	}
}

// pasteFile trata o Ctrl+V com imagem (um print) ou arquivo copiado no gerenciador de
// arquivos. Devolve false se a área de transferência não tem nenhum dos dois ou se não há
// onde colar: o Ctrl+V segue o caminho normal do texto.
func (a *App) pasteFile() bool {
	cb := gdk.DisplayGetDefault().Clipboard()
	f := cb.Formats()
	if f == nil {
		return false
	}
	files := f.ContainGType(gdk.GTypeFileList)
	if !files && (!f.ContainGType(gdk.GTypeTexture) || f.ContainGType(coreglib.TypeString)) {
		return false
	}
	to := a.pasteTarget()
	if to == nil {
		return false
	}
	if files {
		cb.ReadValueAsync(context.Background(), gdk.GTypeFileList, int(coreglib.PriorityDefault), func(res gio.AsyncResulter) {
			v, err := cb.ReadValueFinish(res)
			if err == nil {
				if ps := filePaths(v); len(ps) > 0 {
					to(ps)
					return
				}
			}
			a.toast.show(i18n.T("Não foi possível colar o arquivo"))
		})
		return true
	}
	cb.ReadTextureAsync(context.Background(), func(res gio.AsyncResulter) {
		tex, err := cb.ReadTextureFinish(res)
		if err != nil || tex == nil {
			a.toast.show(i18n.T("Não foi possível colar a imagem"))
			return
		}
		if p := a.saveTempTexture(gdk.BaseTexture(tex)); p != "" {
			to([]string{p})
		}
	})
	return true
}

// filePaths são os caminhos dos arquivos locais de um valor gdk.FileList, na ordem.
func filePaths(v *coreglib.Value) []string {
	var out []string
	if fl, ok := v.GoValue().(*gdk.FileList); ok && fl != nil {
		for _, f := range fl.Files() {
			if p := f.Path(); p != "" {
				out = append(out, p)
			}
		}
	}
	return out
}

// saveTempTexture grava a textura colada como PNG temporário (registrado em a.tempFiles,
// apagado ao sair se ninguém o levar antes) e devolve o caminho; "" se falhar (com aviso).
func (a *App) saveTempTexture(tex *gdk.Texture) string {
	dir := a.tmpDirForPaste()
	p := filepath.Join(dir, fmt.Sprintf("colado-%d.png", time.Now().UnixNano()))
	if dir == "" || !tex.SaveToPNG(p) {
		a.toast.show(i18n.T("Não foi possível colar a imagem"))
		return ""
	}
	a.tempFiles[p] = true
	return p
}

// dropTempFile apaga um temporário de a.tempFiles (colagem cancelada ou já copiada).
func (a *App) dropTempFile(p string) {
	if a.tempFiles[p] {
		_ = os.Remove(p)
		delete(a.tempFiles, p)
	}
}

// finishTempSend (fora da thread principal) cuida do arquivo temporário depois do envio:
// se a mensagem ainda aponta para ele, move para o cache de mídia; senão, apaga.
func (a *App) finishTempSend(chat, path string) {
	if !a.isTempFile(path) && !a.isMediaTmp(path) {
		return
	}
	ms, _ := a.st.MessagesBefore(chat, nil, 30)
	for i := len(ms) - 1; i >= 0; i-- {
		if ms[i].MediaPath != path {
			continue
		}
		id := ms[i].ID
		if a.o.Tools == nil {
			return // sem cache de mídia (demo): a mensagem continua usando o arquivo
		}
		dst := a.o.Tools.CachePath(chat, id, filepath.Ext(path))
		if err := moveFile(path, dst); err != nil {
			// não apaga (nem ao sair): a mensagem ainda aponta para ele
			coreglib.IdleAdd(func() { delete(a.tempFiles, path) })
			return
		}
		_ = a.st.SetMediaPath(chat, id, dst)
		coreglib.IdleAdd(func() {
			delete(a.tempFiles, path)
			if a.chat.jid == chat {
				a.chat.messageChanged(id, false)
			}
		})
		return
	}
	_ = os.Remove(path)
	coreglib.IdleAdd(func() { delete(a.tempFiles, path) })
}

// isMediaTmp diz se path está no tmp/ do cache de mídia (gravações, colados).
func (a *App) isMediaTmp(path string) bool {
	t, ok := a.o.Tools.(interface{ TmpDir() string })
	if !ok || a.o.Tools == nil {
		return false
	}
	d := t.TmpDir()
	return d != "" && strings.HasPrefix(path, d+string(os.PathSeparator))
}

func moveFile(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	out, err := os.Create(dst)
	if err != nil {
		in.Close()
		return err
	}
	_, err = io.Copy(out, in)
	in.Close()
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(dst)
		return err
	}
	return os.Remove(src)
}

// --- menções ---------------------------------------------------------------------

var reAt = regexp.MustCompile(`(?:^|\s)@([\p{L}\p{N}_.\-]*)$`)

func (c *composer) buildMentionPopover() {
	c.mPop = gtk.NewPopover()
	c.mPop.AddCSSClass("wg-pop")
	c.mPop.SetAutohide(false)
	c.mPop.SetHasArrow(false)
	c.mPop.SetPosition(gtk.PosTop)
	c.mPop.SetCanFocus(false)
	c.mList = gtk.NewListBox()
	c.mList.AddCSSClass("mention-list")
	c.mList.SetSelectionMode(gtk.SelectionSingle)
	c.mList.ConnectRowActivated(func(row *gtk.ListBoxRow) { c.pickMention(row.Index()) })
	c.mPop.SetChild(c.mList)
	c.mPop.SetParent(c.tv)
}

// mentionQuery devolve o texto depois do "@" sob o cursor (ok=false se não há).
func (c *composer) mentionQuery() (q string, start int, ok bool) {
	ins := c.buf.IterAtMark(c.buf.GetInsert())
	lineStart := ins.Copy()
	lineStart.SetLineOffset(0)
	before := c.buf.Text(lineStart, ins, false)
	m := reAt.FindStringSubmatchIndex(before)
	if m == nil {
		return "", 0, false
	}
	q = before[m[2]:m[3]]
	// offset do "@" em caracteres
	at := utf8.RuneCountInString(before[:m[2]]) - 1
	return q, lineStart.Offset() + at, true
}

func (c *composer) updateMentions() {
	if c.cv.chat == nil || !c.cv.chat.IsGroup || c.jid == "" {
		c.closeMentions()
		return
	}
	q, start, ok := c.mentionQuery()
	if !ok {
		c.closeMentions()
		return
	}
	gi := c.a.info.cachedGroup(c.jid)
	if gi == nil {
		c.a.info.fetchGroup(c.jid)
		return
	}
	lq := strings.ToLower(q)
	var items []model.Participant
	for _, p := range gi.Participants {
		if p.JID == c.a.be.SelfJID() {
			continue
		}
		name := orStr(p.Name, c.a.senderName(p.JID, ""))
		if lq == "" || strings.Contains(strings.ToLower(name), lq) || strings.Contains(p.JID, lq) {
			items = append(items, model.Participant{JID: p.JID, Name: name})
		}
		if len(items) >= 8 {
			break
		}
	}
	if len(items) == 0 {
		c.closeMentions()
		return
	}
	c.mStart = start
	c.mItems = items
	for r := c.mList.FirstChild(); r != nil; r = c.mList.FirstChild() {
		c.mList.Remove(r)
		releaseTree(r)
	}
	for _, p := range items {
		row := hbox(10, "mention-row")
		av := newAvatar(28)
		path := ""
		if ch, _ := c.a.st.Chat(p.JID); ch != nil {
			path = ch.AvatarPath
		}
		av.set(c.a, p.JID, p.Name, path)
		row.Append(av.box)
		col := vbox(0)
		col.Append(ellipsized(p.Name, "chat-name"))
		col.Append(ellipsized(phoneOf(p.JID), "chat-preview"))
		row.Append(col)
		c.mList.Append(row)
	}
	c.mList.SelectRow(c.mList.RowAtIndex(0))
	if !c.mPop.Visible() {
		r := gdk.NewRectangle(8, 0, 1, 1)
		c.mPop.SetPointingTo(&r)
		c.mPop.Popup()
	}
}

func (c *composer) mentionsOpen() bool { return c.mPop != nil && c.mPop.Visible() }

// closeMentions esconde a lista de menções. Devolve true se estava aberta.
func (c *composer) closeMentions() bool {
	if !c.mentionsOpen() {
		return false
	}
	c.mPop.Popdown()
	c.mItems = nil
	return true
}

// mentionKey trata as teclas enquanto a lista de menções está aberta.
func (c *composer) mentionKey(keyval uint) bool {
	if !c.mentionsOpen() || len(c.mItems) == 0 {
		return false
	}
	sel := 0
	if r := c.mList.SelectedRow(); r != nil {
		sel = r.Index()
	}
	switch keyval {
	case gdk.KEY_Down:
		c.mList.SelectRow(c.mList.RowAtIndex(min(sel+1, len(c.mItems)-1)))
		return true
	case gdk.KEY_Up:
		c.mList.SelectRow(c.mList.RowAtIndex(max(sel-1, 0)))
		return true
	case gdk.KEY_Return, gdk.KEY_KP_Enter, gdk.KEY_Tab:
		c.pickMention(sel)
		return true
	case gdk.KEY_Escape:
		c.closeMentions()
		return true
	}
	return false
}

// pickMention troca "@consulta" por "@Nome " e lembra o JID para o envio.
func (c *composer) pickMention(i int) {
	if i < 0 || i >= len(c.mItems) {
		return
	}
	p := c.mItems[i]
	start := c.buf.IterAtOffset(c.mStart)
	end := c.buf.IterAtMark(c.buf.GetInsert())
	c.mentions[p.Name] = p.JID
	c.closeMentions()
	c.buf.Delete(start, end)
	ins := c.buf.IterAtMark(c.buf.GetInsert())
	c.buf.Insert(ins, "@"+p.Name+" ")
	c.focus()
}
