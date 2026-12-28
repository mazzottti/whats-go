package ui

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

// Painel "Dados do contato" / "Dados do grupo" com os recursos extras: recado, grupos em
// comum, mídia da conversa, mensagens temporárias, bloquear, limpar; no grupo, edição de
// nome/descrição/foto, participantes, convite, configurações e sair.

type partRow struct {
	row  *gtk.Box
	jid  string
	name string
}

// groupSettingsReader é opcional (o demo oferece): estado atual de announce/locked.
type groupSettingsReader interface {
	GroupSettings(jid string) (announce, locked bool)
}

// textStatusBG é opcional (o demo oferece): status de texto com a cor escolhida.
type textStatusBG interface {
	PostTextStatusBG(ctx context.Context, text, bg string) error
}

func (p *infoPanel) show(c *model.Chat) {
	a := p.a
	p.clear()
	p.jid = c.JID
	p.gen++
	if c.IsGroup {
		p.title.SetText(i18n.T("Dados do grupo"))
	} else {
		p.title.SetText(i18n.T("Dados do contato"))
	}
	if a.ex() == nil {
		p.showBasic(c)
		return
	}
	if c.IsGroup {
		p.showGroup(c)
	} else {
		p.showContact(c)
	}
	p.rev.SetRevealChild(true)
}

// refresh redesenha o painel se ele mostra jid (depois de uma alteração).
func (p *infoPanel) refresh(jid string) {
	delete(p.groups, jid)
	if p.a.chat.jid == jid && isGroupJID(jid) {
		p.fetchGroup(jid)
	}
	if !p.visible() || p.jid != jid {
		return
	}
	if c, _ := p.a.st.Chat(jid); c != nil {
		p.show(c)
	}
}

// infoRow é uma linha clicável com ícone, título, subtítulo e um widget à direita.
func infoRow(iconName, title string, sub *gtk.Label, trailing gtk.Widgetter, onClick func()) *gtk.Box {
	row := hbox(14, "info-row")
	if iconName != "" {
		im := icon(iconName, 18, "dim")
		im.SetVAlign(gtk.AlignCenter)
		row.Append(im)
	}
	col := vbox(1)
	col.SetHExpand(true)
	col.SetVAlign(gtk.AlignCenter)
	col.Append(wrapped(title, "info-value"))
	if sub != nil {
		sub.SetWrap(true) // sem quebra, um subtítulo longo alargaria o painel inteiro
		sub.SetWrapMode(pango.WrapWordChar)
		col.Append(sub)
	}
	row.Append(col)
	if trailing != nil {
		row.Append(trailing)
	}
	if onClick != nil {
		clickable(row, onClick)
	}
	return row
}

// infoAction é um botão de ação (vermelho se danger). Devolve o rótulo para trocar o texto.
func infoAction(text, iconName string, danger bool, fn func()) (*gtk.Button, *gtk.Label) {
	b := gtk.NewButton()
	b.AddCSSClass("flat")
	b.AddCSSClass("info-action")
	if !danger {
		b.AddCSSClass("neutral")
	}
	row := hbox(14)
	row.Append(icon(iconName, 18))
	l := label(text)
	row.Append(l)
	b.SetChild(row)
	b.ConnectClicked(fn)
	return b, l
}

func (p *infoPanel) topSection(c *model.Chat, avatarPath string) (*avatar, *gtk.Box) {
	a := p.a
	top := vbox(10, "info-section", "info-top")
	av := newAvatar(200)
	av.set(a, c.JID, c.Name, existingPath(avatarPath))
	a.wantAvatar(c.JID, c.AvatarPath)
	top.Append(av.box)
	return av, top
}

func (p *infoPanel) muteRow(c *model.Chat) *gtk.Box {
	a := p.a
	sw := newSwitch(isMuted(c))
	jid := c.JID
	sw.NotifyProperty("active", func() {
		until := int64(0)
		if sw.Active() {
			until = -1
		}
		a.run("silenciar a conversa", func() error { return a.be.MuteChat(jid, until) })
	})
	return infoRow("audio-volume-muted-symbolic", i18n.T("Silenciar notificações"), nil, sw, nil)
}

// ephemRow abre o menu Desativadas / 24 horas / 7 dias / 90 dias.
func (p *infoPanel) ephemRow(jid string) *gtk.Box {
	p.ephSub = label(ephemName(p.a.ephem[jid]), "info-label")
	var row *gtk.Box
	row = infoRow("alarm-symbolic", i18n.T("Mensagens temporárias"), p.ephSub, icon("go-next-symbolic", 16, "dim"), func() {
		var items []menuItem
		cur := p.a.ephem[jid]
		for _, e := range ephemLabels {
			secs := e.secs
			ic := ""
			if secs == cur {
				ic = "object-select-symbolic"
			}
			items = append(items, menuItem{label: i18n.T(e.name), icon: ic, fn: func() { p.setEphemeral(jid, secs) }})
		}
		p.a.popup(row, 40, 30, nil, items)
	})
	return row
}

