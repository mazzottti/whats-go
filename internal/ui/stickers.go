package ui

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"whats-go/internal/anim"
	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

// Seletor de emojis e figurinhas do compositor. Embaixo, as abas "Figurinhas | Emojis";
// "Emojis" é o GtkEmojiChooser (com as abas acrescentadas embaixo). "Figurinhas" mostra uma
// categoria por vez (Recentes, Favoritas, Mais usadas, Recebidas), escolhida na fileira de
// ícones do topo, numa grade de até 5 colunas, sem teto de itens (o que a lista devolver).
//
// A grade é um GtkGridView sobre um StringList de chaves: só existem as células da área
// visível (recicladas ao rolar), o teclado (setas, Enter) vem pronto e esconder ou mostrar
// uma figurinha é um Splice pequeno, que não refaz a grade nem perde a rolagem. Como na lista
// de conversas, cada célula descartada (teardown) é liberada com releaseLater, e ao fechar o
// modelo é tirado antes de liberar o popover: o GTK desmonta as células com os sinais ainda
// ligados.
//
// Memória: miniaturas (72 px) só das células na área visível mais uma página de folga,
// decodificadas poucas por volta do laço; as que se afastam soltam a textura. Downloads e
// conversões de Lottie seguem a mesma janela (visíveis primeiro), no máximo stickerFetches ao
// mesmo tempo, e a fila é refeita a cada rolagem: o que saiu da janela antes de começar não
// gasta vaga. Trocar de categoria solta a anterior inteira. Animadas mostram o primeiro quadro
// e só animam com o mouse em cima (anim.go).
//
// Figurinha cujo link venceu (StickerFile devolve ErrStickerRenewing ou ErrStickerExpired)
// não ocupa célula, mesmo com miniatura embutida: não daria para enviá-la. A linha
// "N ainda não chegaram do celular" no pé da categoria conta essas e oferece "Tentar de
// novo"; quando o celular as reenvia (EvStickerFiles) elas entram no lugar delas na grade.
// O estado fica no compositor (stkMiss) durante a sessão: reabrir não pede de novo.

const (
	stickerSide    = 72                       // lado da miniatura
	stickerCols    = 5                        // colunas (menos em janela estreita)
	stickerPanelW  = stickerCols*(72+14) + 16 // largura do painel
	stickerPanelH  = 470                      // altura do painel (menos se não couber)
	stickerPerTick = 4                        // miniaturas decodificadas por volta do laço
	stickerFetches = 2                        // downloads do seletor ao mesmo tempo
)

const (
	tabEmoji    = "emoji"
	tabStickers = "stickers"
)

// categorias do seletor
const (
	catRecent = "recent"
	catFav    = "fav"
	catTop    = "top"
	catRecv   = "recv"
)

type stickerCat struct {
	id, icon, title  string
	empty, emptyText string
	list             func(model.Stickers) ([]model.Sticker, error)
}

var stickerCats = []stickerCat{
	{catRecent, iconRecent, "Recentes", "Nenhuma figurinha enviada",
		"As figurinhas que você enviar, daqui ou do celular, aparecem aqui.",
		func(sb model.Stickers) ([]model.Sticker, error) { return sb.RecentStickers(0) }},
	{catFav, iconStar, "Favoritas", "Nenhuma favorita",
		"Clique com o botão direito numa figurinha e escolha “Adicionar às figurinhas favoritas”.",
		func(sb model.Stickers) ([]model.Sticker, error) { return sb.FavoriteStickers(0) }},
	{catTop, iconTop, "Mais usadas", "Nenhuma figurinha usada ainda",
		"As figurinhas que você mais envia aparecem aqui.",
		func(sb model.Stickers) ([]model.Sticker, error) { return sb.FrequentStickers(0) }},
	{catRecv, iconDownload, "Recebidas", "Nenhuma figurinha recebida",
		"As figurinhas que chegarem nas conversas aparecem aqui.",
		func(sb model.Stickers) ([]model.Sticker, error) { return sb.ReceivedStickers(0) }},
}

func catByID(id string) *stickerCat {
	for i := range stickerCats {
		if stickerCats[i].id == id {
			return &stickerCats[i]
		}
	}
	return &stickerCats[0]
}

// figurinhas que o celular precisa reenviar (composer.stkMiss)
const (
	missAsked int8 = 1 // pedida ao celular, ainda não chegou
	missGone  int8 = 2 // o celular não reenviou
)

type pickerItem struct {
	s          model.Sticker
	file       bool // arquivo local existe
	conv       bool // Lottie já convertida para WebP
	hidden     bool // fora da grade (link vencido, ou sem imagem nenhuma)
	fetching   bool
	failed     bool // download ou conversão falhou (não tenta de novo nesta abertura)
	bad        bool // o arquivo não abre como imagem (fica a miniatura)
	converting bool
	cell       *stkCell // célula que a mostra agora (nil = fora da área)
}

// stkCell é uma célula da grade (reciclada pelo GridView).
type stkCell struct {
	li     *gtk.ListItem
	box    *gtk.Box
	pic    *gtk.Picture
	ap     *animPic // criado na primeira figurinha animada mostrada aqui
	it     *pickerItem
	loaded bool // mostra alguma imagem
	full   bool // a imagem é o arquivo (não a miniatura)
	queued bool
}

