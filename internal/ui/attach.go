package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

// maxAttach é o máximo de arquivos num envio: os que passam disso ficam de fora (com aviso).
const maxAttach = 30

const (
	iconViewOnce = "wg-view-once-symbolic"
	attachThumb  = 52 // lado da miniatura da fila, em px
)

// attachItem é um arquivo da pré-visualização de envio.
type attachItem struct {
	path  string
	kind  model.MsgType
	temp  bool         // temporário do app (colado): apagado ao cancelar; finishTempSend após o envio
	cell  *gtk.Overlay // miniatura na fila (nil com um arquivo só)
	btn   *gtk.Button
	shown bool // miniatura já decodificada (loadThumbs)
}

// attachDialog é a pré-visualização dos anexos antes do envio: um arquivo, como sempre, ou
// vários (até maxAttach), com uma fila de miniaturas e a escolhida em destaque.
type attachDialog struct {
	a         *App
	win       *gtk.Window
	prev      *gtk.Box     // área grande: mostra items[sel]
	pic       *gtk.Picture // imagem da área grande (nil se o escolhido não é imagem)
	strip     *gtk.Box     // fila de miniaturas
	stripWrap *gtk.Box     // fila + contador (escondido com um arquivo só)
	count     *gtk.Label
	caption   *gtk.Entry
	asSticker *gtk.CheckButton
	viewOnce  *gtk.ToggleButton
	items     []*attachItem
	sel       int
	closed    bool
	send      func()
}

// showAttachPreview mostra um anexo com legenda antes de enviar. temp: arquivo temporário
// do app, apagado ao cancelar e tratado por finishTempSend depois do envio.
func (a *App) showAttachPreview(chat, path string, kind model.MsgType, reply *model.Message, temp bool) *attachDialog {
	return a.showAttachFiles(chat, []*attachItem{{path: path, kind: kind, temp: temp}}, reply)
}

// acceptsCaption diz se o tipo leva legenda (áudio e figurinha não levam).
func acceptsCaption(k model.MsgType) bool {
	return k != model.TypeSticker && k != model.TypeAudio && k != model.TypeVoice
}