// setEphemeral liga/desliga as mensagens temporárias da conversa.
func (p *infoPanel) setEphemeral(jid string, secs int) {
	a := p.a
	ex := a.ex()
	a.runThen("alterar as mensagens temporárias", func() error {
		ctx, cancel := a.opCtx(30 * time.Second)
		defer cancel()
		return ex.SetEphemeral(ctx, jid, secs)
	}, func() {
		a.noteEphemeral(jid, secs)
		if p.jid == jid && p.ephSub != nil {
			p.ephSub.SetText(ephemName(secs))
		}
	})
}

// clearChat pergunta e limpa as mensagens (a conversa continua na lista).
func (p *infoPanel) clearChat(jid string) {
	a := p.a
	ex := a.ex()
	a.confirm(i18n.T("Limpar esta conversa?"), i18n.T("Todas as mensagens desta conversa serão apagadas deste computador e dos outros aparelhos. A conversa continua na lista."), i18n.T("Limpar conversa"), func() {
		a.runThen("limpar a conversa", func() error {
			ctx, cancel := a.opCtx(60 * time.Second)
			defer cancel()
			return ex.ClearChat(ctx, jid)
		}, func() {
			if a.chat.jid == jid {
				a.openChat(jid, nil) // relê (agora vazia)
			}
			a.sidebar.chatChanged(jid, false)
			a.toast.show(i18n.T("Conversa limpa"))
		})
	})
}

func (p *infoPanel) deleteAction(jid string) *gtk.Button {
	a := p.a
	b, _ := infoAction(i18n.T("Apagar conversa"), "user-trash-symbolic", true, func() {
		a.confirm(i18n.T("Apagar esta conversa?"), i18n.T("As mensagens serão removidas deste computador."), i18n.T("Apagar conversa"), func() {
			a.run("apagar a conversa", func() error { return a.be.DeleteChat(jid) })
		})
	})
	return b
}

func (p *infoPanel) archiveAction(c *model.Chat) *gtk.Button {
	a := p.a
	jid, archived := c.JID, c.Archived
	t := "Arquivar conversa"
	if archived {
		t = "Desarquivar conversa"
	}
	b, _ := infoAction(i18n.T(t), "folder-symbolic", false, func() {
		a.run("arquivar a conversa", func() error { return a.be.ArchiveChat(jid, !archived) })
		p.hide()
	})
	return b
}

// --- contato -----------------------------------------------------------------------