type stickerPicker struct {
	c   *composer
	sb  model.Stickers
	pop *gtk.Popover

	cat     string
	auto    bool // primeira abertura: Recentes, ou Favoritas se não houver recentes
	catBtns map[string]*gtk.Button
	tabs    map[string]*gtk.Button
	title   *gtk.Label
	count   *gtk.Label
	stack   *gtk.Stack
	scroll  *gtk.ScrolledWindow
	grid    *gtk.GridView
	model   *gtk.StringList
	emptyT  *gtk.Label
	emptyX  *gtk.Label
	missBox *gtk.Box
	missLbl *gtk.Label
	missBtn *gtk.Button
	missAsk *gtk.Label
	menu    *gtk.Popover

	items   []*pickerItem
	byKey   map[string]*pickerItem
	shown   []string // chaves no modelo, na ordem
	cells   map[uintptr]*stkCell
	decodeQ []*stkCell
	fetchQ  []*pickerItem
	timer   coreglib.SourceHandle // decodificação
	refT    coreglib.SourceHandle // reavaliação da janela visível
	inflow  int                   // downloads em andamento
	gen     int                   // muda a cada categoria: callbacks antigos não tocam itens novos
	closed  bool

	loading, again, ready bool

	// contadores (autoteste)
	setups, teardowns, dropped, decoded, fetches, missMax int
	lo, hi                                                int // posições visíveis
}

// openPicker abre o seletor na última aba usada (Figurinhas na primeira vez).
func (c *composer) openPicker() {
	if c.pickerTab == tabEmoji {
		c.openEmojis()
		return
	}
	c.openStickers()
}

// switchPicker troca de aba: fecha o popover atual e abre o outro na próxima volta do laço.
func (c *composer) switchPicker(tab string) {
	c.closePickers()
	c.pickerTab = tab
	coreglib.IdleAdd(func() {
		if c.jid == "" {
			return
		}
		if tab == tabStickers {
			c.openStickers()
		} else {
			c.openEmojis()
		}
	})
}

// closePickers fecha o seletor aberto (emoji ou figurinhas); o sinal "closed" libera tudo.
func (c *composer) closePickers() {
	if p := c.picker; p != nil {
		c.picker = nil
		p.pop.Popdown()
	}
	if e := c.emojiPop; e != nil {
		c.emojiPop = nil
		c.emojiTabs = nil
		e.Popdown()
	}
}

// pickerTabs monta a fileira "Figurinhas | Emojis" (no pé); tabs recebe os botões (autoteste).
func (c *composer) pickerTabs(active string, tabs map[string]*gtk.Button) *gtk.Box {
	row := hbox(4, "picker-tabs")
	mk := func(name, text string) {
		b := gtk.NewButtonWithLabel(text)
		b.AddCSSClass("flat")
		b.AddCSSClass("picker-tab")
		b.SetHExpand(true)
		if name == active {
			b.AddCSSClass("active")
		} else {
			b.ConnectClicked(func() { c.switchPicker(name) })
		}
		tabs[name] = b
		row.Append(b)
	}
	mk(tabStickers, i18n.T("Figurinhas"))
	mk(tabEmoji, i18n.T("Emojis"))
	return row
}

func (c *composer) pointPopover(p *gtk.Popover) {
	p.SetParent(c.emojiBtn)
	r := gdk.NewRectangle(c.emojiBtn.Width()/2, 0, 1, 1)
	p.SetPointingTo(&r)
	p.SetPosition(gtk.PosTop)
}

// openEmojis abre o seletor de emoji do GTK com as abas embaixo.
func (c *composer) openEmojis() {
	c.closePickers()
	c.pickerTab = tabEmoji
	ch := gtk.NewEmojiChooser()
	ch.AddCSSClass("wg-emoji")
	tabs := map[string]*gtk.Button{}
	// o conteúdo do GtkEmojiChooser é uma GtkBox vertical: as abas entram no pé, como no
	// painel de figurinhas
	if box, ok := ch.Child().(*gtk.Box); ok {
		box.Append(c.pickerTabs(tabEmoji, tabs))
	}
	c.pointPopover(&ch.Popover)
	ch.ConnectEmojiPicked(func(e string) {
		c.buf.InsertAtCursor(e)
		c.tv.GrabFocus()
	})
	done := false
	ch.ConnectClosed(func() {
		coreglib.IdleAdd(func() {
			if done {
				return
			}
			done = true
			if c.emojiPop == ch {
				c.emojiPop = nil
				c.emojiTabs = nil
			}
			c.a.dropFocus(ch)
			ch.Unparent()
			releaseTree(ch)
		})
	})
	c.emojiPop = ch
	c.emojiTabs = tabs
	ch.Popup()
}

// pickerSize: o painel cabe na janela (janela estreita ou baixa encolhe a grade).
func (c *composer) pickerSize() (int, int) {
	w, h := stickerPanelW, stickerPanelH
	if win := c.a.win; win != nil {
		if ww := win.Width(); ww > 0 {
			w = min(w, ww-24)
		}
		if r, ok := c.emojiBtn.ComputeBounds(win); ok {
			h = min(h, int(r.Y())-24) // o popover abre para cima do botão
		}
	}
	return max(w, 3*(stickerSide+14)+16), max(h, 260)
}

