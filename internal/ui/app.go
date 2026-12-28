// Package ui é a interface GTK4 do Whats-Go. Só conhece model.Store e model.Backend.
package ui

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"runtime/debug"
	"sync"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

// Media toca e grava áudio (implementação real por subprocesso em internal/media).
type Media interface {
	// Play toca path a partir de offset segundos, na velocidade speed. done é chamado
	// quando o áudio termina sozinho (não quando stop é chamado).
	Play(path string, offset, speed float64, done func()) (stop func(), err error)
	// StartRecording começa a gravar do microfone. A função devolvida encerra a gravação:
	// cancel=true descarta; senão devolve o arquivo gravado.
	StartRecording() (stop func(cancel bool) (string, error), err error)
}

// Options configura a interface.
type Options struct {
	Store   model.Store
	Backend model.Backend
	Media   Media            // pode ser nil (sem áudio)
	Tools   model.MediaTools // pode ser nil (sem conversões)
	// Updater consulta e instala versões novas (update.go); nil esconde o recurso.
	Updater model.Updater
	// OnActive é chamado quando a janela ganha ou perde o foco (presença online). Pode ser nil.
	OnActive func(active bool)

	Screenshot string        // grava PNG da janela neste caminho e sai
	ShotDelay  time.Duration // espera antes da captura (padrão 1,5 s)
	OpenChat   string        // JID para abrir ao iniciar
	Theme      string        // "", "dark" ou "light"
	Bubble     string        // cor do balão enviado: "" (usa a configuração) ou "blue"
	SelfTest   bool          // percorre conversas, rola, envia e mede RSS
	SelfTestUI bool          // autoteste funcional: exercita cada ação e confere store/widgets
	Stress     time.Duration // teste de regressão de memória com eventos e navegação (stress.go)
	NonUnique  bool          // não registra instância única (capturas/testes)
	Width      int
	Height     int
	Version    string // versão exibida em Configurações → Sobre
	// corretor ortográfico: pastas dos índices (internal/spell) e arquivo do dicionário pessoal
	SpellDirs     []string
	SpellPersonal string

	// Ajustes de captura: estados extras da interface antes do PNG.
	ShotSearch   string // texto na busca da barra lateral
	ShotInfo     bool   // abre o painel de informações
	ShotScrollUp int    // quantas páginas rolar para cima antes da captura
	ShotMenu     bool   // abre o menu de contexto da última mensagem
	ShotArchived bool   // mostra as arquivadas
	ShotDialog   string // forward, newchat, starred, attach, reply, record, emoji, stickers, tasks…
}

// App guarda o estado global da interface.
type App struct {
	lidWait map[string][]string // grupo → mensagens à espera do dono de uma marcação (nil = já consultado)
	o       Options
	st      model.Store
	be      model.Backend
	app     *gtk.Application
	win     *gtk.ApplicationWindow

	root      *gtk.Overlay
	mainStack *gtk.Stack // loading | qr | main
	chatStack *gtk.Stack // empty | chat | task (detalhe da tarefa, taskdetail.go)
	empty     *emptyView // página "empty" (também o aviso do painel de tarefas)
	toast     *toast

	sidebar *sidebar
	rail    *rail
	left    *gtk.Stack // coluna esquerda: lista de conversas ("chats") e painéis empilhados
	panels  []*sidePanel
	chat    *chatView
	pair    *pairView
	info    *infoPanel
	anim    *animator // figurinhas animadas (anim.go)
	// figurinhas Lottie cuja conversão já foi tentada nesta sessão (anim.go)
	lottieTried map[string]error // Lottie já tentadas nesta sessão (valor: falha; nil = em curso ou ok)
	theme       *theme
	avatars     *avatarCache

	conn      model.ConnState
	curPop    *gtk.Popover
	presence  map[string]model.EvPresence // só das conversas abertas recentemente (limitado)
	freeTimer coreglib.SourceHandle
	sweeping  bool
	trash     []gtk.Widgetter
	ctx       context.Context
	cancel    context.CancelFunc
	exitCode  int
	shotDone  bool

	bg             sync.WaitGroup // goroutines de a.run em andamento
	lastError      string         // último erro mostrado (autoteste)
	activeOverride *bool          // autoteste: força "janela em foco"
	tmp            string
	tmpOnce        sync.Once
	tempFiles      map[string]bool // arquivos temporários ainda não enviados (colados)
	dlg            dialogs         // últimos diálogos abertos (autoteste)
	closeHooks     map[uintptr]func()
	frames         int64 // quadros pintados (diagnóstico de "sem frames")
	lastBound      int   // linhas da lista ligadas (autoteste)
	dlSem          chan struct{}
	paned          *gtk.Paned
	panelSeq       int
	quietErrors    int // erros de ações automáticas (não mostrados)
	// notifier envia a notificação nativa; substituível no autoteste.
	notifier func(id, title, body, chatJID string)

	// recursos extras (rodada 3)
	settings   map[string]string // cache de Store.Setting
	beeper     func()            // som da notificação (substituível no autoteste)
	ephem      map[string]int    // temporizador conhecido por conversa (segundos)
	ephemAsked map[string]bool
	groupFlags map[string][2]bool // announce/locked definidos nesta sessão
	trQueue    []trJob            // transcrição automática (uma por vez)
	trRunning  bool
	statusT    coreglib.SourceHandle
	upd        *updates // atualização pelo app (update.go); nil sem Options.Updater
}