// showAttachFiles abre a pré-visualização de um ou mais arquivos para a conversa chat. Uma
// legenda só, que vai no primeiro arquivo que aceita legenda; o envio é um por vez, na ordem.
func (a *App) showAttachFiles(chat string, items []*attachItem, reply *model.Message) *attachDialog {
	if len(items) == 0 {
		return nil
	}
	if len(items) > maxAttach {
		for _, it := range items[maxAttach:] {
			if it.temp {
				a.dropTempFile(it.path)
			}
		}
		items = items[:maxAttach]
		a.toast.show(fmt.Sprintf(i18n.T("Dá para enviar até %d arquivos de uma vez: só os %d primeiros foram incluídos"), maxAttach, maxAttach))
	}
	title := "Enviar arquivos"
	if len(items) == 1 {
		title = "Enviar arquivo"
		switch items[0].kind {
		case model.TypeImage, model.TypeGIF:
			title = "Enviar imagem"
		case model.TypeVideo:
			title = "Enviar vídeo"
		case model.TypeAudio:
			title = "Enviar áudio"
		case model.TypeSticker:
			title = "Enviar figurinha"
		}
	}
	win, body := a.newDialog(i18n.T(title), 560, 600)
	body.AddCSSClass("dialog-body")
	body.SetSpacing(12)
	d := &attachDialog{a: a, win: win, items: items}
	d.prev = vbox(8, "attach-preview")
	d.prev.SetVExpand(true)
	body.Append(d.prev)

	// fila de miniaturas (só com mais de um arquivo)
	d.stripWrap = vbox(4)
	d.count = label("", "attach-count")
	d.stripWrap.Append(d.count)
	d.strip = hbox(6, "attach-strip")
	sc := gtk.NewScrolledWindow()
	sc.SetPolicy(gtk.PolicyAutomatic, gtk.PolicyNever)
	sc.SetChild(d.strip)
	d.stripWrap.Append(sc)
	body.Append(d.stripWrap)
	if len(items) > 1 {
		for _, it := range items {
			d.addThumb(it)
		}
		d.loadThumbs(0)
	}

	d.asSticker = gtk.NewCheckButtonWithLabel(i18n.T("Enviar como figurinha"))
	d.asSticker.ConnectToggled(d.refresh)
	body.Append(d.asSticker)
	d.caption = gtk.NewEntry()
	d.caption.SetPlaceholderText(i18n.T("Adicione uma legenda…"))
	d.caption.AddCSSClass("wg-search")
	setAccessibleLabel(d.caption, i18n.T("Legenda"))
	d.caption.SetHExpand(true)
	row := hbox(10)
	row.Append(d.caption)
	d.viewOnce = gtk.NewToggleButton()
	d.viewOnce.SetIconName(iconViewOnce)
	d.viewOnce.AddCSSClass("flat")
	d.viewOnce.AddCSSClass("icon-btn")
	d.viewOnce.AddCSSClass("view-once")
	d.viewOnce.SetVAlign(gtk.AlignCenter)
	d.viewOnce.SetTooltipText(i18n.T("Visualização única"))
	setAccessibleLabel(d.viewOnce, i18n.T("Visualização única"))
	row.Append(d.viewOnce)
	send := gtk.NewButtonWithLabel(i18n.T("Enviar"))
	send.AddCSSClass("primary")
	row.Append(send)
	body.Append(row)
	d.showSelected()
	d.refresh()

	opts := model.SendOpts{}
	quoteOpts(&opts, reply, chat)
	sent := false
	d.send = func() {
		if sent || d.closed {
			return
		}
		sent = true
		list := append([]*attachItem(nil), d.items...)
		if len(list) == 1 && d.asSticker.Visible() && d.asSticker.Active() {
			list[0] = &attachItem{path: list[0].path, kind: model.TypeSticker, temp: list[0].temp}
		}
		capt := strings.TrimSpace(d.caption.Text())
		capIdx := -1
		for i, it := range list {
			if acceptsCaption(it.kind) {
				capIdx = i
				break
			}
		}
		first := opts
		first.ViewOnce = d.viewOnce.Visible() && d.viewOnce.Active()
		d.release()
		a.closeWindow(win)
		if a.dlg.attach == d {
			a.dlg.attach = nil
		}
		if a.chat.jid == chat {
			a.chat.stick = true
		}
		// um por vez, na ordem; conversões (figurinha, GIF→MP4, voz) ficam com o backend
		action := "enviar o arquivo"
		if len(list) > 1 {
			action = "enviar os arquivos"
		}
		a.run(action, func() error {
			for i, it := range list {
				o, c := model.SendOpts{}, ""
				if i == 0 {
					o = first // a citação e a visualização única valem só para o primeiro
				}
				if i == capIdx {
					c = capt
				}
				err := a.be.SendMedia(chat, it.path, it.kind, c, o)
				if err == nil && it.temp {
					a.finishTempSend(chat, it.path)
				}
				if err != nil {
					// os que nem chegaram a ser enviados não deixam temporário para trás
					rest := list[i+1:]
					coreglib.IdleAdd(func() {
						for _, r := range rest {
							if r.temp {
								a.dropTempFile(r.path)
							}
						}
					})
					return err
				}
			}
			return nil
		})
	}
	send.ConnectClicked(d.send)
	d.caption.ConnectActivate(d.send)
	a.onWindowClosed(win, func() {
		d.closed = true
		if !sent {
			for _, it := range d.items {
				if it.temp {
					_ = os.Remove(it.path)
					delete(a.tempFiles, it.path)
				}
			}
		}
		d.release()
		if a.dlg.attach == d {
			a.dlg.attach = nil
		}
	})
	a.dlg.attach = d
	win.Present()
	d.caption.GrabFocus()
	return d
}

// release solta a textura da área grande (as miniaturas vão junto com a janela).
func (d *attachDialog) release() {
	if d.pic != nil {
		d.pic.SetPaintable(nil)
	}
}

// refresh acerta o que depende de quantos arquivos há e de quais tipos: fila, contador,
// "enviar como figurinha", visualização única e legenda.
func (d *attachDialog) refresh() {
	n := len(d.items)
	d.stripWrap.SetVisible(n > 1)
	d.count.SetText(fmt.Sprintf(i18n.T("%d arquivos"), n))
	one := model.MsgType("")
	if n == 1 {
		one = d.items[0].kind
	}
	d.asSticker.SetVisible(one == model.TypeImage)
	if !d.asSticker.Visible() {
		d.asSticker.SetActive(false)
	}
	sticker := d.asSticker.Active()
	vo := (one == model.TypeImage || one == model.TypeVideo) && !sticker
	d.viewOnce.SetVisible(vo)
	if !vo {
		d.viewOnce.SetActive(false)
	}
	capt := false
	for _, it := range d.items {
		capt = capt || acceptsCaption(it.kind)
	}
	d.caption.SetVisible(capt && !sticker)
}