// openStickers abre a aba de figurinhas na última categoria usada.
func (c *composer) openStickers() {
	c.closePickers()
	c.pickerTab = tabStickers
	a := c.a
	pk := &stickerPicker{c: c, catBtns: map[string]*gtk.Button{}, tabs: map[string]*gtk.Button{},
		byKey: map[string]*pickerItem{}, cells: map[uintptr]*stkCell{}}
	pk.sb, _ = a.be.(model.Stickers)
	pop := gtk.NewPopover()
	pop.AddCSSClass("wg-pop")
	pop.AddCSSClass("sticker-pop")
	box := vbox(0, "sticker-panel")
	w, h := c.pickerSize()
	box.SetSizeRequest(w, h)

	cats := hbox(0, "sticker-cats")
	cats.SetHomogeneous(true)
	for i := range stickerCats {
		ct := &stickerCats[i]
		b := gtk.NewButtonFromIconName(ct.icon)
		b.AddCSSClass("flat")
		b.AddCSSClass("sticker-cat")
		b.SetTooltipText(i18n.T(ct.title))
		setAccessibleLabel(b, i18n.T(ct.title))
		id := ct.id
		b.ConnectClicked(func() { pk.setCat(id) })
		pk.catBtns[id] = b
		cats.Append(b)
	}
	box.Append(cats)

	head := hbox(8, "sticker-head")
	pk.title = label("", "sticker-title")
	pk.title.SetHExpand(true)
	pk.count = label("", "sticker-count")
	head.Append(pk.title)
	head.Append(pk.count)
	box.Append(head)

	pk.model = gtk.NewStringList(nil)
	f := gtk.NewSignalListItemFactory()
	f.ConnectSetup(pk.setupCell)
	f.ConnectBind(pk.bindCell)
	f.ConnectUnbind(pk.unbindCell)
	f.ConnectTeardown(pk.teardownCell)
	pk.grid = gtk.NewGridView(gtk.NewNoSelection(pk.model), &f.ListItemFactory)
	pk.grid.AddCSSClass("sticker-grid")
	// colunas fixas pela largura do painel: o GridView contaria pela largura natural da
	// imagem (miniaturas maiores que 72 px dariam 4 colunas)
	cols := uint(min(stickerCols, max(3, (w-16)/(stickerSide+14))))
	pk.grid.SetMinColumns(cols)
	pk.grid.SetMaxColumns(cols)
	pk.grid.SetSingleClickActivate(true)
	setAccessibleLabel(pk.grid, i18n.T("Figurinhas"))
	pk.grid.ConnectActivate(func(pos uint) {
		if int(pos) < len(pk.shown) {
			pk.choose(pk.byKey[pk.shown[pos]])
		}
	})
	pk.scroll = gtk.NewScrolledWindow()
	pk.scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	pk.scroll.SetChild(pk.grid)
	pk.scroll.VAdjustment().ConnectValueChanged(pk.queueRefresh)

	empty := vbox(10, "sticker-empty")
	empty.SetVAlign(gtk.AlignCenter)
	empty.Append(icon(iconSticker, 48, "dim"))
	pk.emptyT = label("", "sticker-empty-title")
	pk.emptyT.SetXAlign(0.5)
	pk.emptyX = label("", "sticker-hint")
	pk.emptyX.SetXAlign(0.5)
	pk.emptyX.SetJustify(gtk.JustifyCenter)
	pk.emptyX.SetWrap(true)
	pk.emptyX.SetMaxWidthChars(36)
	empty.Append(pk.emptyT)
	empty.Append(pk.emptyX)

	sp := gtk.NewSpinner()
	sp.SetSizeRequest(24, 24)
	sp.SetHAlign(gtk.AlignCenter)
	sp.SetVAlign(gtk.AlignCenter)
	sp.Start()

	pk.stack = gtk.NewStack()
	pk.stack.SetVExpand(true)
	pk.stack.AddNamed(sp, "load")
	pk.stack.AddNamed(pk.scroll, "grid")
	pk.stack.AddNamed(empty, "empty")
	box.Append(pk.stack)

	pk.missBox = hbox(8, "sticker-miss")
	pk.missLbl = label("", "sticker-hint")
	pk.missLbl.SetHExpand(true)
	pk.missBtn = gtk.NewButtonWithLabel(i18n.T("Tentar de novo"))
	pk.missBtn.AddCSSClass("flat")
	pk.missBtn.AddCSSClass("sticker-retry")
	pk.missBtn.ConnectClicked(pk.retry)
	pk.missAsk = label(i18n.T("Pedindo ao celular…"), "sticker-hint")
	pk.missBox.Append(pk.missLbl)
	pk.missBox.Append(pk.missBtn)
	pk.missBox.Append(pk.missAsk)
	pk.missBox.SetVisible(false)
	box.Append(pk.missBox)

	box.Append(c.pickerTabs(tabStickers, pk.tabs))
	pop.SetChild(box)
	c.pointPopover(pop)
	pk.pop = pop
	done := false
	pop.ConnectClosed(func() {
		// o menu de uma célula é filho dela: fecha antes (a liberação dele roda primeiro)
		if pk.menu != nil && a.curPop == pk.menu {
			a.closePopup()
		}
		coreglib.IdleAdd(func() {
			if done {
				return
			}
			done = true
			pk.release()
		})
	})
	c.picker = pk
	pop.Popup()
	if pk.sb == nil {
		pk.showEmpty(i18n.T("Figurinhas indisponíveis"), i18n.T("Este modo não oferece figurinhas."))
		pk.ready = true
		return
	}
	cat := c.stickerCat
	if cat == "" {
		cat, pk.auto = catRecent, true
	}
	pk.setCat(cat)
}

