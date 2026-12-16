package ui

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

// infoPanel é o painel lateral com os dados do contato ou grupo.
type infoPanel struct {
	a        *App
	rev      *gtk.Revealer
	title    *gtk.Label
	closeBtn *gtk.Button
	scroll   *gtk.ScrolledWindow
	body     *gtk.Box
	jid      string
	from     string                      // grupo de onde veio o contato mostrado: o X vira seta de voltar
	groups   map[string]*model.GroupInfo // cache pequeno (no máximo 16)
	fetching map[string]bool

	// rodada 3 (infopanel.go): estado da conversa mostrada
	gen       int // descarta respostas de uma exibição anterior
	loaded    bool
	prof      *model.Profile
	gi        *model.GroupInfo
	selfAdmin bool
	blockLbl  *gtk.Label
	ephSub    *gtk.Label
	nameStk   *gtk.Stack
	nameEntry *gtk.Entry
	topicBuf  *gtk.TextBuffer
	topicStk  *gtk.Stack
	partRows  []partRow
	partSrch  *gtk.SearchEntry
	announce  *gtk.Switch
	locked    *gtk.Switch
	mediaN    int
	note      *noteSection // "Sua nota" (contactnote.go)
}

// infoPanelWidth é a largura fixa do painel de dados do contato/grupo.
const infoPanelWidth = 340

func newInfoPanel(a *App) *infoPanel {
	p := &infoPanel{a: a, groups: map[string]*model.GroupInfo{}, fetching: map[string]bool{}}
	p.rev = gtk.NewRevealer()
	p.rev.SetTransitionType(gtk.RevealerTransitionTypeSlideLeft)
	p.rev.SetRevealChild(false)
	box := vbox(0, "info-panel")
	box.SetSizeRequest(infoPanelWidth, -1)
	// hexpand explícito: sem isso o hexpand dos filhos sobe até aqui e o painel divide
	// o espaço livre com a conversa.
	box.SetHExpand(false)
	p.rev.SetHExpand(false)
	head := hbox(12, "info-header")
	p.closeBtn = iconButton("", "", func() {
		if c, _ := a.st.Chat(p.from); c != nil {
			p.show(c)
			return
		}
		p.hide()
	})
	p.setFrom("")
	head.Append(p.closeBtn)
	p.title = label(i18n.T("Dados do contato"), "chat-title")
	p.title.SetVAlign(gtk.AlignCenter)
	head.Append(p.title)
	box.Append(head)
	sc := gtk.NewScrolledWindow()
	// Horizontal "externa": o painel não cresce até a largura natural do conteúdo (textos
	// longos sem quebra dobravam a largura em janelas grandes); fica fixo em infoPanelWidth.
	sc.SetPolicy(gtk.PolicyExternal, gtk.PolicyAutomatic)
	sc.SetVExpand(true)
	p.scroll = sc
	p.body = vbox(0)
	sc.SetChild(p.body)
	box.Append(sc)
	p.rev.SetChild(box)
	return p
}

func (p *infoPanel) visible() bool { return p.rev.RevealChild() }

func (p *infoPanel) hide() {
	p.rev.SetRevealChild(false)
	p.clear()
}

func (p *infoPanel) clear() {
	p.gen++
	p.loaded, p.prof, p.gi, p.selfAdmin = false, nil, nil, false
	p.blockLbl, p.ephSub, p.nameStk, p.nameEntry, p.topicBuf, p.topicStk = nil, nil, nil, nil, nil, nil
	p.partRows, p.partSrch, p.announce, p.locked, p.mediaN = nil, nil, nil, nil, 0
	p.note = nil
	p.setFrom("")
	removeAll(p.body)
}

// setFrom guarda o grupo para onde o botão do cabeçalho volta ("" = fecha o painel).
func (p *infoPanel) setFrom(group string) {
	p.from = group
	ic, tip := "window-close-symbolic", "Fechar"
	if group != "" {
		ic, tip = "go-previous-symbolic", "Voltar aos dados do grupo"
	}
	p.closeBtn.SetIconName(ic)
	p.closeBtn.SetTooltipText(i18n.T(tip))
}

