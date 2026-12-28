package ui

import (
	"fmt"
	"os"
	"reflect"
	"strconv"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

const (
	pageSize   = 50  // mensagens por página lida do SQLite
	maxRows    = 200 // teto de linhas de widgets na área de mensagens
	loadMargin = 600 // px da borda em que a próxima página é lida
	staleMS    = 300 // sem layout depois disso = janela sem frames (oculta/tela bloqueada)
)

// msgRow é uma linha da área de mensagens.
type msgRow struct {
	m         model.Message
	row       *gtk.ListBoxRow
	bubble    *gtk.Box
	tk        *ticks
	voice     *voiceUI
	sound     *gtk.Button // botão de som da figurinha (content.go)
	unreadSep int         // >0: mostra "N mensagens não lidas" acima
	dead      bool        // linha descartada: widgets liberados, não tocar

	// álbum (album.go): a líder guarda todas as linhas do grupo (ela inclusive); as
	// demais apontam para a líder e ficam ocultas
	album     []*msgRow
	albumHead *msgRow
	cells     []*gtk.Overlay // células da grade (líder), na ordem de album
	cellOpen  []func()       // ação do clique em cada célula (também usada no autoteste)
}

// dlState é o estado de download de uma mídia (sobrevive à reconstrução da linha).
type dlState int

const (
	dlNone dlState = iota
	dlBusy
	dlError
)

// chatView é o painel da conversa aberta. Mantém uma janela de no máximo maxRows
// mensagens; o resto fica no SQLite e é relido ao rolar.
//
// Rolagem: a carga de páginas é disparada só pelo valor do adjustment (value-changed,
// borda alcançada/ultrapassada, roda do mouse, teclado), nunca por tick ou animação.
// Depois de inserir linhas no topo, a posição de leitura é preservada em dois passos:
// uma estimativa medida (aplicada quando o layout muda o adjustment) e a correção exata
// pela linha-âncora logo depois do layout. Se não houver layout (janela sem frames),
// a estimativa é aplicada assim mesmo após staleMS e nada fica travado.
type chatView struct {
	a   *App
	box *gtk.Box

	hAv      *avatar
	hName    *gtk.Label
	hSub     *gtk.Label
	hEph     *gtk.Image
	hMenu    *gtk.MenuButton
	topBars  *gtk.Box // linhas logo abaixo do cabeçalho (nota do contato…)
	note     *noteBar // linha "Nota: …" (contactnote.go)
	overlay  *gtk.Overlay
	scroll   *gtk.ScrolledWindow
	vadj     *gtk.Adjustment
	col      *gtk.Box
	list     *gtk.ListBox
	spinner  *gtk.Spinner
	typBox   *gtk.Box
	typName  *gtk.Label
	typClass string

	fab      *gtk.Button
	fabBadge *inkText
	fabCount int

	// "carregar mensagens mais antigas do celular" (pílula no topo do histórico local)
	histRow  *gtk.Box
	histBtn  *gtk.Button
	histSpin *gtk.Spinner
	histLbl  *gtk.Label
	histBusy map[string]bool   // pedido em andamento (sobrevive à troca de conversa)
	histEnd  map[string]bool   // o celular não tem mais nada (nesta sessão)
	histErr  map[string]string // última falha

	find     *findBar
	composer *composer
	pins     *pinsUI // fixadas e guardadas (pins.go)

	jid      string
	chat     *model.Chat
	rows     []*msgRow
	byID     map[string]*msgRow
	hasOlder bool
	hasNewer bool
	loading  bool
	queued   bool // carga agendada (idle) e ainda não executada
	stick    bool // grudado no fim
	settling bool // logo após abrir: força o fim
	pending  float64
	hasPend  bool
	anchor   struct {
		id  string
		off float64
		top bool // posiciona o topo da linha perto do topo da área (abertura nas não lidas)
	}
	openAt     string // abertura nas não lidas: linha do separador, mantida no lugar enquanto assenta
	fixQueued  bool
	fixWanted  bool
	want       float64 // posição a reaplicar fora da alocação
	hasWant    bool
	staleGeom  bool // posição aplicada sem layout (janela sem frames) até o próximo layout
	pendGen    int
	maxChars   int
	readT      coreglib.SourceHandle
	widthT     coreglib.SourceHandle
	narrowArea bool // área de mensagens estreita (onWidthChanged)
	audio      *audioState
	sound      *stickerSound // som de figurinha tocando (content.go)
	timers     map[coreglib.SourceHandle]struct{}

	dl       map[string]dlState // downloads em andamento/falhos desta conversa
	trBusy   map[string]bool    // transcrições em andamento desta conversa
	expanded map[string]bool    // textos longos abertos com "Ler mais"
	autoDL   map[string]bool    // figurinhas já pedidas automaticamente

	// contadores para o autoteste
	statLoads, statTrims, statStale, statFixes int
	lastFix                                    float64
}

func newChatView(a *App) *chatView {
	cv := &chatView{a: a, byID: map[string]*msgRow{}, maxChars: 62,
		timers: map[coreglib.SourceHandle]struct{}{}, dl: map[string]dlState{}, trBusy: map[string]bool{},
		expanded: map[string]bool{}, autoDL: map[string]bool{},
		histBusy: map[string]bool{}, histEnd: map[string]bool{}, histErr: map[string]string{}}
	cv.box = vbox(0, "chat-view")
	cv.box.SetHExpand(true)

	// cabeçalho
	head := hbox(12, "chat-header")
	cv.hAv = newAvatar(40)
	head.Append(cv.hAv.box)
	ht := vbox(1)
	ht.SetVAlign(gtk.AlignCenter)
	ht.SetHExpand(true)
	cv.hName = ellipsized("", "chat-title")
	cv.hSub = ellipsized("", "chat-subtitle")
	nameRow := hbox(6)
	nameRow.Append(cv.hName)
	// relógio: mensagens temporárias ativas
	cv.hEph = icon("alarm-symbolic", 14, "eph-icon")
	cv.hEph.SetVAlign(gtk.AlignCenter)
	cv.hEph.SetVisible(false)
	nameRow.Append(cv.hEph)
	ht.Append(nameRow)
	ht.Append(cv.hSub)
	head.Append(ht)
	clickable(cv.hAv.box, func() { a.toggleInfo() })
	clickable(ht, func() { a.toggleInfo() })
	head.Append(iconButton("system-search-symbolic", i18n.T("Pesquisar nesta conversa (Ctrl+F)"), func() {
		cv.find.open()
	}))
	cv.hMenu = gtk.NewMenuButton()
	cv.hMenu.SetIconName("view-more-symbolic")
	cv.hMenu.AddCSSClass("flat")
	cv.hMenu.AddCSSClass("icon-btn")
	cv.hMenu.SetVAlign(gtk.AlignCenter)
	cv.hMenu.SetTooltipText(i18n.T("Mais opções"))
	setAccessibleLabel(cv.hMenu, i18n.T("Mais opções"))
	head.Append(cv.hMenu)
	cv.box.Append(head)
	cv.topBars = vbox(0)
	cv.box.Append(cv.topBars)
	cv.note = &noteBar{cv: cv}
	cv.pins = newPinsUI(cv)
	cv.topBars.Append(cv.pins.slot) // linha das fixadas, acima da nota
	cv.installChatActions()

	cv.find = newFindBar(cv)
	cv.box.Append(cv.find.rev)

	// mensagens
	cv.list = gtk.NewListBox()
	cv.list.AddCSSClass("msg-list")
	cv.list.SetSelectionMode(gtk.SelectionNone)
	cv.list.SetVAlign(gtk.AlignEnd)
	col := vbox(0)
	cv.col = col
	cv.buildHistBar()
	col.Append(cv.histRow)
	col.Append(cv.list)
	// balão "digitando…" no fim da conversa
	cv.typBox = hbox(0, "msg-line", "typing-line")
	cv.typBox.SetHAlign(gtk.AlignStart)
	tb := vbox(2, "bubble", "in", "tail", "typing-bubble")
	cv.typName = ellipsized("", "sender")
	tb.Append(cv.typName)
	dots := hbox(4, "typing-dots")
	for i := 1; i <= 3; i++ {
		d := vbox(0, "tdot", "tdot"+strconv.Itoa(i))
		d.SetVAlign(gtk.AlignCenter)
		dots.Append(d)
	}
	tb.Append(dots)
	cv.typBox.Append(tb)
	cv.typBox.SetVisible(false)
	col.Append(cv.typBox)
	col.SetVExpand(true)
	cv.scroll = gtk.NewScrolledWindow()
	cv.scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	// Viewport explícito com scroll-to-focus desligado: ao fechar um menu (ou clicar fora),
	// o GTK devolve o foco a algum botão da lista e rolaria a conversa até ele.
	vp := gtk.NewViewport(nil, nil)
	vp.SetScrollToFocus(false)
	vp.SetChild(col)
	cv.scroll.SetChild(vp)
	cv.scroll.SetVExpand(true)
	cv.scroll.AddCSSClass("messages")
	cv.vadj = cv.scroll.VAdjustment()
	cv.vadj.ConnectValueChanged(cv.onScroll)
	cv.vadj.ConnectChanged(cv.onAdjChanged)
	// figurinhas animadas: o que está na área visível muda com a rolagem e o tamanho
	cv.vadj.ConnectValueChanged(func() { a.anim.queue() })
	cv.vadj.ConnectChanged(func() { a.anim.queue() })
	cv.scroll.HAdjustment().ConnectChanged(cv.onWidthChanged)
	// borda alcançada/ultrapassada (roda no topo sem mudar o valor, toque, barra arrastada)
	cv.scroll.ConnectEdgeReached(func(gtk.PositionType) { cv.maybeLoad() })
	cv.scroll.ConnectEdgeOvershot(func(gtk.PositionType) { cv.maybeLoad() })
	wheel := gtk.NewEventControllerScroll(gtk.EventControllerScrollVertical)
	wheel.SetPropagationPhase(gtk.PhaseCapture)
	wheel.ConnectScroll(func(dx, dy float64) bool {
		if dy != 0 {
			cv.queueMaybeLoad()
		}
		return false
	})
	cv.scroll.AddController(wheel)

	cv.overlay = gtk.NewOverlay()
	cv.overlay.SetChild(cv.scroll)
	cv.overlay.SetVExpand(true)
	// indicador de carga por cima (fora do fluxo: não desloca as linhas)
	cv.spinner = gtk.NewSpinner()
	cv.spinner.AddCSSClass("loading-older")
	cv.spinner.SetHAlign(gtk.AlignCenter)
	cv.spinner.SetVAlign(gtk.AlignStart)
	cv.spinner.SetCanTarget(false)
	cv.spinner.SetVisible(false)
	cv.overlay.AddOverlay(cv.spinner)
	cv.fab = gtk.NewButton()
	cv.fab.AddCSSClass("fab")
	cv.fab.SetTooltipText(i18n.T("Ir para a mensagem mais recente"))
	setAccessibleLabel(cv.fab, i18n.T("Ir para a mensagem mais recente"))
	fo := gtk.NewOverlay()
	fo.SetChild(icon("go-down-symbolic", 20))
	cv.fabBadge = newInkText("fab-badge")
	fb := cv.fabBadge.da
	fb.SetVisible(false)
	fb.SetCanTarget(false)
	cv.fab.SetChild(fo)
	cv.fab.SetHAlign(gtk.AlignEnd)
	cv.fab.SetVAlign(gtk.AlignEnd)
	cv.fab.SetVisible(false)
	cv.fab.ConnectClicked(cv.scrollToBottom)
	cv.overlay.AddOverlay(cv.fab)
	fb.SetMarginEnd(16)
	fb.SetMarginBottom(44)
	fb.SetHAlign(gtk.AlignEnd)
	fb.SetVAlign(gtk.AlignEnd)
	cv.overlay.AddOverlay(fb)
	cv.box.Append(cv.overlay)

	cv.composer = newComposer(a, cv)
	cv.box.Append(cv.composer.box)

	// teclado: PageUp/PageDown rolam as mensagens; Ctrl+Home/Ctrl+End vão ao topo/fim;
	// Ctrl+C copia o trecho selecionado numa mensagem
	kc := gtk.NewEventControllerKey()
	kc.SetPropagationPhase(gtk.PhaseCapture)
	kc.ConnectKeyPressed(func(keyval, keycode uint, state gdk.ModifierType) bool {
		return cv.onKey(keyval, state)
	})
	cv.box.AddController(kc)

	// arrastar e soltar arquivos
	drop := gtk.NewDropTarget(gdk.GTypeFileList, gdk.ActionCopy)
	drop.ConnectDrop(func(v *coreglib.Value, x, y float64) bool {
		ps := filePaths(v)
		if len(ps) == 0 || cv.jid == "" {
			return false
		}
		cv.composer.attachFiles(ps, "")
		return true
	})
	cv.box.AddController(drop)
	cv.box.ConnectRealize(func() {
		if fc := cv.box.FrameClock(); fc != nil {
			gdk.BaseFrameClock(fc).ConnectLayout(cv.onFrameLayout)
		}
	})
	return cv
}

// later agenda fn na conversa atual; clear() cancela tudo que ainda não rodou.
func (cv *chatView) later(ms uint, fn func()) {
	var h coreglib.SourceHandle
	h = coreglib.TimeoutAdd(ms, func() {
		delete(cv.timers, h)
		fn()
	})
	cv.timers[h] = struct{}{}
}

func (cv *chatView) cancelTimers() {
	for h := range cv.timers {
		coreglib.SourceRemove(h)
	}
	clear(cv.timers)
	if cv.readT != 0 {
		coreglib.SourceRemove(cv.readT)
		cv.readT = 0
	}
	if cv.widthT != 0 {
		coreglib.SourceRemove(cv.widthT)
		cv.widthT = 0
	}
}

// installChatActions cria o menu "⋮" do cabeçalho com ações "chat.*".
func (cv *chatView) installChatActions() {
	a := cv.a
	grp := gio.NewSimpleActionGroup()
	add := func(name string, fn func()) {
		act := gio.NewSimpleAction(name, nil)
		act.ConnectActivate(func(*glib.Variant) { fn() })
		grp.AddAction(act)
	}
	add("info", func() { a.toggleInfo() })
	add("search", func() { cv.find.open() })
	add("starred", func() { a.showStarred(cv.jid) })
	add("unread", func() {
		jid := cv.jid
		a.run("marcar como não lida", func() error { return a.be.MarkUnread(jid) })
		a.closeChat()
	})
	add("mute", func() {
		if cv.chat == nil {
			return
		}
		jid, until := cv.jid, int64(-1)
		if isMuted(cv.chat) {
			until = 0
		}
		a.run("silenciar a conversa", func() error { return a.be.MuteChat(jid, until) })
	})
	add("close", func() { a.closeChat() })
	add("delete", func() {
		jid := cv.jid
		a.confirm(i18n.T("Apagar esta conversa?"), i18n.T("As mensagens serão removidas deste computador."), i18n.T("Apagar conversa"), func() {
			a.run("apagar a conversa", func() error { return a.be.DeleteChat(jid) })
		})
	})
	cv.box.InsertActionGroup("chat", grp)
	menu := gio.NewMenu()
	menu.Append(i18n.T("Dados da conversa"), "chat.info")
	menu.Append(i18n.T("Pesquisar mensagens"), "chat.search")
	menu.Append(i18n.T("Mensagens favoritas"), "chat.starred")
	menu.Append(i18n.T("Silenciar / reativar notificações"), "chat.mute")
	menu.Append(i18n.T("Marcar como não lida"), "chat.unread")
	menu.Append(i18n.T("Fechar conversa"), "chat.close")
	sec := gio.NewMenu()
	sec.Append(i18n.T("Apagar conversa"), "chat.delete")
	menu.AppendSection("", sec)
	cv.hMenu.SetMenuModel(menu)
}

func isMuted(c *model.Chat) bool {
	return c != nil && (c.MutedUntil == -1 || c.MutedUntil > time.Now().Unix())
}

// --- abrir / fechar -------------------------------------------------------

func (cv *chatView) open(c *model.Chat, at *model.Message) {
	if cv.jid != c.JID {
		cv.composer.saveDraft()
		cv.find.close()
		clear(cv.dl)
		clear(cv.trBusy)
		clear(cv.expanded)
		clear(cv.autoDL)
	}
	cv.clear()
	cv.jid = c.JID
	cv.chat = c
	cv.refreshHeader()
	cv.note.load(c.JID)
	cv.pins.load()
	cv.composer.reset(c.JID)
	if !c.IsGroup {
		jid := c.JID
		go cv.a.be.SubscribePresence(jid)
	} else if cv.a.info.cachedGroup(c.JID) == nil {
		cv.a.info.fetchGroup(c.JID)
	}
	cv.a.wantEphemeral(c.JID)
	if at != nil {
		cv.loadAround(*at)
	} else {
		cv.loadLatest(c.Unread)
	}
	cv.composer.focus()
	cv.a.autoTranscribe()
}

// clear destrói todos os widgets da conversa atual (texturas vão junto) e cancela timers.
func (cv *chatView) clear() {
	cv.stopAudio()
	cv.stopSound()
	cv.a.closePopup()
	cv.cancelTimers()
	for _, r := range cv.rows {
		cv.dropRow(r)
	}
	cv.rows = nil
	cv.byID = map[string]*msgRow{}
	cv.hasOlder, cv.hasNewer, cv.hasPend = false, false, false
	cv.loading, cv.queued, cv.settling, cv.staleGeom = false, false, false, false
	cv.anchor.id, cv.anchor.top = "", false
	cv.openAt = ""
	cv.fabCount = 0
	cv.fabBadge.da.SetVisible(false)
	cv.fab.SetVisible(false)
	cv.spinner.SetVisible(false)
	cv.histRow.SetVisible(false)
	cv.histSpin.Stop()
}

func (cv *chatView) close() {
	cv.composer.saveDraft()
	cv.find.close()
	cv.clear()
	cv.pins.drop()
	cv.jid = ""
	cv.chat = nil
	cv.note.load("")
	cv.typBox.SetVisible(false)
	clear(cv.dl)
	clear(cv.trBusy)
	clear(cv.expanded)
	clear(cv.autoDL)
	cv.composer.reset("")
}

func (cv *chatView) refreshHeader() {
	if cv.jid == "" {
		return
	}
	if c, _ := cv.a.st.Chat(cv.jid); c != nil {
		cv.chat = c
	}
	c := cv.chat
	cv.hAv.set(cv.a, c.JID, c.Name, c.AvatarPath)
	cv.a.wantAvatar(c.JID, c.AvatarPath)
	cv.hName.SetText(c.Name)
	if secs := cv.a.ephem[c.JID]; secs > 0 {
		cv.hEph.SetTooltipText(fmt.Sprintf(i18n.T("Mensagens temporárias: %s"), ephemName(secs)))
		cv.hEph.SetVisible(true)
	} else {
		cv.hEph.SetVisible(false)
	}
	sub := ""
	cv.hSub.RemoveCSSClass("typing")
	t, typing := cv.a.sidebar.typingIn(c.JID)
	if typing {
		sub = i18n.T("digitando…")
		if t.audio {
			sub = i18n.T("gravando áudio…")
		}
		if c.IsGroup {
			who := firstName(cv.a.senderName(t.sender, ""))
			sub = fmt.Sprintf(i18n.T("%s está digitando…"), who)
			if t.audio {
				sub = fmt.Sprintf(i18n.T("%s está gravando áudio…"), who)
			}
		}
		cv.hSub.AddCSSClass("typing")
	} else if c.IsGroup {
		sub = i18n.T("clique para ver os dados do grupo")
		if gi := cv.a.info.cachedGroup(c.JID); gi != nil {
			sub = participantsLine(cv.a, gi)
		}
	} else if p, ok := cv.a.presence[c.JID]; ok {
		if p.Online {
			sub = "online"
		} else {
			sub = lastSeenText(p.LastSeen)
		}
	}
	cv.hSub.SetText(sub)
	cv.hSub.SetVisible(sub != "")
	cv.setTypingBubble(typing, t)
}

// setTypingBubble mostra/esconde o balão animado no fim da conversa.
func (cv *chatView) setTypingBubble(on bool, t typingState) {
	// só faz sentido quando o fim da conversa está carregado
	on = on && !cv.hasNewer
	if on {
		name := ""
		if cv.chat != nil && cv.chat.IsGroup {
			name = cv.a.senderName(t.sender, "")
		}
		cv.typName.SetText(name)
		cv.typName.SetVisible(name != "")
		if cv.typClass != "" {
			cv.typName.RemoveCSSClass(cv.typClass)
			cv.typClass = ""
		}
		if name != "" {
			cv.typClass = senderClass(t.sender)
			cv.typName.AddCSSClass(cv.typClass)
		}
	}
	if cv.typBox.Visible() == on {
		return
	}
	cv.typBox.SetVisible(on)
	if on && cv.stick {
		cv.stickToBottom()
	}
}

// --- carregamento ----------------------------------------------------------

func (cv *chatView) loadLatest(unread int) {
	// primeira não lida (só as que contam no contador); fora da última página, abre em volta dela
	var first *model.Message
	if unread > 0 {
		first, _ = cv.a.st.FirstUnread(cv.jid, unread)
	}
	ms, err := cv.a.st.MessagesBefore(cv.jid, nil, pageSize)
	if err != nil {
		cv.a.showError("ler as mensagens", err)
		return
	}
	sepAt := -1
	if first != nil {
		for i := range ms {
			if ms[i].ID == first.ID {
				sepAt = i
			}
		}
		if sepAt < 0 {
			cv.loadUnread(*first, unread)
			return
		}
	}
	cv.statLoads++
	cv.hasOlder = len(ms) == pageSize
	cv.hasNewer = false
	cv.stick = true
	cv.settle()
	for i := range ms {
		r := &msgRow{m: ms[i]}
		if i == sepAt {
			r.unreadSep = unread
		}
		cv.appendRow(r)
	}
	cv.regroup(nil)
	cv.updateHistBar()
	if sepAt >= 0 {
		cv.openAtUnread(ms[sepAt].ID, unread)
		return
	}
	cv.stickToBottom()
}

// unreadContext: quanto do que já foi lido fica visível acima do separador de não lidas.
func unreadContext(page float64) float64 {
	return max(48, min(page*0.15, 120))
}

// loadUnread abre com a primeira não lida fora da última página: um pouco de contexto
// acima e uma página abaixo; o resto vem ao rolar (loadOlder/loadNewer).
func (cv *chatView) loadUnread(first model.Message, unread int) {
	cur := model.Cursor{TS: first.TS, Seq: first.Seq}
	before, _ := cv.a.st.MessagesBefore(cv.jid, &cur, pageSize/5)
	after, _ := cv.a.st.MessagesAfter(cv.jid, cur, pageSize)
	cv.statLoads++
	cv.hasOlder = len(before) == pageSize/5
	cv.hasNewer = len(after) == pageSize
	cv.settle()
	for i := range before {
		cv.appendRow(&msgRow{m: before[i]})
	}
	cv.appendRow(&msgRow{m: first, unreadSep: unread})
	for i := range after {
		cv.appendRow(&msgRow{m: after[i]})
	}
	cv.regroup(nil)
	cv.updateHistBar()
	cv.openAtUnread(first.ID, unread)
}

// openAtUnread posiciona o separador de não lidas perto do topo, sem destaque. Enquanto a
// abertura assenta (settle), cada mudança de layout reaplica a posição pela âncora; se
// tudo o que vem depois cabe na tela, o limite do adjustment deixa no fim.
func (cv *chatView) openAtUnread(id string, unread int) {
	cv.stick = false
	cv.openAt = id
	cv.anchor.id, cv.anchor.top = id, true
	cv.fabCount = unread // não lidas abaixo; some ao chegar ao fim (updateFab)
	cv.queueAnchorFix()
}

// settle mantém a rolagem no fim durante a primeira montagem (alturas ainda mudando).
func (cv *chatView) settle() {
	cv.settling = true
	cv.later(450, func() {
		cv.settling = false
		cv.openAt = ""
		cv.onScroll()
	})
}

func (cv *chatView) loadAround(m model.Message) {
	cur := model.Cursor{TS: m.TS, Seq: m.Seq}
	before, _ := cv.a.st.MessagesBefore(cv.jid, &cur, pageSize/2)
	after, _ := cv.a.st.MessagesAfter(cv.jid, cur, pageSize/2)
	cv.clear()
	cv.statLoads++
	cv.hasOlder = len(before) == pageSize/2
	cv.hasNewer = len(after) == pageSize/2
	cv.stick = false
	cv.settling = false
	all := append(append(before, m), after...)
	for i := range all {
		cv.appendRow(&msgRow{m: all[i]})
	}
	cv.regroup(nil)
	cv.updateHistBar()
	cv.updateFab()
	cv.refreshTyping()
	id := m.ID
	cv.loading = true
	cv.later(80, func() {
		cv.loading = false
		cv.revealRow(id)
	})
}

// revealRow rola até a mensagem e a destaca por um instante.
func (cv *chatView) revealRow(id string) {
	r := cv.byID[id]
	if r == nil {
		return
	}
	// mensagem dentro de um álbum: posiciona e destaca o álbum
	if h := r.albumHead; h != nil && !h.dead {
		r = h
	}
	if b, ok := r.row.ComputeBounds(cv.col); ok {
		y := float64(b.Y()) - cv.vadj.PageSize()/3
		cv.stick = false
		cv.vadj.SetValue(max(0, y))
	}
	if r.bubble != nil {
		r.bubble.AddCSSClass("flash")
		cv.later(1600, func() {
			if !r.dead && r.bubble != nil {
				r.bubble.RemoveCSSClass("flash")
			}
		})
	}
}

// scrollToMessage posiciona na mensagem; se ela não está carregada, relê em volta dela.
func (cv *chatView) scrollToMessage(id string) {
	if cv.byID[id] != nil {
		cv.revealRow(id)
		return
	}
	m, err := cv.a.st.Message(cv.jid, id)
	if err != nil || m == nil {
		cv.a.toast.show(i18n.T("A mensagem original não está neste computador"))
		return
	}
	cv.loadAround(*m)
}

func (cv *chatView) prevOf(i int) *model.Message {
	if i > 0 && i-1 < len(cv.rows) {
		return &cv.rows[i-1].m
	}
	return nil
}

func (cv *chatView) newListRow(r *msgRow, prev *model.Message) {
	r.row = gtk.NewListBoxRow()
	r.row.SetActivatable(false)
	r.row.SetSelectable(false)
	r.row.SetFocusable(false)
	r.row.SetChild(cv.buildContent(r, prev))
}

func (cv *chatView) appendRow(r *msgRow) {
	cv.newListRow(r, cv.prevOf(len(cv.rows)))
	cv.list.Append(r.row)
	cv.rows = append(cv.rows, r)
	cv.byID[r.m.ID] = r
}

// rebuild refaz o conteúdo da linha i (ex.: mudou a mensagem anterior ou a própria).
// Se a linha é membro oculto de um álbum, refaz a líder, que é quem a desenha.
func (cv *chatView) rebuild(i int) {
	if i < 0 || i >= len(cv.rows) {
		return
	}
	if h := cv.rows[i].albumHead; h != nil && !h.dead {
		for j := i - 1; j >= 0; j-- {
			if cv.rows[j] == h {
				i = j
				break
			}
		}
	}
	cv.rebuildRow(i)
}

// rebuildRow refaz a própria linha i, conforme o papel dela no álbum.
func (cv *chatView) rebuildRow(i int) {
	r := cv.rows[i]
	r.voice = nil
	old := r.row.Child()
	r.row.SetChild(cv.buildContent(r, cv.prevOf(i)))
	r.row.SetVisible(r.albumHead == nil)
	if old != nil {
		cv.a.releaseLater(old)
	}
}

// rebuildAll refaz todas as linhas visíveis (largura, tema).
func (cv *chatView) rebuildAll() {
	for i, r := range cv.rows {
		if r.albumHead == nil {
			cv.rebuildRow(i)
		}
	}
}

// rebuildID refaz a linha da mensagem id, se estiver carregada.
func (cv *chatView) rebuildID(id string) {
	if i := cv.indexOf(id); i >= 0 {
		cv.rebuild(i)
	}
}

func (cv *chatView) listWidth() int {
	w := cv.list.Width()
	if w <= 0 {
		w = 700
	}
	return w
}

func measureH(w gtk.Widgetter, width int) float64 {
	_, nat, _, _ := gtk.BaseWidget(w).Measure(gtk.OrientationVertical, width)
	return float64(nat)
}

// effValue é a posição que vale para decidir cargas: a pendente, se houver.
func (cv *chatView) effValue() float64 {
	if cv.hasPend {
		return cv.pending
	}
	return cv.vadj.Value()
}

// captureAnchor guarda a primeira linha visível e sua distância ao topo da área.
// Só funciona se já houve layout; sem layout, mantém a âncora anterior (se viva).
func (cv *chatView) captureAnchor() {
	if cv.anchor.id != "" && cv.byID[cv.anchor.id] != nil {
		return
	}
	cv.anchor.id = ""
	v := cv.vadj.Value()
	for _, r := range cv.rows {
		if r.albumHead != nil {
			continue // membro oculto de álbum
		}
		b, ok := r.row.ComputeBounds(cv.col)
		if !ok || b.Height() <= 0 {
			continue
		}
		if bottom := float64(b.Y() + b.Height()); bottom > v {
			// referência na borda de baixo: separadores de data que somem no topo da
			// linha (ela ganhou uma anterior) não deslocam o balão
			cv.anchor.id, cv.anchor.top = r.m.ID, false
			cv.anchor.off = bottom - v
			return
		}
	}
}

// setPending registra a posição a aplicar no próximo layout; se ele não vier
// (janela sem frames), aplica assim mesmo para nada ficar esperando.
func (cv *chatView) setPending(v float64) {
	dbg("posição pendente %.0f (valor %.0f, upper %.0f)", v, cv.vadj.Value(), cv.vadj.Upper())
	cv.pending = max(0, v)
	cv.hasPend = true
	cv.pendGen++
	gen := cv.pendGen
	cv.later(staleMS, func() {
		if cv.hasPend && gen == cv.pendGen {
			dbg("sem layout em %d ms: aplica %.0f", staleMS, cv.pending)
			cv.statStale++
			cv.hasPend = false
			// geometria velha: o valor aplicado não reflete o conteúdo e não pode disparar cargas
			cv.staleGeom = true
			cv.vadj.SetValue(cv.pending)
		}
	})
}

// loadOlder lê a página anterior e insere no topo mantendo a posição visual.
func (cv *chatView) loadOlder() {
	cv.queued = false
	if cv.loading || !cv.hasOlder || len(cv.rows) == 0 {
		return
	}
	cv.loading = true
	first := cv.rows[0].m
	ms, err := cv.a.st.MessagesBefore(cv.jid, &model.Cursor{TS: first.TS, Seq: first.Seq}, pageSize)
	if err != nil {
		cv.loading = false
		cv.a.showError("ler mensagens antigas", err)
		return
	}
	cv.statLoads++
	cv.hasOlder = len(ms) == pageSize
	if len(ms) == 0 {
		// fim do histórico local: a pílula aparece no topo sem deslocar a leitura
		base := cv.effValue()
		cv.captureAnchor()
		if d := cv.updateHistBar(); d != 0 {
			cv.setPending(base + d)
		}
		cv.loading = false
		return
	}
	base := cv.effValue()
	cv.captureAnchor()
	width := cv.listWidth()
	oldFirstH := measureH(cv.rows[0].row, width)
	added := 0.0
	newRows := make([]*msgRow, len(ms))
	for i := range ms {
		r := &msgRow{m: ms[i]}
		var prev *model.Message
		if i > 0 {
			prev = &ms[i-1]
		}
		cv.newListRow(r, prev)
		cv.list.Insert(r.row, i)
		added += measureH(r.row, width)
		newRows[i] = r
		cv.byID[r.m.ID] = r
	}
	cv.rows = append(newRows, cv.rows...)
	// a antiga primeira linha agora tem anterior: refaz (separador de data/agrupamento)
	cv.rebuild(len(ms))
	added += measureH(cv.rows[len(ms)].row, width) - oldFirstH
	// a página nova pode completar um álbum cortado no limite da anterior
	added += cv.regroup(func(r *msgRow) float64 { return measureH(r.row, width) })
	// pílula do celular acima das linhas: aparece (fim do histórico local) ou some
	added += cv.updateHistBar()
	// teto de linhas: descarta do fim (as mais novas) e marca que há mais novas no banco
	if n := len(cv.rows) - maxRows; n > 0 {
		cv.a.closePopup()
		for _, r := range cv.rows[len(cv.rows)-n:] {
			cv.dropRow(r)
		}
		cv.rows = cv.rows[:len(cv.rows)-n]
		cv.hasNewer = true
		cv.stick = false
		cv.typBox.SetVisible(false)
		cv.statTrims++
		cv.a.scheduleFreeMemory()
		cv.regroup(nil) // álbum cortado no fim (abaixo da leitura: não desloca)
	}
	cv.setPending(base + added)
	cv.finishLoad()
}

// loadNewer lê a página seguinte (depois de ter descartado as mais novas).
func (cv *chatView) loadNewer() {
	cv.queued = false
	if cv.loading || !cv.hasNewer || len(cv.rows) == 0 {
		return
	}
	cv.loading = true
	last := cv.rows[len(cv.rows)-1].m
	ms, err := cv.a.st.MessagesAfter(cv.jid, model.Cursor{TS: last.TS, Seq: last.Seq}, pageSize)
	if err != nil {
		cv.loading = false
		cv.a.showError("ler mensagens", err)
		return
	}
	cv.statLoads++
	cv.hasNewer = len(ms) == pageSize
	base := cv.effValue()
	cv.captureAnchor()
	for i := range ms {
		cv.appendRow(&msgRow{m: ms[i]})
	}
	cv.regroup(nil) // álbum completado pela página nova (no fim: não desloca a leitura)
	removed := 0.0
	if n := len(cv.rows) - maxRows; n > 0 {
		cv.a.closePopup()
		width := cv.listWidth()
		for _, r := range cv.rows[:n] {
			removed += measureH(r.row, width)
			cv.dropRow(r)
		}
		cv.rows = cv.rows[n:]
		cv.hasOlder = true
		cv.statTrims++
		cv.a.scheduleFreeMemory()
		oldH := measureH(cv.rows[0].row, width)
		cv.rebuild(0)
		removed -= measureH(cv.rows[0].row, width) - oldH
		// álbum cortado no topo: os membros que restaram viram álbum menor ou avulsas
		removed -= cv.regroup(func(r *msgRow) float64 { return measureH(r.row, width) })
		removed -= cv.updateHistBar() // a pílula do topo some (há mais antigas no banco)
	}
	cv.setPending(base - removed)
	cv.finishLoad()
	cv.updateFab()
	cv.refreshTyping()
}

func (cv *chatView) dropRow(r *msgRow) {
	cv.list.Remove(r.row)
	if cv.byID[r.m.ID] == r {
		delete(cv.byID, r.m.ID)
	}
	r.dead = true
	r.voice, r.tk, r.bubble, r.sound = nil, nil, nil, nil
	r.album, r.cells, r.cellOpen = nil, nil, nil
	cv.a.releaseLater(r.row)
	r.row = nil
}

func (cv *chatView) finishLoad() {
	// libera novas cargas logo depois; se a posição ainda pede mais, continua
	cv.later(60, func() {
		cv.loading = false
		cv.spinner.SetVisible(false)
		cv.spinner.Stop()
		cv.maybeLoad()
	})
}

// charWidth é a largura em pixels que o Pango atribui a um "caractere" em max-width-chars
// (o maior entre a largura média de letra e a de dígito da fonte da interface).
func (cv *chatView) charWidth() float64 {
	m := cv.scroll.PangoContext().Metrics(nil, nil)
	if w := max(m.ApproximateCharWidth(), m.ApproximateDigitWidth()); w > 0 {
		return float64(w) / pango.SCALE
	}
	return 8
}

// larguras da área de mensagens (px) em que o modo estreito liga e desliga
const (
	narrowAreaEnter = 500
	narrowAreaExit  = 600
)

// onWidthChanged ajusta a largura máxima dos balões (~65% da área) quando a janela muda.
func (cv *chatView) onWidthChanged() {
	w := cv.scroll.HAdjustment().PageSize()
	if w <= 0 {
		return
	}
	// área estreita: margens menores (senão a largura mínima trava a janela). O próprio modo
	// estreito alarga a área (a lista e o trilho encolhem): só sai dele com folga maior que
	// esse ganho, senão os dois modos se alternam sem parar.
	if cv.narrowArea {
		cv.narrowArea = w < narrowAreaExit
	} else {
		cv.narrowArea = w < narrowAreaEnter
	}
	cv.a.updateNarrow()
	mc := min(max(int(w*0.65/cv.charWidth()), 20), 90)
	if mc == cv.maxChars || (mc > cv.maxChars-3 && mc < cv.maxChars+3) {
		return
	}
	cv.maxChars = mc
	if cv.widthT != 0 {
		coreglib.SourceRemove(cv.widthT)
	}
	cv.widthT = coreglib.TimeoutAdd(200, func() {
		cv.widthT = 0
		cv.rebuildAll()
	})
}

// onAdjChanged roda quando o layout muda o tamanho do conteúdo.
func (cv *chatView) onAdjChanged() {
	cv.staleGeom = false
	dbg("layout: upper %.0f página %.0f valor %.0f pendente=%v fim=%v âncora=%q", cv.vadj.Upper(), cv.vadj.PageSize(), cv.vadj.Value(), cv.hasPend, cv.stick, cv.anchor.id)
	if cv.hasPend {
		cv.hasPend = false
		cv.setValueInLayout(cv.pending)
		cv.queueAnchorFix()
		return
	}
	if cv.openAt != "" && cv.settling && cv.byID[cv.openAt] != nil {
		cv.anchor.id, cv.anchor.top = cv.openAt, true // alturas ainda mudando: separador no lugar
	}
	if cv.anchor.id != "" {
		cv.queueAnchorFix()
		return
	}
	if cv.stick || cv.settling {
		cv.setValueInLayout(cv.vadj.Upper() - cv.vadj.PageSize())
	}
}

// setValueInLayout muda a posição a partir do sinal "changed", que roda dentro da
// alocação do viewport: ali o novo valor não move o conteúdo (o viewport já se
// posicionou e ignora o pedido de realocação). O valor é aplicado no sinal "layout"
// do relógio de quadros, fora da alocação; o GTK refaz o layout antes de pintar.
func (cv *chatView) setValueInLayout(v float64) {
	// limita ao intervalo válido: um valor acima do máximo (conversa curta que ganhou
	// histórico) faria a reaplicação em onFrameLayout não mudar nada, e o conteúdo
	// ficaria desenhado no topo com a barra no fim
	v = max(cv.vadj.Lower(), min(v, cv.vadj.Upper()-cv.vadj.PageSize()))
	cv.vadj.SetValue(v) // já vale para as contas (onScroll, cargas)
	cv.want, cv.hasWant = v, true
	if fc := cv.box.FrameClock(); fc != nil {
		gdk.BaseFrameClock(fc).RequestPhase(gdk.FrameClockPhaseLayout)
	}
}

// queueAnchorFix pede a correção pela linha-âncora logo depois do layout: no próprio
// quadro (sinal "layout" do relógio de quadros, depois do GTK alocar) e, por garantia,
// num idle.
func (cv *chatView) queueAnchorFix() {
	cv.fixWanted = true
	if cv.fixQueued {
		return
	}
	cv.fixQueued = true
	jid := cv.jid
	coreglib.IdleAdd(func() {
		cv.fixQueued = false
		if cv.jid == jid {
			cv.anchorFix()
		}
	})
}

// onFrameLayout roda na fase de layout de cada quadro, fora da alocação do viewport.
func (cv *chatView) onFrameLayout() {
	if cv.hasWant {
		cv.hasWant = false
		// reaplica: força o viewport a reposicionar o conteúdo
		v := cv.want
		// (v-1: no fim, v+1 seria limitado ao máximo e nada mudaria)
		cv.vadj.SetValue(v - 1)
		cv.vadj.SetValue(v)
	}
	if cv.fixWanted {
		cv.anchorFix()
	}
}

func (cv *chatView) anchorFix() {
	cv.fixWanted = false
	if cv.anchor.id == "" || cv.hasPend {
		return
	}
	r := cv.byID[cv.anchor.id]
	top := cv.anchor.top
	cv.anchor.id, cv.anchor.top = "", false
	if r != nil && r.albumHead != nil && !r.albumHead.dead {
		// a âncora virou membro de um álbum (a página nova trouxe o começo dele): o
		// fim do álbum fica onde estava o fim da linha
		r = r.albumHead
	}
	if r == nil || r.row == nil {
		return
	}
	b, ok := r.row.ComputeBounds(cv.col)
	if !ok || b.Height() <= 0 {
		return
	}
	want := float64(b.Y()+b.Height()) - cv.anchor.off
	if top {
		want = float64(b.Y()) - unreadContext(cv.vadj.PageSize())
	}
	d := want - cv.vadj.Value()
	dbg("correção pela âncora: valor %.0f -> %.0f", cv.vadj.Value(), want)
	cv.lastFix = d
	if d > 1 || d < -1 {
		cv.statFixes++
		cv.setValueInLayout(want)
	}
}

func (cv *chatView) onScroll() {
	if cv.jid == "" || cv.hasPend {
		return
	}
	v, up, page := cv.vadj.Value(), cv.vadj.Upper(), cv.vadj.PageSize()
	if !cv.settling && page > 0 {
		cv.stick = v+page >= up-40 && !cv.hasNewer
	}
	cv.updateFab()
	cv.maybeLoad()
}

// maybeLoad lê mais mensagens se a posição está perto de uma borda com mais conteúdo.
func (cv *chatView) maybeLoad() {
	if cv.jid == "" || cv.loading || cv.queued || cv.settling || cv.hasPend || cv.staleGeom {
		return
	}
	v, up, page := cv.vadj.Value(), cv.vadj.Upper(), cv.vadj.PageSize()
	if page <= 0 {
		return // área ainda sem geometria
	}
	switch {
	case v < loadMargin && cv.hasOlder:
		cv.queued = true
		cv.spinner.SetVisible(true)
		cv.spinner.Start()
		coreglib.IdleAdd(func() {
			if cv.queued {
				cv.loadOlder()
			}
		})
	case v+page > up-loadMargin && cv.hasNewer:
		cv.queued = true
		coreglib.IdleAdd(func() {
			if cv.queued {
				cv.loadNewer()
			}
		})
	}
}

// queueMaybeLoad confere a posição depois que a roda do mouse foi tratada.
func (cv *chatView) queueMaybeLoad() {
	coreglib.IdleAdd(cv.maybeLoad)
}

func (cv *chatView) onKey(keyval uint, state gdk.ModifierType) bool {
	if cv.jid == "" {
		return false
	}
	page := cv.vadj.PageSize() * 0.85
	ctrl := state&gdk.ControlMask != 0
	switch keyval {
	case gdk.KEY_c, gdk.KEY_C:
		if ctrl && state&(gdk.ShiftMask|gdk.AltMask) == 0 {
			return cv.copySelection()
		}
	case gdk.KEY_Page_Up, gdk.KEY_KP_Page_Up:
		cv.scrollBy(-page)
		return true
	case gdk.KEY_Page_Down, gdk.KEY_KP_Page_Down:
		cv.scrollBy(page)
		return true
	case gdk.KEY_Home, gdk.KEY_KP_Home:
		if ctrl {
			cv.stick = false
			cv.vadj.SetValue(0)
			cv.maybeLoad()
			return true
		}
	case gdk.KEY_End, gdk.KEY_KP_End:
		if ctrl {
			cv.scrollToBottom()
			return true
		}
	}
	return false
}

func (cv *chatView) scrollBy(d float64) {
	if d < 0 {
		cv.stick = false
	}
	cv.vadj.SetValue(cv.vadj.Value() + d)
	cv.maybeLoad()
}

// fabDistance: a menos disto do fim (px) o botão de descer não aparece.
const fabDistance = 250

func (cv *chatView) updateFab() {
	v, up, page := cv.vadj.Value(), cv.vadj.Upper(), cv.vadj.PageSize()
	show := cv.hasNewer || (page > 0 && v+page < up-fabDistance)
	cv.fab.SetVisible(show)
	if !show && !cv.settling { // na abertura a geometria ainda não vale
		cv.fabCount = 0
	}
	cv.fabBadge.da.SetVisible(show && cv.fabCount > 0)
	if cv.fabCount > 0 {
		cv.fabBadge.setText(itoa(cv.fabCount))
	}
}

// stickToBottom rola até o fim agora e de novo quando o layout terminar.
func (cv *chatView) stickToBottom() {
	cv.stick = true
	cv.vadj.SetValue(cv.vadj.Upper() - cv.vadj.PageSize())
}

func (cv *chatView) scrollToBottom() {
	cv.fabCount = 0
	if cv.hasNewer {
		cv.clear()
		cv.loadLatest(0)
		cv.refreshTyping()
		return
	}
	cv.stickToBottom()
	cv.updateFab()
}

func (cv *chatView) refreshTyping() {
	if cv.jid == "" {
		return
	}
	t, ok := cv.a.sidebar.typingIn(cv.jid)
	cv.setTypingBubble(ok, t)
}

// --- eventos ---------------------------------------------------------------

func (cv *chatView) messageNew(id string) {
	if cv.byID[id] != nil {
		cv.messageChanged(id, false)
		return
	}
	m, err := cv.a.st.Message(cv.jid, id)
	if err != nil || m == nil {
		return
	}
	if cv.hasNewer {
		if !m.FromMe {
			cv.fabCount++
			cv.updateFab()
		} else {
			cv.scrollToBottom()
		}
		return
	}
	// mensagens antigas (histórico) que chegam fora de ordem não entram no meio da janela
	if n := len(cv.rows); n > 0 && (m.TS < cv.rows[n-1].m.TS) {
		return
	}
	if m.FromMe {
		cv.stick = true
	} else if !cv.stick {
		cv.fabCount++
	}
	// quem mandou mensagem parou de digitar
	if !m.FromMe {
		cv.a.sidebar.setTyping(cv.jid, m.SenderJID, false, false)
	}
	cv.appendRow(&msgRow{m: *m})
	cv.regroup(nil) // a mensagem nova pode criar ou estender um álbum
	if len(cv.rows) == 1 {
		cv.updateHistBar() // primeira mensagem de uma conversa vazia: já serve de referência
	}
	if n := len(cv.rows) - maxRows; n > 0 {
		if !cv.stick {
			cv.captureAnchor()
		}
		removed := 0.0
		width := cv.listWidth()
		for _, r := range cv.rows[:n] {
			removed += measureH(r.row, width)
			cv.dropRow(r)
		}
		cv.rows = cv.rows[n:]
		cv.hasOlder = true
		cv.rebuild(0)
		removed -= cv.regroup(func(r *msgRow) float64 { return measureH(r.row, width) })
		removed -= cv.updateHistBar()
		if !cv.stick {
			cv.setPending(cv.effValue() - removed)
		}
	}
	if cv.stick {
		cv.stickToBottom()
	}
	cv.updateFab()
	if !m.FromMe && cv.a.isActive() {
		cv.scheduleRead()
	}
}

func (cv *chatView) scheduleRead() {
	if cv.readT != 0 {
		return
	}
	jid := cv.jid
	cv.readT = coreglib.TimeoutAdd(800, func() {
		cv.readT = 0
		if cv.jid == jid {
			cv.a.runQuiet(func() error { return cv.a.be.MarkRead(jid) })
		}
	})
}

func (cv *chatView) indexOf(id string) int {
	for i, r := range cv.rows {
		if r.m.ID == id {
			return i
		}
	}
	return -1
}

func (cv *chatView) messageChanged(id string, deleted bool) {
	cv.pins.messageChanged(id)
	i := cv.indexOf(id)
	if i < 0 {
		return
	}
	if deleted {
		cv.a.closePopup()
		cv.dropRow(cv.rows[i])
		cv.rows = append(cv.rows[:i], cv.rows[i+1:]...)
		cv.regroup(nil) // saiu do meio de um álbum: refaz o grupo
		cv.rebuild(i)
		return
	}
	m, err := cv.a.st.Message(cv.jid, id)
	if err != nil || m == nil {
		return
	}
	r := cv.rows[i]
	// só mudou o status: atualiza os tiques sem refazer o balão
	old := r.m
	old.Status = m.Status
	if reflect.DeepEqual(&old, m) {
		r.m.Status = m.Status
		if r.tk != nil {
			r.tk.set(m.Status)
		}
		return
	}
	if m.MediaPath != r.m.MediaPath && fileExists(m.MediaPath) {
		delete(cv.dl, id)
	}
	r.m = *m
	cv.regroup(nil) // apagada/editada/legenda nova pode quebrar ou formar um álbum
	cv.rebuild(i)
	// citações desta mensagem nas próximas linhas
	for j := i + 1; j < len(cv.rows) && j <= i+40; j++ {
		if cv.rows[j].m.QuotedID == id {
			cv.rebuild(j)
		}
	}
}

func (cv *chatView) themeChanged() {
	cv.rebuildAll()
}

func itoa(n int) string {
	if n > 999 {
		return "999+"
	}
	return strconv.Itoa(n)
}

var debugScroll = os.Getenv("WM_DEBUG_SCROLL") != ""
var dbgT0 = time.Now()

func dbg(f string, args ...any) {
	if debugScroll {
		fmt.Printf("%7.3f "+f+"\n", append([]any{time.Since(dbgT0).Seconds()}, args...)...)
	}
}