// release solta o seletor fechado: temporizadores, células (pelo teardown) e a árvore.
func (pk *stickerPicker) release() {
	c, a := pk.c, pk.c.a
	pk.closed = true
	for _, t := range []*coreglib.SourceHandle{&pk.timer, &pk.refT} {
		if *t != 0 {
			coreglib.SourceRemove(*t)
			*t = 0
		}
	}
	if c.picker == pk {
		c.picker = nil
	}
	a.dropFocus(pk.pop)
	// sem modelo, o GridView desmonta as células agora, com os sinais da fábrica ainda ligados
	pk.grid.SetModel(nil)
	// as que o GTK ainda guarda (foco, âncora da rolagem) são soltas aqui como no teardown:
	// a ListItem prenderia a célula até o GC do Go passar
	for _, cl := range pk.cells {
		pk.unload(cl)
		cl.li.SetChild(nil)
		cl.li, cl.it, cl.ap = nil, nil, nil
		a.releaseLater(cl.box)
		pk.dropped++
	}
	pk.pop.Unparent()
	releaseTree(pk.pop)
	pk.items, pk.byKey, pk.shown, pk.cells, pk.decodeQ, pk.fetchQ = nil, nil, nil, nil, nil, nil
	pk.grid, pk.model, pk.scroll, pk.stack, pk.menu = nil, nil, nil, nil, nil
	pk.catBtns, pk.tabs = nil, nil
	a.scheduleFreeMemory()
}

// setCat mostra a categoria id (soltando a anterior) e a lembra para a próxima abertura.
func (pk *stickerPicker) setCat(id string) {
	if pk.closed || pk.sb == nil {
		return
	}
	ct := catByID(id)
	pk.c.stickerCat = ct.id
	for k, b := range pk.catBtns {
		if k == ct.id {
			b.AddCSSClass("active")
		} else {
			b.RemoveCSSClass("active")
		}
	}
	pk.title.SetText(i18n.T(ct.title))
	if pk.cat != ct.id {
		pk.cat = ct.id
		pk.gen++
		pk.items, pk.byKey, pk.decodeQ, pk.fetchQ = nil, map[string]*pickerItem{}, nil, nil
		// solta as imagens já, sem esperar o GridView desligar as células
		for _, cl := range pk.cells {
			if cl.it != nil {
				cl.it.cell, cl.it = nil, nil
			}
			pk.unload(cl)
		}
		pk.sync()
		pk.count.SetText("")
		pk.missBox.SetVisible(false)
		pk.stack.SetVisibleChildName("load")
		pk.ready = false
	}
	pk.reload()
}

// reload busca a lista da categoria fora da thread principal (também em EvStickers).
func (pk *stickerPicker) reload() {
	if pk.closed || pk.sb == nil {
		return
	}
	if pk.loading {
		pk.again = true
		return
	}
	pk.loading = true
	sb, ct := pk.sb, catByID(pk.cat)
	inBackground(func() ([]*pickerItem, error) {
		l, err := ct.list(sb)
		items := make([]*pickerItem, len(l))
		for i := range l {
			it := &pickerItem{s: l[i], file: fileExists(l[i].Path)}
			if it.file && it.s.Lottie {
				it.conv = animWebPFor(it.s.Path, true) != ""
			}
			items[i] = it
		}
		return items, err
	}, func(items []*pickerItem, err error) {
		pk.loading = false
		if pk.closed {
			return
		}
		if pk.again || ct.id != pk.cat {
			pk.again = false
			pk.reload()
			return
		}
		pk.build(items, err)
	})
}

func (pk *stickerPicker) showEmpty(title, text string) {
	pk.emptyT.SetText(title)
	pk.emptyX.SetText(text)
	pk.stack.SetVisibleChildName("empty")
}

// build põe a lista na grade. Numa recarga (EvStickers) as figurinhas que continuam
// guardam o estado (arquivo, célula) e só o que mudou entra ou sai do modelo.
func (pk *stickerPicker) build(items []*pickerItem, err error) {
	ct := catByID(pk.cat)
	if pk.auto {
		pk.auto = false
		if err == nil && len(items) == 0 && ct.id == catRecent {
			pk.setCat(catFav)
			return
		}
	}
	pk.ready = true
	if err != nil {
		pk.showEmpty(i18n.T("Não foi possível carregar as figurinhas"), friendlyErr(err))
		return
	}
	byKey := make(map[string]*pickerItem, len(items))
	for i, it := range items {
		if old := pk.byKey[it.s.Key]; old != nil {
			if !old.file {
				old.s, old.file, old.conv = it.s, it.file, it.conv
			}
			it = old
			items[i] = old
		}
		it.hidden = it.hidden || !it.file && pk.c.stkMiss[it.s.Key] != 0
		byKey[it.s.Key] = it
	}
	first := len(pk.items) == 0
	pk.items, pk.byKey = items, byKey
	pk.count.SetText(fmt.Sprint(len(items)))
	pk.sync()
	pk.updateMiss()
	if len(items) == 0 {
		pk.showEmpty(i18n.T(ct.empty), i18n.T(ct.emptyText))
		return
	}
	pk.stack.SetVisibleChildName("grid")
	if first {
		pk.scroll.VAdjustment().SetValue(0)
		pk.grid.GrabFocus()
	}
}

