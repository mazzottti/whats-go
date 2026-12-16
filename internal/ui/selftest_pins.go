package ui

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"whats-go/internal/model"
)

const (
	stRafael = "5521987650004@s.whatsapp.net" // conversa com mensagens temporárias no demo
	stMae    = "5511987650001@s.whatsapp.net"
)

// hasIconNamed diz se há um ícone com o nome dado dentro de w.
func hasIconNamed(w gtk.Widgetter, name string) bool {
	if img, ok := w.(*gtk.Image); ok && img.IconName() == name {
		return true
	}
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if hasIconNamed(c, name) {
			return true
		}
	}
	return false
}

func hasLabel(items []menuItem, lbl string) bool { return action(items, lbl) != nil }

// pins confere fixar (prazo, limite de 3 com aviso, falha), a linha sob o cabeçalho
// (alternar, ir para a mensagem, menu do botão direito, vencimento, nada montado sem
// fixadas), guardar e deixar de guardar mensagem temporária (marca no balão, recusa do
// remetente, falha) e a memória de montar e desmontar a linha 100 vezes.
func (t *uiTest) pins() {
	a := t.a
	cv := a.chat
	p := cv.pins
	ps, _ := a.st.(model.PinStore)
	if ps == nil {
		t.ok(false, "fixadas: o store não guarda fixadas")
		return
	}
	jid := stFamilia
	var seeded []model.Pin // estado do demo, devolvido no fim
	var ids []string       // quatro mensagens de texto carregadas

	pinIDs := func() []string {
		out := []string{}
		for _, x := range p.pins {
			out = append(out, x.MsgID)
		}
		return out
	}
	segs := func() int {
		n := 0
		if p.segs != nil {
			for c := p.segs.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
				n++
			}
		}
		return n
	}
	msgOf := func(id string) *model.Message {
		if r := cv.byID[id]; r != nil {
			return &r.m
		}
		return t.msg(jid, id)
	}
	// pin escolhe o prazo i (0 = 24 horas) no diálogo aberto e confirma.
	choose := func(i int) {
		t.wait("fixar: diálogo do prazo não abriu", 2000, func() bool { return p.durOK != nil })
		t.do("", func() {
			if p.durOK == nil {
				return
			}
			t.ok(len(p.durChecks) == 3 && p.durChecks[1].Active(), "fixar: o prazo padrão não é 7 dias")
			p.durChecks[i].SetActive(true)
			p.durOK.Activate()
		})
	}

	t.open(jid, nil)
	t.do("fixadas: a linha do demo bate com o store", func() {
		seeded, _ = ps.PinRows(jid)
		pins, _ := ps.Pins(jid, time.Now().Unix())
		t.ok(len(pins) == 2, fmt.Sprintf("fixadas do demo: %d (esperadas 2)", len(pins)))
		t.ok(p.bar != nil && segs() == len(pins) && p.text.Text() != "", "linha das fixadas do demo não montada")
		for i := len(cv.rows) - 1; i >= 0 && len(ids) < 4; i-- {
			if m := cv.rows[i].m; m.Type == model.TypeText && m.Text != "" {
				ids = append(ids, m.ID)
			}
		}
		t.ok(len(ids) == 4, "fixadas: faltam mensagens de texto na conversa")
		_ = ps.RestorePins(jid, nil)
		a.handleEvent(model.EvPins{ChatJID: jid})
		t.ok(p.bar == nil && p.slot.FirstChild() == nil, "sem fixadas a linha continuou montada")
	})
	t.do("fixar: menu da mensagem, prazo de 24 horas", func() {
		t.run(cv.messageActions(msgOf(ids[0]), ""), "Fixar")
	})
	choose(0)
	t.wait("fixar: a mensagem não ficou fixada", 3000, func() bool { return len(p.pins) == 1 && p.bar != nil })
	t.do("", func() {
		if len(p.pins) != 1 {
			return
		}
		want := time.Now().Unix() + 86400
		t.ok(p.pins[0].Until > want-10 && p.pins[0].Until <= want, fmt.Sprintf("fixar: prazo %d (esperado ~%d)", p.pins[0].Until, want))
		m := msgOf(ids[0])
		t.ok(strings.Contains(p.text.Text(), oneLine(previewText(m))), "fixar: a linha não mostra o resumo: "+p.text.Text())
		t.ok(segs() == 0, "uma fixada só: sem segmentos")
		items := cv.messageActions(m, "")
		t.ok(hasLabel(items, "Desafixar") && !hasLabel(items, "Fixar"), "fixada: o menu não troca para Desafixar")
	})
	t.noError("fixar")
	for _, i := range []int{1, 2} {
		t.do("fixar mais uma (7 dias)", func() { t.run(cv.messageActions(msgOf(ids[i]), ""), "Fixar") })
		choose(1)
		t.wait("fixar: a fixada não entrou", 3000, func() bool { return len(p.pins) == i+1 })
	}
	t.do("fixar a quarta: avisa que a mais antiga será substituída", func() {
		t.ok(segs() == 3, fmt.Sprintf("três fixadas: %d segmentos", segs()))
		t.run(cv.messageActions(msgOf(ids[3]), ""), "Fixar")
	})
	t.wait("quarta fixada: sem aviso de substituição", 2000, func() bool { return a.dlg.confirmOK != nil })
	t.do("", func() {
		if a.dlg.confirmOK != nil {
			a.dlg.confirmOK.Activate()
		}
	})
	choose(1)
	t.wait("quarta fixada: a mais antiga não saiu", 3000, func() bool {
		got := pinIDs()
		return len(got) == 3 && got[0] == ids[3] && got[2] == ids[1]
	})
	t.noError("fixar a quarta")

	// alternar e ir para a mensagem
	t.do("linha: clicar leva à mensagem e passa para a próxima", func() {
		p.cur = 0
		p.show()
		p.activate()
		t.ok(p.cur == 1, "clicar não passou para a próxima fixada")
		t.ok(strings.Contains(p.text.Text(), oneLine(previewText(msgOf(p.pins[1].MsgID)))), "a linha não mostra a próxima")
	})
	t.wait("clicar na linha não levou à mensagem", 2000, func() bool {
		r := cv.byID[ids[3]]
		return r != nil && r.bubble != nil && r.bubble.HasCSSClass("flash")
	})
	t.do("linha: botão direito → Ir para a mensagem", func() {
		items := p.barMenu()
		t.run(items, "Ir para a mensagem")
	})
	t.wait("Ir para a mensagem não levou à fixada", 2000, func() bool {
		r := cv.byID[ids[2]]
		return r != nil && r.bubble != nil && r.bubble.HasCSSClass("flash")
	})
	t.do("linha: botão direito → Desafixar", func() { t.run(p.barMenu(), "Desafixar") })
	t.wait("Desafixar pela linha não tirou a fixada", 3000, func() bool {
		got := pinIDs()
		return len(got) == 2 && got[0] == ids[3] && got[1] == ids[1] && segs() == 2
	})
	t.noError("desafixar")

	// falha no envio: volta ao anterior e avisa
	t.do("desafixar com falha de envio", func() {
		t.h.FailNext("pinmsg", errors.New("sem conexão"))
		t.run(cv.messageActions(msgOf(ids[3]), ""), "Desafixar")
	})
	t.wait("falha ao desafixar: sem aviso", 3000, func() bool { return strings.Contains(a.lastError, "desafixar") })
	t.do("", func() {
		got := pinIDs()
		t.ok(len(got) == 2 && got[0] == ids[3], fmt.Sprintf("falha ao desafixar: fixadas %v", got))
		a.lastError = ""
	})

	// vencimento: um só temporizador, da próxima a vencer
	t.do("vencer: fixada com 1 segundo some sozinha", func() {
		now := time.Now()
		_, _ = ps.ApplyPin(model.Pin{ChatJID: jid, MsgID: ids[0], By: a.be.SelfJID(), TS: now.UnixMilli(), Until: now.Unix() + 1, Pinned: true})
		a.handleEvent(model.EvPins{ChatJID: jid})
		t.ok(len(p.pins) == 3 && p.timer != 0, "vencer: a fixada curta não entrou ou sem temporizador")
	})
	t.wait("vencer: a fixada vencida não sumiu", 4000, func() bool { return len(p.pins) == 2 && !p.pinned(ids[0]) })
	t.do("", func() { t.ok(p.timer != 0, "vencer: o temporizador da próxima não foi reagendado") })

	// apagar para mim tira a fixada
	t.do("apagar para mim tira a fixada", func() {
		t.run(cv.messageActions(msgOf(ids[1]), ""), "Apagar para mim")
	})
	t.wait("apagar: sem confirmação", 2000, func() bool { return a.dlg.confirmOK != nil })
	t.do("", func() {
		if a.dlg.confirmOK != nil {
			a.dlg.confirmOK.Activate()
		}
	})
	t.wait("apagada continuou fixada", 3000, func() bool { return len(p.pins) == 1 && p.pins[0].MsgID == ids[3] })

	// memória: montar e desmontar a linha (e o diálogo do prazo) 100 vezes
	var rss0 int
	var base int
	t.add(300, func() {
		t.report("fixadas: antes de montar 100 vezes")
		rss0 = rssKB()
		base = aliveCount()
		rows, _ := ps.PinRows(jid)
		for i := 0; i < 100; i++ {
			_ = ps.RestorePins(jid, nil)
			p.reload()
			_ = ps.RestorePins(jid, rows)
			p.reload()
			if p.bar != nil {
				watchAlive(p.bar)
			}
		}
		_ = ps.RestorePins(jid, nil)
		p.reload()
		a.scheduleFreeMemory()
		for i := 0; i < 100; i++ {
			p.pickDuration(ids[2])
			a.closeWindow(p.durWin)
		}
	})
	t.wait("linha das fixadas: barras desmontadas não foram liberadas", 6000, func() bool { return aliveCount() <= base })
	t.add(600, func() {
		t.report("fixadas: depois de montar 100 vezes")
		fmt.Printf("[autoteste-ui] fixadas: RSS %+d KiB em 100 montagens da linha e 100 diálogos de prazo\n", rssKB()-rss0)
		t.ok(p.bar == nil && p.slot.FirstChild() == nil, "sem fixadas a linha continuou montada")
		t.ok(p.timer == 0, "sem fixadas o temporizador continuou")
	})

	// --- guardar mensagem temporária ----------------------------------------------------
	var eph, other string // temporária não guardada e mensagem comum
	t.open(stMae, nil)
	t.do("guardar: só nas temporárias", func() {
		if r := t.lastIn(); r != nil {
			items := cv.messageActions(&r.m, "")
			t.ok(!hasLabel(items, "Guardar") && !hasLabel(items, "Não guardar mais"), "mensagem comum oferece Guardar")
		}
	})
	t.open(stRafael, nil)
	t.do("guardar: marca da guardada do demo", func() {
		t.ok(len(p.kept) == 1, fmt.Sprintf("guardadas do demo: %d", len(p.kept)))
		for id := range p.kept {
			if r := cv.byID[id]; r != nil {
				t.ok(hasIconNamed(r.bubble, iconKeep), "guardada do demo sem marca no balão")
				t.ok(hasLabel(cv.messageActions(&r.m, ""), "Não guardar mais"), "guardada sem Não guardar mais")
			}
		}
		pb, _ := a.be.(model.Pins)
		for i := len(cv.rows) - 1; i >= 0; i-- {
			r := cv.rows[i]
			if r.m.Type != model.TypeText || p.kept[r.m.ID] {
				continue
			}
			if k, _ := pb.KeepOf(stRafael, r.m.ID); k != nil && eph == "" {
				eph = r.m.ID
			} else if !r.m.FromMe && other == "" {
				other = r.m.ID
			}
		}
		if other != "" {
			_ = ps.MarkEphemeral(stRafael, other) // recebida de Rafael, para a recusa do remetente
		}
		t.ok(eph != "" && other != "", "guardar: faltam temporárias não guardadas no demo")
		if eph != "" {
			t.run(cv.messageActions(&cv.byID[eph].m, ""), "Guardar")
		}
	})
	t.wait("guardar: a marca não apareceu", 3000, func() bool {
		r := cv.byID[eph]
		return p.kept[eph] && r != nil && hasIconNamed(r.bubble, iconKeep)
	})
	t.noError("guardar")
	t.do("não guardar mais", func() {
		if r := cv.byID[eph]; r != nil {
			t.run(cv.messageActions(&r.m, ""), "Não guardar mais")
		}
	})
	t.wait("não guardar mais: a marca não saiu", 3000, func() bool {
		r := cv.byID[eph]
		return !p.kept[eph] && r != nil && !hasIconNamed(r.bubble, iconKeep)
	})
	t.noError("não guardar mais")
	t.do("guardar com falha de envio", func() {
		t.h.FailNext("keep", errors.New("sem conexão"))
		if r := cv.byID[eph]; r != nil {
			t.run(cv.messageActions(&r.m, ""), "Guardar")
		}
	})
	t.wait("falha ao guardar: sem aviso", 3000, func() bool { return strings.Contains(a.lastError, "guardar") })
	t.do("", func() {
		t.ok(!p.kept[eph], "falha ao guardar: ficou guardada")
		a.lastError = ""
		// o remetente desfez o guardar: ninguém mais guarda
		if m := msgOf(other); m != nil {
			_, _ = ps.ApplyKeep(model.Keep{ChatJID: stRafael, MsgID: other, By: m.SenderJID, TS: time.Now().UnixMilli(), Locked: true}, true)
		}
		if r := cv.byID[other]; r != nil {
			t.run(cv.messageActions(&r.m, ""), "Guardar")
		}
	})
	t.wait("recusa do remetente: sem aviso claro", 3000, func() bool { return strings.Contains(a.lastError, "não permite") })
	t.do("", func() {
		a.lastError = ""
		_, _ = ps.ApplyKeep(model.Keep{ChatJID: stRafael, MsgID: other}, true)
		// devolve as fixadas do demo e tira os avisos "Você fixou" (o teste das não lidas conta
		// as últimas mensagens da Família)
		_ = ps.RestorePins(jid, seeded)
		ms, _ := a.st.MessagesBefore(jid, nil, 30)
		for _, m := range ms {
			if m.Type == model.TypeSystem && m.Text == "Você fixou uma mensagem" {
				_ = a.st.DeleteMessage(jid, m.ID)
			}
		}
		_ = a.st.RecalcChat(jid)
		a.closeChat()
		t.ok(p.timer == 0 && p.bar == nil && len(p.kept) == 0, "fechar a conversa não soltou fixadas e guardadas")
	})
}
