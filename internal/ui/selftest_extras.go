package ui

import (
	"errors"
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

// Autoteste dos recursos extras (rodada 3): grupos, contato, perfil, número,
// status, configurações, prévia de link. Roda contra o backend demo.

// yes confirma o diálogo de confirmação aberto.
func (t *uiTest) yes(what string) {
	t.wait("confirmação não apareceu: "+what, 2000, func() bool { return t.a.dlg.confirmOK != nil })
	t.do("", func() {
		if t.a.dlg.confirmOK != nil {
			t.a.dlg.confirmOK.Activate()
		}
	})
}

func (t *uiTest) toastHas(desc string, ms int, s string) {
	t.wait(desc+" (aviso esperado: "+s+")", ms, func() bool {
		return t.a.toast.rev.RevealChild() && strings.Contains(t.a.toast.lbl.Text(), s)
	})
}

// infoReady espera o painel de dados carregado para *jid (lido na hora da espera).
func (t *uiTest) infoReady(desc string, jid *string) {
	t.wait(desc, 4000, func() bool { p := t.a.info; return p.jid == *jid && p.loaded })
}

func (t *uiTest) member(jid string, admin *bool) bool {
	gi := t.a.info.gi
	if gi == nil {
		return false
	}
	for _, p := range gi.Participants {
		if p.JID == jid {
			if admin != nil {
				*admin = p.Admin
			}
			return true
		}
	}
	return false
}

func (t *uiTest) feeds() []model.StatusFeed {
	fs, _ := t.a.ex().StatusFeeds()
	return fs
}

func (t *uiTest) extras(active *bool) {
	a, h := t.a, t.h
	cv := a.chat
	c := cv.composer
	ex := a.ex()
	if ex == nil {
		t.ok(false, "o demo não implementa model.Extras")
		return
	}
	self := a.be.SelfJID()

	// --- nova conversa por número (CheckPhone) -------------------------------------
	t.do("nova conversa por número com WhatsApp", func() { a.showNewChat() })
	t.wait("campo de número não apareceu", 2500, func() bool { return a.dlg.newChatPhone != nil })
	t.do("", func() {
		a.dlg.newChatPhone.SetText("+55 11 91234-5678")
		a.dlg.newChatGo.Activate()
	})
	t.wait("número com WhatsApp não abriu a conversa", 3000, func() bool {
		return cv.jid == "5511912345678@s.whatsapp.net" && a.dlg.newChatWin == nil
	})
	t.do("número sem WhatsApp vira aviso", func() { a.showNewChat() })
	t.wait("campo de número não apareceu", 2500, func() bool { return a.dlg.newChatPhone != nil })
	t.do("", func() {
		a.dlg.newChatPhone.SetText("(11) 91234-5677")
		a.dlg.newChatGo.Activate()
	})
	t.toastHas("número sem WhatsApp não avisou", 3000, "não está no WhatsApp")
	t.do("", func() {
		t.ok(a.dlg.newChatWin != nil, "diálogo fechou com número sem WhatsApp")
		t.ok(a.lastError == "", "número sem WhatsApp virou erro: "+a.lastError)
		if a.dlg.newChatWin != nil {
			a.closeWindow(a.dlg.newChatWin)
		}
	})

	t.add(300, func() { t.report("extras: antes dos extras") })
	// --- criar grupo ------------------------------------------------------------------
	var gj string
	gname := "Grupo do autoteste"
	t.do("novo grupo: escolher participantes, nome, criar", func() { a.showNewGroup() })
	t.wait("lista do novo grupo não carregou", 2500, func() bool { return a.dlg.newGroup != nil && a.dlg.newGroup.pick != nil })
	t.do("", func() {
		u := a.dlg.newGroup
		u.pick.activate(0)
		u.pick.activate(1)
		t.ok(u.next.Sensitive(), "\"Avançar\" desligado com 2 selecionados")
		u.next.Activate()
	})
	t.wait("não passou para o nome do grupo", 1500, func() bool { return a.dlg.newGroup.stack.VisibleChildName() == "name" })
	t.do("", func() {
		u := a.dlg.newGroup
		u.name.SetText(gname)
		u.create.Activate()
	})
	t.wait("grupo criado não abriu", 4000, func() bool {
		if strings.HasSuffix(cv.jid, "@g.us") && a.chatName(cv.jid) == gname && a.dlg.newGroup == nil {
			gj = cv.jid
			return true
		}
		return false
	})
	t.noError("criar grupo")

	// --- dados do grupo ---------------------------------------------------------------
	t.do("dados do grupo: editar nome", func() {
		if ch := t.chat(gj); ch != nil {
			a.info.show(ch)
		}
	})
	t.infoReady("dados do grupo não carregaram", &gj)
	t.do("", func() {
		t.ok(a.info.selfAdmin, "criador do grupo não é admin")
		t.ok(len(a.info.gi.Participants) == 3, fmt.Sprintf("grupo novo com %d participantes (esperado 3)", len(a.info.gi.Participants)))
		a.info.nameEntry.SetText("Grupo renomeado")
		a.info.saveGroupName(gj, a.info.nameEntry.Text())
	})
	t.wait("nome do grupo não mudou", 3000, func() bool {
		p := a.info
		return p.loaded && p.gi != nil && p.gi.Name == "Grupo renomeado" && t.chat(gj).Name == "Grupo renomeado"
	})
	t.do("editar descrição", func() { a.info.saveGroupTopic(gj, "Descrição do autoteste") })
	t.wait("descrição não mudou", 3000, func() bool { return a.info.loaded && a.info.gi.Topic == "Descrição do autoteste" })

	var pj, pname string
	t.do("promover participante a admin", func() {
		for _, p := range a.info.gi.Participants {
			if p.JID != self && !p.Admin {
				pj, pname = p.JID, a.senderName(p.JID, "")
				break
			}
		}
		t.ok(pj != "", "nenhum participante comum no grupo novo")
		t.run(a.info.participantActions(gj, pj, pname, false), "Tornar admin do grupo")
	})
	t.wait("promover não virou admin", 3000, func() bool {
		var adm bool
		return a.info.loaded && t.member(pj, &adm) && adm
	})
	t.do("remover como admin", func() { t.run(a.info.participantActions(gj, pj, pname, true), "Remover como admin") })
	t.wait("rebaixar não tirou o admin", 3000, func() bool {
		adm := true
		return a.info.loaded && t.member(pj, &adm) && !adm
	})
	t.do("remover participante", func() {
		a.dlg.confirmOK = nil
		t.run(a.info.participantActions(gj, pj, pname, false), "Remover "+firstName(pname))
	})
	t.yes("remover participante")
	t.wait("remover não tirou o participante", 3000, func() bool { return a.info.loaded && !t.member(pj, nil) })
	t.do("adicionar participantes", func() { a.showAddParticipants(gj) })
	t.wait("lista de adicionar não carregou", 2500, func() bool { return a.dlg.addPeople != nil })
	t.do("", func() {
		p := a.dlg.addPeople
		i := p.index(pj)
		t.ok(i >= 0, "removido não aparece para adicionar")
		t.ok(p.index(self) < 0, "você aparece na lista de adicionar")
		p.activate(i)
		a.dlg.addPeopleBtn.Activate()
	})
	t.wait("adicionar não incluiu o participante", 3000, func() bool { return a.info.loaded && t.member(pj, nil) })

	t.do("configurações do grupo (só admins enviam)", func() { a.info.announce.SetActive(true) })
	t.wait("\"só admins enviam\" não gravou", 3000, func() bool {
		r, ok := a.be.(groupSettingsReader)
		if !ok {
			return false
		}
		ann, _ := r.GroupSettings(gj)
		return ann
	})

	var link1 string
	t.do("link de convite", func() { a.showInvite(gj) })
	t.wait("link de convite não carregou", 3000, func() bool {
		u := a.dlg.invite
		return u != nil && strings.HasPrefix(u.cur, "https://chat.whatsapp.com/") && u.copy.Sensitive()
	})
	t.do("copiar e redefinir o link", func() {
		u := a.dlg.invite
		link1 = u.cur
		u.copy.Activate()
	})
	t.toastHas("copiar o link não avisou", 1500, "Link copiado")
	t.do("", func() {
		a.dlg.confirmOK = nil
		a.dlg.invite.reset.Activate()
	})
	t.yes("redefinir link")
	t.wait("redefinir não trocou o link", 3000, func() bool {
		u := a.dlg.invite
		return u != nil && u.cur != "" && u.cur != link1
	})
	t.do("", func() { a.closeWindow(a.dlg.invite.win) })

	t.do("mensagens temporárias: 24 horas", func() { a.info.setEphemeral(gj, 86400) })
	t.wait("temporizador não ligou (ícone no cabeçalho)", 3000, func() bool {
		return a.ephem[gj] == 86400 && cv.jid == gj && cv.hEph.Visible() && a.info.ephSub.Text() == "24 horas"
	})
	t.do("desligar temporizador", func() { a.info.setEphemeral(gj, 0) })
	t.wait("temporizador não desligou", 3000, func() bool { return a.ephem[gj] == 0 && !cv.hEph.Visible() })

	t.do("limpar conversa", func() {
		t.ok(t.last(gj) != nil, "grupo novo sem mensagens de sistema")
		a.dlg.confirmOK = nil
		a.info.clearChat(gj)
	})
	t.yes("limpar conversa")
	t.wait("limpar conversa não apagou as mensagens", 3000, func() bool {
		return t.last(gj) == nil && cv.jid == gj && len(cv.rows) == 0 && t.chat(gj) != nil
	})
	t.do("sair do grupo", func() {
		a.dlg.confirmOK = nil
		a.info.leaveGroup(gj)
	})
	t.yes("sair do grupo")
	t.toastHas("sair do grupo não avisou", 3000, "Você saiu do grupo")
	t.wait("ainda membro depois de sair", 3000, func() bool { return a.info.loaded && !t.member(self, nil) })
	t.noError("dados do grupo")

	t.add(300, func() { t.report("extras: grupos") })
	// --- entrar por link ----------------------------------------------------------------
	t.do("entrar em grupo pelo link de convite", func() { a.showJoinLink() })
	t.do("", func() {
		a.dlg.join.entry.SetText("https://chat.whatsapp.com/CodigoDesconhecido123")
		a.dlg.join.btn.Activate()
	})
	t.wait("entrar pelo link não abriu o grupo", 3000, func() bool {
		return a.dlg.join == nil && strings.HasSuffix(cv.jid, "@g.us") && cv.jid != gj
	})
	t.noError("entrar pelo link")

	// --- convite de grupo recebido por mensagem -------------------------------------------
	var inv *model.Message
	linked := ""
	t.do("convite de grupo: cartão com botão de entrar", func() {
		linked = cv.jid
		inv = t.find(model.TypeText, func(m *model.Message) bool { return strings.Contains(m.Extra, `"invite"`) })
		t.ok(inv != nil, "a demonstração não tem mensagem de convite de grupo")
		if inv != nil {
			a.openChat(inv.ChatJID, inv)
		}
	})
	t.wait("o convite não apareceu na conversa", 3000, func() bool {
		return inv != nil && cv.byID[inv.ID] != nil && !cv.loading
	})
	t.do("", func() {
		b := findButton(cv.byID[inv.ID].bubble, "Entrar no grupo")
		t.ok(b != nil && b.Sensitive(), "o convite não mostra o botão de entrar")
		if b != nil {
			b.Emit("clicked") // direto: Activate espera a animação e o balão pode ser redesenhado antes
		}
	})
	t.wait("aceitar o convite não abriu o grupo", 3000, func() bool {
		return strings.HasSuffix(cv.jid, "@g.us") && cv.jid != inv.ChatJID && cv.jid != linked
	})
	t.noError("convite de grupo")

	// --- marcação por identificador oculto: o nome chega ao consultar o grupo ---------------
	var hid *model.Message
	t.do("marcação por identificador oculto mostra o nome", func() {
		hid = t.find(model.TypeText, func(m *model.Message) bool { return len(m.Mentions) == 1 && m.Mentions[0] == "99887766554433@lid" })
		t.ok(hid != nil, "a demonstração não tem marcação por identificador oculto")
		if hid != nil {
			a.openChat(hid.ChatJID, hid)
		}
	})
	t.wait("a marcação continuou mostrando o identificador", 4000, func() bool {
		if hid == nil || cv.byID[hid.ID] == nil {
			return false
		}
		l := selectableLabel(cv.byID[hid.ID].bubble)
		return l != nil && strings.Contains(l.Text(), "@Tiago Nunes") && !strings.Contains(l.Text(), "99887766554433")
	})
	t.noError("marcação por identificador oculto")

	// --- contato: temporizador, bloquear ------------------------------------------------
	var rj string
	t.do("contato: dados, bloquear, desbloquear", func() {
		cs, _ := a.st.Chats(false)
		for _, ch := range cs {
			if ch.Name == "Rafael Oliveira" {
				rj = ch.JID
			}
		}
		t.ok(rj != "", "Rafael não está na lista")
		a.openChat(rj, nil)
		if ch := t.chat(rj); ch != nil {
			a.info.show(ch)
		}
	})
	t.infoReady("dados do contato não carregaram", &rj)
	t.wait("perfil do contato não carregou", 3000, func() bool { return a.info.prof != nil && a.info.prof.JID == rj })
	t.do("", func() {
		t.ok(a.ephem[rj] == 86400 && cv.hEph.Visible(), "temporizador do contato (24 h) não aparece no cabeçalho")
		a.dlg.confirmOK = nil
		a.info.toggleBlock(rj)
	})
	t.yes("bloquear")
	t.wait("bloquear não gravou", 3000, func() bool { return a.info.prof.Blocked && strings.HasPrefix(a.info.blockLbl.Text(), "Desbloquear") })
	t.do("", func() {
		a.dlg.confirmOK = nil
		a.info.toggleBlock(rj)
	})
	t.yes("desbloquear")
	t.wait("desbloquear não gravou", 3000, func() bool { return !a.info.prof.Blocked && strings.HasPrefix(a.info.blockLbl.Text(), "Bloquear") })
	t.do("contato: temporizador 7 dias", func() { a.info.setEphemeral(rj, 604800) })
	t.wait("temporizador do contato não mudou", 3000, func() bool { return a.ephem[rj] == 604800 && a.info.ephSub.Text() == "7 dias" })
	t.do("", func() { a.info.hide() })
	t.noError("dados do contato")

	t.add(300, func() { t.report("extras: contato") })
	// --- perfil ---------------------------------------------------------------------------
	t.do("perfil: nome e recado", func() { a.showProfile() })
	t.wait("perfil não carregou", 3000, func() bool { return a.dlg.profile != nil && a.dlg.profile.loaded })
	t.do("", func() {
		u := a.dlg.profile
		t.ok(u.name.MaxLength() == 25 && u.about.MaxLength() == 139, "limites de nome/recado errados")
		u.name.SetText("Autoteste")
		u.saveName()
	})
	t.toastHas("nome não foi salvo", 3000, "Nome atualizado")
	t.do("", func() {
		a.dlg.profile.about.SetText("Recado do autoteste")
		a.dlg.profile.saveAbt()
	})
	t.toastHas("recado não foi salvo", 3000, "Recado atualizado")
	t.do("reabrir o perfil", func() {
		a.dlg.profile.panel.close()
		a.showProfile()
	})
	t.wait("perfil não guardou nome/recado", 3000, func() bool {
		u := a.dlg.profile
		return u != nil && u.loaded && u.name.Text() == "Autoteste" && u.about.Text() == "Recado do autoteste"
	})
	t.do("", func() { a.dlg.profile.panel.close() })
	t.noError("perfil")

	t.add(300, func() { t.report("extras: perfil") })
	// --- status -------------------------------------------------------------------------
	var sv *statusViewer
	var sender string
	var shown int
	t.do("status: lista", func() { a.showStatus() })
	t.wait("lista de status vazia", 2500, func() bool { return a.dlg.status != nil && len(a.dlg.status.feeds) > 0 })
	t.do("abrir um status não visto", func() {
		l := a.dlg.status
		for i := range l.feeds {
			f := &l.feeds[i]
			if f.SenderJID != self && feedUnseen(f) && f.Items[0].Type == model.TypeText {
				sender = f.SenderJID
				a.openStatusViewer(l.feeds, i, 0)
				break
			}
		}
		t.ok(sender != "", "sem feed não visto começando por texto")
		sv = a.dlg.statusView
	})
	t.wait("status visto não foi marcado", 3000, func() bool {
		for _, f := range t.feeds() {
			if f.SenderJID == sender {
				return f.Items[0].Seen
			}
		}
		return false
	})
	t.do("pausar (espaço)", func() {
		shown = sv.shown
		sv.key(gdk.KEY_space)
	})
	var el float64
	t.add(300, func() { el = sv.elapsed })
	t.add(600, func() {
		t.ok(sv.paused && sv.elapsed == el, "pausa não parou o tempo")
		t.ok(sv.bars[0].Fraction() > 0, "barra de progresso parada no zero")
		sv.key(gdk.KEY_space)
	})
	t.wait("avanço automático (texto ~5 s) não aconteceu", 7000, func() bool { return sv.shown > shown })
	t.wait("imagem do status não baixou", 4000, func() bool {
		_, it := sv.cur()
		return !sv.loading && fileExists(it.MediaPath) && sv.tex != nil
	})
	t.do("voltar (←) e avançar (→)", func() {
		ii := sv.ii
		sv.key(gdk.KEY_Left)
		t.ok(sv.ii == ii-1, "← não voltou")
		sv.key(gdk.KEY_Right)
		t.ok(sv.ii == ii, "→ não avançou")
	})
	t.do("responder ao status", func() { sv.replyTo() })
	t.wait("responder não abriu a conversa com a citação", 3000, func() bool {
		return cv.jid == sender && strings.HasPrefix(c.text(), "> Status:") && sv.closed && a.dlg.status == nil
	})
	t.do("", func() {
		t.ok(sv.tex == nil && sv.tick == 0, "visualizador fechado segurou textura/temporizador")
		c.setText("")
	})
	t.do("publicar status de texto", func() {
		a.showStatus()
		a.showTextStatus()
		a.dlg.textStatus.buf.SetText("Status do autoteste")
		a.dlg.textStatus.publish()
	})
	t.toastHas("status de texto não publicado", 3000, "Status publicado")
	t.wait("lista de status não mostrou o novo (EvStatus)", 3000, func() bool {
		l := a.dlg.status
		if l == nil {
			return false
		}
		for _, f := range l.feeds {
			if f.SenderJID == self {
				it := f.Items[len(f.Items)-1]
				return it.Text == "Status do autoteste" && strings.Contains(it.Extra, "#")
			}
		}
		return false
	})
	t.do("publicar com erro vira aviso", func() {
		h.FailNext("statuspost", errors.New("falha simulada"))
		a.showTextStatus()
		a.dlg.textStatus.buf.SetText("vai falhar")
		a.dlg.textStatus.publish()
	})
	t.wait("erro ao publicar não virou aviso", 3000, func() bool {
		return strings.HasPrefix(a.lastError, "Não foi possível publicar o status")
	})
	t.do("", func() {
		t.ok(a.dlg.textStatus != nil, "editor fechou depois do erro")
		a.lastError = ""
		if a.dlg.textStatus != nil {
			a.closeWindow(a.dlg.textStatus.win)
		}
	})
	t.do("publicar status de imagem com legenda", func() {
		p := filepath.Join(t.tmp, "status.png")
		_ = writePNG(p, 320, 480, color.RGBA{200, 0, 0, 255})
		u := a.showMediaStatus(p)
		u.caption.SetText("Foto do autoteste")
		u.publish()
	})
	t.toastHas("status de imagem não publicado", 3000, "Status publicado")
	t.do("", func() {
		if a.dlg.status != nil {
			a.dlg.status.panel.close()
		}
	})
	t.noError("status")

	t.add(300, func() { t.report("extras: status") })
	// --- configurações --------------------------------------------------------------------
	var theme0 string
	t.do("configurações: tema escuro", func() {
		theme0 = a.theme.forced
		a.showSettings("appearance")
		a.dlg.settings.theme["dark"].SetActive(true)
	})
	t.wait("tema escuro não aplicou", 1500, func() bool {
		return a.theme.dark && a.win.HasCSSClass("theme-dark") && a.setting(model.SetTheme, "") == "dark"
	})
	t.do("configurações: painel na coluna esquerda", func() {
		st := a.dlg.settings
		p := a.topPanel()
		t.ok(p != nil && p == st.panel && p.kind == "settings" && a.left.VisibleChildName() == p.name, "configurações não abriram como painel da coluna esquerda")
		t.ok(a.rail.active == "settings", "trilho não destacou Configurações: "+a.rail.active)
		t.ok(st.current == "appearance" && p.title.Text() == "Aparência" && p.back.Visible(), "seção Aparência sem título/seta de voltar")
	})
	t.do("tema claro", func() { a.dlg.settings.theme["light"].SetActive(true) })
	t.add(100, func() {
		st := a.dlg.settings
		t.ok(st.saveMsg.Text() == "Alteração salva", "rodapé das configurações não confirmou o salvamento")
		t.ok(st.foot.HasCSSClass("saved") && st.saveIcon.Visible() && st.foot.Visible(), "pé do painel não destacou o salvamento")
	})
	t.wait("tema claro não aplicou", 1500, func() bool {
		return !a.theme.dark && a.win.HasCSSClass("theme-light") && a.setting(model.SetTheme, "") == "light"
	})
	// Automático: segue a preferência do sistema, sem repetir a troca (no GTK 4.24 travava)
	gs := gtk.SettingsGetDefault()
	t.do("tema automático segue o sistema", func() {
		a.dlg.settings.theme[""].SetActive(true)
		t.ok(!a.theme.override && a.theme.dark == systemDark(), "Automático não voltou à preferência do sistema")
		gs.SetObjectProperty(colorScheme, gtk.InterfaceColorSchemeDark)
		t.ok(a.theme.dark && a.win.HasCSSClass("theme-dark"), "Automático não escureceu com o sistema")
		gs.SetObjectProperty(colorScheme, gtk.InterfaceColorSchemeLight)
		t.ok(!a.theme.dark && a.win.HasCSSClass("theme-light"), "Automático não clareou com o sistema")
		gs.ResetProperty(colorScheme)
	})
	// barra e botões da janela: continuam os do tema do sistema depois da troca clara/escura
	t.do("tema do sistema mantido na troca", func() {
		const name = "gtk-theme-name"
		if _, err := os.Stat("/usr/share/themes/Yaru-dark/gtk-4.0"); err != nil {
			return // só confere onde há um tema com recursos próprios
		}
		barHeight := func() int {
			_, h, _, _ := gtk.NewHeaderBar().Measure(gtk.OrientationVertical, -1)
			return h
		}
		theme := gs.ObjectProperty(name)
		gs.SetObjectProperty(name, "Yaru-dark")
		want := barHeight()
		for _, v := range []gtk.InterfaceColorScheme{gtk.InterfaceColorSchemeDark, gtk.InterfaceColorSchemeDark, gtk.InterfaceColorSchemeLight} {
			gs.SetObjectProperty(colorScheme, v)
			t.ok(barHeight() == want, fmt.Sprintf("barra da janela perdeu o tema do sistema: %d px (esperado %d)", barHeight(), want))
		}
		gs.ResetProperty(colorScheme)
		gs.SetObjectProperty(name, theme)
	})
	t.do("idioma: escolher inglês oferece o reinício", func() {
		st := a.dlg.settings
		st.open("language")
		t.ok(st.current == "language" && st.appLang[""].Active(), "seção Idioma não abriu no Automático")
		st.appLang[i18n.EN].SetActive(true)
		t.ok(a.setting(model.SetAppLang, "") == i18n.EN && findText(st.langBox, "Restart now") && !st.langNote.Visible(), "inglês não ofereceu o reinício")
		st.appLang[""].SetActive(true)
		t.ok(a.setting(model.SetAppLang, "") == "" && (st.langBox.FirstChild() == nil) == (i18n.SystemLang() == i18n.Lang()), "Automático não desfez a oferta de reinício")
		st.open("appearance")
	})
	var bubble0 string
	t.do("balão enviado azul", func() {
		bubble0 = a.theme.bubble
		a.dlg.settings.bubble["blue"].SetActive(true)
	})
	t.wait("balão azul não aplicou", 1500, func() bool {
		return a.theme.pal.OutBubble == bubbleBlue && a.theme.pal.OutLight && a.setting(model.SetBubbleColor, "") == "blue"
	})
	t.do("balão enviado verde", func() { a.dlg.settings.bubble[""].SetActive(true) })
	t.wait("balão verde não aplicou", 1500, func() bool {
		return a.theme.pal.OutBubble != bubbleBlue && !a.theme.pal.OutLight && a.setting(model.SetBubbleColor, "") == ""
	})
	t.do("restaura a cor do balão", func() { a.dlg.settings.bubble[bubble0].SetActive(true) })
	t.do("notificações desligadas não notificam", func() {
		a.dlg.settings.notify.SetActive(false)
		t.ok(a.setting(model.SetNotify, "") == "0", "SetNotify não gravou 0")
		t.notes = nil
		*active = false
		h.Incoming(stFamilia, "5511987650001@s.whatsapp.net", "autoteste: notificação desligada")
	})
	t.add(800, func() {
		t.ok(len(t.notes) == 0, "notificou com as notificações desligadas")
		a.dlg.settings.notify.SetActive(true)
		a.dlg.settings.notifyPrev.SetActive(false)
		h.Incoming(stFamilia, "5511987650001@s.whatsapp.net", "autoteste: sem prévia")
	})
	t.wait("notificação religada não notificou", 2500, func() bool { return len(t.notes) == 1 })
	t.do("", func() {
		if len(t.notes) > 0 {
			t.ok(!strings.Contains(t.notes[0], "sem prévia"), "prévia apareceu com a prévia desligada: "+t.notes[0])
		}
		a.dlg.settings.notifyPrev.SetActive(true)
		*active = true
	})
	t.do("Enter envia desligado: Enter quebra a linha", func() {
		a.dlg.settings.enterSends.SetActive(false)
		t.ok(a.setting(model.SetEnterSends, "") == "0", "SetEnterSends não gravou 0")
		c.setText("linha 1")
		n := len(cv.rows)
		t.ok(c.onKey(gdk.KEY_Return, 0), "Enter não foi tratado")
		t.ok(strings.Contains(c.text(), "\n") && len(cv.rows) == n, "Enter enviou com \"Enter envia\" desligado")
		a.dlg.settings.enterSends.SetActive(true)
		c.setText("")
	})
	t.do("idioma, download, cache", func() {
		s := a.dlg.settings
		s.open("chats")
		selectChoice(langChoices, s.lang, "en")
		selectChoice(autoDLChoices, s.autoDL, "images")
		selectChoice(cacheChoices, s.cache, "1000")
		t.ok(a.setting(model.SetWhisperLang, "") == "en", "SetWhisperLang não gravou")
		t.ok(a.setting(model.SetAutoDownload, "") == "images", "SetAutoDownload não gravou")
		t.ok(a.setting(model.SetCacheMaxMB, "") == "1000", "SetCacheMaxMB não gravou")
		selectChoice(langChoices, s.lang, "auto")
	})
	var tr0 int
	var vj string
	t.do("transcrição automática (uma por vez)", func() {
		m := t.find(model.TypeVoice, func(m *model.Message) bool { return !m.FromMe && m.Transcript == "" })
		t.ok(m != nil, "sem áudio recebido sem transcrição")
		if m != nil {
			vj = m.ChatJID
		}
		tr0, _ = h.Calls("transcribe")
		a.dlg.settings.autoTrans.SetActive(true)
		t.ok(a.setting(model.SetAutoTranscribe, "") == "1", "SetAutoTranscribe não gravou 1")
		a.openChat(vj, nil)
	})
	t.wait("transcrição automática não transcreveu", 5000, func() bool { n, _ := h.Calls("transcribe"); return n > tr0 })
	t.add(200, func() {
		_, mx := h.Calls("transcribe")
		t.ok(mx <= 1, fmt.Sprintf("transcrições simultâneas: %d (limite 1)", mx))
		a.dlg.settings.autoTrans.SetActive(false)
		a.trQueue = a.trQueue[:0]
	})
	t.do("privacidade", func() { a.dlg.settings.open("privacy") })
	t.wait("privacidade não carregou", 3000, func() bool { s := a.dlg.settings; return s.privLoaded && s.priv["last"] != nil })
	var sp0 int
	t.do("", func() {
		sp0, _ = h.Calls("setprivacy")
		s := a.dlg.settings
		selectChoice(privAll, s.priv["last"], "none")
		s.readRcpt.SetActive(false)
		t.ok(a.setting(model.SetReadReceipts, "") == "0", "SetReadReceipts não gravou 0")
	})
	t.wait("privacidade não gravou", 3000, func() bool { n, _ := h.Calls("setprivacy"); return n >= sp0+2 })
	t.wait("lista de bloqueados vazia", 3000, func() bool { return a.dlg.settings.blockedBox.FirstChild() != nil })
	t.do("", func() {
		a.dlg.settings.readRcpt.SetActive(true)
		a.dlg.settings.theme[theme0].SetActive(true)
	})
	var view0 uintptr
	t.do("configurações: voltar leva à lista de seções", func() {
		view0 = objPtr(a.sidebar.view)
		st := a.dlg.settings
		st.panel.goBack()
		t.ok(st.current == "home" && !st.panel.back.Visible() && st.panel.title.Text() == "Configurações", "voltar não levou à tela inicial")
		n := 0
		for r := st.nav.RowAtIndex(0); r != nil; r = st.nav.RowAtIndex(n) {
			n++
		}
		t.ok(n == len(st.keys) && n >= 7, fmt.Sprintf("tela inicial com %d seções (esperado %d)", n, len(st.keys)))
		st.nav.RowAtIndex(len(st.keys) - 1).Activate()
		t.ok(st.current == "about", "clicar na seção não abriu Sobre")
	})
	t.do("configurações → perfil empilha e volta", func() {
		st := a.dlg.settings
		st.open("home")
		st.nav.RowAtIndex(0).Activate()
		p := a.topPanel()
		t.ok(p != nil && p.kind == "profile" && p.back.Visible() && len(a.panels) == 2, "perfil não abriu empilhado sobre as configurações")
		t.ok(a.rail.active == "settings", "trilho perdeu o destaque das configurações")
		t.ok(a.onEscape(), "Esc não foi tratado no perfil")
		t.ok(a.topPanel() == st.panel && a.dlg.profile == nil, "Esc no perfil não voltou às configurações")
	})
	t.add(600, func() { a.dlg.settings.panel.close() })
	t.add(100, func() {
		t.ok(a.dlg.settings == nil && len(a.panels) == 0 && a.left.VisibleChildName() == "chats", "fechar configurações não voltou à lista")
		t.ok(objPtr(a.sidebar.view) == view0 && a.sidebar.view.Parent() != nil, "lista de conversas foi recriada ao trocar de painel")
	})
	t.do("trilho: Arquivadas e Conversas", func() {
		a.rail.btns["archived"].Emit("clicked")
		t.ok(a.sidebar.archived && a.rail.active == "archived", "trilho não abriu as arquivadas")
		a.rail.btns["chats"].Emit("clicked")
		t.ok(!a.sidebar.archived && a.rail.active == "chats", "trilho não voltou às conversas")
	})
	t.do("trilho: foto abre o perfil; Status abre o painel", func() {
		a.rail.btns["me"].Emit("clicked")
		t.ok(a.dlg.profile != nil && a.rail.active == "me" && !a.dlg.profile.panel.back.Visible(), "foto do trilho não abriu o perfil")
		a.rail.btns["status"].Emit("clicked")
		t.ok(a.dlg.status != nil && a.dlg.profile == nil && a.rail.active == "status" && len(a.panels) == 1, "Status do trilho não substituiu o perfil")
		a.rail.btns["settings"].Emit("clicked")
		t.ok(a.dlg.settings != nil && a.dlg.status == nil && a.dlg.settings.current == "home", "Configurações do trilho não abriu a tela inicial")
		a.rail.btns["chats"].Emit("clicked")
		t.ok(len(a.panels) == 0 && a.dlg.settings == nil, "Conversas não fechou os painéis")
	})
	t.noError("configurações")

	t.add(300, func() { t.report("extras: configurações") })
	// --- prévia de link -------------------------------------------------------------------
	var lp0 int
	t.do("prévia de link: aparece", func() {
		lp0, _ = h.Calls("linkpreview")
		a.openChat(stEquipe, nil)
	})
	t.add(300, func() {
		c.setText("olha https://exemplo.com.br/a")
		c.setText("olha https://exemplo.com.br/ab")
		c.setText("olha https://exemplo.com.br/abc")
	})
	t.wait("cartão da prévia não apareceu", 4000, func() bool { return c.lp.shown && c.lp.rev.RevealChild() })
	t.do("prévia some sem link", func() {
		n, mx := h.Calls("linkpreview")
		t.ok(n-lp0 == 1 && mx <= 1, fmt.Sprintf("prévia: %d pedidos (máx. simultâneos %d); esperado 1 com debounce", n-lp0, mx))
		c.setText("sem link agora")
	})
	t.wait("prévia não sumiu", 2000, func() bool { return !c.lp.rev.RevealChild() })
	t.do("", func() { c.setText("") })
	t.noError("prévia de link")

	// --- janelas abertas ao desconectar ----------------------------------------------------
	t.do("desconectar fecha as janelas auxiliares", func() {
		a.showSettings("account")
		a.closeAuxWindows()
	})
	t.add(300, func() { t.ok(a.dlg.settings == nil, "configurações ficaram abertas ao desconectar") })
}

// pairByCode: tela de pareamento → número → código de 8 caracteres.
func (t *uiTest) pairByCode() {
	a := t.a
	t.do("pareamento por código", func() {
		a.pair.showPhone()
		a.pair.phone.SetText("+55 11 98765-4321")
		a.pair.requestCode()
	})
	t.wait("código de pareamento não apareceu", 3000, func() bool {
		s := a.pair.code.Text()
		return a.pair.left.VisibleChildName() == "code" && len(s) == 9 && s[4] == '-'
	})
	t.do("voltar ao QR", func() { a.pair.showQR() })
	t.add(100, func() { t.ok(a.pair.left.VisibleChildName() == "qr", "não voltou ao QR") })
}

// findText procura, na subárvore de w, um rótulo com o texto exato s.
func findText(w gtk.Widgetter, s string) bool {
	if w == nil {
		return false
	}
	if l, ok := w.(*gtk.Label); ok && l.Text() == s {
		return true
	}
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if findText(c, s) {
			return true
		}
	}
	return false
}