var registered *gtk.Application

// Register registra a aplicação no barramento (instância única). Devolve remote=true se
// já existe uma instância rodando: nesse caso ela foi ativada (janela trazida para frente)
// e o chamador deve sair sem abrir store nem backend.
func Register(nonUnique bool) (remote bool, err error) {
	flags := gio.ApplicationFlagsNone
	if nonUnique {
		flags = gio.ApplicationNonUnique
	}
	app := gtk.NewApplication(model.AppID, flags)
	if err := app.Register(context.Background()); err != nil {
		return false, err
	}
	if app.IsRemote() {
		app.Activate()
		return true, nil
	}
	registered = app
	return false, nil
}

// Run abre a janela e roda o laço principal. Devolve o código de saída.
func Run(o Options) int {
	if o.ShotDelay == 0 {
		o.ShotDelay = 1500 * time.Millisecond
	}
	if o.Width == 0 {
		o.Width, o.Height = 1200, 780
	}
	a := &App{o: o, st: o.Store, be: o.Backend, presence: map[string]model.EvPresence{}, tempFiles: map[string]bool{}, dlSem: make(chan struct{}, 2),
		ephem: map[string]int{}, ephemAsked: map[string]bool{}, groupFlags: map[string][2]bool{}}
	a.ctx, a.cancel = context.WithCancel(context.Background())
	a.app = registered
	if a.app == nil {
		if _, err := Register(o.NonUnique || o.Screenshot != "" || o.SelfTest || o.SelfTestUI || o.Stress > 0); err != nil {
			fmt.Fprintln(os.Stderr, "ui: registro:", err)
		}
		a.app = registered
		if a.app == nil {
			return 0 // outra instância foi ativada
		}
	}
	a.app.ConnectActivate(a.activate)
	code := a.app.Run(nil)
	if a.exitCode != 0 {
		return a.exitCode
	}
	return code
}

func (a *App) activate() {
	if a.win != nil {
		a.win.Present()
		return
	}
	forced := a.o.Theme
	if forced == "" {
		forced = a.setting(model.SetTheme, "")
	}
	bubble := a.o.Bubble
	if bubble == "" {
		bubble = a.setting(model.SetBubbleColor, "")
	}
	registerIcons() // antes do tema: o CSS usa o papel de parede do recurso embutido
	a.theme = newTheme(a, forced, bubble)
	a.avatars = newAvatarCache(64)
	a.notifier = a.sendNotification
	a.buildWindow()
	a.setUpdater(a.o.Updater)
	a.theme.mark()
	a.installActions()

	a.be.Subscribe(func(ev model.Event) {
		coreglib.IdleAdd(func() { a.handleEvent(ev) })
	})
	if err := a.be.Start(a.ctx); err != nil {
		a.showError("conectar", err)
	}
	a.sidebar.reload()
	a.win.Present()
	a.upd.start()

	if a.o.OpenChat != "" {
		jid := a.o.OpenChat
		coreglib.TimeoutAdd(300, func() { a.openChat(jid, nil) })
	}
	a.prepareShot()
	if a.o.Screenshot != "" {
		a.scheduleScreenshot()
	}
	if a.o.SelfTest {
		a.startSelfTest()
	}
	if a.o.SelfTestUI {
		a.startSelfTestUI()
	}
	if a.o.Stress > 0 {
		a.startStress()
	}
}