// sync leva o modelo às figurinhas não escondidas com um Splice só do trecho que mudou: a
// grade não é refeita e a rolagem fica onde estava.
func (pk *stickerPicker) sync() {
	keys := make([]string, 0, len(pk.items))
	for _, it := range pk.items {
		if !it.hidden {
			keys = append(keys, it.s.Key)
		}
	}
	old := pk.shown
	i := 0
	for i < len(old) && i < len(keys) && old[i] == keys[i] {
		i++
	}
	j := 0
	for j < len(old)-i && j < len(keys)-i && old[len(old)-1-j] == keys[len(keys)-1-j] {
		j++
	}
	pk.shown = keys
	if i == len(old) && i == len(keys) {
		return
	}
	// a que saiu solta a imagem já (o GridView pode guardar a célula ligada por um tempo)
	for _, it := range pk.items {
		if cl := it.cell; it.hidden && cl != nil {
			cl.it, it.cell = nil, nil
			pk.unload(cl)
		}
	}
	pk.model.Splice(uint(i), uint(len(old)-i-j), keys[i:len(keys)-j])
	pk.queueRefresh()
}

// --- células (fábrica do GridView) -------------------------------------------

func (pk *stickerPicker) setupCell(obj *coreglib.Object) {
	li := obj.Cast().(*gtk.ListItem)
	pk.setups++
	cl := &stkCell{li: li}
	cl.box = vbox(0, "sticker-cell", "pending")
	cl.pic = gtk.NewPicture()
	cl.pic.SetContentFit(gtk.ContentFitContain)
	cl.pic.SetCanShrink(true)
	cl.pic.SetSizeRequest(stickerSide, stickerSide)
	cl.box.Append(cl.pic)
	onRightClick(cl.box, func(x, y float64) {
		if cl.it != nil {
			pk.itemMenu(cl, x, y)
		}
	})
	li.SetChild(cl.box)
	li.SetAccessibleLabel(i18n.T("Enviar figurinha"))
	pk.cells[objPtr(li)] = cl
}

func (pk *stickerPicker) bindCell(obj *coreglib.Object) {
	li := obj.Cast().(*gtk.ListItem)
	cl := pk.cells[objPtr(li)]
	if cl == nil {
		return
	}
	it := pk.byKey[li.Item().Cast().(*gtk.StringObject).String()]
	if it == nil {
		return
	}
	cl.it, it.cell = it, cl
	pk.queueRefresh()
}

func (pk *stickerPicker) unbindCell(obj *coreglib.Object) {
	cl := pk.cells[objPtr(obj.Cast().(*gtk.ListItem))]
	if cl == nil {
		return
	}
	if cl.it != nil && cl.it.cell == cl {
		cl.it.cell = nil
	}
	cl.it = nil
	pk.unload(cl)
	cl.box.SetTooltipText("")
}

// teardownCell: a célula foi descartada; a subárvore dela é liberada (os gestos prendem a
// célula num ciclo Go↔GObject que o GC não quebra).
func (pk *stickerPicker) teardownCell(obj *coreglib.Object) {
	li := obj.Cast().(*gtk.ListItem)
	cl := pk.cells[objPtr(li)]
	if cl == nil {
		return
	}
	delete(pk.cells, objPtr(li))
	pk.teardowns++
	if cl.it != nil && cl.it.cell == cl {
		cl.it.cell = nil
	}
	pk.unload(cl)
	li.SetChild(nil)
	cl.li, cl.it, cl.ap = nil, nil, nil
	pk.c.a.releaseLater(cl.box)
}

// unload solta a imagem (e a animação) da célula.
func (pk *stickerPicker) unload(cl *stkCell) {
	if cl.ap != nil {
		pk.c.a.anim.retarget(cl.ap, "")
	}
	if cl.loaded {
		cl.pic.SetPaintable(nil)
		cl.loaded, cl.full = false, false
		cl.box.AddCSSClass("pending")
	}
	cl.queued = false
}

// --- janela visível: texturas, downloads e conversões -------------------------

func (pk *stickerPicker) queueRefresh() {
	if pk.closed || pk.refT != 0 {
		return
	}
	pk.refT = coreglib.TimeoutAdd(30, func() bool {
		pk.refT = 0
		pk.refresh()
		return false
	})
}