// albums confere o agrupamento de fotos/vídeos em álbum na Família (dados do demo):
// 4 recebidas agrupam, 3 não, 6 enviadas mostram "+3", clique abre o visualizador, e
// mensagens novas/apagadas refazem o grupo.
func (t *uiTest) albums() {
	a, h := t.a, t.h
	cv := a.chat
	const pai, carla, mae = "5511987650013@s.whatsapp.net", "5511987650002@s.whatsapp.net", "5511987650001@s.whatsapp.net"
	var a4, a6 *msgRow
	t.do("álbum: abre a Família no fim", func() { a.openChat(stFamilia, nil) })
	t.wait("Família não abriu no fim", 3000, func() bool { return cv.jid == stFamilia && !cv.hasNewer && len(cv.rows) > 0 })
	t.do("álbum: 4 fotos recebidas agrupam; 6 enviadas mostram \"+3\"; 3 não agrupam", func() {
		for _, r := range cv.rows {
			if len(r.album) == 4 && r.m.SenderJID == pai {
				a4 = r
			}
			if len(r.album) == 6 && r.m.FromMe {
				a6 = r
			}
		}
		t.ok(a4 != nil, "álbum de 4 fotos recebidas não se formou")
		t.ok(a6 != nil, "álbum de 6 fotos enviadas não se formou")
		for _, g := range []*msgRow{a4, a6} {
			if g == nil {
				continue
			}
			t.ok(g.row.Visible() && len(g.cells) == 4, fmt.Sprintf("líder do álbum: visível=%v células=%d", g.row.Visible(), len(g.cells)))
			hidden := true
			for _, mr := range g.album[1:] {
				hidden = hidden && !mr.row.Visible() && mr.albumHead == g && cv.byID[mr.m.ID] == mr
			}
			t.ok(hidden, "membros do álbum não estão ocultos/ligados à líder")
		}
		if a6 != nil {
			t.ok(findText(a6.row, "+3"), "álbum de 6 sem \"+3\" na quarta célula")
			t.ok(a6.album[5].tk != nil, "álbum enviado sem tiques da última mensagem")
		}
		if a4 != nil {
			t.ok(!findText(a4.row, "+0") && !findText(a4.row, "+1"), "álbum de 4 com \"+N\" indevido")
			// reações dos itens somadas sob o álbum (1 + 2)
			t.ok(findText(a4.row, "3"), "pílula de reações do álbum não soma as dos itens")
		}
		// as 3 fotos da Carla seguidas: cada uma no seu balão
		run := 0
		for _, r := range cv.rows {
			if r.m.Type == model.TypeImage && r.m.SenderJID == carla && r.m.Text == "" {
				run++
				t.ok(r.album == nil && r.albumHead == nil && r.row.Visible(), "sequência de 3 fotos agrupou")
			}
		}
		t.ok(run >= 3, fmt.Sprintf("sequência de 3 fotos da Carla não encontrada (%d)", run))
		// botão direito numa célula age sobre a mídia dela
		if a4 != nil && len(a4.cells) == 4 {
			b, ok := a4.cells[2].ComputeBounds(a4.bubble)
			if ok {
				x, y := float64(b.X()+b.Width()/2), float64(b.Y()+b.Height()/2)
				t.ok(cellAt(a4.bubble, a4.cells, a4.album, x, y) == a4.album[2], "botão direito na 3ª célula não acha a 3ª mídia")
			} else {
				t.ok(false, "sem geometria da célula do álbum")
			}
		}
	})
	t.do("álbum: clique na 2ª célula abre o visualizador nela", func() {
		if a4 != nil && len(a4.cellOpen) == 4 {
			a4.cellOpen[1]()
		}
	})
	t.wait("clique na célula não abriu o visualizador na mídia dela", 4000, func() bool {
		v := a.dlg.viewer
		return a4 != nil && v != nil && v.m.ID == a4.album[1].m.ID && v.tex != nil
	})
	t.wait("mídia baixada pela célula não apareceu na grade", 2500, func() bool {
		return a4 != nil && !a4.dead && fileExists(a4.album[1].m.MediaPath) && cv.dl[a4.album[1].m.ID] == dlNone
	})
	t.do("álbum: \"+3\" abre a 4ª mídia", func() {
		if v := a.dlg.viewer; v != nil {
			v.close()
		}
		if a6 != nil && len(a6.cellOpen) == 4 {
			a6.cellOpen[3]()
		}
	})
	t.wait("\"+3\" não abriu a 4ª mídia", 4000, func() bool {
		v := a.dlg.viewer
		return a6 != nil && v != nil && v.m.ID == a6.album[3].m.ID && v.tex != nil
	})
	t.do("álbum: ir para mensagem oculta destaca o álbum", func() {
		if v := a.dlg.viewer; v != nil {
			v.close()
		}
		if a6 != nil {
			cv.scrollToMessage(a6.album[4].m.ID)
			t.ok(a6.bubble != nil && a6.bubble.HasCSSClass("flash"), "ir para mídia do álbum não destacou o álbum")
		}
	})
	// dinâmico: chegam 4 fotos (a 4ª forma o álbum), uma é apagada (volta a 3 avulsas)
	var ids []string
	for k := 0; k < 4; k++ {
		k := k
		t.do(fmt.Sprintf("álbum: chega a foto %d", k+1), func() {
			m := &model.Message{ChatJID: stFamilia, ID: fmt.Sprintf("ALBUMTESTE%d", k), SenderJID: mae, SenderName: "Mãe",
				TS: time.Now().Unix(), Type: model.TypeImage, Width: 800, Height: 600, Mime: "image/jpeg"}
			if _, err := a.st.PutMessage(m, true, false); err != nil {
				t.ok(false, "gravar foto de teste: "+err.Error())
				return
			}
			ids = append(ids, m.ID)
			h.Inject(model.EvMessageNew{ChatJID: stFamilia, ID: m.ID})
		})
		t.wait("foto nova não apareceu", 2000, func() bool { return len(ids) == k+1 && cv.byID[ids[k]] != nil })
		if k == 2 {
			t.do("", func() {
				r := cv.byID[ids[0]]
				t.ok(r != nil && r.album == nil && r.albumHead == nil, "3 fotos novas agruparam")
			})
		}
	}
	t.do("", func() {
		r := cv.byID[ids[0]]
		t.ok(r != nil && len(r.album) == 4 && !cv.byID[ids[3]].row.Visible(), "4ª foto nova não formou o álbum")
		_ = a.st.DeleteMessage(stFamilia, ids[1])
		h.Inject(model.EvMessageChanged{ChatJID: stFamilia, ID: ids[1], Deleted: true})
	})
	t.wait("apagar uma foto do álbum não desfez o grupo", 2000, func() bool {
		for _, id := range []string{ids[0], ids[2], ids[3]} {
			r := cv.byID[id]
			if r == nil || r.album != nil || r.albumHead != nil || !r.row.Visible() {
				return false
			}
		}
		return cv.byID[ids[1]] == nil
	})
	t.do("", func() {
		for _, id := range []string{ids[0], ids[2], ids[3]} {
			_ = a.st.DeleteMessage(stFamilia, id)
			h.Inject(model.EvMessageChanged{ChatJID: stFamilia, ID: id, Deleted: true})
		}
	})
	t.noError("álbum")
}