func (a *App) buildWindow() {
	a.win = gtk.NewApplicationWindow(a.app)
	a.win.SetTitle(model.AppName)
	a.win.SetIconName(model.AppID)
	a.win.SetDefaultSize(a.o.Width, a.o.Height)
	a.updateNarrow()
	a.win.AddCSSClass("wg-window")
	a.win.ConnectCloseRequest(func() bool {
		// O X encerra de verdade: fecha janelas auxiliares, para o backend e sai.
		a.quit()
		return false
	})

	a.win.NotifyProperty("is-active", func() { a.onActiveChanged(a.win.IsActive()) })
	a.anim = newAnimator(a)
	a.anim.watchWindow(a.win)
	// janela estreita: margens menores nas mensagens (ver .narrow no CSS)
	a.win.NotifyProperty("default-width", a.updateNarrow)
	// conta quadros pintados: sem isso não dá para saber se a janela está sendo desenhada
	a.win.ConnectRealize(func() {
		if fc := a.win.FrameClock(); fc != nil {
			gdk.BaseFrameClock(fc).ConnectAfterPaint(func() {
				a.frames++
				a.anim.afterPaint()
			})
		}
	})

	a.root = gtk.NewOverlay()
	a.mainStack = gtk.NewStack()
	a.mainStack.SetTransitionType(gtk.StackTransitionTypeCrossfade)
	a.root.SetChild(a.mainStack)
	a.toast = newToast()
	a.root.AddOverlay(a.toast.rev)

	// carregando
	load := gtk.NewBox(gtk.OrientationVertical, 16)
	load.AddCSSClass("loading-view")
	load.SetVAlign(gtk.AlignCenter)
	load.SetHAlign(gtk.AlignCenter)
	sp := gtk.NewSpinner()
	sp.SetSizeRequest(40, 40)
	sp.Start()
	load.Append(sp)
	ll := gtk.NewLabel(model.AppName)
	ll.AddCSSClass("loading-title")
	load.Append(ll)
	l2 := gtk.NewLabel(i18n.T("Conectando…"))
	l2.AddCSSClass("dim")
	load.Append(l2)
	a.mainStack.AddNamed(load, "loading")

	a.pair = newPairView(a)
	a.mainStack.AddNamed(a.pair.box, "qr")

	// principal: trilho | [coluna esquerda | conversa | painel de informações]
	a.sidebar = newSidebar(a)
	a.left = gtk.NewStack()
	a.left.SetHhomogeneous(false) // a largura mínima é a do painel visível
	a.left.AddCSSClass("left-col")
	a.left.AddNamed(a.sidebar.box, "chats")
	a.left.SetVisibleChildName("chats")
	a.left.SetSizeRequest(leftMin, -1)
	a.rail = newRail(a)
	a.chat = newChatView(a)
	a.info = newInfoPanel(a)

	a.chatStack = gtk.NewStack()
	a.chatStack.SetHExpand(true)
	a.chatStack.SetHhomogeneous(false) // a largura mínima é a da página visível
	a.empty = newEmptyView()
	a.chatStack.AddNamed(a.empty.box, "empty")
	chatWithInfo := gtk.NewBox(gtk.OrientationHorizontal, 0)
	chatWithInfo.Append(a.chat.box)
	chatWithInfo.Append(a.info.rev)
	a.chatStack.AddNamed(chatWithInfo, "chat")
	a.chatStack.SetVisibleChildName("empty")

	paned := gtk.NewPaned(gtk.OrientationHorizontal)
	a.paned = paned
	paned.SetStartChild(a.left)
	paned.SetEndChild(a.chatStack)
	paned.SetResizeStartChild(false)
	paned.SetShrinkStartChild(false)
	paned.SetShrinkEndChild(false)
	paned.SetPosition(400)
	if a.win.HasCSSClass("narrow") { // janela já nasce estreita (updateNarrow rodou antes)
		a.left.SetSizeRequest(leftMinNarrow, -1)
		paned.SetPosition(leftMinNarrow)
	}
	paned.AddCSSClass("main-paned")
	// a "folha" branca de canto arredondado sobre o fundo cinza do trilho
	sheet := hbox(0, "sheet")
	sheet.SetOverflow(gtk.OverflowHidden)
	sheet.SetHExpand(true)
	sheet.Append(paned)
	paned.SetHExpand(true)
	main := hbox(0, "main-area")
	main.Append(a.rail.box)
	main.Append(sheet)
	a.mainStack.AddNamed(main, "main")
	a.mainStack.SetVisibleChildName("loading")

	a.win.SetChild(a.root)
	a.installShortcuts()
}

