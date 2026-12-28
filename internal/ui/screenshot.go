package ui

import (
	"errors"
	"fmt"
	"os"
	"strings"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"whats-go/internal/model"
)

// prepareShot coloca a interface no estado pedido pelas opções Shot* (para capturas).
func (a *App) prepareShot() {
	o := a.o
	step := uint(o.ShotDelay.Milliseconds())
	coreglib.TimeoutAdd(step/2, func() {
		if o.ShotArchived {
			a.sidebar.setArchived(true)
		}
		if o.ShotSearch != "" {
			a.sidebar.search.SetText(o.ShotSearch)
		}
		if o.ShotInfo && a.chat.chat != nil {
			a.info.show(a.chat.chat)
		}
		for i := 0; i < o.ShotScrollUp; i++ {
			a.chat.loadOlder()
			a.chat.loading = false
		}
		if o.ShotScrollUp > 0 {
			a.chat.stick = false
			coreglib.TimeoutAdd(200, func() { a.chat.vadj.SetValue(a.chat.vadj.Upper() * 0.35) })
		}
		if o.ShotMenu && len(a.chat.rows) > 0 {
			coreglib.TimeoutAdd(step/4, func() {
				for i := len(a.chat.rows) - 1; i >= 0; i-- {
					r := a.chat.rows[i]
					if r.bubble != nil && !r.m.FromMe {
						a.chat.messageMenu(r.bubble, 30, 10, r)
						break
					}
				}
			})
		}
		if o.ShotDialog != "" {
			a.shotDialog(o.ShotDialog)
		}
	})
}