// refresh acha as posições visíveis pela rolagem e decide o que carrega (visíveis mais uma
// página acima e abaixo) e o que solta. O GridView mantém até ~30 fileiras de células
// ligadas, bem mais que as visíveis: não dá para usar "ligada" como "na tela".
func (pk *stickerPicker) refresh() {
	if pk.closed || len(pk.shown) == 0 {
		return
	}
	adj := pk.scroll.VAdjustment()
	cols := 0
	for _, cl := range pk.cells {
		if cw := gtk.BaseWidget(cl.box).Parent(); cl.it != nil && cw != nil && gtk.BaseWidget(cw).Width() > 0 {
			cols = max(1, int(float64(pk.grid.Width())/float64(gtk.BaseWidget(cw).Width())))
			break
		}
	}
	if cols == 0 || adj.PageSize() == 0 {
		// ainda sem alocação: de novo depois do próximo layout
		pk.refT = coreglib.TimeoutAdd(60, func() bool {
			pk.refT = 0
			pk.refresh()
			return false
		})
		return
	}
	n := len(pk.shown)
	rows := (n + cols - 1) / cols
	rowH := adj.Upper() / float64(rows)
	lo := min(n-1, int(adj.Value()/rowH)*cols)
	hi := min(n-1, (int((adj.Value()+adj.PageSize())/rowH)+1)*cols-1)
	pk.lo, pk.hi = lo, hi
	page := hi - lo + 1
	wlo, whi := lo-page, hi+page
	// texturas: solta o que se afastou; decodifica as visíveis antes da folga
	var slack []*stkCell
	for _, cl := range pk.cells {
		it := cl.it
		if it == nil {
			continue
		}
		p := int(cl.li.Position())
		switch {
		case p < wlo || p > whi:
			pk.unload(cl)
		case cl.queued || cl.loaded && (cl.full || !pk.showable(it)):
		case p >= lo && p <= hi:
			cl.queued = true
			pk.decodeQ = append(pk.decodeQ, cl)
		default:
			slack = append(slack, cl)
		}
	}
	for _, cl := range slack {
		cl.queued = true
		pk.decodeQ = append(pk.decodeQ, cl)
	}
	pk.fetchQ = pk.fetchQ[:0]
	add := func(from, to int) {
		for p := max(from, 0); p <= min(to, len(pk.shown)-1); p++ {
			if it := pk.byKey[pk.shown[p]]; it != nil && pk.needsWork(it) {
				pk.fetchQ = append(pk.fetchQ, it)
			}
		}
	}
	add(lo, hi)
	add(hi+1, whi)
	add(wlo, lo-1)
	pk.pump()
	pk.startDecoder()
}

// showable: o arquivo pode virar a imagem da célula (Lottie: depois de convertida).
func (pk *stickerPicker) showable(it *pickerItem) bool {
	return it.file && !it.bad && (!it.s.Lottie || it.conv)
}

// needsWork: falta baixar o arquivo ou converter a Lottie.
func (pk *stickerPicker) needsWork(it *pickerItem) bool {
	if it.hidden || it.failed || it.fetching || it.converting {
		return false
	}
	return !it.file || it.s.Lottie && !it.conv
}

// pump inicia downloads e conversões da fila (visíveis primeiro).
func (pk *stickerPicker) pump() {
	for len(pk.fetchQ) > 0 && pk.inflow < stickerFetches {
		it := pk.fetchQ[0]
		pk.fetchQ = pk.fetchQ[1:]
		switch {
		case !pk.needsWork(it):
		case !it.file:
			pk.fetch(it)
		default:
			pk.convert(it) // não ocupa vaga de download (a conversão tem fila própria)
		}
	}
}

// startDecoder decodifica as miniaturas da fila aos poucos (não trava a rolagem).
func (pk *stickerPicker) startDecoder() {
	if pk.timer != 0 || len(pk.decodeQ) == 0 {
		return
	}
	pk.timer = coreglib.TimeoutAdd(15, func() bool {
		if pk.closed {
			pk.timer = 0
			return false
		}
		for n := 0; n < stickerPerTick && len(pk.decodeQ) > 0; {
			cl := pk.decodeQ[0]
			pk.decodeQ = pk.decodeQ[1:]
			if cl.queued && cl.it != nil {
				pk.load(cl)
				n++
			}
		}
		if len(pk.decodeQ) == 0 {
			pk.timer = 0
			return false
		}
		return true
	})
}

// load mostra o arquivo da figurinha (ou, enquanto ele não vem, a miniatura embutida).
func (pk *stickerPicker) load(cl *stkCell) {
	cl.queued = false
	it := cl.it
	var tex gdk.Paintabler
	full := false
	if pk.showable(it) {
		if t := fileTexture(stickerImagePath(&it.s), stickerSide, stickerSide); t != nil {
			tex, full = t, true
		} else {
			it.bad = true
			log.Printf("figurinha %s: %s não abre como imagem", it.s.Key, it.s.Path)
		}
	}
	if tex == nil && !cl.loaded {
		if t := thumbTexture(it.s.Thumb, false); t != nil {
			tex = t
		}
	}
	if tex == nil {
		if !cl.loaded && it.bad {
			pk.hide(it) // nem arquivo nem miniatura: não ocupa célula
		}
		return
	}
	cl.pic.SetPaintable(tex)
	cl.loaded, cl.full = true, full
	cl.box.RemoveCSSClass("pending")
	pk.decoded++
	if !full {
		return
	}
	if p := animWebPFor(stickerImagePath(&it.s), false); p != "" {
		if cl.ap == nil {
			cl.ap = pk.c.a.anim.attach(cl.pic, p, stickerSide, nil, cl.box)
		} else {
			pk.c.a.anim.retarget(cl.ap, p)
		}
	}
}

func (pk *stickerPicker) hide(it *pickerItem) {
	if !it.hidden {
		it.hidden = true
		pk.sync()
	}
}

// stickerImagePath: o arquivo que dá para mostrar (Lottie: a conversão em cache).
func stickerImagePath(s *model.Sticker) string {
	if s.Lottie {
		return animWebPFor(s.Path, true)
	}
	return s.Path
}

