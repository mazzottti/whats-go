package ui

import (
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"whats-go/internal/model"
)

// tasks confere as tarefas: adicionar pelo menu da mensagem (com e sem comentário,
// cancelar), painel do trilho (abre sozinho a primeira pendente no lugar da conversa),
// ordem e altura das linhas, detalhe (abrir pelo clique, prazo e conclusão pelo cabeçalho,
// anotações sem envio ao WhatsApp, código e imagem nas anotações, Ir para a conversa, Esc,
// outra conversa, excluir com o detalhe aberto), aviso da área principal, conversa anterior
// (volta ao sair do painel, não volta se outra foi aberta, Tarefas de novo, outro painel),
// editar comentário, tarefa avulsa, EvTasks e liberação do painel e do detalhe ao fechar.
func (t *uiTest) tasks() {
	a := t.a
	cv := a.chat
	chat := stFamilia
	var n0 int
	var idText, idPhoto string // mensagens de origem
	var keep []int64           // tarefas do demo (não são apagadas no fim)

	all := func() []model.Task {
		ts, _ := a.st.Tasks()
		return ts
	}
	byMsg := func(id string) *model.Task {
		for _, tk := range all() {
			if tk.MsgID == id && tk.ChatJID != "" {
				return &tk
			}
		}
		return nil
	}
	// row devolve a linha do painel e a tarefa que satisfaz match (ok=false se não está no painel).
	row := func(match func(*model.Task) bool) (*gtk.ListBoxRow, model.Task, bool) {
		u := a.dlg.tasks
		if u == nil {
			return nil, model.Task{}, false
		}
		for i := range u.pend {
			if match(&u.pend[i]) {
				return u.pendList.RowAtIndex(i), u.pend[i], true
			}
		}
		for i := range u.done {
			if match(&u.done[i]) {
				return u.doneList.RowAtIndex(i), u.done[i], true
			}
		}
		return nil, model.Task{}, false
	}
	isMsg := func(id string) func(*model.Task) bool {
		return func(tk *model.Task) bool { return tk.MsgID == id && tk.ChatJID != "" }
	}
	day := func(n int) int64 { return dayStart(time.Now().AddDate(0, 0, n)).Unix() }
	detail := func() *taskDetail {
		if u := a.dlg.tasks; u != nil {
			return u.detail
		}
		return nil
	}

	t.open(chat, nil)
	t.do("tarefas: Adicionar tarefa com comentário (menu da mensagem)", func() {
		for _, tk := range all() {
			keep = append(keep, tk.ID)
		}
		n0 = len(keep)
		r := t.lastIn()
		if r == nil {
			t.ok(false, "tarefas: sem mensagem recebida na Família")
			return
		}
		idText = r.m.ID
		t.run(cv.messageActions(&r.m, ""), "Adicionar tarefa")
		e := a.dlg.askEntry
		t.ok(e != nil && a.curPop != nil && a.curPop.Visible(), "tarefas: caixinha de adicionar não abriu")
	})
	t.wait("tarefas: campo de comentário sem foco", 1500, func() bool { e := a.dlg.askEntry; return e != nil && e.StateFlags()&gtk.StateFlagFocusWithin != 0 })
	t.do("", func() {
		a.dlg.askEntry.SetText("  Conferir o horário  ")
		a.dlg.askEntry.Emit("activate") // Enter
	})
	t.wait("tarefas: tarefa com comentário não gravada", 2000, func() bool {
		tk := byMsg(idText)
		return tk != nil && tk.Comment == "Conferir o horário" && tk.Preview != "" && tk.Sender != "" &&
			tk.ChatName == a.chatName(chat) && tk.MsgTS > 0 && tk.Created > 0 && tk.Due == 0 && tk.Done == 0
	})
	t.toastHas("tarefas: aviso ao adicionar", 1500, "Tarefa adicionada")
	t.do("tarefas: caixinha fecha ao confirmar", func() { t.ok(a.curPop == nil, "tarefas: caixinha continuou aberta") })

	t.do("tarefas: Esc cancela a caixinha", func() {
		t.run(cv.messageActions(&cv.byID[idText].m, ""), "Adicionar tarefa")
		a.dlg.askEntry.SetText("não gravar")
		a.curPop.Popdown() // o que o Esc faz no popover
	})
	t.add(300, func() { t.ok(len(all()) == n0+1, fmt.Sprintf("tarefas: cancelar gravou (%d tarefas)", len(all()))) })

	t.do("tarefas: Adicionar tarefa sem comentário (foto)", func() {
		var m *model.Message
		for i := len(cv.rows) - 1; i >= 0; i-- {
			if r := cv.rows[i]; r.m.Type == model.TypeImage && len(r.m.Thumb) > 0 {
				m = &r.m
				break
			}
		}
		if m == nil {
			t.ok(false, "tarefas: sem foto na Família")
			return
		}
		idPhoto = m.ID
		t.run(cv.messageActions(m, ""), "Adicionar tarefa")
		a.dlg.askEntry.Emit("activate") // Enter com o campo vazio
	})
	t.wait("tarefas: tarefa sem comentário não gravada (com miniatura)", 2000, func() bool {
		tk := byMsg(idPhoto)
		return tk != nil && tk.Comment == "" && tk.MsgType == model.TypeImage && len(tk.Thumb) > 0
	})
	t.noError("adicionar tarefa")

	// painel: troca a área principal na hora (a conversa fecha e a primeira pendente abre)
	t.do("tarefas: painel pelo trilho", func() {
		t.ok(cv.jid == chat, "tarefas: conversa não estava aberta antes do painel")
		a.rail.btns["tasks"].Activate()
	})
	t.wait("tarefas: painel não abriu com a primeira pendente no lugar da conversa", 2000, func() bool {
		u, d := a.dlg.tasks, detail()
		return u != nil && a.rail.active == "tasks" && a.left.VisibleChildName() == u.p.name && u.pendList != nil &&
			len(u.pend) > 0 && d != nil && d.t.ID == u.pend[0].ID && cv.jid == "" && u.prev == chat &&
			a.chatStack.VisibleChildName() == "task" && u.pendList.RowAtIndex(0).IsSelected()
	})
	t.wait("tarefas: campo de anotação sem foco ao abrir sozinho", 1500, func() bool {
		d := detail()
		return d != nil && d.grow.tv.StateFlags()&gtk.StateFlagFocusWithin != 0
	})
	t.do("tarefas: itens, ordem, destaque do vencido e altura das linhas", func() {
		u := a.dlg.tasks
		t.ok(len(u.pend)+len(u.done) == n0+2, fmt.Sprintf("tarefas: %d itens para %d tarefas", len(u.pend)+len(u.done), n0+2))
		t.ok(findText(u.p.box, "Conferir o horário"), "tarefas: comentário não aparece")
		_, ph, _ := row(isMsg(idPhoto))
		_, tx, _ := row(isMsg(idText))
		ip, it := -1, -1
		for i := range u.pend {
			switch u.pend[i].ID {
			case ph.ID:
				ip = i
			case tx.ID:
				it = i
			}
		}
		t.ok(ip >= 0 && it > ip, fmt.Sprintf("tarefas: sem prazo fora da ordem (foto %d, texto %d)", ip, it))
		hMax := 0
		for i := range u.pend {
			r := u.pendList.RowAtIndex(i)
			if i > 0 && u.pend[i].Due > 0 && (u.pend[i-1].Due == 0 || u.pend[i-1].Due > u.pend[i].Due) {
				t.ok(false, "tarefas: com prazo fora da ordem de vencimento")
			}
			if over := u.pend[i].Due > 0 && u.pend[i].Due < day(0); over != hasClass(r, "overdue") {
				t.ok(false, "tarefas: destaque de vencida errado: "+u.pend[i].Comment)
			}
			if b, ok := r.ComputeBounds(u.pendList); ok { // com o preenchimento da linha
				hMax = max(hMax, int(b.Height()+0.5))
			}
		}
		// duas linhas por tarefa, como as conversas da lista (antes: ~108 px, com foto ~140)
		t.ok(hMax > 0 && hMax <= 64, fmt.Sprintf("tarefas: linha da lista com %d px (máximo 64)", hMax))
		fmt.Printf("[ui] tarefas: altura da linha na lista = %d px\n", hMax)
		t.ok(u.doneExp != nil && !u.doneExp.Expanded(), "tarefas: concluídas não começam recolhidas")
	})

	// detalhe: clicar na tarefa abre o detalhe na área principal (a conversa fecha)
	t.do("tarefas: clicar abre o detalhe", func() {
		if r, _, ok := row(isMsg(idText)); ok {
			r.Activate()
		}
	})
	t.wait("tarefas: detalhe não abriu", 2000, func() bool {
		d := detail()
		r, tk, _ := row(isMsg(idText))
		return d != nil && d.t.ID == tk.ID && a.chatStack.VisibleChildName() == "task" && cv.jid == "" &&
			r != nil && r.IsSelected() && d.goBtn != nil && findText(d.box, "Conferir o horário")
	})

	// prazo pelo cabeçalho do detalhe
	due := func(n int, remove bool) {
		d := detail()
		if d == nil {
			t.ok(false, "tarefas: sem detalhe aberto para o prazo")
			return
		}
		a.pickDue(d.cal, d.t)
		cal := a.dlg.taskCal
		t.ok(cal != nil && a.curPop != nil && a.curPop.Visible(), "tarefas: calendário não abriu")
		a.closePopup()
		if remove {
			t.run(a.dueItems(cal, d.t), "Remover prazo")
			return
		}
		if n == 1 {
			t.ok(action(a.dueItems(cal, d.t), "Remover prazo") == nil, "tarefas: Remover prazo sem prazo definido")
		}
		x := time.Now().AddDate(0, 0, n)
		cal.SelectDay(glib.NewDateTimeLocal(x.Year(), int(x.Month()), x.Day(), 12, 0, 0))
		t.run(a.dueItems(cal, d.t), "Definir prazo")
	}
	t.do("tarefas: definir prazo pelo cabeçalho (amanhã)", func() { due(1, false) })
	t.wait("tarefas: prazo não gravado/mostrado", 2000, func() bool {
		tk, d := byMsg(idText), detail()
		r, _, _ := row(isMsg(idText))
		return tk != nil && tk.Due == day(1) && d != nil && d.due.Text() == "Prazo: amanhã" && r != nil &&
			findText(r, "amanhã") && !hasClass(r, "overdue")
	})
	t.do("tarefas: prazo vencido fica destacado", func() { due(-1, false) })
	t.wait("tarefas: vencida sem destaque", 2000, func() bool {
		d := detail()
		r, tk, _ := row(isMsg(idText))
		return r != nil && tk.Due == day(-1) && findText(r, "ontem") && hasClass(r, "overdue") &&
			d != nil && d.due.HasCSSClass("overdue") && d.due.Text() == "Prazo: ontem"
	})
	t.do("tarefas: remover prazo pelo cabeçalho", func() { due(0, true) })
	t.wait("tarefas: prazo não removido", 2000, func() bool {
		r, tk, ok := row(isMsg(idText))
		d := detail()
		return ok && tk.Due == 0 && !hasClass(r, "overdue") && d != nil && !d.due.Visible()
	})

	// anotações: só no banco local; nenhuma mensagem nova em conversa nenhuma
	lastMsgs := func() map[string]string {
		m := map[string]string{}
		for _, arch := range []bool{false, true} {
			cs, _ := a.st.Chats(arch)
			for _, c := range cs {
				if ms, _ := a.st.MessagesBefore(c.JID, nil, 1); len(ms) > 0 {
					m[c.JID] = ms[0].ID
				}
			}
		}
		return m
	}
	var before map[string]string
	notes := func() []model.TaskNote {
		tk := byMsg(idText)
		if tk == nil {
			return nil
		}
		ns, _ := a.st.TaskNotes(tk.ID)
		return ns
	}
	t.do("tarefas: anotação pelo botão de adicionar", func() {
		before = lastMsgs()
		d := detail()
		t.ok(!d.add.Sensitive(), "tarefas: adicionar ativo com o campo vazio")
		d.grow.buf.SetText("  Liguei e ficou para sexta  ")
		t.ok(d.add.Sensitive() && !d.ph.Visible(), "tarefas: adicionar inativo com texto")
		d.add.Activate()
	})
	t.wait("tarefas: anotação não aparece no detalhe e na lista", 2000, func() bool {
		d := detail()
		r, tk, _ := row(isMsg(idText))
		ns := notes()
		return len(ns) == 1 && ns[0].Text == "Liguei e ficou para sexta" && d != nil && d.grow.text() == "" &&
			findText(d.notes, "Liguei e ficou para sexta") && tk.Notes == 1 && findText(r, "Liguei e ficou para sexta")
	})
	t.do("tarefas: anotação com Enter (Shift+Enter quebra a linha)", func() {
		d := detail()
		d.grow.buf.SetText("Linha 1")
		t.ok(!a.enterKey(d.grow.buf, gdk.ShiftMask, d.addNote) && len(notes()) == 1, "tarefas: Shift+Enter gravou a anotação")
		d.grow.buf.SetText("Linha 1\nLinha 2")
		t.ok(a.enterKey(d.grow.buf, 0, d.addNote), "tarefas: Enter não foi tratado")
	})
	t.wait("tarefas: segunda anotação não gravada (última na lista)", 2000, func() bool {
		r, tk, _ := row(isMsg(idText))
		ns := notes()
		return len(ns) == 2 && ns[1].Text == "Linha 1\nLinha 2" && tk.LastNote == "Linha 1\nLinha 2" &&
			findText(r, "Linha 1 Linha 2") && findText(detail().notes, "Linha 1\nLinha 2")
	})
	t.do("tarefas: anotar não envia nada ao WhatsApp", func() {
		after := lastMsgs()
		same := len(after) == len(before)
		for k, v := range before {
			same = same && after[k] == v
		}
		t.ok(same && cv.jid == "", "tarefas: anotação gerou mensagem em alguma conversa")
	})
	t.do("tarefas: excluir anotação (botão direito)", func() {
		ns := notes()
		if len(ns) < 2 {
			t.ok(false, "tarefas: sem anotações para excluir")
			return
		}
		t.ok(action(a.noteItems(ns[0]), "Copiar") != nil, "tarefas: Copiar ausente no menu da anotação")
		t.run(a.noteItems(ns[0]), "Excluir anotação")
	})
	t.yes("excluir anotação")
	t.wait("tarefas: anotação não excluída", 2000, func() bool {
		ns := notes()
		d := detail()
		return len(ns) == 1 && d != nil && !findText(d.notes, "Liguei e ficou para sexta") && findText(d.notes, "Linha 1\nLinha 2")
	})

	// concluir pelo cabeçalho e reabrir pela lista
	t.do("tarefas: concluir pelo cabeçalho", func() { detail().check.SetActive(true) })
	t.wait("tarefas: concluída não foi para a seção recolhida", 2000, func() bool {
		u, d := a.dlg.tasks, detail()
		tk := byMsg(idText)
		if u == nil || tk == nil || tk.Done == 0 || u.doneExp == nil || d == nil {
			return false
		}
		_, in, _ := row(func(x *model.Task) bool { return x.ID == tk.ID })
		return in.Done > 0 && u.doneExp.Label() == fmt.Sprintf("Concluídas (%d)", len(u.done)) &&
			d.box.HasCSSClass("task-done") && !d.cal.Visible() && d.check.Active()
	})
	t.do("tarefas: reabrir pela seção de concluídas", func() {
		a.dlg.tasks.doneExp.SetExpanded(true)
		if r, _, ok := row(isMsg(idText)); ok && findCheck(r) != nil {
			findCheck(r).SetActive(false)
		}
	})
	t.wait("tarefas: reabrir não funcionou", 2000, func() bool {
		tk, d := byMsg(idText), detail()
		u := a.dlg.tasks
		return tk != nil && tk.Done == 0 && u != nil && u.doneExp != nil && u.doneExp.Expanded() &&
			d != nil && !d.check.Active() && !d.box.HasCSSClass("task-done")
	})

	// editar comentário (menu da linha)
	t.do("tarefas: ⋮ de cada tarefa abre o menu dela", func() {
		r, _, _ := row(isMsg(idPhoto))
		b, _ := findClass(r, "task-more").(*gtk.Button)
		if b == nil {
			t.ok(false, "tarefas: linha sem o botão de opções")
			return
		}
		b.Activate()
	})
	t.wait("tarefas: menu do ⋮ sem editar ou excluir", 2000, func() bool {
		return a.curPop != nil && findText(a.curPop, "Editar comentário") && findText(a.curPop, "Excluir tarefa…")
	})
	t.do("", func() { a.closePopup() })
	t.do("tarefas: editar comentário", func() {
		r, tk, _ := row(isMsg(idPhoto))
		t.run(a.taskRowItems(r, tk), "Editar comentário")
		e := a.dlg.askEntry
		t.ok(e != nil && e.Text() == "", "tarefas: editar não abriu com o comentário atual")
		e.SetText("Mandar para a gráfica")
		e.Emit("activate")
	})
	t.wait("tarefas: comentário editado não gravado/mostrado", 2000, func() bool {
		r, tk, _ := row(isMsg(idPhoto))
		return r != nil && tk.Comment == "Mandar para a gráfica" && findText(r, "Mandar para a gráfica")
	})

	// avulsa
	t.do("tarefas: tarefa avulsa pelo campo do topo", func() {
		u := a.dlg.tasks
		u.entry.SetText("Comprar pão")
		u.entry.Emit("activate")
	})
	t.wait("tarefas: avulsa não criada", 2000, func() bool {
		r, tk, ok := row(func(x *model.Task) bool { return x.ChatJID == "" && x.Comment == "Comprar pão" })
		return ok && tk.Done == 0 && findText(r, "Tarefa avulsa") && a.dlg.tasks.entry.Text() == ""
	})
	t.do("tarefas: detalhe da avulsa sem Ir para a conversa", func() {
		r, _, _ := row(func(x *model.Task) bool { return x.ChatJID == "" && x.Comment == "Comprar pão" })
		r.Activate()
		d := detail()
		t.ok(d != nil && d.t.Comment == "Comprar pão" && d.goBtn == nil, "tarefas: detalhe da avulsa errado")
		t.ok(action(a.taskRowItems(r, d.t), "Ir para a conversa") == nil, "tarefas: Ir para a conversa na avulsa")
	})

	// EvTasks: mudança feita fora do painel aparece nele
	t.do("tarefas: EvTasks atualiza o painel aberto", func() {
		_ = a.st.PutTask(&model.Task{Comment: "Tarefa vinda do evento", Created: time.Now().Unix()})
		t.h.Inject(model.EvTasks{})
	})
	t.wait("tarefas: painel não atualizou com EvTasks", 2000, func() bool {
		u := a.dlg.tasks
		return u != nil && findText(u.p.box, "Tarefa vinda do evento")
	})

	// Ir para a conversa: fecha o detalhe e abre a mensagem (o painel continua aberto)
	t.do("tarefas: Ir para a conversa", func() {
		if r, _, ok := row(isMsg(idPhoto)); ok {
			r.Activate()
		}
		if d := detail(); d != nil && d.goBtn != nil {
			d.goBtn.Activate()
		} else {
			t.ok(false, "tarefas: detalhe da foto sem Ir para a conversa")
		}
	})
	t.wait("tarefas: não abriu a conversa na mensagem", 3000, func() bool {
		u := a.dlg.tasks
		return cv.jid == chat && cv.byID[idPhoto] != nil && u != nil && !u.p.closed && u.detail == nil &&
			a.chatStack.VisibleChildName() == "chat" && a.chatStack.ChildByName("task") == nil && u.prev == ""
	})
	t.do("tarefas: mensagem que não existe mais abre só a conversa", func() {
		a.closeChat()
		a.openTask(&model.Task{ChatJID: chat, MsgID: "nao-existe"})
	})
	t.wait("tarefas: conversa não abriu", 3000, func() bool { return cv.jid == chat && len(cv.rows) > 0 })
	t.toastHas("tarefas: aviso de mensagem ausente", 1500, "A mensagem original não está mais neste computador")

	// com o detalhe aberto, abrir outra conversa (lista, notificação) mostra a conversa;
	// abrir uma tarefa sobre a conversa aberta a guarda como anterior
	t.do("tarefas: abrir conversa com o detalhe aberto", func() {
		if r, _, ok := row(isMsg(idPhoto)); ok {
			r.Activate()
		}
		u := a.dlg.tasks
		t.ok(detail() != nil && cv.jid == "" && u.prev == chat, "tarefas: detalhe não abriu sobre a conversa (ou não a guardou)")
		a.openChat(stEquipe, nil)
	})
	t.wait("tarefas: conversa não substituiu o detalhe", 3000, func() bool {
		u := a.dlg.tasks
		return detail() == nil && cv.jid == stEquipe && len(cv.rows) > 0 && a.chatStack.VisibleChildName() == "chat" &&
			u != nil && u.prev == ""
	})
	// Esc fecha o detalhe e mostra o aviso (a conversa só volta ao sair do painel)
	t.do("tarefas: Esc fecha o detalhe e mostra o aviso", func() {
		if r, _, ok := row(isMsg(idPhoto)); ok {
			r.Activate()
		}
		t.ok(detail() != nil && cv.jid == "" && a.dlg.tasks.prev == stEquipe, "tarefas: detalhe não abriu")
		a.onEscape()
	})
	t.wait("tarefas: Esc não deixou o aviso no lugar do detalhe", 3000, func() bool {
		u := a.dlg.tasks
		return detail() == nil && cv.jid == "" && u != nil && !u.p.closed && u.prev == stEquipe &&
			a.chatStack.VisibleChildName() == "empty" && a.empty.tasks && a.empty.title.Text() == emptyTasksTitle &&
			!a.empty.foot.Visible() && a.chatStack.ChildByName("task") == nil
	})
	// clicar de novo em Tarefas refaz o painel sem reabrir a conversa nem perdê-la
	var oldU *tasksUI
	t.do("tarefas: Tarefas de novo com o painel aberto", func() {
		oldU = a.dlg.tasks
		a.rail.btns["tasks"].Activate()
	})
	t.wait("tarefas: Tarefas de novo perdeu a conversa anterior ou não abriu a primeira pendente", 3000, func() bool {
		u, d := a.dlg.tasks, detail()
		return u != nil && u != oldU && oldU.p.closed && u.prev == stEquipe && cv.jid == "" && d != nil &&
			len(u.pend) > 0 && d.t.ID == u.pend[0].ID && len(a.panels) == 1
	})

	// anotações com código e imagem
	imgs := t.notesCodeImage(func() *taskDetail {
		if r, _, ok := row(isMsg(idText)); ok {
			r.Activate()
		}
		return detail()
	}, func() model.Task { _, tk, _ := row(isMsg(idText)); return tk }, func() *gtk.ListBoxRow { r, _, _ := row(isMsg(idText)); return r })

	// excluir a tarefa com o detalhe aberto (as anotações vão junto)
	var gone int64
	t.do("tarefas: excluir pela lixeira do detalhe pede a palavra", func() {
		if r, _, ok := row(isMsg(idText)); ok {
			r.Activate()
		}
		d := detail()
		if d == nil {
			t.ok(false, "tarefas: detalhe não abriu para excluir")
			return
		}
		gone = d.t.ID
		d.trash.Activate()
	})
	t.wait("tarefas: confirmação de exclusão não apareceu", 2000, func() bool { return a.dlg.confirmOK != nil && a.dlg.confirmEntry != nil })
	t.do("tarefas: só a palavra certa libera o botão", func() {
		ok, e := a.dlg.confirmOK, a.dlg.confirmEntry
		if ok == nil || e == nil {
			return
		}
		t.ok(!ok.Sensitive(), "tarefas: Excluir liberado sem a palavra")
		e.SetText("exclui")
		t.ok(!ok.Sensitive(), "tarefas: Excluir liberado com a palavra errada")
		e.SetText(" Excluir ")
		t.ok(ok.Sensitive(), "tarefas: Excluir não liberou com a palavra certa")
	})
	t.yes("excluir tarefa")
	t.wait("tarefas: tarefa não excluída / detalhe não fechou", 3000, func() bool {
		_, _, ok := row(isMsg(idText))
		ns, _ := a.st.TaskNotes(gone)
		gone := true
		for _, p := range *imgs {
			gone = gone && !fileExists(p)
		}
		return byMsg(idText) == nil && !ok && len(ns) == 0 && detail() == nil && cv.jid == "" && gone &&
			a.chatStack.ChildByName("task") == nil && a.chatStack.VisibleChildName() == "empty" && a.empty.tasks
	})
	t.do("tarefas: limpar as criadas pelo teste", func() {
		old := map[int64]bool{}
		for _, id := range keep {
			old[id] = true
		}
		for _, tk := range all() {
			if !old[tk.ID] {
				_ = a.st.DeleteTask(tk.ID)
			}
		}
		a.handleEvent(model.EvTasks{})
		t.ok(len(all()) == n0, fmt.Sprintf("tarefas: %d tarefas depois da limpeza (esperado %d)", len(all()), n0))
	})
	t.noError("tarefas")

	// fechar o painel com o detalhe aberto libera os dois e reabre a conversa anterior
	var old *tasksUI
	var oldD *taskDetail
	t.do("tarefas: Conversas no trilho fecha o painel e o detalhe", func() {
		old = a.dlg.tasks
		if old != nil && len(old.pend) > 0 {
			old.openDetail(a, old.pend[0])
		}
		oldD = detail()
		t.ok(oldD != nil && cv.jid == "", "tarefas: detalhe não abriu antes de fechar o painel")
		a.rail.btns["chats"].Activate()
	})
	t.wait("tarefas: painel/detalhe não foram fechados/liberados", 3000, func() bool {
		return a.dlg.tasks == nil && old != nil && old.p.closed && len(a.panels) == 0 && a.rail.active == "chats" &&
			oldD != nil && oldD.closed && a.chatStack.ChildByName("task") == nil && cv.jid == stEquipe &&
			a.chatStack.VisibleChildName() == "chat" && !a.empty.tasks && a.empty.title.Text() == emptyTitle
	})
	// abrir outro painel (favoritas) a partir de Tarefas também reabre a conversa anterior
	t.do("tarefas: Favoritas a partir de Tarefas", func() {
		a.showTasks() // o que os botões do trilho fazem
		t.ok(cv.jid == "" && a.dlg.tasks != nil && a.dlg.tasks.prev == stEquipe, "tarefas: painel não guardou a conversa")
		a.showStarred("")
	})
	t.wait("tarefas: Favoritas não reabriu a conversa anterior", 3000, func() bool {
		return a.dlg.tasks == nil && a.dlg.starredPnl != nil && a.rail.active == "chats" && cv.jid == stEquipe && a.chatStack.ChildByName("task") == nil &&
			!a.empty.tasks
	})
	// sem conversa antes: sair do painel deixa a página de boas-vindas
	t.do("tarefas: painel sem conversa anterior", func() {
		a.closePanels()
		a.closeChat()
		a.showTasks()
		t.ok(a.dlg.tasks != nil && a.dlg.tasks.prev == "", "tarefas: conversa anterior sem conversa aberta")
		a.onEscape() // fecha o detalhe: fica o aviso
		a.onEscape() // fecha o painel
	})
	t.wait("tarefas: sair do painel sem conversa anterior", 3000, func() bool {
		return a.dlg.tasks == nil && cv.jid == "" && a.chatStack.VisibleChildName() == "empty" && !a.empty.tasks &&
			a.empty.foot.Visible() && len(a.panels) == 0
	})
	t.do("", func() { a.openChat(stEquipe, nil) })
	t.noError("tarefas: conversa anterior")
}