// showPerson abre os dados de quem escreveu ou participa de um grupo, com ou sem conversa.
func (a *App) showPerson(jid, name string) {
	p := a.info
	if jid == "" {
		return
	}
	if jid == a.be.SelfJID() {
		a.showProfile()
		return
	}
	from := ""
	if p.visible() && isGroupJID(p.jid) {
		from = p.jid
	}
	c, _ := a.st.Chat(jid)
	if c == nil {
		c = &model.Chat{JID: jid, Name: a.senderName(jid, name)}
	}
	p.show(c)
	p.setFrom(from)
	p.scroll.VAdjustment().SetValue(0)
}

func (a *App) toggleInfo() {
	if a.info.visible() && a.info.jid == a.chat.jid {
		a.info.hide()
		return
	}
	if a.chat.chat != nil {
		a.info.show(a.chat.chat)
	}
}

func (p *infoPanel) cachedGroup(jid string) *model.GroupInfo { return p.groups[jid] }

// fetchGroup busca os dados do grupo em segundo plano e atualiza o cabeçalho.
func (p *infoPanel) fetchGroup(jid string) {
	a := p.a
	if p.fetching[jid] {
		return
	}
	p.fetching[jid] = true
	inBackground(func() (*model.GroupInfo, error) {
		ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
		defer cancel()
		return a.be.GroupInfo(ctx, jid)
	}, func(gi *model.GroupInfo, err error) {
		delete(p.fetching, jid)
		if err != nil || gi == nil {
			return
		}
		if len(p.groups) >= 16 {
			clear(p.groups)
		}
		p.groups[jid] = gi
		if a.chat.jid == jid {
			a.chat.refreshHeader()
			// "@" digitado enquanto os participantes chegavam
			if c := a.chat.composer; c.jid == jid {
				if _, _, ok := c.mentionQuery(); ok {
					c.updateMentions()
				}
			}
		}
	})
}

func participantsLine(a *App, gi *model.GroupInfo) string {
	names := make([]string, 0, len(gi.Participants))
	for _, pt := range gi.Participants {
		if pt.JID == a.be.SelfJID() {
			continue
		}
		names = append(names, firstName(orStr(pt.Name, a.senderName(pt.JID, ""))))
	}
	// quem tem nome vem antes de quem só aparece pelo número, como no WhatsApp
	sort.Slice(names, func(i, j int) bool {
		if ni, nj := isPhone(names[i]), isPhone(names[j]); ni != nj {
			return nj
		}
		return strings.ToLower(names[i]) < strings.ToLower(names[j])
	})
	return strings.Join(names, ", ") + ", " + i18n.T("Você")
}