// fetch garante o arquivo da figurinha (StickerFile) fora da thread principal.
func (pk *stickerPicker) fetch(it *pickerItem) {
	it.fetching = true
	pk.inflow++
	pk.fetches++
	a, c, sb, s, gen := pk.c.a, pk.c, pk.sb, it.s, pk.gen
	a.bg.Add(1)
	go func() {
		defer a.bg.Done()
		a.dlSem <- struct{}{}
		ctx, cancel := context.WithTimeout(a.ctx, 2*time.Minute)
		p, err := sb.StickerFile(ctx, s)
		cancel()
		<-a.dlSem
		coreglib.IdleAdd(func() {
			pk.inflow--
			it.fetching = false
			// o estado do reenvio vale para a sessão, mesmo com o seletor fechado
			switch {
			case errors.Is(err, model.ErrStickerRenewing):
				c.setStickerMiss(s.Key, missAsked)
			case errors.Is(err, model.ErrStickerExpired):
				c.setStickerMiss(s.Key, missGone)
			}
			if pk.closed {
				return
			}
			defer pk.pump() // a vaga liberada serve à categoria atual
			if pk.gen != gen {
				return
			}
			switch {
			case err == nil:
				it.s.Path, it.file = p, true
				if it.s.Lottie {
					it.conv = animWebPFor(p, true) != ""
				}
				if it.cell != nil {
					pk.queueRefresh() // troca a miniatura pelo arquivo
				}
			case errors.Is(err, model.ErrStickerRenewing), errors.Is(err, model.ErrStickerExpired):
			default:
				it.failed = true
				log.Printf("figurinha %s: %v", s.Key, err)
				if len(it.s.Thumb) == 0 {
					pk.hide(it)
				} else if it.cell != nil {
					it.cell.box.SetTooltipText(fmt.Sprintf(i18n.T("Não foi possível baixar: %s"), err.Error()))
				}
			}
		})
	}()
}

// convert converte a Lottie (uma por vez no app) e recarrega a célula.
func (pk *stickerPicker) convert(it *pickerItem) {
	it.converting = true
	gen := pk.gen
	pk.c.a.convertLottie(it.s.Path, func() {
		it.converting = false
		if pk.closed || pk.gen != gen {
			return
		}
		it.conv = true
		pk.queueRefresh()
	}, func(err error) {
		it.converting, it.failed = false, true
		if pk.closed || pk.gen != gen {
			return
		}
		if it.cell == nil || !it.cell.loaded {
			pk.hide(it) // sem miniatura e sem conversão: nada para mostrar
		} else {
			it.cell.box.SetTooltipText(err.Error())
		}
	})
	if anim.RendererMissing() && it.cell != nil {
		it.cell.box.SetTooltipText(anim.ErrNoRenderer.Error())
	}
}

// --- figurinhas que o celular precisa reenviar --------------------------------

// setStickerMiss anota o estado do reenvio (0 = chegou) e atualiza o seletor aberto.
func (c *composer) setStickerMiss(key string, st int8) {
	if st == 0 {
		delete(c.stkMiss, key)
	} else {
		if c.stkMiss == nil {
			c.stkMiss = map[string]int8{}
		}
		c.stkMiss[key] = st
	}
	if pk := c.picker; pk != nil && !pk.closed {
		if it := pk.byKey[key]; it != nil && st != 0 && !it.file {
			pk.hide(it)
		}
		pk.updateMiss()
	}
}

// stickerFiles trata o resultado dos reenvios (EvStickerFiles): as que chegaram entram no
// lugar delas na grade aberta, sem refazê-la.
func (c *composer) stickerFiles(e model.EvStickerFiles) {
	pk := c.picker
	for k, p := range e.Ready {
		delete(c.stkMiss, k)
		if pk == nil || pk.closed {
			continue
		}
		if it := pk.byKey[k]; it != nil {
			it.s.Path, it.file, it.failed, it.bad, it.hidden = p, true, false, false, false
			if it.s.Lottie {
				it.conv = animWebPFor(p, true) != ""
			}
		}
	}
	for _, k := range e.Failed {
		c.setStickerMiss(k, missGone)
	}
	if pk != nil && !pk.closed {
		pk.sync()
		pk.updateMiss()
	}
}

// missing conta as figurinhas da categoria que não chegaram do celular (asking: alguma
// ainda pedida).
func (pk *stickerPicker) missing() (n int, asking bool) {
	for _, it := range pk.items {
		switch pk.c.stkMiss[it.s.Key] {
		case missAsked:
			n++
			asking = true
		case missGone:
			n++
		}
	}
	return
}

// updateMiss atualiza a linha "N ainda não chegaram do celular" no pé da categoria.
func (pk *stickerPicker) updateMiss() {
	n, asking := pk.missing()
	pk.missMax = max(pk.missMax, n)
	pk.missBox.SetVisible(n > 0)
	if n == 0 {
		return
	}
	pk.missLbl.SetText(fmt.Sprintf(i18n.N(n, "%d ainda não chegou do celular", "%d ainda não chegaram do celular"), n))
	pk.missBtn.SetVisible(!asking)
	pk.missAsk.SetVisible(asking)
}