// narrowWidth: abaixo disto a área de mensagens usa margens menores.
const narrowWidth = 800

// largura mínima da coluna esquerda (lista ou painel); menor na janela estreita, onde o
// trilho também encolhe (.narrow no CSS)
const (
	leftMin       = 340
	leftMinNarrow = 290
)

func (a *App) updateNarrow() {
	w, _ := a.win.DefaultSize()
	if w <= 0 {
		w = a.win.Width()
	}
	on := (w > 0 && w < narrowWidth) || (a.chat != nil && a.chat.narrowArea)
	if on == a.win.HasCSSClass("narrow") {
		return
	}
	if on {
		a.win.AddCSSClass("narrow")
		if a.left != nil {
			a.left.SetSizeRequest(leftMinNarrow, -1)
		}
		// a lista de conversas cede espaço até o mínimo dela
		if a.paned != nil && a.paned.Position() > leftMinNarrow {
			a.paned.SetPosition(leftMinNarrow)
		}
	} else {
		a.win.RemoveCSSClass("narrow")
		if a.left != nil {
			a.left.SetSizeRequest(leftMin, -1)
		}
	}
}

// onActiveChanged: presença online e, ao ganhar foco com a conversa aberta, marca como lida.
func (a *App) onActiveChanged(active bool) {
	if a.o.OnActive != nil {
		a.o.OnActive(active)
	}
	if active {
		a.upd.auto()
	}
	if !active || a.chat.jid == "" {
		return
	}
	if c, _ := a.st.Chat(a.chat.jid); c != nil && c.Unread != 0 {
		jid := c.JID
		a.runQuiet(func() error { return a.be.MarkRead(jid) })
	}
	a.app.WithdrawNotification("chat-" + a.chat.jid)
}

// Restart diz, depois de Run, se o app deve ser aberto de novo (troca de idioma).
var Restart bool

func (a *App) restart() {
	Restart = true
	a.quit()
}

func (a *App) quit() {
	if a.cancel != nil {
		a.cancel()
	}
	a.chat.stopAudio()
	a.chat.stopSound()
	a.chat.composer.discardRecording()
	a.removeTempDir()
	go a.be.Stop()
	for _, w := range gtk.WindowListToplevels() {
		if win, ok := w.(*gtk.Window); ok && objPtr(win) != objPtr(a.win) {
			win.Destroy()
		}
	}
	a.app.Quit()
}

// installActions registra as ações da aplicação e os atalhos.
func (a *App) installActions() {
	add := func(name string, accels []string, fn func()) {
		act := gio.NewSimpleAction(name, nil)
		act.ConnectActivate(func(*glib.Variant) { fn() })
		a.app.AddAction(act)
		if len(accels) > 0 {
			a.app.SetAccelsForAction("app."+name, accels)
		}
	}
	add("quit", []string{"<Control>q", "<Control>w"}, a.quit)
	add("search", []string{"<Control>f"}, func() {
		if a.chat.jid != "" && a.mainStack.VisibleChildName() == "main" {
			a.chat.find.open()
			return
		}
		a.sidebar.focusSearch()
	})
	add("search-chats", []string{"<Control><Shift>f"}, func() { a.sidebar.focusSearch() })
	add("new-chat", []string{"<Control>n"}, func() { a.showNewChat() })
	add("starred", nil, func() { a.showStarred("") })
	add("archived", nil, func() {
		a.closePanels()
		a.sidebar.setArchived(true)
	})
	add("logout", nil, func() {
		a.confirm(i18n.T("Desconectar este aparelho?"), i18n.T("Você vai precisar escanear o QR code (ou usar o código por telefone) de novo."), i18n.T("Desconectar"), func() {
			a.closeAuxWindows()
			a.run("desconectar", a.be.Logout)
		})
	})
	add("about", nil, func() { a.showSettings("about") })
	add("settings", []string{"<Control>comma"}, func() { a.showSettings("") })
	add("theme-toggle", nil, func() {
		if a.theme.dark {
			a.setTheme("light")
		} else {
			a.setTheme("dark")
		}
	})
	if a.ex() != nil {
		add("new-group", nil, func() { a.showNewGroup() })
		add("join-group", nil, func() { a.showJoinLink() })
		add("status", nil, func() { a.showStatus() })
		add("profile", nil, func() { a.showProfile() })
	}

	open := gio.NewSimpleAction("open-chat", glib.NewVariantType("s"))
	open.ConnectActivate(func(p *glib.Variant) {
		if p == nil {
			return
		}
		a.win.Present()
		a.openChat(p.String(), nil)
	})
	a.app.AddAction(open)
}