func (p *infoPanel) showContact(c *model.Chat) {
	a := p.a
	ex := a.ex()
	gen, jid := p.gen, c.JID
	av, top := p.topSection(c, c.AvatarPath)
	n := wrapped(c.Name, "info-name")
	n.SetXAlign(0.5)
	n.SetJustify(gtk.JustifyCenter)
	top.Append(n)
	phone := label(phoneOf(jid), "info-sub")
	phone.SetXAlign(0.5)
	phone.SetSelectable(true)
	top.Append(phone)
	if jid != a.chat.jid { // aberto a partir de um grupo
		b := gtk.NewButtonWithLabel(i18n.T("Conversar"))
		b.AddCSSClass("primary")
		b.SetHAlign(gtk.AlignCenter)
		b.ConnectClicked(func() { a.openOrCreate(jid, c.Name, false) })
		top.Append(b)
	}
	p.body.Append(top)
	p.appendNote(jid)
	saved, _ := a.st.Chat(jid)
	hasChat := saved != nil // sem conversa não há o que silenciar, arquivar, limpar ou apagar

	about := vbox(4, "info-section")
	about.Append(label(i18n.T("Recado"), "info-label"))
	aboutL := wrapped("…", "info-value")
	aboutL.SetSelectable(true)
	about.Append(aboutL)
	p.body.Append(about)

	p.body.Append(p.mediaSection(jid))

	if hasChat {
		opts := vbox(0, "info-section", "info-list")
		opts.Append(infoRow("starred-symbolic", i18n.T("Mensagens favoritas"), nil, icon("go-next-symbolic", 16, "dim"), func() { a.showStarred(jid) }))
		opts.Append(p.muteRow(c))
		opts.Append(p.ephemRow(jid))
		p.body.Append(opts)
	}

	common := vbox(0, "info-section", "info-list")
	common.SetVisible(false)
	p.body.Append(common)

	acts := vbox(0, "info-section", "info-list")
	if hasChat {
		acts.Append(p.archiveAction(c))
		cl, _ := infoAction(i18n.T("Limpar conversa"), "edit-clear-all-symbolic", true, func() { p.clearChat(jid) })
		acts.Append(cl)
	}
	bb, bl := infoAction(fmt.Sprintf(i18n.T("Bloquear %s"), firstName(c.Name)), "action-unavailable-symbolic", true, func() { p.toggleBlock(jid) })
	p.blockLbl = bl
	acts.Append(bb)
	if hasChat {
		acts.Append(p.deleteAction(jid))
	}
	p.body.Append(acts)

	inBackground(func() (*model.Profile, error) {
		ctx, cancel := a.opCtx(45 * time.Second)
		defer cancel()
		return ex.ContactProfile(ctx, jid)
	}, func(pr *model.Profile, err error) {
		if gen != p.gen {
			return
		}
		if err != nil || pr == nil {
			aboutL.SetText(fmt.Sprintf(i18n.T("Não foi possível carregar o perfil: %s"), friendlyErr(err)))
			return
		}
		p.prof, p.loaded = pr, true
		aboutL.SetText(orStr(pr.About, i18n.T("Sem recado")))
		if pr.Phone != "" {
			phone.SetText(pr.Phone)
		}
		if fileExists(pr.Avatar) {
			av.set(a, jid, c.Name, pr.Avatar)
		}
		a.noteEphemeral(jid, pr.Ephemeral)
		if p.ephSub != nil {
			p.ephSub.SetText(ephemName(pr.Ephemeral))
		}
		p.setBlockedLabel(c.Name, pr.Blocked)
		if len(pr.Groups) > 0 {
			common.Append(label(fmt.Sprintf(i18n.N(len(pr.Groups), "%d grupo em comum", "%d grupos em comum"), len(pr.Groups)), "info-label", "info-list-head"))
			for _, g := range pr.Groups {
				row := hbox(12, "person-row")
				gav := newAvatar(40)
				gav.set(a, g.JID, g.Name, existingPath(g.AvatarPath))
				row.Append(gav.box)
				gl := ellipsized(g.Name, "info-value")
				gl.SetHExpand(true)
				row.Append(gl)
				gj, gn := g.JID, g.Name
				clickable(row, func() { a.openOrCreate(gj, gn, true) })
				common.Append(row)
			}
			common.SetVisible(true)
		}
	})
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func (p *infoPanel) setBlockedLabel(name string, blocked bool) {
	if p.blockLbl == nil {
		return
	}
	if blocked {
		p.blockLbl.SetText(fmt.Sprintf(i18n.T("Desbloquear %s"), firstName(name)))
	} else {
		p.blockLbl.SetText(fmt.Sprintf(i18n.T("Bloquear %s"), firstName(name)))
	}
}

// toggleBlock bloqueia ou desbloqueia o contato (com confirmação).
func (p *infoPanel) toggleBlock(jid string) {
	a := p.a
	ex := a.ex()
	blocked := p.prof != nil && p.prof.Blocked && p.prof.JID == jid
	name := a.chatName(jid)
	title, text, act := "Bloquear %s?", "Contatos bloqueados não podem ligar nem enviar mensagens para você.", "Bloquear"
	if blocked {
		title, text, act = "Desbloquear %s?", "Essa pessoa poderá enviar mensagens e ligar para você.", "Desbloquear"
	}
	a.confirm(fmt.Sprintf(i18n.T(title), name), i18n.T(text), i18n.T(act), func() {
		a.runThen(strings.ToLower(act), func() error {
			ctx, cancel := a.opCtx(30 * time.Second)
			defer cancel()
			return ex.Block(ctx, jid, !blocked)
		}, func() {
			if p.jid == jid && p.prof != nil {
				p.prof.Blocked = !blocked
				p.setBlockedLabel(name, !blocked)
			}
			if blocked {
				a.toast.show(fmt.Sprintf(i18n.T("%s foi desbloqueado(a)"), name))
			} else {
				a.toast.show(fmt.Sprintf(i18n.T("%s foi bloqueado(a)"), name))
			}
			if s := a.dlg.settings; s != nil && !s.closed && s.privLoaded {
				s.loadBlocked(a)
			}
		})
	})
}

// openOrCreate abre a conversa (criando-a no store se ainda não existe).
func (a *App) openOrCreate(jid, name string, group bool) {
	if c, _ := a.st.Chat(jid); c == nil {
		if err := a.st.EnsureChat(jid, name, group); err != nil {
			a.showError("abrir a conversa", err)
			return
		}
		a.sidebar.chatChanged(jid, false)
	}
	a.openChat(jid, nil)
}

// --- mídia, links e documentos --------------------------------------------------------

type mediaScan struct {
	visual, docs, links int
	recent              []model.Message
}

// mediaSection conta (fora da thread principal) mídia, links e documentos das mensagens
// mais recentes e mostra as miniaturas das últimas fotos/vídeos.
func (p *infoPanel) mediaSection(jid string) *gtk.Box {
	a := p.a
	gen := p.gen
	sec := vbox(8, "info-section")
	sec.SetVisible(false)
	st := a.st
	inBackground(func() (mediaScan, error) {
		var r mediaScan
		var cur *model.Cursor
		for page := 0; page < 5; page++ {
			ms, err := st.MessagesBefore(jid, cur, 200)
			if err != nil || len(ms) == 0 {
				break
			}
			for i := len(ms) - 1; i >= 0; i-- {
				m := &ms[i]
				if m.ViewOnce {
					continue // visualização única fica fora da galeria
				}
				switch m.Type {
				case model.TypeImage, model.TypeVideo, model.TypeGIF:
					r.visual++
					if len(r.recent) < 4 && len(m.Thumb) > 0 {
						mm := *m
						mm.Waveform, mm.MediaMeta = nil, nil
						r.recent = append(r.recent, mm)
					}
				case model.TypeDocument:
					r.docs++
				case model.TypeText:
					if strings.Contains(m.Text, "http") && firstURL(m.Text) != "" {
						r.links++
					}
				}
			}
			cur = &model.Cursor{TS: ms[0].TS, Seq: ms[0].Seq}
			if len(ms) < 200 {
				break
			}
		}
		return r, nil
	}, func(r mediaScan, _ error) {
		if gen != p.gen {
			return
		}
		p.mediaN = r.visual + r.docs + r.links
		if p.mediaN == 0 {
			return
		}
		head := hbox(8)
		hl := label(i18n.T("Mídia, links e docs"), "info-label")
		hl.SetHExpand(true)
		head.Append(hl)
		head.Append(label(fmt.Sprint(p.mediaN), "info-label"))
		sec.Append(head)
		if len(r.recent) > 0 {
			row := hbox(6, "media-strip")
			row.SetHomogeneous(true) // divide a largura do painel por igual, sem estourá-la
			for i := range r.recent {
				m := r.recent[i]
				t := thumbTexture(m.Thumb, false)
				if t == nil {
					continue
				}
				pic := gtk.NewPicture()
				pic.SetPaintable(t)
				pic.SetContentFit(gtk.ContentFitCover)
				pic.SetCanShrink(true)
				pic.SetSizeRequest(56, 68)
				pic.AddCSSClass("media-thumb")
				clickable(pic, func() { a.openChat(jid, &m) })
				row.Append(pic)
			}
			sec.Append(row)
		}
		var parts []string
		if r.visual > 0 {
			parts = append(parts, fmt.Sprintf(i18n.N(r.visual, "%d foto ou vídeo", "%d fotos e vídeos"), r.visual))
		}
		if r.links > 0 {
			parts = append(parts, fmt.Sprintf(i18n.N(r.links, "%d link", "%d links"), r.links))
		}
		if r.docs > 0 {
			parts = append(parts, fmt.Sprintf(i18n.N(r.docs, "%d documento", "%d documentos"), r.docs))
		}
		sec.Append(wrapped(strings.Join(parts, " · "), "info-label"))
		sec.SetVisible(true)
	})
	return sec
}

// --- grupo -------------------------------------------------------------------------

type groupData struct {
	gi   *model.GroupInfo
	prof *model.Profile
}

func (p *infoPanel) showGroup(c *model.Chat) {
	a := p.a
	ex := a.ex()
	gen, jid := p.gen, c.JID
	av, top := p.topSection(c, c.AvatarPath)
	p.nameStk = gtk.NewStack()
	p.nameStk.SetHhomogeneous(false)
	nv := hbox(6)
	nv.SetHAlign(gtk.AlignCenter)
	nl := wrapped(c.Name, "info-name")
	nl.SetJustify(gtk.JustifyCenter)
	nv.Append(nl)
	editName := iconButton("document-edit-symbolic", i18n.T("Editar o nome do grupo"), nil)
	editName.SetVisible(false)
	editName.SetVAlign(gtk.AlignCenter)
	nv.Append(editName)
	p.nameStk.AddNamed(nv, "view")
	ne := hbox(6)
	p.nameEntry = gtk.NewEntry()
	p.nameEntry.SetMaxLength(100)
	p.nameEntry.SetHExpand(true)
	p.nameEntry.AddCSSClass("wg-search")
	setAccessibleLabel(p.nameEntry, i18n.T("Nome do grupo"))
	ne.Append(p.nameEntry)
	ok := iconButton("object-select-symbolic", i18n.T("Salvar"), func() { p.saveGroupName(jid, p.nameEntry.Text()) })
	ne.Append(ok)
	ne.Append(iconButton("window-close-symbolic", i18n.T("Cancelar"), func() { p.nameStk.SetVisibleChildName("view") }))
	p.nameEntry.ConnectActivate(func() { p.saveGroupName(jid, p.nameEntry.Text()) })
	p.nameStk.AddNamed(ne, "edit")
	editName.ConnectClicked(func() {
		p.nameEntry.SetText(c.Name)
		p.nameStk.SetVisibleChildName("edit")
		p.nameEntry.GrabFocus()
	})
	top.Append(p.nameStk)
	sub := label(i18n.T("Grupo"), "info-sub")
	sub.SetXAlign(0.5)
	top.Append(sub)
	p.body.Append(top)
	p.appendNote(jid)

	rest := vbox(0)
	rest.Append(label(i18n.T("Carregando…"), "info-label", "info-loading"))
	p.body.Append(rest)

	inBackground(func() (groupData, error) {
		ctx, cancel := a.opCtx(45 * time.Second)
		defer cancel()
		gi, err := a.be.GroupInfo(ctx, jid)
		if err != nil {
			return groupData{}, err
		}
		pr, _ := ex.ContactProfile(ctx, jid) // opcional: temporizador e foto
		return groupData{gi, pr}, nil
	}, func(d groupData, err error) {
		if gen != p.gen {
			return
		}
		removeAll(rest)
		if err != nil || d.gi == nil {
			rest.Append(wrapped(fmt.Sprintf(i18n.T("Não foi possível carregar os dados do grupo: %s"), friendlyErr(err)), "info-label", "info-loading"))
			return
		}
		gi := d.gi
		p.gi, p.prof, p.loaded = gi, d.prof, true
		if len(p.groups) >= 16 {
			clear(p.groups)
		}
		p.groups[jid] = gi
		if a.chat.jid == jid {
			a.chat.refreshHeader()
		}
		self := a.be.SelfJID()
		member := false
		for _, pt := range gi.Participants {
			if pt.JID == self {
				member = true
				p.selfAdmin = pt.Admin
			}
		}
		if gi.Name != "" {
			nl.SetText(gi.Name)
		}
		sub.SetText(fmt.Sprintf(i18n.N(len(gi.Participants), "Grupo · %d participante", "Grupo · %d participantes"), len(gi.Participants)))
		if d.prof != nil {
			a.noteEphemeral(jid, d.prof.Ephemeral)
			if fileExists(d.prof.Avatar) {
				av.set(a, jid, c.Name, d.prof.Avatar)
			}
		}
		if p.selfAdmin {
			editName.SetVisible(true)
			av.box.SetTooltipText(i18n.T("Trocar a foto do grupo"))
			clickable(av.box, func() {
				p.a.popup(av.box, 100, 100, nil, []menuItem{
					{label: i18n.T("Escolher foto…"), icon: "camera-photo-symbolic", fn: func() {
						a.pickImage(i18n.T("Foto do grupo"), func(path string) { p.setGroupPhoto(jid, path) })
					}},
					{label: i18n.T("Remover foto"), icon: "user-trash-symbolic", danger: true, fn: func() { p.setGroupPhoto(jid, "") }},
				})
			})
		}
		p.fillGroup(rest, c, gi, member)
	})
}

func (p *infoPanel) fillGroup(rest *gtk.Box, c *model.Chat, gi *model.GroupInfo, member bool) {
	a := p.a
	jid := c.JID
	admin := p.selfAdmin

	// descrição
	desc := vbox(6, "info-section")
	dh := hbox(6)
	dl := label(i18n.T("Descrição"), "info-label")
	dl.SetHExpand(true)
	dh.Append(dl)
	desc.Append(dh)
	p.topicStk = gtk.NewStack()
	p.topicStk.SetVhomogeneous(false)
	tv := wrapped(orStr(gi.Topic, i18n.T("Sem descrição")), "info-value")
	if gi.Topic == "" {
		tv.AddCSSClass("dim")
	}
	tv.SetSelectable(true)
	p.topicStk.AddNamed(tv, "view")
	te := vbox(8)
	tview := gtk.NewTextView()
	tview.SetWrapMode(gtk.WrapWordChar)
	tview.AddCSSClass("topic-edit")
	setAccessibleLabel(tview, i18n.T("Descrição do grupo"))
	p.topicBuf = tview.Buffer()
	te.Append(tview)
	tb := hbox(8)
	tb.SetHAlign(gtk.AlignEnd)
	cancel := gtk.NewButtonWithLabel(i18n.T("Cancelar"))
	cancel.AddCSSClass("secondary")
	cancel.ConnectClicked(func() { p.topicStk.SetVisibleChildName("view") })
	save := gtk.NewButtonWithLabel(i18n.T("Salvar"))
	save.AddCSSClass("primary")
	save.ConnectClicked(func() {
		s, e := p.topicBuf.Bounds()
		p.saveGroupTopic(jid, p.topicBuf.Text(s, e, false))
	})
	tb.Append(cancel)
	tb.Append(save)
	te.Append(tb)
	p.topicStk.AddNamed(te, "edit")
	desc.Append(p.topicStk)
	if admin {
		dh.Append(iconButton("document-edit-symbolic", i18n.T("Editar a descrição"), func() {
			p.topicBuf.SetText(gi.Topic)
			p.topicStk.SetVisibleChildName("edit")
			tview.GrabFocus()
		}))
	}
	rest.Append(desc)

	rest.Append(p.mediaSection(jid))

	opts := vbox(0, "info-section", "info-list")
	opts.Append(infoRow("starred-symbolic", i18n.T("Mensagens favoritas"), nil, icon("go-next-symbolic", 16, "dim"), func() { a.showStarred(jid) }))
	opts.Append(p.muteRow(c))
	if member {
		opts.Append(p.ephemRow(jid))
	}
	rest.Append(opts)

	if admin {
		gs := vbox(0, "info-section", "info-list")
		gs.Append(label(i18n.T("Configurações do grupo"), "info-label", "info-list-head"))
		ann, lck := false, false
		if r, ok := a.be.(groupSettingsReader); ok {
			ann, lck = r.GroupSettings(jid)
		} else if f, ok := a.groupFlags[jid]; ok {
			ann, lck = f[0], f[1]
		}
		p.announce = newSwitch(ann)
		p.locked = newSwitch(lck)
		gs.Append(infoRow("", i18n.T("Só admins enviam mensagens"), label(i18n.T("Os demais só leem"), "info-label"), p.announce, nil))
		gs.Append(infoRow("", i18n.T("Só admins editam os dados do grupo"), label(i18n.T("Nome, foto, descrição e temporizador"), "info-label"), p.locked, nil))
		p.announce.NotifyProperty("active", func() { p.setGroupFlag(jid, true, p.announce.Active()) })
		p.locked.NotifyProperty("active", func() { p.setGroupFlag(jid, false, p.locked.Active()) })
		rest.Append(gs)
	}

	// participantes
	parts := vbox(2, "info-section", "info-list")
	ph := label(fmt.Sprintf(i18n.N(len(gi.Participants), "%d participante", "%d participantes"), len(gi.Participants)), "info-label", "info-list-head")
	parts.Append(ph)
	p.partSrch = gtk.NewSearchEntry()
	p.partSrch.AddCSSClass("wg-search")
	p.partSrch.SetObjectProperty("placeholder-text", i18n.T("Pesquisar participantes"))
	setAccessibleLabel(p.partSrch, i18n.T("Pesquisar participantes"))
	parts.Append(p.partSrch)
	if admin {
		parts.Append(infoRow("contact-new-symbolic", i18n.T("Adicionar participantes"), nil, nil, func() { a.showAddParticipants(jid) }))
		parts.Append(infoRow("insert-link-symbolic", i18n.T("Convidar via link"), nil, nil, func() { a.showInvite(jid) }))
	}
	self := a.be.SelfJID()
	ps := append([]model.Participant(nil), gi.Participants...)
	// você primeiro, depois admins, depois por nome
	sort.SliceStable(ps, func(i, j int) bool {
		if (ps[i].JID == self) != (ps[j].JID == self) {
			return ps[i].JID == self
		}
		if ps[i].Admin != ps[j].Admin {
			return ps[i].Admin
		}
		return strings.ToLower(orStr(ps[i].Name, a.senderName(ps[i].JID, ""))) < strings.ToLower(orStr(ps[j].Name, a.senderName(ps[j].JID, "")))
	})
	p.partRows = p.partRows[:0]
	for _, pt := range ps {
		row := hbox(12, "person-row")
		pav := newAvatar(40)
		name := orStr(pt.Name, a.senderName(pt.JID, ""))
		if pt.JID == self {
			name = i18n.T("Você")
		}
		path := ""
		if ch, _ := a.st.Chat(pt.JID); ch != nil {
			path = existingPath(ch.AvatarPath)
		}
		pav.set(a, pt.JID, name, path)
		row.Append(pav.box)
		col := vbox(1)
		col.SetHExpand(true)
		col.SetVAlign(gtk.AlignCenter)
		col.Append(ellipsized(name, "info-value"))
		col.Append(ellipsized(phoneOf(pt.JID), "info-label"))
		row.Append(col)
		if pt.Admin {
			adm := label(i18n.T("Admin"), "admin-tag")
			adm.SetVAlign(gtk.AlignCenter)
			row.Append(adm)
		}
		if pt.JID != self {
			pj, pn, padm := pt.JID, name, pt.Admin
			clickable(row, func() {
				p.a.popup(row, 60, 30, nil, p.participantActions(jid, pj, pn, padm))
			})
		}
		parts.Append(row)
		p.partRows = append(p.partRows, partRow{row: row, jid: pt.JID, name: strings.ToLower(name + " " + phoneOf(pt.JID))})
	}
	p.partSrch.ConnectSearchChanged(func() {
		q := strings.ToLower(strings.TrimSpace(p.partSrch.Text()))
		for _, r := range p.partRows {
			r.row.SetVisible(q == "" || strings.Contains(r.name, q))
		}
	})
	rest.Append(parts)

	acts := vbox(0, "info-section", "info-list")
	acts.Append(p.archiveAction(c))
	cl, _ := infoAction(i18n.T("Limpar conversa"), "edit-clear-all-symbolic", true, func() { p.clearChat(jid) })
	acts.Append(cl)
	if member {
		lv, _ := infoAction(i18n.T("Sair do grupo"), "system-log-out-symbolic", true, func() { p.leaveGroup(jid) })
		acts.Append(lv)
	}
	acts.Append(p.deleteAction(jid))
	rest.Append(acts)
}

// participantActions: conversar, tornar/remover admin, remover (as duas últimas só para admins).
func (p *infoPanel) participantActions(group, jid, name string, isAdmin bool) []menuItem {
	a := p.a
	items := []menuItem{{label: i18n.T("Ver dados do contato"), icon: "avatar-default-symbolic", fn: func() {
		a.showPerson(jid, name)
	}}, {label: fmt.Sprintf(i18n.T("Conversar com %s"), firstName(name)), icon: "chat-message-new-symbolic", fn: func() {
		a.openOrCreate(jid, name, false)
	}}}
	if !p.selfAdmin {
		return items
	}
	if isAdmin {
		items = append(items, menuItem{label: i18n.T("Remover como admin"), icon: "changes-prevent-symbolic", fn: func() {
			p.updateParticipants(group, []string{jid}, "demote", "remover o admin")
		}})
	} else {
		items = append(items, menuItem{label: i18n.T("Tornar admin do grupo"), icon: "security-high-symbolic", fn: func() {
			p.updateParticipants(group, []string{jid}, "promote", "tornar admin")
		}})
	}
	items = append(items, menuItem{}, menuItem{label: fmt.Sprintf(i18n.T("Remover %s"), firstName(name)), icon: "list-remove-symbolic", danger: true, fn: func() {
		a.confirm(fmt.Sprintf(i18n.T("Remover %s do grupo?"), name), "", i18n.T("Remover"), func() {
			p.updateParticipants(group, []string{jid}, "remove", "remover o participante")
		})
	}})
	return items
}

func (p *infoPanel) updateParticipants(group string, jids []string, action, what string) {
	a := p.a
	ex := a.ex()
	a.runThen(what, func() error {
		ctx, cancel := a.opCtx(60 * time.Second)
		defer cancel()
		return ex.UpdateParticipants(ctx, group, jids, action)
	}, func() { p.refresh(group) })
}

func (p *infoPanel) saveGroupName(jid, name string) {
	a := p.a
	ex := a.ex()
	name = strings.TrimSpace(name)
	if name == "" {
		a.toast.show(i18n.T("O nome do grupo não pode ficar vazio"))
		return
	}
	a.runThen("trocar o nome do grupo", func() error {
		ctx, cancel := a.opCtx(30 * time.Second)
		defer cancel()
		return ex.SetGroupName(ctx, jid, name)
	}, func() {
		_ = a.st.SetChatName(jid, name) // o backend também grava; garante a lista atualizada
		a.sidebar.chatChanged(jid, false)
		if a.chat.jid == jid {
			a.chat.refreshHeader()
		}
		p.refresh(jid)
	})
}

func (p *infoPanel) saveGroupTopic(jid, topic string) {
	a := p.a
	ex := a.ex()
	a.runThen("trocar a descrição", func() error {
		ctx, cancel := a.opCtx(30 * time.Second)
		defer cancel()
		return ex.SetGroupTopic(ctx, jid, strings.TrimSpace(topic))
	}, func() { p.refresh(jid) })
}

func (p *infoPanel) setGroupPhoto(jid, path string) {
	a := p.a
	ex := a.ex()
	a.runThen("trocar a foto do grupo", func() error {
		ctx, cancel := a.opCtx(60 * time.Second)
		defer cancel()
		return ex.SetGroupAvatar(ctx, jid, path)
	}, func() {
		delete(a.avatars.asked, jid)
		a.wantAvatar(jid, "")
		p.refresh(jid)
	})
}

// setGroupFlag: announce (só admins enviam) ou locked (só admins editam).
func (p *infoPanel) setGroupFlag(jid string, announce, on bool) {
	a := p.a
	ex := a.ex()
	var ann, lck *bool
	if announce {
		ann = &on
	} else {
		lck = &on
	}
	a.runThen("alterar as configurações do grupo", func() error {
		ctx, cancel := a.opCtx(30 * time.Second)
		defer cancel()
		return ex.SetGroupSettings(ctx, jid, ann, lck)
	}, func() {
		f := a.groupFlags[jid]
		if announce {
			f[0] = on
		} else {
			f[1] = on
		}
		if len(a.groupFlags) > 256 {
			clear(a.groupFlags)
		}
		a.groupFlags[jid] = f
	})
}

func (p *infoPanel) leaveGroup(jid string) {
	a := p.a
	ex := a.ex()
	a.confirm(fmt.Sprintf(i18n.T("Sair do grupo \"%s\"?"), a.chatName(jid)), i18n.T("Você não vai mais receber mensagens deste grupo. A conversa continua na lista."), i18n.T("Sair do grupo"), func() {
		a.runThen("sair do grupo", func() error {
			ctx, cancel := a.opCtx(30 * time.Second)
			defer cancel()
			return ex.LeaveGroup(ctx, jid)
		}, func() {
			a.toast.show(i18n.T("Você saiu do grupo"))
			p.refresh(jid)
		})
	})
}

// --- adicionar participantes e convite ------------------------------------------------

func (a *App) showAddParticipants(group string) {
	win, body := a.newDialog(i18n.T("Adicionar participantes"), 420, 620)
	inBackground(func() ([]model.Contact, error) { return a.be.Contacts() }, func(cs []model.Contact, err error) {
		if err != nil {
			a.showError("listar os contatos", err)
			a.closeWindow(win)
			return
		}
		in := map[string]bool{}
		if gi := a.info.groups[group]; gi != nil {
			for _, pt := range gi.Participants {
				in[pt.JID] = true
			}
		}
		items := contactItems(a, cs, in)
		p := a.pickList(body, items, true, nil)
		foot := hbox(10, "dialog-body")
		count := label(selectedText(0), "dim")
		count.SetHExpand(true)
		foot.Append(count)
		add := gtk.NewButtonWithLabel(i18n.T("Adicionar"))
		add.AddCSSClass("primary")
		add.SetSensitive(false)
		for _, cb := range p.checks {
			cb.ConnectToggled(func() {
				n := len(p.selected())
				add.SetSensitive(n > 0)
				count.SetText(selectedText(n))
			})
		}
		add.ConnectClicked(func() {
			sel := p.selected()
			if len(sel) == 0 {
				return
			}
			jids := make([]string, len(sel))
			for i, it := range sel {
				jids[i] = it.jid
			}
			a.closeWindow(win)
			a.dlg.addPeople, a.dlg.addPeopleBtn = nil, nil
			a.info.updateParticipants(group, jids, "add", "adicionar participantes")
		})
		foot.Append(add)
		body.Append(foot)
		a.dlg.addPeople, a.dlg.addPeopleBtn = p, add
		p.search.GrabFocus()
	})
	a.onWindowClosed(win, func() { a.dlg.addPeople, a.dlg.addPeopleBtn = nil, nil })
	win.Present()
}

func selectedText(n int) string {
	if n == 0 {
		return i18n.T("Nenhum selecionado")
	}
	return fmt.Sprintf(i18n.N(n, "%d selecionado", "%d selecionados"), n)
}

// contactItems monta a lista de contatos (ordenada) sem os de skip.
func contactItems(a *App, cs []model.Contact, skip map[string]bool) []pickItem {
	sort.Slice(cs, func(i, j int) bool { return strings.ToLower(cs[i].Name) < strings.ToLower(cs[j].Name) })
	items := make([]pickItem, 0, len(cs))
	for _, c := range cs {
		if skip[c.JID] || c.JID == a.be.SelfJID() {
			continue
		}
		path := ""
		if ch, _ := a.st.Chat(c.JID); ch != nil {
			path = existingPath(ch.AvatarPath)
		}
		items = append(items, pickItem{jid: c.JID, name: orStr(c.Name, phoneOf(c.JID)), sub: c.Phone, avatar: path})
	}
	return items
}

// inviteUI é o diálogo do link de convite.
type inviteUI struct {
	win   *gtk.Window
	link  *gtk.Label
	copy  *gtk.Button
	reset *gtk.Button
	cur   string
}

func (a *App) showInvite(group string) {
	ex := a.ex()
	win, body := a.newDialog(i18n.T("Link de convite"), 480, -1)
	body.AddCSSClass("dialog-body")
	body.SetSpacing(14)
	u := &inviteUI{win: win}
	body.Append(wrapped(fmt.Sprintf(i18n.T("Qualquer pessoa com este link pode entrar no grupo \"%s\". Compartilhe só com quem você confia."), a.chatName(group)), "info-value"))
	u.link = label(i18n.T("Carregando…"), "invite-link")
	u.link.SetSelectable(true)
	u.link.SetWrap(true)
	body.Append(u.link)
	btns := hbox(10)
	btns.SetHAlign(gtk.AlignEnd)
	reset := gtk.NewButtonWithLabel(i18n.T("Redefinir link"))
	reset.AddCSSClass("secondary")
	u.copy = gtk.NewButtonWithLabel(i18n.T("Copiar link"))
	u.copy.AddCSSClass("primary")
	u.copy.SetSensitive(false)
	u.reset = reset
	btns.Append(reset)
	btns.Append(u.copy)
	body.Append(btns)
	load := func(doReset bool) {
		u.copy.SetSensitive(false)
		inBackground(func() (string, error) {
			ctx, cancel := a.opCtx(30 * time.Second)
			defer cancel()
			return ex.GroupInviteLink(ctx, group, doReset)
		}, func(link string, err error) {
			if a.dlg.invite != u {
				return
			}
			if err != nil {
				u.link.SetText(fmt.Sprintf(i18n.T("Não foi possível obter o link: %s"), friendlyErr(err)))
				return
			}
			u.cur = link
			u.link.SetText(link)
			u.copy.SetSensitive(true)
			if doReset {
				a.toast.show(i18n.T("Link redefinido: o anterior não funciona mais"))
			}
		})
	}
	u.copy.ConnectClicked(func() {
		if u.cur != "" {
			gdk.DisplayGetDefault().Clipboard().SetText(u.cur)
			a.toast.show(i18n.T("Link copiado"))
		}
	})
	reset.ConnectClicked(func() {
		a.confirm(i18n.T("Redefinir o link?"), i18n.T("O link atual deixa de funcionar e um novo é criado."), i18n.T("Redefinir"), func() { load(true) })
	})
	a.onWindowClosed(win, func() {
		if a.dlg.invite == u {
			a.dlg.invite = nil
		}
	})
	a.dlg.invite = u
	win.Present()
	load(false)
}

// pickImage abre o seletor de arquivos de imagem.
func (a *App) pickImage(title string, fn func(path string)) {
	d := gtk.NewFileDialog()
	d.SetTitle(title)
	f := gtk.NewFileFilter()
	f.SetName(i18n.T("Imagens"))
	f.AddMIMEType("image/*")
	d.SetDefaultFilter(f)
	d.Open(context.Background(), &a.win.Window, func(res gio.AsyncResulter) {
		file, err := d.OpenFinish(res)
		if err != nil || file == nil || file.Path() == "" {
			return
		}
		fn(file.Path())
	})
}