// shotDialog abre diálogos e estados do compositor para conferência visual.
func (a *App) shotDialog(name string) {
	cv := a.chat
	var lastIn *msgRow
	for i := len(cv.rows) - 1; i >= 0; i-- {
		if !cv.rows[i].m.FromMe && cv.rows[i].m.Type == model.TypeText {
			lastIn = cv.rows[i]
			break
		}
	}
	switch name {
	case "forward":
		if lastIn != nil {
			a.showForward(cv.jid, lastIn.m.ID)
		}
	case "newchat":
		a.showNewChat()
	case "labels", "labels-edit", "labels-new": // etiquetas (labels.go): janelinha da primeira conversa com etiqueta
		a.shotLabels(name)
	case "starred":
		a.showStarred("")
	case "tasks": // painel de tarefas com o detalhe de uma tarefa com anotações
		a.showTasks()
		if u := a.dlg.tasks; u != nil && len(u.pend) > 0 {
			t := u.pend[0]
			for _, x := range u.pend {
				if x.Notes > 0 {
					t = x
					break
				}
			}
			u.openDetail(a, t)
		}
	case "tasks-attach": // detalhe com bloco de código no campo e imagem pendente acima dele
		a.showTasks()
		if u := a.dlg.tasks; u != nil && u.detail != nil {
			d := u.detail
			d.grow.buf.SetText("Resposta do fornecedor:\n```\nprazo: 10 dias úteis\n```")
			if cs, _ := a.st.Chats(false); len(cs) > 0 {
				for _, c := range cs {
					if c.AvatarPath != "" {
						d.setPending(c.AvatarPath)
						break
					}
				}
			}
		}
	case "tasks-add": // caixinha de adicionar tarefa pelo menu da mensagem
		if lastIn != nil {
			coreglib.TimeoutAdd(600, func() { cv.addTask(&lastIn.m) })
		}
	case "tasks-due": // seletor de prazo no cabeçalho do detalhe da primeira tarefa pendente
		a.showTasks()
		if u := a.dlg.tasks; u != nil && len(u.pend) > 0 {
			u.openDetail(a, u.pend[0])
		}
		coreglib.TimeoutAdd(600, func() {
			if u := a.dlg.tasks; u != nil && u.detail != nil {
				a.pickDue(u.detail.cal, u.detail.t)
			}
		})
	case "attach":
		if cs, _ := a.st.Chats(false); len(cs) > 0 {
			for _, c := range cs {
				if c.AvatarPath != "" {
					a.showAttachPreview(cv.jid, c.AvatarPath, model.TypeImage, nil, false)
					break
				}
			}
		}
	case "attach-multi": // prévia de vários arquivos (fotos das conversas), a segunda em destaque
		var ps []string
		cs, _ := a.st.Chats(false)
		for _, c := range cs {
			if c.AvatarPath != "" && len(ps) < 6 {
				ps = append(ps, c.AvatarPath)
			}
		}
		if d := cv.composer.attachFiles(ps, ""); d != nil && len(d.items) > 1 {
			d.selectItem(1)
		}
	case "reply":
		if lastIn != nil {
			cv.composer.setReply(&lastIn.m)
			cv.composer.setText("Combinado, até já! 👍")
		}
	case "viewer":
		for i := len(cv.rows) - 1; i >= 0; i-- {
			if cv.rows[i].m.Type == model.TypeImage {
				cv.openMedia(cv.rows[i])
				break
			}
		}
	case "typing":
		sender := cv.jid
		if lastIn != nil {
			sender = lastIn.m.SenderJID
		}
		a.sidebar.setTyping(cv.jid, sender, true, false)
		cv.refreshHeader()
	case "record":
		cv.composer.startRecording()
	case "emoji": // seletor de emoji do GTK, com as abas no pé
		cv.composer.openEmojis()
	case "stickers", "stickers-recent", "stickers-fav", "stickers-top", "stickers-recv":
		// seletor aberto na aba Figurinhas (na categoria do sufixo; sem ele, Recentes)
		cv.composer.stickerCat = strings.TrimPrefix(strings.TrimPrefix(name, "stickers"), "-")
		cv.composer.openStickers()
	case "note", "note-edit": // nota do contato: linha na conversa e seção nos dados (contactnote.go)
		a.shotNote(name == "note-edit")
	case "profile":
		a.showProfile()
	case "newgroup", "newgroup-name":
		a.showNewGroup()
		if name == "newgroup-name" {
			coreglib.TimeoutAdd(400, func() {
				if u := a.dlg.newGroup; u != nil && u.pick != nil {
					for i := 0; i < 3 && i < len(u.pick.items); i++ {
						u.pick.activate(i)
					}
					u.toName()
					u.name.SetText("Churrasco de sábado 🔥")
				}
			})
		}
	case "join":
		a.showJoinLink()
		a.dlg.join.entry.SetText("https://chat.whatsapp.com/AbCdEfGhIjKlMnOpQrStUv")
	case "status":
		a.showStatus()
	case "status-view", "status-view-text":
		a.showStatus()
		if l := a.dlg.status; l != nil {
			for i := range l.feeds {
				f := &l.feeds[i]
				if feedUnseen(f) && f.SenderJID != a.be.SelfJID() && (name == "status-view") == (f.Items[0].Type != model.TypeText) {
					a.openStatusViewer(l.feeds, i, 0)
					break
				}
			}
		}
	case "status-text":
		a.showTextStatus()
		a.dlg.textStatus.buf.SetText("Sextou! 🎉")
	case "invite":
		a.showInvite(cv.jid)
	case "addpeople":
		a.showAddParticipants(cv.jid)
	case "pair-phone", "pair-code":
		a.pair.showPhone()
		a.pair.phone.SetText("+55 11 98765-4321")
		if name == "pair-code" {
			a.pair.requestCode()
		}
	case "history", "history-loading", "history-loaded": // topo do histórico local (pílula do celular)
		coreglib.TimeoutAdd(50, func() bool {
			if cv.jid == "" {
				return false
			}
			if cv.loading || cv.queued || cv.hasPend {
				return true
			}
			cv.stick = false
			cv.vadj.SetValue(0)
			if cv.hasOlder {
				cv.maybeLoad()
				return true
			}
			if name != "history" {
				cv.requestHistory()
			}
			return false
		})
	case "caption": // salta para a primeira mídia com legenda longa da conversa aberta
		cv.shotJump(func(m *model.Message) bool { return m.Type == model.TypeImage && len(m.Text) > 60 })
	case "transcript": // salta para o primeiro áudio já transcrito da conversa aberta
		cv.shotJump(func(m *model.Message) bool { return m.Transcript != "" })
	case "emoji-msg": // salta para a primeira mensagem só de emoji da conversa aberta
		cv.shotJump(bareEmoji)
	case "badges": // contadores de 1 a 3 dígitos na lista e no botão de descer (centralização)
		if cs, _ := a.st.Chats(false); len(cs) > 5 {
			for i, n := range []int{7, 42, 128} {
				_ = a.st.SetUnread(cs[i+3].JID, n)
			}
			a.sidebar.reload()
		}
		coreglib.TimeoutAdd(1200, func() { // com --shot-scroll-up: o botão de descer já está à mostra
			cv.fabCount = 12
			cv.updateFab()
		})
	case "history-short": // conversa curta, parada no fim: pede o lote sem mexer na rolagem
		coreglib.TimeoutAdd(50, func() bool {
			if cv.jid == "" {
				return false
			}
			if cv.loading || cv.queued || cv.hasPend {
				return true
			}
			cv.requestHistory()
			return false
		})
	case "link":
		cv.composer.setText("Olha isso: https://www.exemplo.com.br/noticias/2026/12/festival")
	case "spell", "spell-menu": // corretor: frase com erros em pt e en (e o menu de sugestões)
		cv.composer.setText("Oi, tudo bme? Vou chegar atrazado, the meeting is tomorow. Veja https://exemplo.com e fale com @Pai")
		if name == "spell-menu" {
			coreglib.TimeoutAdd(600, func() {
				tv := cv.composer.tv
				r := tv.IterLocation(cv.composer.buf.IterAtOffset(len("Oi, tudo b")))
				x, y := tv.BufferToWindowCoords(gtk.TextWindowWidget, r.X(), r.Y()+r.Height()/2)
				cv.composer.spell.menu(float64(x), float64(y))
			})
		}
	case "text3", "text12": // caixa de texto com 3 ou 12 linhas
		n := 3
		if name == "text12" {
			n = 12
		}
		if a.chat.chat != nil {
			a.chat.composer.setText(strings.TrimSuffix(strings.Repeat("linha de teste\n", n), "\n"))
		}
	case "event-new", "event-invalid", "event-replies":
		a.shotEvent(name) // events.go
	case "update", "update-progress", "update-install", "update-error", "update-nopkg", "update-about", "update-latest", "update-model":
		a.shotUpdate(name)
	default:
		if sec, ok := strings.CutPrefix(name, "settings"); ok {
			a.showSettings(strings.TrimPrefix(sec, "-"))
		} else if t, ok := strings.CutPrefix(name, "goto-"); ok { // salta para a 1ª mensagem do tipo (goto-poll…)
			cv.shotJump(func(m *model.Message) bool { return m.Type == model.MsgType(t) })
		}
	}
}

