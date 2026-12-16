package ui

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"whats-go/internal/model"
)

// eventWidgets percorre o cartão de evento: botões de resposta e textos dos rótulos.
func eventWidgets(w gtk.Widgetter) (btns []*gtk.Button, texts []string, count *gtk.Label) {
	var walk func(gtk.Widgetter)
	walk = func(w gtk.Widgetter) {
		switch v := w.(type) {
		case *gtk.Button:
			if v.HasCSSClass("event-btn") {
				btns = append(btns, v)
			}
		case *gtk.Label:
			texts = append(texts, v.Text())
			if v.HasCSSClass("event-count") {
				count = v
			}
		}
		for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			walk(c)
		}
	}
	if w != nil {
		walk(w)
	}
	return
}

// events confere os eventos: opção no menu +, cartão (folhinha, contagem, avatares e
// botões), responder e trocar a resposta, lista de quem respondeu, evento cancelado e
// passado sem botões, criação com validação ao lado dos campos, prévia "Evento: nome",
// cancelamento pelo menu da mensagem (só no meu) e o formulário aberto/fechado sem sobras.
func (t *uiTest) events() {
	a := t.a
	cv := a.chat
	self := a.be.SelfJID()
	var ev, canceled, past, mine *model.Message
	row := func(m *model.Message) *msgRow {
		if m == nil {
			return nil
		}
		return cv.byID[m.ID]
	}
	card := func(m *model.Message) ([]*gtk.Button, []string, *gtk.Label) {
		if r := row(m); r != nil && r.bubble != nil {
			return eventWidgets(r.bubble)
		}
		return nil, nil, nil
	}
	has := func(texts []string, s string) bool {
		for _, x := range texts {
			if x == s {
				return true
			}
		}
		return false
	}
	stored := func(m *model.Message) model.EventInfo {
		if m == nil {
			return model.EventInfo{}
		}
		e, _ := model.ParseEvent(t.msg(m.ChatJID, m.ID))
		return e
	}

	t.do("eventos: demo e opção Evento no menu +", func() {
		ev = t.find(model.TypeEvent, func(m *model.Message) bool {
			e, ok := model.ParseEvent(m)
			return ok && !e.Canceled && len(e.Responses) > 0
		})
		canceled = t.find(model.TypeEvent, func(m *model.Message) bool { e, _ := model.ParseEvent(m); return e.Canceled })
		past = t.find(model.TypeEvent, func(m *model.Message) bool {
			e, ok := model.ParseEvent(m)
			return ok && !e.Canceled && e.Past(time.Now())
		})
		t.ok(ev != nil && canceled != nil && past != nil, "faltam eventos no demo (com respostas, cancelado e passado)")
		found := false
		for mm, i := gio.BaseMenuModel(cv.composer.attach.MenuModel()), 0; mm != nil && i < mm.NItems(); i++ {
			if v := mm.ItemAttributeValue(i, "label", glib.NewVariantType("s")); v != nil && v.String() == "Evento" {
				found = true
			}
		}
		t.ok(found, "menu + sem a opção Evento")
		if ev != nil {
			a.openChat(ev.ChatJID, ev)
		}
	})
	t.wait("evento não carregado na conversa", 3000, func() bool { return row(ev) != nil && row(ev).bubble != nil })
	t.do("eventos: cartão com folhinha, contagem, avatares e botões", func() {
		if ev == nil {
			return
		}
		btns, texts, count := card(ev)
		e := stored(ev)
		st := time.Unix(e.Start, 0)
		t.ok(len(btns) == 3, fmt.Sprintf("cartão com %d botões de resposta (esperado 3)", len(btns)))
		t.ok(has(texts, fmt.Sprint(st.Day())) && has(texts, strings.ToUpper(string([]rune(months[st.Month()-1])[:3]))), "folhinha sem dia/mês")
		t.ok(has(texts, eventWhen(&e)) && has(texts, e.Location), "cartão sem horário ou local")
		t.ok(count != nil && count.Text() == eventCounts(&e) && count.HasCSSClass("click"), "contagem ausente ou não clicável")
		t.ok(strings.HasPrefix(eventCounts(&e), "3 vão · 1 talvez · 1 não vai"), "contagem do demo: "+eventCounts(&e))
		cv.respondEvent(ev.ChatJID, ev.ID, model.EventGoing)
	})
	t.wait("resposta Vou não gravada", 2500, func() bool { return stored(ev).Responses[self].R == model.EventGoing })
	t.wait("cartão não destacou Vou", 2500, func() bool {
		btns, _, count := card(ev)
		return len(btns) == 3 && btns[0].HasCSSClass("on") && !btns[2].HasCSSClass("on") && count != nil &&
			strings.HasPrefix(count.Text(), "4 vão")
	})
	t.do("eventos: trocar para Não vou pelo botão", func() {
		if btns, _, _ := card(ev); len(btns) == 3 {
			btns[2].Activate()
		}
	})
	t.wait("troca para Não vou não gravada", 2500, func() bool { return stored(ev).Responses[self].R == model.EventNotGoing })
	t.wait("cartão não acompanhou a troca", 2500, func() bool {
		btns, _, count := card(ev)
		return len(btns) == 3 && btns[2].HasCSSClass("on") && !btns[0].HasCSSClass("on") && count != nil &&
			count.Text() == "3 vão · 1 talvez · 2 não vão"
	})
	t.do("eventos: lista de quem respondeu", func() {
		if ev == nil {
			return
		}
		a.showEventReplies(t.msg(ev.ChatJID, ev.ID))
		w := a.dlg.eventReplies
		t.ok(w != nil, "lista de respostas não abriu")
		if w != nil {
			_, texts, _ := eventWidgets(w)
			t.ok(has(texts, "Você") && has(texts, "Vão (3)") && has(texts, "Não vão (2)") && has(texts, "Talvez (1)"),
				fmt.Sprintf("lista de respostas incompleta: %v", texts))
			a.closeWindow(w)
		}
	})
	t.wait("lista de respostas não fechou", 2000, func() bool { return a.dlg.eventReplies == nil })

	// cancelado e passado: marcados e sem botões
	t.do("eventos: cancelado sem botões", func() {
		if canceled != nil && past != nil {
			a.openChat(canceled.ChatJID, canceled)
		}
	})
	t.wait("evento cancelado não carregado", 3000, func() bool { return row(canceled) != nil })
	t.do("", func() {
		if canceled == nil || past == nil {
			return
		}
		btns, texts, _ := card(canceled)
		t.ok(len(btns) == 0 && has(texts, "Evento cancelado"), "evento cancelado com botões ou sem a marca")
		t.ok(action(cv.messageActions(ev, ""), "Cancelar evento") == nil, "Cancelar evento oferecido em evento de outra pessoa")
		a.openChat(past.ChatJID, past)
	})
	t.wait("evento passado não carregado", 3000, func() bool { return row(past) != nil })
	t.do("eventos: passado sem botões", func() {
		if past == nil {
			return
		}
		btns, texts, _ := card(past)
		t.ok(len(btns) == 0 && has(texts, "Este evento já aconteceu"), "evento passado com botões ou sem aviso")
		t.ok(a.eventBE().RespondEvent(past.ChatJID, past.ID, model.EventGoing) != nil, "resposta a evento passado aceita")
	})

	// criar com validação
	t.open(stFamilia, nil)
	var before string
	t.do("eventos: criar com validação ao lado dos campos", func() {
		if l := t.last(stFamilia); l != nil {
			before = l.ID
		}
		a.showNewEvent(stFamilia)
		d := a.dlg.event
		t.ok(d != nil, "formulário de evento não abriu")
		if d == nil {
			return
		}
		t.ok(d.start.Text() != "", "início sem sugestão")
		d.name.SetText("  ")
		d.start.SetText("31/02/2027 12:00")
		a.submitEvent(d)
		t.ok(d.errName.Visible() && d.errStart.Visible() && !d.errEnd.Visible(), "avisos de nome/início não apareceram")
		t.ok(d.errStart.Text() == "Essa data não existe", "aviso do início: "+d.errStart.Text())
		day := time.Now().AddDate(0, 0, 3)
		d.name.SetText("Teste de evento")
		d.start.SetText(time.Date(day.Year(), day.Month(), day.Day(), 12, 0, 0, 0, time.Local).Format(eventDateFmt))
		d.end.SetText("10:00")
		a.submitEvent(d)
		t.ok(!d.errName.Visible() && !d.errStart.Visible() && d.errEnd.Visible() && d.errEnd.Text() == "O término precisa ser depois do início",
			"aviso do término: "+d.errEnd.Text())
		t.ok(a.dlg.event == d && !d.busy, "formulário inválido foi enviado")
		d.end.SetText("18:30")
		d.loc.SetText("Salão do prédio")
		d.remind.SetActive(true)
		a.submitEvent(d)
	})
	t.wait("evento válido não foi criado", 3000, func() bool {
		l := t.last(stFamilia)
		return a.dlg.event == nil && l != nil && l.ID != before && l.Type == model.TypeEvent && l.Text == "Teste de evento"
	})
	t.do("eventos: prévia e conteúdo do evento criado", func() {
		mine = t.last(stFamilia)
		e := stored(mine)
		t.ok(time.Unix(e.End, 0).Format("15:04") == "18:30" && e.Location == "Salão do prédio" && e.Reminder && !e.Guests,
			fmt.Sprintf("evento criado: %+v", e))
		c := t.chat(stFamilia)
		t.ok(c != nil && strings.HasSuffix(c.LastPreview, "Evento: Teste de evento"), "prévia da conversa: "+c.LastPreview)
		t.ok(previewText(mine) == "Evento: Teste de evento", "prévia (citação/notificação): "+previewText(mine))
	})
	t.wait("evento criado sem cartão", 3000, func() bool { b, _, _ := card(mine); return len(b) == 3 })
	t.do("eventos: cancelar pelo menu da mensagem", func() { t.run(cv.messageActions(&row(mine).m, ""), "Cancelar evento") })
	t.yes("cancelar evento")
	t.wait("cancelamento não gravado", 2500, func() bool { return stored(mine).Canceled })
	t.wait("cartão cancelado ainda com botões", 2500, func() bool {
		b, texts, _ := card(mine)
		return len(b) == 0 && has(texts, "Evento cancelado")
	})
	t.do("", func() {
		t.ok(action(cv.messageActions(&row(mine).m, ""), "Cancelar evento") == nil, "Cancelar evento oferecido de novo")
	})
	t.noError("eventos")

	// abrir e fechar o formulário (e a lista) sem deixar a árvore presa
	var base int
	t.do("eventos: formulário aberto e fechado com o foco no campo", func() {
		a.showNewEvent(stFamilia)
		base = aliveCount()
		if d := a.dlg.event; d != nil {
			watchAlive(d.win)
		}
	})
	t.do("", func() {
		if d := a.dlg.event; d != nil {
			a.closeWindow(d.win)
		}
	})
	t.wait("formulário de evento não foi liberado", 4000, func() bool { return a.dlg.event == nil && aliveCount() <= base })
	if os.Getenv("WM_EVENT_MEM") != "" {
		t.eventMem()
	}
}

// eventMem mede o RSS abrindo e fechando o formulário e a lista de respostas 100 vezes.
// Só com WM_EVENT_MEM=1.
func (t *uiTest) eventMem() {
	a := t.a
	var ev *model.Message
	t.do("", func() {
		ev = t.find(model.TypeEvent, func(m *model.Message) bool { e, _ := model.ParseEvent(m); return len(e.Responses) > 0 })
	})
	t.add(800, func() { t.report("eventos: memória antes") })
	for i := 0; i < 100; i++ {
		t.add(20, func() {
			a.showNewEvent(stFamilia)
			if d := a.dlg.event; d != nil {
				d.name.SetText("Evento de teste")
				d.name.GrabFocus()
			}
		})
		t.add(20, func() {
			if d := a.dlg.event; d != nil {
				a.closeWindow(d.win)
			}
			if ev != nil {
				a.showEventReplies(ev)
			}
		})
		t.add(20, func() {
			if w := a.dlg.eventReplies; w != nil {
				a.closeWindow(w)
			}
		})
		if (i+1)%50 == 0 {
			n := i + 1
			t.add(800, func() { t.report(fmt.Sprintf("eventos: aberto/fechado %d vezes", n)) })
		}
	}
}