// retry pede de novo ao celular as que ele não reenviou.
func (pk *stickerPicker) retry() {
	if pk.closed {
		return
	}
	var keys []string
	for _, it := range pk.items {
		if pk.c.stkMiss[it.s.Key] == missGone {
			keys = append(keys, it.s.Key)
			pk.c.stkMiss[it.s.Key] = missAsked
		}
	}
	if len(keys) == 0 {
		return
	}
	pk.updateMiss()
	pk.sb.RetryStickers(keys)
}

// --- envio e menu ---------------------------------------------------------------

// choose envia a figurinha na conversa aberta (com a citação em andamento) e fecha o seletor.
func (pk *stickerPicker) choose(it *pickerItem) {
	c := pk.c
	jid := c.jid
	if it == nil || jid == "" || pk.closed {
		return
	}
	var opts model.SendOpts
	quoteOpts(&opts, c.replyTo, c.jid)
	c.cancelReply()
	c.cv.stick = true
	s := it.s
	pk.pop.Popdown()
	c.sendSticker(jid, s, opts)
}

// sendSticker baixa (se preciso) e envia o arquivo da figurinha como está (sem reconverter).
func (c *composer) sendSticker(jid string, s model.Sticker, opts model.SendOpts) {
	a := c.a
	sb, ok := a.be.(model.Stickers)
	if !ok {
		return
	}
	a.run("enviar a figurinha", func() error {
		ctx, cancel := context.WithTimeout(a.ctx, 2*time.Minute)
		defer cancel()
		p := s.Path
		if !fileExists(p) {
			var err error
			if p, err = sb.StickerFile(ctx, s); err != nil {
				return err
			}
		}
		if s.Lottie {
			// vai como WebP animado (a conversão em cache): enviar Lottie exige o .was
			// assinado do WhatsApp, formato não documentado
			var err error
			if p, err = anim.ConvertLottie(ctx, p); err != nil {
				return err
			}
		}
		return a.be.SendMedia(jid, p, model.TypeSticker, "", opts)
	})
}

// menuFor: as ações do botão direito numa célula (nil = nenhuma funciona, sem menu). A que
// veio de mensagem favorita/desfavorita pela mensagem; a favorita sem mensagem sai pela chave.
func (pk *stickerPicker) menuFor(it *pickerItem) []menuItem {
	cv, key := pk.c.cv, it.s.Key
	remove := func(fn func()) []menuItem {
		return []menuItem{{label: i18n.T("Remover das figurinhas favoritas"), icon: "non-starred-symbolic", fn: fn}}
	}
	if pk.cat == catFav {
		return remove(func() { cv.removeStickerFav(key) })
	}
	chat, id := it.s.ChatJID, it.s.MsgID
	if chat == "" || id == "" {
		return nil
	}
	if pk.sb.IsFavoriteSticker(chat, id) {
		return remove(func() { cv.setStickerFav(chat, id, false) })
	}
	return []menuItem{{label: i18n.T("Adicionar às figurinhas favoritas"), icon: iconStar,
		fn: func() { cv.setStickerFav(chat, id, true) }}}
}

func (pk *stickerPicker) itemMenu(cl *stkCell, x, y float64) {
	if pk.closed {
		return
	}
	if items := pk.menuFor(cl.it); items != nil {
		pk.menu = pk.c.a.popup(cl.box, x, y, nil, items)
	}
}

// setStickerFav favorita/desfavorita a figurinha de uma mensagem (menu do balão e do seletor).
func (cv *chatView) setStickerFav(chat, id string, fav bool) {
	sb, ok := cv.a.be.(model.Stickers)
	if !ok {
		return
	}
	cv.stickerFavDone(fav, func() error { return sb.SetFavoriteSticker(chat, id, fav) })
}

// removeStickerFav tira uma favorita pela chave (seletor).
func (cv *chatView) removeStickerFav(key string) {
	sb, ok := cv.a.be.(model.Stickers)
	if !ok {
		return
	}
	cv.stickerFavDone(false, func() error { return sb.RemoveFavoriteSticker(key) })
}

// stickerFavDone roda a mudança nas favoritas fora da thread principal e avisa o resultado.
func (cv *chatView) stickerFavDone(fav bool, fn func() error) {
	a := cv.a
	a.bg.Add(1)
	go func() {
		defer a.bg.Done()
		err := fn()
		coreglib.IdleAdd(func() {
			switch {
			case err != nil:
				a.showError("atualizar as figurinhas favoritas", err)
			case fav:
				a.toast.show(i18n.T("Figurinha adicionada às favoritas"))
			default:
				a.toast.show(i18n.T("Figurinha removida das favoritas"))
			}
		})
	}()
}

// stickerFavItem é a entrada do menu da mensagem para figurinhas (nil se não se aplica).
func (cv *chatView) stickerFavItem(m *model.Message) *menuItem {
	sb, ok := cv.a.be.(model.Stickers)
	if !ok || m.Type != model.TypeSticker {
		return nil
	}
	chat, id := m.ChatJID, m.ID
	if sb.IsFavoriteSticker(chat, id) {
		return &menuItem{label: i18n.T("Remover das figurinhas favoritas"), icon: "non-starred-symbolic",
			fn: func() { cv.setStickerFav(chat, id, false) }}
	}
	return &menuItem{label: i18n.T("Adicionar às figurinhas favoritas"), icon: iconSticker,
		fn: func() { cv.setStickerFav(chat, id, true) }}
}
