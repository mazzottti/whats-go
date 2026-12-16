package ui

import (
	"fmt"
	"strings"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

const archivedKey = "@arquivadas"

type typingState struct {
	sender string
	audio  bool
	until  time.Time
}

// sidebar é a barra lateral: cabeçalho, busca, filtros e lista de conversas.
// A lista é um ListView com StringList de JIDs (linhas recicladas pela fábrica);
// os dados ficam num mapa Go só com as conversas listadas.
type sidebar struct {
	a   *App
	box *gtk.Box

	title   *gtk.Label
	backBtn *gtk.Button
	menuBtn *gtk.MenuButton
	newBtn  *gtk.Button

	banner      *gtk.Revealer
	bannerBox   *gtk.Box
	bannerTitle *gtk.Label
	bannerText  *gtk.Label
	bannerSpin  *gtk.Spinner

	search  *gtk.SearchEntry
	filters *gtk.Box
	chips   map[string]*gtk.ToggleButton
	filter  string // "", "unread", "groups"

	stack *gtk.Stack
	model *gtk.StringList
	sel   *gtk.SingleSelection
	view  *gtk.ListView
	empty *gtk.Label

	results     *gtk.Box
	resultsList *gtk.ListBox
	// prévias das conversas achadas na busca: acompanham as mudanças (resposta enviada com
	// a busca ainda aberta) em vez de ficarem com o texto do momento da busca
	hitPrev map[string]*gtk.Label

	chats    map[string]*model.Chat
	order    []string
	rows     map[uintptr]*chatRow
	archived bool
	archInfo struct{ count, unread int }
	openJID  string

	setups, teardowns, released int // linhas criadas/descartadas/liberadas pela fábrica (teste de memória)

	lab labelState // etiquetas (labels.go)

	typing      map[string]typingState
	typingTimer coreglib.SourceHandle
	refreshT    coreglib.SourceHandle
	searchT     coreglib.SourceHandle
	selecting   bool
}

type chatRow struct {
	box     *gtk.Box
	av      *avatar
	name    *gtk.Label
	time    *gtk.Label
	tick    *ticks
	preview *gtk.Label
	mute    *gtk.Image
	pin     *gtk.Image
	badge   *inkText
	jid     string
	text    *gtk.Box
	tags    *tagLine // etiquetas (labels.go); nil até a conversa ter alguma
}

func newSidebar(a *App) *sidebar {
	s := &sidebar{a: a, chats: map[string]*model.Chat{}, rows: map[uintptr]*chatRow{},
		typing: map[string]typingState{}, chips: map[string]*gtk.ToggleButton{}}
	s.box = vbox(0, "sidebar")

	// cabeçalho
	head := hbox(4, "side-header")
	s.backBtn = iconButton("go-previous-symbolic", i18n.T("Voltar"), func() { s.setArchived(false) })
	s.backBtn.SetVisible(false)
	head.Append(s.backBtn)
	s.title = label(i18n.T("Conversas"), "side-title")
	s.title.SetHExpand(true)
	s.title.SetVAlign(gtk.AlignCenter)
	head.Append(s.title)
	// menu de três pontos e o botão verde de nova conversa (status, favoritas, configurações
	// e perfil ficam no trilho à esquerda; o menu repete tudo para quem usa o teclado)
	s.menuBtn = gtk.NewMenuButton()
	s.menuBtn.SetIconName("view-more-symbolic")
	s.menuBtn.AddCSSClass("flat")
	s.menuBtn.AddCSSClass("icon-btn")
	s.menuBtn.SetTooltipText(i18n.T("Menu"))
	s.menuBtn.SetVAlign(gtk.AlignCenter)
	setAccessibleLabel(s.menuBtn, i18n.T("Menu"))
	menu := gio.NewMenu()
	ex := a.ex() != nil
	menu.Append(i18n.T("Nova conversa"), "app.new-chat")
	if ex {
		menu.Append(i18n.T("Novo grupo"), "app.new-group")
	}
	menu.Append(i18n.T("Mensagens favoritas"), "app.starred")
	if ex {
		menu.Append(i18n.T("Status"), "app.status")
	}
	menu.Append(i18n.T("Arquivadas"), "app.archived")
	sec := gio.NewMenu()
	sec.Append(i18n.T("Configurações"), "app.settings")
	if ex {
		sec.Append(i18n.T("Perfil"), "app.profile")
	}
	menu.AppendSection("", sec)
	sec2 := gio.NewMenu()
	sec2.Append(i18n.T("Desconectar"), "app.logout")
	sec2.Append(i18n.T("Sobre"), "app.about")
	sec2.Append(i18n.T("Sair"), "app.quit")
	menu.AppendSection("", sec2)
	s.menuBtn.SetMenuModel(menu)
	head.Append(s.menuBtn)
	s.newBtn = iconButton(iconNewChat, i18n.T("Nova conversa (Ctrl+N)"), func() { a.showNewChat() })
	s.newBtn.AddCSSClass("new-chat-btn")
	s.newBtn.SetVAlign(gtk.AlignCenter)
	setAccessibleLabel(s.newBtn, i18n.T("Nova conversa"))
	head.Append(s.newBtn)
	s.box.Append(head)

	// aviso de conexão / sincronização
	s.banner = gtk.NewRevealer()
	s.bannerBox = hbox(12, "banner")
	s.bannerSpin = gtk.NewSpinner()
	s.bannerBox.Append(s.bannerSpin)
	bt := vbox(2)
	s.bannerTitle = label("", "banner-title")
	s.bannerText = wrapped("")
	bt.Append(s.bannerTitle)
	bt.Append(s.bannerText)
	s.bannerBox.Append(bt)
	s.banner.SetChild(s.bannerBox)
	s.box.Append(s.banner)

	// busca
	sw := hbox(0, "search-wrap")
	s.search = gtk.NewSearchEntry()
	s.search.SetHExpand(true)
	s.search.SetObjectProperty("placeholder-text", i18n.T("Pesquisar ou começar uma nova conversa"))
	setAccessibleLabel(s.search, i18n.T("Pesquisar conversas e mensagens"))
	s.search.ConnectSearchChanged(s.onSearchChanged)
	s.search.ConnectActivate(func() {
		if s.resultsList != nil {
			for i := 0; ; i++ {
				r := s.resultsList.RowAtIndex(i)
				if r == nil {
					break
				}
				if r.Activatable() {
					r.Activate()
					break
				}
			}
			return
		}
		if len(s.order) > 0 {
			s.view.ScrollTo(0, gtk.ListScrollFocus, nil)
		}
	})
	// seta para baixo na busca leva o foco para a lista (setas navegam, Enter abre)
	skc := gtk.NewEventControllerKey()
	skc.ConnectKeyPressed(func(keyval, keycode uint, state gdk.ModifierType) bool {
		if keyval != gdk.KEY_Down {
			return false
		}
		if s.stack.VisibleChildName() == "search" && s.resultsList != nil {
			s.resultsList.ChildFocus(gtk.DirTabForward)
			return true
		}
		if len(s.order) > 0 {
			s.view.ScrollTo(0, gtk.ListScrollFocus, nil)
			return true
		}
		return false
	})
	s.search.AddController(skc)
	sw.Append(s.search)
	s.box.Append(sw)

	// filtros
	s.filters = hbox(8, "filters")
	var first *gtk.ToggleButton
	for _, f := range []struct{ key, name string }{{"", "Todas"}, {"unread", "Não lidas"}, {"groups", "Grupos"}} {
		b := gtk.NewToggleButtonWithLabel(i18n.T(f.name))
		b.AddCSSClass("chip")
		if first == nil {
			first = b
			b.SetActive(true)
		} else {
			b.SetGroup(first)
		}
		key := f.key
		b.ConnectToggled(func() {
			if b.Active() {
				s.filter = key
				s.reload()
			}
		})
		s.chips[key] = b
		s.filters.Append(b)
	}
	s.initLabels()
	s.box.Append(s.filters)

	// lista
	s.model = gtk.NewStringList(nil)
	s.sel = gtk.NewSingleSelection(s.model)
	s.sel.SetAutoselect(false)
	s.sel.SetCanUnselect(true)
	factory := gtk.NewSignalListItemFactory()
	factory.ConnectSetup(s.setupRow)
	factory.ConnectBind(s.bindRow)
	factory.ConnectTeardown(func(obj *coreglib.Object) {
		item := obj.Cast().(*gtk.ListItem)
		s.teardowns++
		r := s.rows[objPtr(item)]
		delete(s.rows, objPtr(item))
		// O ListView descarta linhas inteiras (teardown) sempre que o modelo é trocado por
		// Splice. O gesto do clique direito prende a linha num ciclo Go↔GObject que o GC não
		// quebra: sem liberar a subárvore aqui, cada linha descartada vazava inteira, com a
		// textura da foto de perfil (~85 KiB de malloc nativo por linha).
		if r == nil {
			return
		}
		if ch := item.Child(); ch != nil {
			item.SetChild(nil)
		}
		s.released++
		a.releaseLater(r.box)
	})
	s.view = gtk.NewListView(s.sel, &factory.ListItemFactory)
	s.view.AddCSSClass("chat-list")
	s.view.SetSingleClickActivate(true)
	setAccessibleLabel(s.view, i18n.T("Lista de conversas"))
	s.view.ConnectActivate(func(pos uint) {
		jid := s.model.String(pos)
		if jid == archivedKey {
			s.setArchived(true)
			return
		}
		a.openChat(jid, nil)
	})
	scroll := gtk.NewScrolledWindow()
	scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	scroll.SetChild(s.view)
	scroll.SetVExpand(true)

	s.empty = wrapped("", "side-empty")
	s.empty.SetJustify(gtk.JustifyCenter)
	s.empty.SetXAlign(0.5)
	s.empty.SetVAlign(gtk.AlignStart)

	s.results = vbox(0)
	rs := gtk.NewScrolledWindow()
	rs.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	rs.SetChild(s.results)

	s.stack = gtk.NewStack()
	s.stack.AddNamed(scroll, "list")
	s.stack.AddNamed(rs, "search")
	s.stack.AddNamed(s.empty, "empty")
	s.stack.SetVExpand(true)
	s.box.Append(s.stack)
	return s
}

func (s *sidebar) setupRow(obj *coreglib.Object) {
	item := obj.Cast().(*gtk.ListItem)
	s.setups++
	r := &chatRow{}
	r.box = hbox(13, "chat-row")
	r.av = newAvatar(49)
	r.box.Append(r.av.box)
	text := vbox(3, "chat-row-text")
	text.SetHExpand(true)
	text.SetVAlign(gtk.AlignCenter)
	l1 := hbox(6)
	r.name = ellipsized("", "chat-name")
	r.name.SetHExpand(true)
	r.time = label("", "chat-time")
	r.time.SetVAlign(gtk.AlignEnd)
	l1.Append(r.name)
	l1.Append(r.time)
	l2 := hbox(4)
	r.tick = newTicks()
	r.preview = ellipsized("", "chat-preview")
	r.preview.SetHExpand(true)
	r.mute = icon("audio-volume-muted-symbolic", 15, "row-icon")
	r.pin = icon("view-pin-symbolic", 15, "row-icon")
	r.badge = newInkText("unread-badge")
	r.badge.da.SetVAlign(gtk.AlignCenter)
	l2.Append(r.tick.da)
	l2.Append(r.preview)
	l2.Append(r.mute)
	l2.Append(r.pin)
	l2.Append(r.badge.da)
	text.Append(l1)
	text.Append(l2)
	r.text = text
	r.box.Append(text)
	onRightClick(r.box, func(x, y float64) {
		if r.jid != "" && r.jid != archivedKey {
			s.chatMenu(r.box, x, y, r.jid)
		}
	})
	item.SetChild(r.box)
	s.rows[objPtr(item)] = r
}

func (s *sidebar) bindRow(obj *coreglib.Object) {
	item := obj.Cast().(*gtk.ListItem)
	r := s.rows[objPtr(item)]
	if r == nil {
		return
	}
	jid := item.Item().Cast().(*gtk.StringObject).String()
	r.jid = jid
	s.bindTags(r, jid)
	if jid == archivedKey {
		r.av.setIcon("folder-symbolic")
		r.av.box.AddCSSClass("archived-icon")
		r.name.SetText(i18n.T("Arquivadas"))
		r.time.SetText("")
		r.tick.da.SetVisible(false)
		r.preview.SetText(labelCount(s.archInfo.count)) // segunda linha, como nas outras conversas
		r.mute.SetVisible(false)
		r.pin.SetVisible(false)
		if s.archInfo.unread > 0 {
			r.badge.setText(fmt.Sprint(s.archInfo.unread))
			r.badge.da.SetVisible(true)
		} else {
			r.badge.da.SetVisible(false)
		}
		return
	}
	r.av.box.RemoveCSSClass("archived-icon")
	c := s.chats[jid]
	if c == nil {
		return
	}
	r.av.set(s.a, c.JID, c.Name, c.AvatarPath)
	s.a.wantAvatar(c.JID, c.AvatarPath)
	r.name.SetText(c.Name)
	s.a.lastBound++
	r.time.SetText(listTime(c.LastTS))
	muted := isMuted(c)
	unread := c.Unread != 0
	if unread && !muted {
		r.time.AddCSSClass("unread")
	} else {
		r.time.RemoveCSSClass("unread")
	}
	if t, ok := s.typing[jid]; ok && time.Now().Before(t.until) {
		txt := i18n.T("digitando…")
		if t.audio {
			txt = i18n.T("gravando áudio…")
		}
		if c.IsGroup {
			name := firstName(s.a.senderName(t.sender, ""))
			if t.audio {
				txt = fmt.Sprintf(i18n.T("%s está gravando áudio…"), name)
			} else {
				txt = fmt.Sprintf(i18n.T("%s está digitando…"), name)
			}
		}
		r.preview.SetText(txt)
		r.preview.AddCSSClass("typing")
		r.tick.da.SetVisible(false)
	} else {
		r.preview.RemoveCSSClass("typing")
		prev := s.previewLine(c)
		r.tick.da.SetVisible(c.LastFromMe && c.LastTS > 0)
		if c.LastFromMe {
			r.tick.set(c.LastStatus)
		}
		r.preview.SetText(prev)
	}
	r.mute.SetVisible(muted)
	r.pin.SetVisible(c.Pinned)
	b := r.badge.da
	b.RemoveCSSClass("dot")
	switch {
	case c.Unread > 0:
		r.badge.setText(fmt.Sprint(c.Unread))
		b.SetVisible(true)
	case c.Unread < 0:
		r.badge.setText("")
		b.AddCSSClass("dot")
		b.SetVisible(true)
	default:
		b.SetVisible(false)
	}
	if muted {
		b.AddCSSClass("muted")
	} else {
		b.RemoveCSSClass("muted")
	}
}

func firstName(n string) string {
	if f := strings.Fields(n); len(f) > 0 {
		return f[0]
	}
	return n
}

// previewLine é o texto da prévia de uma conversa (grupo: "Nome: " antes; a própria
// mensagem vai sem prefixo, com o tique ao lado na lista).
func (s *sidebar) previewLine(c *model.Chat) string {
	prev := oneLine(c.LastPreview)
	if c.LastSender != "" && prev != "" {
		prev = firstName(plainStyles(s.a.senderName(c.LastSender, c.LastSenderName))) + ": " + prev
	}
	return plainStyles(prev)
}

// refreshHits atualiza a prévia das conversas mostradas na busca.
func (s *sidebar) refreshHits() {
	for jid, l := range s.hitPrev {
		c := s.chats[jid]
		if c == nil { // fora da lista atual (arquivada, filtro): lê do store
			c, _ = s.a.st.Chat(jid)
		}
		if c != nil {
			l.SetText(s.previewLine(c))
		}
	}
}

// reload consulta o store e atualiza a lista, mexendo só no que mudou.
func (s *sidebar) reload() {
	s.ensureLabels()
	cs, err := s.a.st.Chats(s.archived)
	if err != nil {
		s.a.toast.show(fmt.Sprintf(i18n.T("Erro ao ler conversas: %s"), err.Error()))
		return
	}
	newChats := make(map[string]*model.Chat, len(cs))
	order := make([]string, 0, len(cs)+1)
	if !s.archived && s.filter == "" {
		if arch, err := s.a.st.Chats(true); err == nil && len(arch) > 0 {
			s.archInfo.count = len(arch)
			s.archInfo.unread = 0
			for _, c := range arch {
				if c.Unread != 0 {
					s.archInfo.unread++
				}
			}
			order = append(order, archivedKey)
		}
	}
	for i := range cs {
		c := &cs[i]
		switch s.filter {
		case "unread":
			if c.Unread == 0 && c.JID != s.openJID {
				continue
			}
		case "groups":
			if !c.IsGroup {
				continue
			}
		default:
			if !s.labelPass(c.JID) {
				continue
			}
		}
		newChats[c.JID] = c
		order = append(order, c.JID)
	}
	old := s.chats
	s.chats = newChats
	s.selecting = true
	s.applyOrder(order, func(jid string) bool {
		return jid == archivedKey || old[jid] == nil || !sameChat(old[jid], newChats[jid])
	})
	s.selecting = false
	s.selectJID(s.openJID)
	s.refreshHits()
	switch {
	case len(order) > 0:
		if s.search.Text() == "" {
			s.stack.SetVisibleChildName("list")
		}
	case s.archived:
		s.empty.SetText(i18n.T("Nenhuma conversa arquivada"))
		s.stack.SetVisibleChildName("empty")
	case s.filter == "unread":
		s.empty.SetText(i18n.T("Nenhuma conversa não lida"))
		s.stack.SetVisibleChildName("empty")
	case s.filter == "groups":
		s.empty.SetText(i18n.T("Nenhum grupo"))
		s.stack.SetVisibleChildName("empty")
	case s.labelEmpty() != "":
		s.empty.SetText(s.labelEmpty())
		s.stack.SetVisibleChildName("empty")
	default:
		s.empty.SetText(i18n.T("Nenhuma conversa ainda.\nAs conversas aparecem aqui quando chegarem mensagens."))
		s.stack.SetVisibleChildName("empty")
	}
}

// maxMoves: acima disto (troca de filtro, arquivadas, primeira carga) a lista é trocada inteira.
const maxMoves = 24

// applyOrder leva o modelo da lista de s.order para order com o mínimo de Splices: só as
// conversas que mudaram de lugar ou de conteúdo são religadas. Trocar o modelo inteiro a cada
// mensagem nova fazia o ListView descartar e recriar todas as ~200 linhas que ele mantém
// (e decodificar de novo cada foto de perfil), várias vezes por segundo numa conta movimentada.
func (s *sidebar) applyOrder(order []string, changed func(jid string) bool) {
	cur := s.order
	if len(cur) == 0 || absInt(len(cur)-len(order)) > maxMoves {
		s.model.Splice(0, s.model.NItems(), order)
		s.order = order
		return
	}
	want := make(map[string]bool, len(order))
	for _, j := range order {
		want[j] = true
	}
	cur = append([]string(nil), cur...)
	ops := 0
	for i := len(cur) - 1; i >= 0; i-- { // saíram da lista
		if !want[cur[i]] {
			s.model.Splice(uint(i), 1, nil)
			cur = append(cur[:i], cur[i+1:]...)
			ops++
		}
	}
	for i, jid := range order {
		if ops > maxMoves {
			s.model.Splice(0, s.model.NItems(), order)
			s.order = order
			return
		}
		if i < len(cur) && cur[i] == jid {
			if changed(jid) {
				s.model.Splice(uint(i), 1, []string{jid})
			}
			continue
		}
		for j := i + 1; j < len(cur); j++ { // mudou de lugar: tira de onde estava
			if cur[j] == jid {
				s.model.Splice(uint(j), 1, nil)
				cur = append(cur[:j], cur[j+1:]...)
				break
			}
		}
		s.model.Splice(uint(i), 0, []string{jid})
		cur = append(cur[:i], append([]string{jid}, cur[i:]...)...)
		ops++
	}
	s.order = order
}

func absInt(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func sameChat(a, b *model.Chat) bool {
	return a.Name == b.Name && a.LastTS == b.LastTS && a.LastPreview == b.LastPreview && a.LastSender == b.LastSender &&
		a.LastFromMe == b.LastFromMe && a.LastStatus == b.LastStatus && a.Unread == b.Unread &&
		a.Pinned == b.Pinned && a.MutedUntil == b.MutedUntil && a.Archived == b.Archived &&
		a.AvatarPath == b.AvatarPath
}

// chatChanged agenda a atualização (com debounce: muitas mudanças viram uma consulta).
func (s *sidebar) chatChanged(jid string, deleted bool) {
	if deleted {
		s.lab.loaded = false // contagens e marcações da conversa apagada
	}
	if s.refreshT != 0 {
		return
	}
	s.refreshT = coreglib.TimeoutAdd(60, func() {
		s.refreshT = 0
		s.reload()
	})
}

func (s *sidebar) selectJID(jid string) {
	s.openJID = jid
	for i, j := range s.order {
		if j == jid && jid != "" {
			s.sel.SetSelected(uint(i))
			return
		}
	}
	s.sel.SetSelected(gtk.INVALID_LIST_POSITION)
}

func (s *sidebar) setArchived(on bool) {
	if s.archived == on {
		return
	}
	s.archived = on
	s.backBtn.SetVisible(on)
	s.newBtn.SetVisible(!on)
	s.filters.SetVisible(!on)
	if on {
		s.title.SetText(i18n.T("Arquivadas"))
	} else {
		s.title.SetText(i18n.T("Conversas"))
	}
	s.order = nil
	s.reload()
	if s.a.rail != nil {
		s.a.rail.sync()
	}
}

func (s *sidebar) setBanner(kind string) {
	switch kind {
	case "":
		s.banner.SetRevealChild(false)
		s.bannerSpin.Stop()
		return
	case "connecting":
		s.bannerTitle.SetText(i18n.T("Conectando…"))
		s.bannerText.SetText(i18n.T("Aguarde enquanto o aplicativo se conecta."))
		s.bannerBox.RemoveCSSClass("syncing")
	case "syncing":
		s.bannerTitle.SetText(i18n.T("Sincronizando mensagens"))
		s.bannerText.SetText(i18n.T("As conversas recentes estão chegando do celular. Mantenha-o conectado à internet."))
		s.bannerBox.AddCSSClass("syncing")
	case "disconnected":
		s.bannerTitle.SetText(i18n.T("Sem conexão — reconectando…"))
		s.bannerText.SetText(i18n.T("Verifique a conexão do computador com a internet."))
		s.bannerBox.RemoveCSSClass("syncing")
	}
	s.bannerSpin.Start()
	s.banner.SetRevealChild(true)
}

// setTyping atualiza "digitando…" na prévia; expira sozinho após alguns segundos.
func (s *sidebar) setTyping(chat, sender string, on, audio bool) {
	if on {
		s.typing[chat] = typingState{sender: sender, audio: audio, until: time.Now().Add(8 * time.Second)}
	} else {
		delete(s.typing, chat)
	}
	s.rebind(chat)
	if s.typingTimer == 0 && len(s.typing) > 0 {
		s.typingTimer = coreglib.TimeoutSecondsAdd(2, func() bool {
			now := time.Now()
			for j, t := range s.typing {
				if now.After(t.until) {
					delete(s.typing, j)
					s.rebind(j)
					if j == s.a.chat.jid {
						s.a.chat.refreshHeader()
					}
				}
			}
			if len(s.typing) == 0 {
				s.typingTimer = 0
				return false
			}
			return true
		})
	}
}

func (s *sidebar) typingIn(chat string) (typingState, bool) {
	t, ok := s.typing[chat]
	return t, ok && time.Now().Before(t.until)
}

func (s *sidebar) rebind(jid string) {
	for i, j := range s.order {
		if j == jid {
			s.selecting = true
			s.model.Splice(uint(i), 1, []string{jid})
			s.selecting = false
			if jid == s.openJID {
				s.sel.SetSelected(uint(i))
			}
			return
		}
	}
}

// chatMenu é o menu de contexto de uma conversa.
func (s *sidebar) chatMenu(anchor gtk.Widgetter, x, y float64, jid string) {
	items := s.chatActions(jid)
	if items != nil {
		s.a.popup(anchor, x, y, nil, items)
	}
}

// chatActions são as entradas do menu de contexto de uma conversa.
func (s *sidebar) chatActions(jid string) []menuItem {
	a := s.a
	c, _ := a.st.Chat(jid)
	if c == nil {
		return nil
	}
	be := a.be
	var items []menuItem
	if c.Archived {
		items = append(items, menuItem{label: i18n.T("Desarquivar conversa"), icon: "document-revert-symbolic", fn: func() {
			a.run("desarquivar a conversa", func() error { return be.ArchiveChat(jid, false) })
		}})
	} else {
		items = append(items, menuItem{label: i18n.T("Arquivar conversa"), icon: "folder-symbolic", fn: func() {
			a.run("arquivar a conversa", func() error { return be.ArchiveChat(jid, true) })
		}})
	}
	if isMuted(c) {
		items = append(items, menuItem{label: i18n.T("Reativar notificações"), icon: "audio-volume-high-symbolic", fn: func() {
			a.run("reativar as notificações", func() error { return be.MuteChat(jid, 0) })
		}})
	} else {
		now := time.Now()
		mute := func(until int64) func() {
			return func() { a.run("silenciar a conversa", func() error { return be.MuteChat(jid, until) }) }
		}
		items = append(items,
			menuItem{label: i18n.T("Silenciar por 8 horas"), icon: "audio-volume-muted-symbolic", fn: mute(now.Add(8 * time.Hour).Unix())},
			menuItem{label: i18n.T("Silenciar por 1 semana"), icon: "audio-volume-muted-symbolic", fn: mute(now.Add(7 * 24 * time.Hour).Unix())},
			menuItem{label: i18n.T("Silenciar sempre"), icon: "audio-volume-muted-symbolic", fn: mute(-1)},
		)
	}
	if c.Pinned {
		items = append(items, menuItem{label: i18n.T("Desafixar conversa"), icon: "view-pin-symbolic", fn: func() {
			a.run("desafixar a conversa", func() error { return be.PinChat(jid, false) })
		}})
	} else {
		items = append(items, menuItem{label: i18n.T("Fixar conversa"), icon: "view-pin-symbolic", fn: func() {
			a.run("fixar a conversa", func() error { return be.PinChat(jid, true) })
		}})
	}
	if c.Unread != 0 {
		items = append(items, menuItem{label: i18n.T("Marcar como lida"), icon: "mail-read-symbolic", fn: func() {
			a.run("marcar como lida", func() error { return be.MarkRead(jid) })
		}})
	} else {
		items = append(items, menuItem{label: i18n.T("Marcar como não lida"), icon: "mail-unread-symbolic", fn: func() {
			a.run("marcar como não lida", func() error { return be.MarkUnread(jid) })
			if a.chat.jid == jid {
				a.closeChat()
			}
		}})
	}
	if a.labels() != nil {
		items = append(items, menuItem{label: i18n.T(labelMenuText), icon: iconLabel, fn: func() { s.showLabels(jid) }})
	}
	items = append(items, menuItem{}, menuItem{label: i18n.T("Apagar conversa"), icon: "user-trash-symbolic", danger: true, fn: func() {
		a.confirm(i18n.T("Apagar esta conversa?"), i18n.T("As mensagens serão removidas deste computador."), i18n.T("Apagar conversa"), func() {
			a.run("apagar a conversa", func() error { return be.DeleteChat(jid) })
		})
	}})
	return items
}

// --- busca -----------------------------------------------------------------

func (s *sidebar) focusSearch() {
	s.search.GrabFocus()
}

func (s *sidebar) clearSearch() bool {
	if s.search.Text() == "" {
		if s.archived {
			s.setArchived(false)
			return true
		}
		return false
	}
	s.search.SetText("")
	return true
}

func (s *sidebar) onSearchChanged() {
	if s.searchT != 0 {
		coreglib.SourceRemove(s.searchT)
	}
	s.searchT = coreglib.TimeoutAdd(180, func() {
		s.searchT = 0
		s.runSearch(strings.TrimSpace(s.search.Text()))
	})
}

// runSearch mostra conversas (Store.SearchChats) e mensagens (Store.SearchMessages).
func (s *sidebar) runSearch(q string) {
	// descarta resultados anteriores
	removeAll(s.results)
	s.resultsList = nil
	clear(s.hitPrev)
	if q == "" {
		s.stack.SetVisibleChildName("list")
		s.reload()
		return
	}
	a := s.a
	chats, err := a.st.SearchChats(q)
	msgs, err2 := a.st.SearchMessages(q, "", 40)
	if err == nil {
		err = err2
	}
	if err != nil {
		a.showError("pesquisar", err)
	}
	list := gtk.NewListBox()
	list.AddCSSClass("search-results")
	list.SetSelectionMode(gtk.SelectionNone)
	type hit struct {
		jid string
		msg *model.Message
	}
	var hits []hit
	if len(chats) > 0 {
		h := label(i18n.T("Conversas"), "search-section")
		row := gtk.NewListBoxRow()
		row.SetChild(h)
		row.SetActivatable(false)
		list.Append(row)
		hits = append(hits, hit{})
		for i := range chats {
			if i >= 30 {
				break
			}
			c := chats[i]
			row := hbox(12, "search-hit")
			av := newAvatar(40)
			av.set(a, c.JID, c.Name, existingPath(c.AvatarPath))
			row.Append(av.box)
			t := vbox(2)
			t.SetHExpand(true)
			t.Append(ellipsized(c.Name, "chat-name"))
			pl := ellipsized(s.previewLine(&c), "chat-preview")
			t.Append(pl)
			if s.hitPrev == nil {
				s.hitPrev = map[string]*gtk.Label{}
			}
			s.hitPrev[c.JID] = pl
			row.Append(t)
			list.Append(row)
			hits = append(hits, hit{jid: c.JID})
		}
	}
	if len(msgs) > 0 {
		h := label(i18n.T("Mensagens"), "search-section")
		row := gtk.NewListBoxRow()
		row.SetChild(h)
		row.SetActivatable(false)
		list.Append(row)
		hits = append(hits, hit{})
		for i := range msgs {
			m := msgs[i]
			box := vbox(3, "search-hit")
			l1 := hbox(6)
			name := a.chatName(m.ChatJID)
			l1.Append(ellipsized(name, "chat-name"))
			tl := label(listTime(m.TS), "chat-time")
			l1.Append(spacer())
			l1.Append(tl)
			box.Append(l1)
			prefix := ""
			if m.FromMe {
				prefix = i18n.T("Você: ")
			} else if isGroupJID(m.ChatJID) {
				prefix = firstName(a.senderName(m.SenderJID, m.SenderName)) + ": "
			}
			snip := ellipsized("", "search-hit-text")
			snip.SetMarkup(highlight(prefix+oneLine(previewText(&m)), q))
			box.Append(snip)
			list.Append(box)
			mm := m
			hits = append(hits, hit{jid: m.ChatJID, msg: &mm})
		}
	}
	if len(chats) == 0 && len(msgs) == 0 {
		l := wrapped(i18n.T("Nenhuma conversa, contato ou mensagem encontrada"), "side-empty")
		l.SetXAlign(0.5)
		l.SetJustify(gtk.JustifyCenter)
		s.results.Append(l)
	}
	list.ConnectRowActivated(func(row *gtk.ListBoxRow) {
		i := row.Index()
		if i < 0 || i >= len(hits) || hits[i].jid == "" {
			return
		}
		a.openChat(hits[i].jid, hits[i].msg)
	})
	s.results.Append(list)
	s.resultsList = list
	s.stack.SetVisibleChildName("search")
}

// highlight destaca q (sem diferenciar maiúsculas) em negrito.
func highlight(text, q string) string {
	lt, lq := strings.ToLower(text), strings.ToLower(q)
	i := strings.Index(lt, lq)
	if i < 0 || len(lt) != len(text) {
		return escape(text)
	}
	// começa um pouco antes do termo para ele aparecer mesmo em textos longos
	start := 0
	if i > 40 {
		start = i - 30
		for start < i && (text[start]&0xC0) == 0x80 {
			start++
		}
	}
	pre := text[start:i]
	if start > 0 {
		pre = "…" + pre
	}
	return escape(pre) + "<b>" + escape(text[i:i+len(q)]) + "</b>" + escape(text[i+len(q):])
}

var _ = pango.EllipsizeEnd