// notesCodeImage confere código e imagem nas anotações do detalhe que open abre: Enter
// dentro de bloco ``` aberto, botão Código (com e sem seleção), bloco numa caixa própria
// (legenda, copiar, sem ``` na lista), imagem pelo arquivo e colada (prévia, remover,
// temporário apagado ao trocar e ao fechar, recusa de arquivo grande), miniatura,
// visualizador sem conversa, "Copiar" só com texto, arquivo sumido e exclusão do arquivo.
// Devolve os arquivos de imagem que ficaram no store (somem quando a tarefa for excluída).
func (t *uiTest) notesCodeImage(open func() *taskDetail, task func() model.Task, row func() *gtk.ListBoxRow) *[]string {
	a := t.a
	var imgs []string
	detail := func() *taskDetail {
		if u := a.dlg.tasks; u != nil {
			return u.detail
		}
		return nil
	}
	notes := func() []model.TaskNote {
		ns, _ := a.st.TaskNotes(task().ID)
		return ns
	}
	last := func() model.TaskNote {
		if ns := notes(); len(ns) > 0 {
			return ns[len(ns)-1]
		}
		return model.TaskNote{}
	}
	var n0 int
	t.do("anotações: Enter dentro de bloco ``` aberto quebra a linha", func() {
		d := open()
		if d == nil {
			t.ok(false, "anotações: detalhe não abriu")
			return
		}
		n0 = len(notes())
		d.grow.buf.SetText("```go\nx := 1")
		t.ok(d.onKey(gdk.KEY_Return, 0) && d.grow.text() == "```go\nx := 1\n" && len(notes()) == n0,
			"anotações: Enter no bloco aberto gravou ou não quebrou a linha: "+d.grow.text())
		t.ok(!d.onKey(gdk.KEY_Return, gdk.ShiftMask), "anotações: Shift+Enter no bloco não seguiu o padrão")
	})
	t.do("anotações: checklist pelo botão, Enter continua e item vazio encerra", func() {
		d := detail()
		d.grow.buf.SetText("leite")
		d.toggleList()
		t.ok(d.grow.text() == "* leite", "checklist: botão não criou o item: "+d.grow.text())
		d.toggleList()
		t.ok(d.grow.text() == "leite", "checklist: botão não desfez o item: "+d.grow.text())
		d.onKey(gdk.KEY_l, gdk.ControlMask)
		d.grow.buf.PlaceCursor(d.grow.buf.EndIter())
		t.ok(d.onKey(gdk.KEY_Return, 0) && d.grow.text() == "* leite\n* " && len(notes()) == n0,
			"checklist: Enter não começou o próximo item: "+d.grow.text())
		d.grow.buf.InsertAtCursor("pão")
		d.onKey(gdk.KEY_Return, 0)
		d.onKey(gdk.KEY_Return, 0)
		t.ok(len(notes()) == n0+1 && last().Text == "* leite\n* pão" && d.grow.text() == "", "checklist: item vazio não encerrou e gravou: "+last().Text)
	})
	t.wait("checklist: caixinhas não mostradas", 2000, func() bool {
		d := detail()
		return d != nil && hasClass(d.notes.LastChild(), "note-check") && findText(row(), "☑ 0/2 · leite pão")
	})
	t.do("checklist: marcar grava sem refazer a lista", func() {
		d := detail()
		line := d.notes.LastChild()
		item := gtk.BaseWidget(findClass(line, "note-check"))
		chk, _ := item.FirstChild().(*gtk.CheckButton)
		if chk == nil {
			t.ok(false, "checklist: item sem caixinha")
			return
		}
		chk.SetActive(true)
		t.ok(last().Text == "* [x] leite\n* pão" && item.HasCSSClass("checked"), "checklist: marcar não gravou: "+last().Text)
		t.ok(hasClass(d.notes.LastChild(), "checked"), "checklist: marcar refez a lista")
	})
	t.wait("checklist: andamento não atualizado na lista", 2000, func() bool { return findText(row(), "☑ 1/2 · leite pão") })
	t.do("checklist: limpar", func() {
		_ = a.st.DeleteTaskNote(last().ID)
		a.handleEvent(model.EvTasks{})
		t.ok(len(notes()) == n0, "checklist: anotação de teste ficou")
	})
	t.do("anotações: botão Código com seleção envolve o texto", func() {
		d := detail()
		buf := d.grow.buf
		buf.SetText("linha um")
		s, e := buf.Bounds()
		buf.SelectRange(s, e)
		d.insertCode() // o que o botão Código faz (Activate do botão é assíncrono)
		t.ok(d.grow.text() == "```\nlinha um\n```", "anotações: seleção não envolvida: "+d.grow.text())
	})
	t.do("anotações: botão Código sem seleção insere bloco vazio com o cursor dentro", func() {
		d := detail()
		d.grow.buf.SetText("Veja:")
		d.insertCode()
		t.ok(d.grow.text() == "Veja:\n```\n\n```" && d.beforeCursor() == "Veja:\n```\n",
			fmt.Sprintf("anotações: bloco vazio %q, cursor depois de %q", d.grow.text(), d.beforeCursor()))
		d.grow.buf.InsertAtCursor("fmt.Println(\"oi\")")
		d.grow.buf.PlaceCursor(d.grow.buf.EndIter())
		t.ok(d.onKey(gdk.KEY_Return, 0), "anotações: Enter com o bloco fechado não foi tratado")
	})
	t.wait("anotações: código não aparece numa caixa própria (ou a lista mostra ```)", 2000, func() bool {
		d, ns := detail(), notes()
		return d != nil && len(ns) == n0+1 && ns[n0].Text == "Veja:\n```\nfmt.Println(\"oi\")\n```" &&
			hasClass(d.notes, "code-block") && findText(d.notes, "fmt.Println(\"oi\")") && findText(d.notes, "Veja:") &&
			!labelHas(d.notes, "```") && findText(row(), "Veja: fmt.Println(\"oi\")") && d.grow.text() == ""
	})
	t.do("anotações: legenda da linguagem e copiar o código", func() {
		d := detail()
		d.grow.buf.SetText("```python\nprint(1)\n    recuo  mantido\n```")
		d.addNote()
	})
	t.wait("anotações: bloco com legenda", 2000, func() bool {
		d := detail()
		return d != nil && len(notes()) == n0+2 && findText(d.notes, "python") && findText(d.notes, "print(1)\n    recuo  mantido")
	})
	t.do("", func() {
		b, _ := findClass(detail().notes.LastChild(), "code-copy").(*gtk.Button)
		if b == nil {
			t.ok(false, "anotações: bloco sem botão de copiar")
			return
		}
		t.ok(b.TooltipText() == tipCopyCode, "anotações: botão de copiar sem dica")
		b.Activate()
		t.ok(action(a.noteItems(last()), "Copiar") != nil, "anotações: Copiar ausente com texto")
	})
	t.toastHas("anotações: copiar o código", 1500, "Código copiado")

	// imagem pelo arquivo: prévia, remover, adicionar ativo só com imagem
	img := filepath.Join(t.tmp, "anotacao.png")
	var pasted string
	t.do("anotações: imagem pendente pelo arquivo (prévia e remover)", func() {
		d := detail()
		t.ok(writePNG(img, 400, 300, color.RGBA{20, 120, 200, 255}) == nil, "anotações: não gravou a imagem de teste")
		t.ok(d.image.TooltipText() == tipNoteImage && d.code.TooltipText() == tipNoteCode, "anotações: botões sem dica")
		d.setPending(img)
		t.ok(d.pend == img && d.pendBox.Visible() && d.pendPic.Paintable() != nil && d.add.Sensitive() && d.grow.text() == "",
			"anotações: prévia da imagem ou botão de adicionar errados")
		a.dropFocus(d.box)
		d.attach(img)
		t.ok(d.grow.tv.HasFocus() && d.ph.Text() == noteImagePrompt && !d.image.FocusOnClick() && !d.add.FocusOnClick(),
			"anotações: anexar a imagem não deixou o cursor no campo para comentar")
		d.setPending("")
		t.ok(d.pend == "" && d.ph.Text() == notePrompt && !d.pendBox.Visible() && !d.add.Sensitive() && fileExists(img),
			"anotações: remover a imagem pendente não funcionou (ou apagou a origem)")
	})
	t.do("anotações: colar imagem e trocar apaga o temporário", func() {
		d := detail()
		d.attach(a.saveTempTexture(pngTexture(img)))
		pasted = d.pend
		t.ok(pasted != "" && a.tempFiles[pasted] && fileExists(pasted) && strings.HasPrefix(pasted, t.tmp),
			"anotações: imagem colada não ficou pendente no temporário: "+pasted)
		d.setPending(img)
		t.ok(!fileExists(pasted) && !a.tempFiles[pasted] && d.pend == img, "anotações: trocar a colada não apagou o temporário")
		d.add.Activate() // só imagem
	})
	t.wait("anotações: anotação só com imagem não gravada/mostrada", 2000, func() bool {
		d, n := detail(), last()
		ok := d != nil && len(notes()) == n0+3 && n.Text == "" && n.Image != "" && n.Image != img && fileExists(n.Image) &&
			fileExists(img) && hasClass(d.notes, "media-pic") && findText(row(), noteImageLabel) && !d.pendBox.Visible() &&
			len(d.pics) == 1
		if ok {
			imgs = append(imgs, n.Image)
		}
		return ok
	})
	t.do("anotações: só imagem não tem Copiar; visualizador sem conversa", func() {
		n := last()
		t.ok(action(a.noteItems(n), "Copiar") == nil && action(a.noteItems(n), "Excluir anotação") != nil,
			"anotações: menu da anotação só com imagem")
		a.showNoteImage(n)
	})
	t.wait("anotações: visualizador não mostrou a imagem da anotação", 2000, func() bool {
		v := a.dlg.viewer
		return v != nil && v.tex != nil && v.stage.VisibleChildName() == "pic" && !v.prevB.Sensitive() && !v.nextB.Sensitive() &&
			v.who.Text() == "Você"
	})
	t.do("", func() {
		if v := a.dlg.viewer; v != nil {
			v.close()
		}
	})
	t.wait("anotações: visualizador não fechou", 1500, func() bool { return a.dlg.viewer == nil })

	// recusa de arquivo grande; texto + imagem; colada cancelada ao fechar o detalhe
	t.do("anotações: imagem acima de 20 MB é recusada", func() {
		big := filepath.Join(t.tmp, "grande.png")
		t.ok(writePNG(big, 8, 8, color.RGBA{1, 2, 3, 255}) == nil && os.Truncate(big, model.MaxNoteImage+1) == nil, "anotações: arquivo grande")
		detail().setPending(big)
		t.ok(detail().pend == "" && fileExists(big), "anotações: imagem grande aceita (ou origem apagada)")
	})
	t.toastHas("anotações: aviso de imagem grande", 1500, "passa de 20 MB")
	t.do("anotações: texto com imagem", func() {
		d := detail()
		d.setPending(img)
		d.grow.buf.SetText("Comprovante *pago*")
		d.addNote()
	})
	t.wait("anotações: texto com imagem não gravado", 2000, func() bool {
		d, n := detail(), last()
		ok := d != nil && n.Text == "Comprovante *pago*" && fileExists(n.Image) && len(d.pics) == 2 &&
			findText(row(), "📷 Comprovante pago")
		if ok {
			imgs = append(imgs, n.Image)
		}
		return ok
	})
	t.do("anotações: fechar o detalhe cancela a colada e solta as texturas", func() {
		d := detail()
		d.attach(a.saveTempTexture(pngTexture(img)))
		pasted = d.pend
		pics := d.pics
		a.dlg.tasks.closeDetail(a)
		t.ok(pasted != "" && !fileExists(pasted) && !a.tempFiles[pasted], "anotações: fechar não apagou a colada pendente")
		t.ok(len(d.pics) == 0 && len(pics) == 2 && pics[0].Paintable() == nil, "anotações: texturas presas depois de fechar")
	})

	// arquivo sumido: aviso discreto no balão e no clique
	t.do("anotações: imagem sumida do disco", func() {
		d := open()
		ns := notes()
		var n model.TaskNote
		for _, x := range ns {
			if x.Image != "" && x.Text == "" {
				n = x
			}
		}
		t.ok(n.ID != 0 && os.Remove(n.Image) == nil, "anotações: sem a anotação só com imagem")
		d.shown = nil
		d.loadNotes()
		t.ok(hasClass(d.notes, "note-missing") && len(d.pics) == 1, "anotações: imagem sumida sem aviso")
		a.showNoteImage(n)
		t.ok(a.dlg.viewer == nil, "anotações: visualizador abriu sem arquivo")
	})
	t.toastHas("anotações: aviso de imagem sumida", 1500, "não está mais neste computador")

	// excluir a anotação com imagem apaga o arquivo
	var gone string
	t.do("anotações: excluir anotação com imagem", func() {
		n := last()
		gone = n.Image
		t.run(a.noteItems(n), "Excluir anotação")
	})
	t.yes("excluir anotação com imagem")
	t.wait("anotações: arquivo da anotação excluída ficou", 2000, func() bool {
		return gone != "" && !fileExists(gone) && len(notes()) == n0+3
	})
	t.noError("anotações com código e imagem")
	return &imgs
}