func (a *App) installShortcuts() {
	kc := gtk.NewEventControllerKey()
	kc.ConnectKeyPressed(func(keyval, keycode uint, state gdk.ModifierType) bool {
		if keyval == gdk.KEY_Escape {
			return a.onEscape()
		}
		return false
	})
	a.win.AddController(kc)
	// Ctrl+V com imagem vale na janela toda, antes do campo com foco: depois de um print o
	// cursor pode estar em qualquer lugar
	paste := gtk.NewEventControllerKey()
	paste.SetPropagationPhase(gtk.PhaseCapture)
	paste.ConnectKeyPressed(func(keyval, keycode uint, state gdk.ModifierType) bool {
		return (keyval == gdk.KEY_v || keyval == gdk.KEY_V) && state&gdk.ControlMask != 0 && a.pasteFile()
	})
	a.win.AddController(paste)
}

// onEscape: cancela resposta/edição, fecha painel de informações, o detalhe da tarefa, o
// painel da esquerda ou a conversa.
func (a *App) onEscape() bool {
	if a.chat.composer.closeMentions() {
		return true
	}
	if a.chat.composer.cancelReply() {
		return true
	}
	if a.chat.find.close() {
		return true
	}
	if a.info.visible() {
		a.info.hide()
		return true
	}
	if u := a.dlg.tasks; u != nil && u.detail != nil {
		u.closeDetail(a) // fica o aviso; o próximo Esc fecha o painel e reabre a conversa
		return true
	}
	if p := a.topPanel(); p != nil {
		p.goBack()
		return true
	}
	if a.sidebar.clearSearch() {
		return true
	}
	if a.chat.jid != "" {
		a.closeChat()
		return true
	}
	return false
}

// handleEvent roda na thread principal.
func (a *App) handleEvent(ev model.Event) {
	switch e := ev.(type) {
	case model.EvConn:
		a.onConn(e)
	case model.EvChat:
		a.sidebar.chatChanged(e.JID, e.Deleted)
		if e.JID == a.chat.jid {
			if e.Deleted {
				a.closeChat()
			} else {
				a.chat.refreshHeader()
			}
		}
	case model.EvChatsReset:
		a.sidebar.reload()
		if a.chat.jid != "" {
			if c, _ := a.st.Chat(a.chat.jid); c == nil {
				a.closeChat()
			} else {
				a.chat.refreshHeader()
			}
		}
	case model.EvMessageNew:
		if e.ChatJID == a.chat.jid {
			a.chat.messageNew(e.ID)
		}
		if e.Notify {
			a.notify(e.ChatJID, e.ID)
		}
	case model.EvMessageChanged:
		if e.ChatJID == a.chat.jid {
			a.chat.messageChanged(e.ID, e.Deleted)
		}
	case model.EvTyping:
		a.sidebar.setTyping(e.ChatJID, e.SenderJID, e.Typing, e.Audio)
		if e.ChatJID == a.chat.jid {
			a.chat.refreshHeader()
		}
	case model.EvHistoryLoaded:
		a.chat.historyLoaded(e)
	case model.EvStatus:
		a.statusChanged()
	case model.EvTasks:
		if u := a.dlg.tasks; u != nil {
			u.reload(a)
		}
	case model.EvStickers:
		if p := a.chat.composer.picker; p != nil {
			p.reload()
		}
	case model.EvPins:
		if e.ChatJID == a.chat.jid {
			a.chat.pins.reload()
		}
	case model.EvLabels:
		a.sidebar.labelsChanged()
	case model.EvStickerFiles:
		a.chat.composer.stickerFiles(e)
	case model.EvContactNote:
		a.contactNoteChanged(e.ChatJID)
	case model.EvPresence:
		if len(a.presence) > 256 {
			clear(a.presence)
		}
		a.presence[e.JID] = e
		if e.JID == a.chat.jid {
			a.chat.refreshHeader()
		}
	}
}