// showSelected mostra items[sel] na área grande; só ele fica em tamanho de prévia.
func (d *attachDialog) showSelected() {
	d.release()
	d.pic = nil
	for c := d.prev.FirstChild(); c != nil; c = d.prev.FirstChild() {
		d.prev.Remove(c)
	}
	it := d.items[d.sel]
	for _, x := range d.items {
		if x.btn != nil {
			x.btn.RemoveCSSClass("selected")
			if x == it {
				x.btn.AddCSSClass("selected")
			}
		}
	}
	switch it.kind {
	case model.TypeImage, model.TypeSticker, model.TypeGIF:
		pic := gtk.NewPicture()
		pic.SetContentFit(gtk.ContentFitContain)
		pic.SetCanShrink(true)
		pic.SetVExpand(true)
		if t := fileTexture(it.path, 900, 700); t != nil {
			pic.SetPaintable(t)
		} else {
			pic.SetVisible(false)
			l := label(i18n.T("Não foi possível mostrar a imagem"), "dim")
			l.SetXAlign(0.5)
			l.SetVExpand(true)
			d.prev.Append(l)
		}
		d.prev.Append(pic)
		d.pic = pic
	default:
		im := icon(kindIcon(it.kind), 96, "dim")
		im.SetVExpand(true)
		im.SetVAlign(gtk.AlignEnd)
		d.prev.Append(im)
		size := ""
		if fi, err := os.Stat(it.path); err == nil {
			size = humanSize(fi.Size())
		}
		n := label(filepath.Base(it.path), "info-value")
		n.SetXAlign(0.5)
		n.SetEllipsize(pango.EllipsizeMiddle)
		d.prev.Append(n)
		s := label(size, "dim")
		s.SetXAlign(0.5)
		s.SetVExpand(true)
		s.SetVAlign(gtk.AlignStart)
		d.prev.Append(s)
	}
}

// kindIcon é o ícone de um anexo que não se mostra como imagem.
func kindIcon(k model.MsgType) string {
	switch k {
	case model.TypeVideo:
		return "video-x-generic-symbolic"
	case model.TypeAudio:
		return "audio-x-generic-symbolic"
	}
	return "x-office-document-symbolic"
}

// addThumb põe o item na fila: botão que o escolhe e um "x" que o tira do envio. A imagem
// entra depois, em loadThumbs.
func (d *attachDialog) addThumb(it *attachItem) {
	b := gtk.NewButton()
	b.AddCSSClass("flat")
	b.AddCSSClass("attach-thumb")
	b.SetTooltipText(filepath.Base(it.path))
	setAccessibleLabel(b, filepath.Base(it.path))
	im := icon(kindIcon(it.kind), 28, "dim")
	b.SetChild(im)
	b.ConnectClicked(func() { d.selectItem(d.indexOf(it)) })
	ov := gtk.NewOverlay()
	ov.SetChild(b)
	x := iconButton("window-close-symbolic", i18n.T("Remover"), func() { d.removeItem(d.indexOf(it)) })
	x.AddCSSClass("attach-thumb-x")
	x.SetHAlign(gtk.AlignEnd)
	x.SetVAlign(gtk.AlignStart)
	ov.AddOverlay(x)
	d.strip.Append(ov)
	it.cell, it.btn = ov, b
}

// loadThumbs decodifica as miniaturas em tamanho reduzido, uma por vez entre os quadros,
// para a janela abrir na hora mesmo com fotos grandes.
func (d *attachDialog) loadThumbs(i int) {
	coreglib.IdleAdd(func() {
		if d.closed || i >= len(d.items) {
			return
		}
		it := d.items[i]
		switch it.kind {
		case model.TypeImage, model.TypeSticker, model.TypeGIF:
			if t := fileTexture(it.path, attachThumb*2, attachThumb*2); t != nil && it.btn != nil {
				im := gtk.NewImageFromPaintable(t)
				im.SetPixelSize(attachThumb)
				it.btn.SetChild(im)
				it.shown = true
			}
		}
		d.loadThumbs(i + 1)
	})
}

func (d *attachDialog) indexOf(it *attachItem) int {
	for i, x := range d.items {
		if x == it {
			return i
		}
	}
	return -1
}

// selectItem põe o item i em destaque na área grande.
func (d *attachDialog) selectItem(i int) {
	if d.closed || i < 0 || i >= len(d.items) || i == d.sel {
		return
	}
	d.sel = i
	d.showSelected()
}

// removeItem tira o item i do envio (o temporário colado é apagado). O último não sai:
// com um arquivo só a fila some, e para desistir basta fechar.
func (d *attachDialog) removeItem(i int) {
	if d.closed || i < 0 || i >= len(d.items) || len(d.items) < 2 {
		return
	}
	it := d.items[i]
	if it.cell != nil {
		d.strip.Remove(it.cell)
		it.cell, it.btn = nil, nil
	}
	if it.temp {
		d.a.dropTempFile(it.path)
	}
	d.items = append(d.items[:i], d.items[i+1:]...)
	switch {
	case i < d.sel:
		d.sel--
	case i == d.sel:
		d.sel = min(d.sel, len(d.items)-1)
		d.showSelected()
	}
	d.refresh()
}