// labelHas diz se algum rótulo da subárvore de w contém s.
func labelHas(w gtk.Widgetter, s string) bool {
	if w == nil {
		return false
	}
	if l, ok := w.(*gtk.Label); ok && strings.Contains(l.Text(), s) {
		return true
	}
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if labelHas(c, s) {
			return true
		}
	}
	return false
}

// findClass devolve o primeiro widget da subárvore de w com a classe CSS cls.
func findClass(w gtk.Widgetter, cls string) gtk.Widgetter {
	if w == nil {
		return nil
	}
	if gtk.BaseWidget(w).HasCSSClass(cls) {
		return w
	}
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if r := findClass(c, cls); r != nil {
			return r
		}
	}
	return nil
}

// hasClass diz se algum widget da subárvore de w tem a classe CSS cls.
func hasClass(w gtk.Widgetter, cls string) bool {
	if w == nil {
		return false
	}
	if gtk.BaseWidget(w).HasCSSClass(cls) {
		return true
	}
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if hasClass(c, cls) {
			return true
		}
	}
	return false
}

// findCheck devolve a primeira caixa de marcar na subárvore de w.
func findCheck(w gtk.Widgetter) *gtk.CheckButton {
	if w == nil {
		return nil
	}
	if c, ok := w.(*gtk.CheckButton); ok {
		return c
	}
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if r := findCheck(c); r != nil {
			return r
		}
	}
	return nil
}
