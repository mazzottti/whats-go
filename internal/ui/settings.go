package ui

import (
	"fmt"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

// settingsUI é o painel de configurações na coluna esquerda: a tela inicial lista as
// seções (ícone, título e explicação); clicar numa seção mostra o conteúdo dela no mesmo
// painel, com seta de voltar. O pé do painel confirma cada alteração salva.
type settingsUI struct {
	panel   *sidePanel
	nav     *gtk.ListBox
	stack   *gtk.Stack
	keys    []string
	current string // "home" ou a chave da seção aberta
	meAv    *avatar
	meName  *gtk.Label
	mePhone *gtk.Label
	foot    *gtk.Box

	theme, bubble                               map[string]*gtk.CheckButton
	notify, notifyPrev, notifySound, enterSends *gtk.Switch
	autoTrans, readRcpt                         *gtk.Switch
	rejectCalls                                 *gtk.Switch // rejectcalls.go
	voKeep                                      *gtk.Switch // viewonce.go
	lang, autoDL, cache, spell                  *gtk.DropDown
	priv                                        map[string]*gtk.DropDown
	privBox, blockedBox                         *gtk.Box
	privMsg                                     *gtk.Label
	loading                                     bool // preenchendo controles: não grava
	privLoaded                                  bool
	closed                                      bool
	saveIcon                                    *gtk.Image
	saveMsg                                     *gtk.Label
	appLang                                     map[string]*gtk.CheckButton // language.go
	langNote                                    *gtk.Label
	langBox                                     *gtk.Box // oferta de reinício
	saveGen                                     int
	updCard                                     *taskCard   // update.go
	modelCards                                  []*taskCard // idem: oferta do modelo de transcrição
	modelAbout                                  *taskCard   // idem: estado do modelo, em Sobre
	updAuto                                     *gtk.Switch
}

const settingsAutoSave = "As alterações são salvas automaticamente."

// saved confirma no rodapé que a última alteração foi gravada (volta ao texto padrão em 3 s).
func (s *settingsUI) saved() {
	if s == nil || s.closed || s.loading || s.saveMsg == nil {
		return
	}
	s.saveGen++
	gen := s.saveGen
	s.saveMsg.SetText(i18n.T("Alteração salva"))
	s.saveMsg.AddCSSClass("set-saved")
	s.foot.AddCSSClass("saved")
	s.saveIcon.SetVisible(true)
	coreglib.TimeoutAdd(3000, func() bool {
		if !s.closed && s.saveGen == gen {
			s.saveMsg.SetText(i18n.T(settingsAutoSave))
			s.saveMsg.RemoveCSSClass("set-saved")
			s.foot.RemoveCSSClass("saved")
			s.saveIcon.SetVisible(false)
		}
		return false
	})
}

// saveRemote grava no servidor (privacidade) e só confirma no rodapé se deu certo.
func (s *settingsUI) saveRemote(a *App, action string, fn func() error) {
	inBackground(func() (struct{}, error) { return struct{}{}, fn() }, func(_ struct{}, err error) {
		if err != nil {
			a.showError(action, err)
			return
		}
		s.saved()
	})
}

// opções das listas: valor gravado ↔ rótulo
type choice struct{ value, label string }

var (
	langChoices   = []choice{{"auto", "Automático"}, {"pt", "Português"}, {"en", "Inglês"}, {"es", "Espanhol"}}
	spellChoices  = []choice{{"auto", "Automático"}, {"pt", "Português"}, {"en", "Inglês"}, {"pt+en", "Português e inglês"}, {"off", "Desligado"}}
	autoDLChoices = []choice{{"none", "Nunca"}, {"images", "Só imagens"}, {"all", "Fotos, vídeos, áudios e documentos"}}
	cacheChoices  = []choice{{"200", "200 MB"}, {"300", "300 MB"}, {"500", "500 MB"}, {"1000", "1 GB"}, {"2000", "2 GB"}}
	privAll       = []choice{{"all", "Todos"}, {"contacts", "Meus contatos"}, {"contact_blacklist", "Meus contatos, exceto…"}, {"none", "Ninguém"}}
	privOnline    = []choice{{"all", "Todos"}, {"match_last_seen", "Igual ao visto por último"}}
	privGroupAdd  = []choice{{"all", "Todos"}, {"contacts", "Meus contatos"}, {"contact_blacklist", "Meus contatos, exceto…"}}
)

// campos de privacidade: chave da UI → (campo do backend, opções)
var privFields = []struct {
	key, field, title string
	opts              []choice
}{
	{"last", "last", "Visto por último", privAll},
	{"online", "online", "Quem pode ver quando estou online", privOnline},
	{"profile", "profile", "Foto do perfil", privAll},
	{"status", "status", "Recado", privAll},
	{"groupadd", "groupadd", "Quem pode me adicionar a grupos", privGroupAdd},
}

var settingsSections = []struct{ key, title, sub, icon string }{
	{"appearance", "Aparência", "Tema claro ou escuro, cor do balão", "preferences-desktop-appearance-symbolic"},
	{"language", "Idioma", "Aplicativo, transcrição e corretor", iconLanguage},
	{"notify", "Notificações", "Mensagens, prévia e som", "preferences-system-notifications-symbolic"},
	{"chats", "Conversas", "Tecla Enter, transcrição automática, chamadas", iconChats},
	{"media", "Mídia", "Download automático, espaço do cache", "folder-pictures-symbolic"},
	{"privacy", "Privacidade", "Visto por último, foto, contatos bloqueados", "security-high-symbolic"},
	{"account", "Conta", "Número vinculado, desconectar", "avatar-default-symbolic"},
	{"about", "Sobre", "Versão e licença", "help-about-symbolic"},
}

func dropDown(cs []choice, cur string) *gtk.DropDown {
	names := make([]string, len(cs))
	sel := 0
	for i, c := range cs {
		names[i] = i18n.T(c.label)
		if c.value == cur {
			sel = i
		}
	}
	dd := gtk.NewDropDownFromStrings(names)
	dd.SetSelected(uint(sel))
	dd.SetVAlign(gtk.AlignCenter)
	dd.AddCSSClass("wg-dropdown")
	return dd
}

func choiceValue(cs []choice, dd *gtk.DropDown) string {
	i := int(dd.Selected())
	if i < 0 || i >= len(cs) {
		return cs[0].value
	}
	return cs[i].value
}

func selectChoice(cs []choice, dd *gtk.DropDown, v string) {
	for i, c := range cs {
		if c.value == v {
			dd.SetSelected(uint(i))
			return
		}
	}
}

// settingRow: título e explicação à esquerda, controle à direita.
func settingRow(title, sub string, ctl gtk.Widgetter) *gtk.Box {
	row := hbox(16, "set-row")
	col := vbox(2)
	col.SetHExpand(true)
	col.SetVAlign(gtk.AlignCenter)
	col.Append(wrapped(title, "set-title"))
	if sub != "" {
		col.Append(wrapped(sub, "set-sub"))
	}
	row.Append(col)
	if ctl != nil {
		row.Append(ctl)
	}
	return row
}

func newSwitch(on bool) *gtk.Switch {
	sw := gtk.NewSwitch()
	sw.SetActive(on)
	sw.SetVAlign(gtk.AlignCenter)
	return sw
}

// sectionPage é a página rolável de uma seção (o título vai no cabeçalho do painel).
func sectionPage(title string) (*gtk.ScrolledWindow, *gtk.Box) {
	box := vbox(0, "set-page")
	sc := gtk.NewScrolledWindow()
	sc.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	sc.SetChild(box)
	sc.SetHExpand(true)
	sc.SetVExpand(true)
	return sc, box
}

// showSettings abre o painel de configurações na coluna esquerda (section "" = tela
// inicial com a lista de seções).
func (a *App) showSettings(section string) {
	if s := a.dlg.settings; s != nil && !s.closed {
		s.panel.raise()
		s.open(section)
		return
	}
	s := &settingsUI{theme: map[string]*gtk.CheckButton{}, bubble: map[string]*gtk.CheckButton{}, priv: map[string]*gtk.DropDown{}}
	p := a.openPanel("settings", i18n.T("Configurações"), false)
	s.panel = p
	s.stack = gtk.NewStack()
	s.stack.SetVExpand(true)
	s.stack.SetHhomogeneous(false)
	s.stack.SetTransitionType(gtk.StackTransitionTypeSlideLeftRight)
	s.stack.SetTransitionDuration(160)
	s.stack.AddNamed(s.buildHome(a), "home")
	for _, sec := range settingsSections {
		if sec.key == "privacy" && a.ex() == nil {
			continue
		}
		var page gtk.Widgetter
		switch sec.key {
		case "appearance":
			page = s.buildAppearance(a)
		case "language":
			page = s.buildLanguage(a)
		case "notify":
			page = s.buildNotify(a)
		case "chats":
			page = s.buildChats(a)
		case "media":
			page = s.buildMedia(a)
		case "privacy":
			page = s.buildPrivacy(a)
		case "account":
			page = s.buildAccount(a)
		case "about":
			page = s.buildAbout(a)
		}
		s.stack.AddNamed(page, sec.key)
	}
	p.body.Append(s.stack)
	// pé do painel: confirma cada alteração gravada (fica verde por 3 s)
	s.foot = hbox(8, "set-foot")
	s.saveIcon = icon("object-select-symbolic", 16, "set-saved")
	s.saveIcon.SetVisible(false)
	s.foot.Append(s.saveIcon)
	s.saveMsg = wrapped(i18n.T(settingsAutoSave), "set-foot-msg")
	s.saveMsg.SetHExpand(true)
	s.saveMsg.SetXAlign(0)
	s.foot.Append(s.saveMsg)
	p.body.Append(s.foot)
	p.onBack = func() bool {
		if s.current != "home" {
			s.open("home")
			return true
		}
		return false
	}
	p.onClose(func() {
		s.closed = true
		if a.dlg.settings == s {
			a.dlg.settings = nil
		}
	})
	a.dlg.settings = s
	a.upd.refresh()
	a.upd.loadModel()
	s.open(section)
	a.rail.loadMe()
}

// buildHome monta a tela inicial: foto, nome e telefone (abre o perfil) e as seções.
func (s *settingsUI) buildHome(a *App) gtk.Widgetter {
	box := vbox(0, "set-home")
	me := vbox(6, "set-me")
	s.meAv = newAvatar(96)
	s.meAv.box.SetHAlign(gtk.AlignCenter)
	jid := a.be.SelfJID()
	s.meAv.set(a, jid, i18n.T("Você"), "")
	me.Append(s.meAv.box)
	s.meName = label(i18n.T("Você"), "set-me-name")
	s.meName.SetXAlign(0.5)
	s.meName.SetEllipsize(pango.EllipsizeEnd)
	me.Append(s.meName)
	s.mePhone = label(phoneOf(jid), "set-sub")
	s.mePhone.SetXAlign(0.5)
	me.Append(s.mePhone)
	if a.ex() != nil {
		me.SetTooltipText(i18n.T("Abrir o perfil"))
		clickable(me, func() { a.showProfile() })
	}
	if jid == "" {
		me.SetVisible(false)
	}
	box.Append(me)

	s.nav = gtk.NewListBox()
	s.nav.AddCSSClass("set-nav")
	s.nav.SetSelectionMode(gtk.SelectionNone)
	setAccessibleLabel(s.nav, i18n.T("Seções das configurações"))
	navRow := func(iconName, title, sub string) {
		row := hbox(18, "set-nav-row")
		row.Append(icon(iconName, 20, "set-nav-icon"))
		col := vbox(2)
		col.SetHExpand(true)
		col.SetVAlign(gtk.AlignCenter)
		col.Append(ellipsized(title, "set-title"))
		col.Append(wrapped(sub, "set-sub"))
		row.Append(col)
		s.nav.Append(row)
	}
	if a.ex() != nil {
		navRow("avatar-default-symbolic", i18n.T("Perfil"), i18n.T("Nome, foto do perfil e recado"))
		s.keys = append(s.keys, "profile")
	}
	for _, sec := range settingsSections {
		if sec.key == "privacy" && a.ex() == nil {
			continue
		}
		navRow(sec.icon, i18n.T(sec.title), i18n.T(sec.sub))
		s.keys = append(s.keys, sec.key)
	}
	s.nav.ConnectRowActivated(func(row *gtk.ListBoxRow) {
		if i := row.Index(); i >= 0 && i < len(s.keys) {
			if s.keys[i] == "profile" {
				a.showProfile()
				return
			}
			s.open(s.keys[i])
		}
	})
	box.Append(s.nav)
	sc := gtk.NewScrolledWindow()
	sc.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	sc.SetChild(box)
	sc.SetVExpand(true)
	return sc
}

// setMe atualiza a foto e o nome da tela inicial com o perfil lido.
func (s *settingsUI) setMe(a *App, p *model.Profile) {
	name := orStr(p.Name, i18n.T("Você"))
	s.meName.SetText(name)
	if p.Phone != "" {
		s.mePhone.SetText(p.Phone)
	}
	s.meAv.set(a, orStr(p.JID, a.be.SelfJID()), name, existingPath(p.Avatar))
}

// open mostra uma seção ("" ou "home" = tela inicial).
func (s *settingsUI) open(section string) {
	if section == "" {
		section = "home"
	}
	if section != "home" && s.stack.ChildByName(section) == nil {
		section = "home"
	}
	s.current = section
	s.stack.SetVisibleChildName(section)
	p := s.panel
	if section == "home" {
		p.title.SetText(i18n.T("Configurações"))
		p.setBack(false)
		return
	}
	for _, sec := range settingsSections {
		if sec.key == section {
			p.title.SetText(i18n.T(sec.title))
		}
	}
	p.setBack(true)
	if section == "privacy" {
		s.loadPrivacy(p.a)
	}
}

func (s *settingsUI) buildAppearance(a *App) gtk.Widgetter {
	sc, box := sectionPage(i18n.T("Aparência"))
	box.Append(label(i18n.T("Tema"), "set-group"))
	cur := a.theme.forced
	var first *gtk.CheckButton
	for _, t := range []choice{{"", "Padrão do sistema"}, {"light", "Claro"}, {"dark", "Escuro"}} {
		cb := gtk.NewCheckButtonWithLabel(i18n.T(t.label))
		cb.AddCSSClass("set-radio")
		if first == nil {
			first = cb
		} else {
			cb.SetGroup(first)
		}
		cb.SetActive(t.value == cur)
		v := t.value
		cb.ConnectToggled(func() {
			if cb.Active() && !s.loading {
				a.setTheme(v)
			}
		})
		s.theme[v] = cb
		box.Append(cb)
	}
	box.Append(wrapped("O tema escolhido vale na hora para todas as janelas.", "set-sub", "set-note"))
	box.Append(label(i18n.T("Cor do balão das mensagens enviadas"), "set-group"))
	curB := a.theme.bubble
	var firstB *gtk.CheckButton
	for _, t := range []choice{{"", "Verde"}, {"blue", "Azul escuro"}} {
		cb := gtk.NewCheckButtonWithLabel(i18n.T(t.label))
		cb.AddCSSClass("set-radio")
		if firstB == nil {
			firstB = cb
		} else {
			cb.SetGroup(firstB)
		}
		cb.SetActive(t.value == curB)
		v := t.value
		cb.ConnectToggled(func() {
			if cb.Active() && !s.loading {
				a.setBubbleColor(v)
			}
		})
		s.bubble[v] = cb
		box.Append(cb)
	}
	return sc
}

// bindSwitch grava a chave quando o interruptor muda.
func (s *settingsUI) bindSwitch(a *App, sw *gtk.Switch, key string, after func(on bool)) {
	sw.NotifyProperty("active", func() {
		if s.loading {
			return
		}
		a.setSetting(key, boolStr(sw.Active()))
		if after != nil {
			after(sw.Active())
		}
	})
}

func (s *settingsUI) bindDrop(a *App, dd *gtk.DropDown, cs []choice, key string, after func()) {
	dd.NotifyProperty("selected", func() {
		if s.loading {
			return
		}
		a.setSetting(key, choiceValue(cs, dd))
		if after != nil {
			after()
		}
	})
}

func (s *settingsUI) buildNotify(a *App) gtk.Widgetter {
	sc, box := sectionPage(i18n.T("Notificações"))
	s.notify = newSwitch(a.settingOn(model.SetNotify, true))
	s.notifyPrev = newSwitch(a.settingOn(model.SetNotifyPreview, true))
	s.notifySound = newSwitch(a.settingOn(model.SetNotifySound, false))
	box.Append(settingRow(i18n.T("Notificações de mensagens"), i18n.T("Avisar quando chegar mensagem com a janela fora de foco."), s.notify))
	box.Append(settingRow(i18n.T("Mostrar prévia"), i18n.T("Exibir o texto da mensagem na notificação."), s.notifyPrev))
	box.Append(settingRow(i18n.T("Som"), i18n.T("Tocar o aviso sonoro do sistema ao notificar."), s.notifySound))
	sync := func(on bool) {
		s.notifyPrev.SetSensitive(on)
		s.notifySound.SetSensitive(on)
	}
	sync(s.notify.Active())
	s.bindSwitch(a, s.notify, model.SetNotify, sync)
	s.bindSwitch(a, s.notifyPrev, model.SetNotifyPreview, nil)
	s.bindSwitch(a, s.notifySound, model.SetNotifySound, nil)
	return sc
}

func (s *settingsUI) buildChats(a *App) gtk.Widgetter {
	sc, box := sectionPage(i18n.T("Conversas"))
	s.enterSends = newSwitch(a.settingOn(model.SetEnterSends, true))
	box.Append(settingRow(i18n.T("Enter envia a mensagem"), i18n.T("Desligado: Enter quebra a linha e Ctrl+Enter envia."), s.enterSends))
	s.bindSwitch(a, s.enterSends, model.SetEnterSends, nil)
	box.Append(label(i18n.T("Transcrição de áudios"), "set-group"))
	s.buildModel(a, box)
	s.autoTrans = newSwitch(a.settingOn(model.SetAutoTranscribe, false))
	box.Append(settingRow(i18n.T("Transcrever automaticamente"), i18n.T("Ao abrir uma conversa, transcreve as mensagens de voz recebidas (uma por vez, no computador)."), s.autoTrans))
	s.bindSwitch(a, s.autoTrans, model.SetAutoTranscribe, func(on bool) {
		if on {
			a.autoTranscribe()
		}
	})
	s.buildCalls(a, box)
	return sc
}

func (s *settingsUI) buildMedia(a *App) gtk.Widgetter {
	sc, box := sectionPage(i18n.T("Mídia"))
	s.autoDL = dropDown(autoDLChoices, a.setting(model.SetAutoDownload, "none"))
	box.Append(settingRow(i18n.T("Download automático"), i18n.T("Mídia recebida baixada sem clicar."), s.autoDL))
	s.bindDrop(a, s.autoDL, autoDLChoices, model.SetAutoDownload, nil)
	s.cache = dropDown(cacheChoices, a.setting(model.SetCacheMaxMB, "300"))
	box.Append(settingRow(i18n.T("Tamanho máximo do cache de mídia"), i18n.T("Os arquivos mais antigos são apagados do disco ao passar deste limite."), s.cache))
	s.bindDrop(a, s.cache, cacheChoices, model.SetCacheMaxMB, nil)
	return sc
}

func (s *settingsUI) buildPrivacy(a *App) gtk.Widgetter {
	sc, box := sectionPage(i18n.T("Privacidade"))
	s.privMsg = wrapped(i18n.T("Carregando…"), "set-sub", "set-note")
	box.Append(s.privMsg)
	s.privBox = vbox(0)
	s.privBox.SetVisible(false)
	for _, f := range privFields {
		dd := dropDown(f.opts, "")
		s.priv[f.key] = dd
		s.privBox.Append(settingRow(i18n.T(f.title), "", dd))
		field, opts := f.field, f.opts
		dd.NotifyProperty("selected", func() {
			if s.loading {
				return
			}
			v := model.PrivacyValue(choiceValue(opts, dd))
			ex := a.ex()
			s.saveRemote(a, "alterar a privacidade", func() error {
				ctx, cancel := a.opCtx(30 * time.Second)
				defer cancel()
				return ex.SetPrivacy(ctx, field, v)
			})
		})
	}
	s.readRcpt = newSwitch(a.settingOn(model.SetReadReceipts, true))
	s.privBox.Append(settingRow(i18n.T("Confirmações de leitura"), i18n.T("Desligado: ninguém vê quando você leu, e você também não vê as dos outros (em grupos continuam)."), s.readRcpt))
	s.readRcpt.NotifyProperty("active", func() {
		if s.loading {
			return
		}
		on := s.readRcpt.Active()
		a.setSettingQuiet(model.SetReadReceipts, boolStr(on))
		v := model.PrivacyValue("none")
		if on {
			v = "all"
		}
		ex := a.ex()
		s.saveRemote(a, "alterar as confirmações de leitura", func() error {
			ctx, cancel := a.opCtx(30 * time.Second)
			defer cancel()
			return ex.SetPrivacy(ctx, "readreceipts", v)
		})
	})
	box.Append(s.privBox)
	s.buildViewOnce(a, box) // viewonce.go: local, aparece sem esperar a privacidade da conta
	box.Append(label(i18n.T("Contatos bloqueados"), "set-group"))
	s.blockedBox = vbox(0)
	box.Append(s.blockedBox)
	return sc
}

// loadPrivacy busca a privacidade e os bloqueados (na primeira vez que a seção abre).
func (s *settingsUI) loadPrivacy(a *App) {
	ex := a.ex()
	if ex == nil || s.privLoaded {
		return
	}
	s.privLoaded = true
	inBackground(func() (*model.Privacy, error) {
		ctx, cancel := a.opCtx(30 * time.Second)
		defer cancel()
		return ex.GetPrivacy(ctx)
	}, func(p *model.Privacy, err error) {
		if s.closed {
			return
		}
		if err != nil || p == nil {
			s.privMsg.SetText(fmt.Sprintf(i18n.T("Não foi possível ler a privacidade: %s"), friendlyErr(err)))
			s.privLoaded = false
			return
		}
		s.privMsg.SetVisible(false)
		s.loading = true
		vals := map[string]model.PrivacyValue{"last": p.LastSeen, "online": p.Online, "profile": p.ProfilePhoto,
			"status": p.About, "groupadd": p.GroupAdd}
		for _, f := range privFields {
			selectChoice(f.opts, s.priv[f.key], string(vals[f.key]))
		}
		if p.ReadReceipts != "" {
			s.readRcpt.SetActive(p.ReadReceipts != "none")
		}
		s.loading = false
		s.privBox.SetVisible(true)
	})
	s.loadBlocked(a)
}

func (s *settingsUI) loadBlocked(a *App) {
	ex := a.ex()
	inBackground(func() ([]model.Contact, error) {
		ctx, cancel := a.opCtx(30 * time.Second)
		defer cancel()
		return ex.Blocked(ctx)
	}, func(cs []model.Contact, err error) {
		if s.closed {
			return
		}
		removeAll(s.blockedBox)
		if err != nil {
			s.blockedBox.Append(wrapped(fmt.Sprintf(i18n.T("Não foi possível ler a lista: %s"), friendlyErr(err)), "set-sub", "set-note"))
			return
		}
		if len(cs) == 0 {
			s.blockedBox.Append(wrapped(i18n.T("Nenhum contato bloqueado."), "set-sub", "set-note"))
			return
		}
		for _, c := range cs {
			row := hbox(12, "set-row")
			av := newAvatar(36)
			name := orStr(c.Name, phoneOf(c.JID))
			av.set(a, c.JID, name, "")
			row.Append(av.box)
			col := vbox(1)
			col.SetHExpand(true)
			col.SetVAlign(gtk.AlignCenter)
			col.Append(ellipsized(name, "set-title"))
			if c.Phone != "" && c.Phone != name {
				col.Append(ellipsized(c.Phone, "set-sub"))
			}
			row.Append(col)
			b := gtk.NewButtonWithLabel(i18n.T("Desbloquear"))
			b.AddCSSClass("secondary")
			b.SetVAlign(gtk.AlignCenter)
			jid := c.JID
			b.ConnectClicked(func() {
				a.confirm(fmt.Sprintf(i18n.T("Desbloquear %s?"), name), i18n.T("Essa pessoa poderá enviar mensagens e ligar para você."), i18n.T("Desbloquear"), func() {
					a.runThen("desbloquear", func() error {
						ctx, cancel := a.opCtx(30 * time.Second)
						defer cancel()
						return ex.Block(ctx, jid, false)
					}, func() {
						if !s.closed {
							s.loadBlocked(a)
						}
						a.info.refresh(jid)
					})
				})
			})
			row.Append(b)
			s.blockedBox.Append(row)
		}
	})
}

func (s *settingsUI) buildAccount(a *App) gtk.Widgetter {
	sc, box := sectionPage(i18n.T("Conta"))
	num := phoneOf(a.be.SelfJID())
	if a.be.SelfJID() == "" {
		num = i18n.T("nenhum aparelho pareado")
	}
	box.Append(settingRow(i18n.T("Número vinculado"), num, nil))
	box.Append(settingRow(i18n.T("Este computador"), i18n.T("Conectado como aparelho vinculado. As mensagens ficam guardadas só neste computador."), nil))
	out := gtk.NewButtonWithLabel(i18n.T("Desconectar"))
	out.AddCSSClass("secondary")
	out.AddCSSClass("danger")
	out.SetVAlign(gtk.AlignCenter)
	out.ConnectClicked(func() { a.app.ActivateAction("logout", nil) })
	box.Append(settingRow(i18n.T("Desconectar este aparelho"), i18n.T("Apaga a sessão; para voltar é preciso parear de novo."), out))
	return sc
}

func (s *settingsUI) buildAbout(a *App) gtk.Widgetter {
	sc, box := sectionPage(i18n.T("Sobre"))
	top := vbox(8, "about-top")
	top.Append(icon(model.AppID, 96))
	n := label(model.AppName, "about-name")
	n.SetXAlign(0.5)
	top.Append(n)
	ver := a.o.Version
	if ver == "" {
		ver = i18n.T("desenvolvimento")
	}
	v := label(fmt.Sprintf(i18n.T("Versão %s"), ver), "set-sub")
	v.SetXAlign(0.5)
	top.Append(v)
	box.Append(top)
	s.buildUpdates(a, box)
	for _, line := range []struct{ markup, class string }{
		{i18n.T("Cliente de WhatsApp desenvolvido em Go e GTK 4."), "set-title"},
		{i18n.T("Licença Apache 2.0"), "set-sub"},
		{fmt.Sprintf(i18n.T("Criado por %s"), `Mazzotti (<a href="https://github.com/mazzottti">@mazzottti</a>)`), "set-sub"},
	} {
		l := wrapped("", line.class)
		l.SetMarkup(line.markup)
		l.SetJustify(gtk.JustifyCenter)
		l.SetXAlign(0.5)
		box.Append(l)
	}
	return sc
}