// shotJump rola até a primeira mensagem carregada que satisfaz match (capturas).
func (cv *chatView) shotJump(match func(*model.Message) bool) {
	coreglib.TimeoutAdd(400, func() {
		for _, r := range cv.rows {
			if match(&r.m) {
				cv.scrollToMessage(r.m.ID)
				return
			}
		}
	})
}

// scheduleScreenshot prepara o estado pedido, espera renderizar, grava o PNG e sai.
func (a *App) scheduleScreenshot() {
	o := a.o
	step := uint(o.ShotDelay.Milliseconds())
	coreglib.TimeoutAdd(step, func() {
		if err := a.saveScreenshot(o.Screenshot); err != nil {
			fmt.Fprintln(os.Stderr, "captura:", err)
			a.exitCode = 1
		} else {
			fmt.Println("captura gravada em", o.Screenshot)
		}
		a.quit()
	})
}

// saveScreenshot renderiza a janela pelo próprio GTK (snapshot → textura → PNG).
// Feito em C (screenshot_cgo.go): o gotk4 trata GskRenderNode como GObject e quebra.
func (a *App) saveScreenshot(path string) error {
	if d := a.eventShotWindow(); d != nil { // diálogo de evento aberto: captura só ele (events.go)
		return renderWidgetPNG(objPtr(d), d.Width(), d.Height(), path)
	}
	if d := a.dlg.attach; d != nil && !d.closed { // prévia de anexos aberta: captura só ela
		return renderWidgetPNG(objPtr(d.win), d.win.Width(), d.win.Height(), path)
	}
	w, h := a.win.Width(), a.win.Height()
	if w <= 0 || h <= 0 {
		return errors.New("janela sem tamanho")
	}
	return renderWidgetPNG(objPtr(a.win), w, h, path)
}

// shotUpdate mostra a atualização pelo app com o atualizador falso do demo: a faixa ("update"),
// as fases e a falha dela, a seção Sobre e a oferta do modelo de transcrição.
func (a *App) shotUpdate(name string) {
	h := a.demoUpdater()
	if h == nil {
		return
	}
	if name != "update-latest" {
		h.SetNext(demoUpdate)
	}
	h.SetCanInstall(name != "update-nopkg")
	h.SetModel(name != "update-model")
	a.setUpdater(h)
	u := a.upd
	u.check(true)
	h.Hold(name == "update-progress")
	if name == "update-error" {
		h.FailNext("install", errors.New("falha de rede"))
	}
	switch name {
	case "update-about", "update-latest":
		a.showSettings("about")
	case "update-model":
		a.showSettings("chats")
	case "update-progress", "update-install", "update-error":
		u.restart = func() {}
		coreglib.TimeoutAdd(400, u.install)
	}
}