func (a *App) onConn(e model.EvConn) {
	prev := a.conn
	a.conn = e.State
	switch e.State {
	case model.ConnQR, model.ConnLoggedOut:
		if e.State == model.ConnLoggedOut {
			if u := a.dlg.tasks; u != nil {
				u.prev = "" // o painel fecha sem reabrir conversa
			}
			a.closeChat()
			a.closePanels()
			a.pair.setQR("")
		} else {
			a.pair.setQR(e.QR)
		}
		a.mainStack.SetVisibleChildName("qr")
	case model.ConnConnecting:
		if prev == "" {
			a.mainStack.SetVisibleChildName("loading")
		}
		a.sidebar.setBanner("connecting")
	case model.ConnSyncing:
		a.mainStack.SetVisibleChildName("main")
		a.sidebar.setBanner("syncing")
	case model.ConnConnected:
		a.pair.showQR() // a próxima tela de pareamento começa pelo QR
		a.mainStack.SetVisibleChildName("main")
		a.sidebar.setBanner("")
		if prev != model.ConnConnected {
			a.rail.loadMe()
		}
		if prev == model.ConnSyncing || prev == model.ConnQR {
			a.sidebar.reload()
		}
	case model.ConnDisconnected:
		if a.mainStack.VisibleChildName() == "loading" {
			a.mainStack.SetVisibleChildName("main")
		}
		a.sidebar.setBanner("disconnected")
	}
}

// openChat abre a conversa; se at != nil, posiciona naquela mensagem.
func (a *App) openChat(jid string, at *model.Message) {
	if jid == "" {
		return
	}
	c, err := a.st.Chat(jid)
	if err != nil || c == nil {
		a.toast.show(i18n.T("Conversa não encontrada"))
		return
	}
	a.closeTaskDetail()
	if u := a.dlg.tasks; u != nil {
		u.prev = "" // esta passa a ser a conversa atual: sair do painel não a troca
	}
	a.chatStack.SetVisibleChildName("chat")
	a.chat.open(c, at)
	a.sidebar.selectJID(jid)
	if a.info.visible() {
		a.info.show(c)
	}
	a.app.WithdrawNotification("chat-" + jid)
	if c.Unread != 0 && a.isActive() {
		a.runQuiet(func() error { return a.be.MarkRead(jid) })
	}
	a.scheduleFreeMemory()
}

func (a *App) closeChat() {
	a.closeTaskDetail()
	a.chat.close()
	a.info.hide()
	a.chatStack.SetVisibleChildName("empty")
	a.sidebar.selectJID("")
	a.scheduleFreeMemory()
}

// scheduleFreeMemory devolve memória ao SO pouco depois de trocar de conversa (com debounce).
//
// Por que vários GCs: o gotk4 só solta a referência de um widget GTK quando o GC do Go
// coleta o wrapper; o filho só fica livre depois que o pai é finalizado. Cada nível da
// árvore de widgets precisa, então, de um ciclo de GC seguido de uma volta do laço
// principal. Sem isso a memória nativa só voltaria quando o heap Go crescesse.
func (a *App) scheduleFreeMemory() {
	if a.freeTimer != 0 {
		coreglib.SourceRemove(a.freeTimer)
	}
	a.freeTimer = coreglib.TimeoutAdd(1200, func() {
		a.freeTimer = 0
		a.sweep(14)
	})
}

// sweep roda n ciclos de GC intercalados com o laço principal e devolve a memória ao SO.
func (a *App) sweep(n int) {
	if a.sweeping {
		return
	}
	a.sweeping = true
	i := 0
	coreglib.TimeoutAdd(25, func() bool {
		i++
		if i < n {
			runtime.GC()
			return true
		}
		debug.FreeOSMemory()
		a.sweeping = false
		return false
	})
}

// chatName devolve o nome de exibição de uma conversa.
func (a *App) chatName(jid string) string {
	if c, _ := a.st.Chat(jid); c != nil && c.Name != "" {
		return c.Name
	}
	return a.be.DisplayName(jid)
}

// senderName devolve o nome do remetente para exibição ("Você" para mim).
func (a *App) senderName(jid, fallback string) string {
	if jid == "" {
		return fallback
	}
	if jid == a.be.SelfJID() {
		return i18n.T("Você")
	}
	if n := a.be.DisplayName(jid); n != "" && n != jid {
		return n
	}
	if fallback != "" {
		return fallback
	}
	return phoneOf(jid)
}

// inBackground roda fn fora da thread principal e devolve o resultado em done (na principal).
func inBackground[T any](fn func() (T, error), done func(T, error)) {
	go func() {
		v, err := fn()
		coreglib.IdleAdd(func() { done(v, err) })
	}()
}