// showBasic é o painel sem os recursos extras (backend sem model.Extras).
func (p *infoPanel) showBasic(c *model.Chat) {
	a := p.a
	p.clear()
	p.jid = c.JID
	if c.IsGroup {
		p.title.SetText(i18n.T("Dados do grupo"))
	} else {
		p.title.SetText(i18n.T("Dados do contato"))
	}
	top := vbox(10, "info-section")
	av := newAvatar(180)
	av.set(a, c.JID, c.Name, c.AvatarPath)
	a.wantAvatar(c.JID, c.AvatarPath)
	top.Append(av.box)
	n := wrapped(c.Name, "info-name")
	n.SetXAlign(0.5)
	n.SetJustify(gtk.JustifyCenter)
	top.Append(n)
	sub := label("", "info-sub")
	sub.SetXAlign(0.5)
	if c.IsGroup {
		sub.SetText(i18n.T("Grupo"))
	} else {
		sub.SetText(phoneOf(c.JID))
	}
	top.Append(sub)
	p.body.Append(top)
	p.appendNote(c.JID)

	about := vbox(6, "info-section")
	p.body.Append(about)

	star := hbox(10, "info-section")
	star.Append(icon("starred-symbolic", 18, "dim"))
	sl := label(i18n.T("Mensagens favoritas"), "info-value")
	sl.SetHExpand(true)
	star.Append(sl)
	star.Append(icon("go-next-symbolic", 16, "dim"))
	clickable(star, func() { a.showStarred(c.JID) })
	p.body.Append(star)

	// silenciar
	mute := hbox(10, "info-section")
	mute.Append(icon("audio-volume-muted-symbolic", 18, "dim"))
	ml := label(i18n.T("Silenciar notificações"), "info-value")
	ml.SetHExpand(true)
	mute.Append(ml)
	sw := gtk.NewSwitch()
	sw.SetActive(isMuted(c))
	sw.SetVAlign(gtk.AlignCenter)
	jid := c.JID
	sw.ConnectStateSet(func(state bool) bool {
		until := int64(0)
		if state {
			until = -1
		}
		a.run("silenciar a conversa", func() error { return a.be.MuteChat(jid, until) })
		return false
	})
	mute.Append(sw)
	p.body.Append(mute)

	parts := vbox(4, "info-section")
	if c.IsGroup {
		p.body.Append(parts)
		parts.Append(label(i18n.T("Carregando participantes…"), "info-label"))
		inBackground(func() (*model.GroupInfo, error) {
			ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
			defer cancel()
			return a.be.GroupInfo(ctx, jid)
		}, func(gi *model.GroupInfo, err error) {
			if p.jid != jid {
				return
			}
			removeAll(parts)
			if err != nil || gi == nil {
				parts.Append(label(i18n.T("Não foi possível carregar os participantes"), "info-label"))
				return
			}
			if len(p.groups) >= 16 {
				clear(p.groups)
			}
			p.groups[jid] = gi
			sub.SetText(fmt.Sprintf(i18n.N(len(gi.Participants), "Grupo · %d participante", "Grupo · %d participantes"), len(gi.Participants)))
			if gi.Topic != "" {
				about.Append(label(i18n.T("Descrição"), "info-label"))
				t := wrapped(gi.Topic, "info-value")
				t.SetSelectable(true)
				about.Append(t)
			}
			parts.Append(label(fmt.Sprintf(i18n.N(len(gi.Participants), "%d participante", "%d participantes"), len(gi.Participants)), "info-label"))
			for _, pt := range gi.Participants {
				row := hbox(12, "person-row")
				pav := newAvatar(40)
				name := orStr(pt.Name, a.senderName(pt.JID, ""))
				if pt.JID == a.be.SelfJID() {
					name = i18n.T("Você")
				}
				path := ""
				if ch, _ := a.st.Chat(pt.JID); ch != nil {
					path = ch.AvatarPath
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
				if pt.JID != a.be.SelfJID() {
					pj, pn := pt.JID, name
					clickable(row, func() {
						_ = a.st.EnsureChat(pj, pn, false)
						a.sidebar.chatChanged(pj, false)
						a.openChat(pj, nil)
					})
				}
				parts.Append(row)
			}
			if a.chat.jid == jid {
				a.chat.refreshHeader()
			}
		})
	} else {
		about.Append(label(i18n.T("Recado"), "info-label"))
		about.Append(label(i18n.T("Disponível"), "info-value"))
	}

	acts := vbox(0, "info-section")
	arch := "Arquivar conversa"
	if c.Archived {
		arch = "Desarquivar conversa"
	}
	archived := c.Archived
	ab := gtk.NewButtonWithLabel(i18n.T(arch))
	ab.AddCSSClass("flat")
	ab.AddCSSClass("info-action")
	ab.ConnectClicked(func() {
		a.run("arquivar a conversa", func() error { return a.be.ArchiveChat(jid, !archived) })
		p.hide()
	})
	acts.Append(ab)
	del := gtk.NewButtonWithLabel(i18n.T("Apagar conversa"))
	del.AddCSSClass("flat")
	del.AddCSSClass("info-action")
	del.ConnectClicked(func() {
		a.confirm(i18n.T("Apagar esta conversa?"), i18n.T("As mensagens serão removidas deste computador."), i18n.T("Apagar conversa"), func() {
			a.run("apagar a conversa", func() error { return a.be.DeleteChat(jid) })
		})
	})
	acts.Append(del)
	p.body.Append(acts)
	p.rev.SetRevealChild(true)
}

// isPhone diz se o nome exibido é só um número de telefone (contato sem nome).
func isPhone(name string) bool {
	return name != "" && strings.Trim(name, "+0123456789 ()-") == ""
}
