package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"whats-go/internal/model"
)

// contatoHooks são as simulações do demo para a nota e as chamadas (internal/demo/contato.go).
type contatoHooks interface {
	SimulateCall(chat string, video bool) string
	SimulatePhoneNote(chat, text string, mark int64)
	Calls(op string) (n, maxConcurrent int)
}

// contato confere a nota do contato (adicionar, editar, cancelar, limite, linha na conversa,
// esconder e reaparecer ao mudar, clique abre os dados, nota vinda do celular, apagar, grupo,
// liberação do editor com foco e memória) e a recusa automática de chamadas (interruptor
// grava e persiste; recusa só ligada e só chamada individual).
func (t *uiTest) contato() {
	a := t.a
	cv := a.chat
	h, _ := a.be.(contatoHooks)
	chat := stCarla
	note := func() *model.ContactNote {
		if n, _ := a.st.ContactNote(chat); n != nil {
			return n
		}
		return &model.ContactNote{} // sem nota: texto vazio
	}
	sec := func() *noteSection { return a.info.note }
	barText := func() string {
		if cv.note.box == nil {
			return ""
		}
		return cv.note.text.Text()
	}
	edit := func(text string) {
		s := sec()
		s.startEdit()
		s.tv.Buffer().SetText(text)
	}

	t.do("nota: começa sem nota", func() { _, _ = a.st.SetContactNote(chat, "", 0) })
	t.open(chat, nil)
	t.do("nota: sem nota, nada montado; painel com Adicionar nota", func() {
		t.ok(cv.note.box == nil, "linha da nota montada sem nota")
		a.info.show(cv.chat)
		s := sec()
		t.ok(s != nil, "dados do contato sem a seção da nota")
		if s != nil {
			_, isBtn := s.body.FirstChild().(*gtk.Button)
			t.ok(isBtn && !s.acts.Visible() && s.tv == nil, "sem nota deveria mostrar só Adicionar nota")
		}
	})
	t.do("nota: adicionar", func() {
		edit("  Dono da Oficina Central.\nPrefere falar de manhã.  ")
		s := sec()
		t.ok(s.tv != nil && s.save.Sensitive(), "editor da nota não abriu")
		t.ok(strings.HasPrefix(s.count.Text(), "48/"), "contador da nota: "+s.count.Text())
		s.save.Emit("clicked")
	})
	t.wait("nota: não gravou ou a linha não apareceu", 2000, func() bool {
		n := note()
		return n.Text == "Dono da Oficina Central.\nPrefere falar de manhã." &&
			barText() == "Dono da Oficina Central. Prefere falar de manhã." && sec().tv == nil && sec().acts.Visible()
	})
	t.do("nota: editar e cancelar não muda", func() {
		edit("descartada")
		sec().show()
		t.ok(note().Text == "Dono da Oficina Central.\nPrefere falar de manhã.", "cancelar mudou a nota")
	})
	t.do("nota: acima do limite não salva", func() {
		edit(strings.Repeat("a", model.MaxContactNote+1))
		s := sec()
		t.ok(!s.save.Sensitive() && s.count.HasCSSClass("over"), "nota acima do limite pode ser salva")
		s.commit()
		t.ok(note().Text == "Dono da Oficina Central.\nPrefere falar de manhã.", "nota acima do limite gravada")
		s.show()
	})
	t.do("nota: editar", func() {
		edit("Dono da Oficina Central. Prefere de manhã.")
		sec().commit()
		t.ok(note().Text == "Dono da Oficina Central. Prefere de manhã." && barText() == note().Text, "edição não refletiu na linha")
	})
	t.do("nota: × esconde a linha", func() {
		if cv.note.box == nil {
			t.ok(false, "linha da nota sumiu antes do ×")
			return
		}
		x, _ := cv.note.box.LastChild().(*gtk.Button)
		t.ok(x != nil, "linha da nota sem o ×")
		if x != nil {
			x.Emit("clicked")
		}
	})
	t.wait("nota: × não escondeu a linha", 2000, func() bool { return cv.note.box == nil && note().Hidden })
	t.do("nota: escondida continua escondida ao reabrir", func() { a.closeChat() })
	t.open(chat, nil)
	t.do("", func() { t.ok(cv.note.box == nil, "linha escondida voltou ao reabrir a conversa") })
	t.do("nota: mudar a nota reexibe a linha", func() {
		a.info.show(cv.chat)
		edit("Dono da Oficina Central. Filha: Júlia.")
		sec().commit()
		t.ok(barText() == "Dono da Oficina Central. Filha: Júlia.", "linha não voltou com a nota nova")
		if cv.note.box != nil {
			cv.note.box.LastChild().(*gtk.Button).Emit("clicked")
		}
	})
	t.wait("nota: × (2) não escondeu", 2000, func() bool { return cv.note.box == nil })
	if h != nil {
		t.do("nota: recebida do celular reexibe e atualiza o painel", func() {
			h.SimulatePhoneNote(chat, "Nota do celular", 42)
		})
		t.wait("nota do celular não apareceu", 2000, func() bool {
			s := sec()
			return barText() == "Nota do celular" && s != nil && s.tv == nil && s.body.FirstChild() != nil
		})
	}
	t.do("nota: clique na linha abre os dados na nota", func() {
		a.info.hide()
		a.showContactNote(chat)
		t.ok(a.info.visible() && a.info.jid == chat && sec() != nil, "clique na linha não abriu os dados")
	})
	t.do("nota: apagar (vazia)", func() {
		edit("   ")
		sec().commit()
	})
	t.wait("nota: apagar não tirou a nota e a linha", 2000, func() bool {
		s := sec()
		_, isBtn := s.body.FirstChild().(*gtk.Button)
		return note().Text == "" && cv.note.box == nil && isBtn && !s.hint.Visible()
	})
	t.do("nota: botão Apagar pede confirmação", func() {
		edit("Nota para o botão Apagar")
		sec().commit()
		sec().acts.FirstChild().(*gtk.Button).Emit("clicked")
		t.ok(a.dlg.confirmOK != nil && note().Text != "", "Apagar sem confirmação")
		if a.dlg.confirmOK != nil {
			a.dlg.confirmOK.Activate()
		}
	})
	t.wait("nota: botão Apagar não tirou a nota e a linha", 2000, func() bool {
		return note().Text == "" && cv.note.box == nil && !sec().acts.Visible()
	})
	t.open(stFamilia, nil)
	t.do("nota: grupo também tem nota", func() {
		a.info.show(cv.chat)
		t.ok(sec() != nil && sec().jid == stFamilia, "dados do grupo sem a seção da nota")
		edit("Grupo da família")
		sec().commit()
		t.ok(barText() == "Grupo da família", "linha da nota no grupo")
		_, _ = a.st.SetContactNote(stFamilia, "", 0)
		a.contactNoteChanged(stFamilia)
		t.ok(cv.note.box == nil, "linha do grupo ficou depois de apagar")
	})
	// editor fechado com o foco dentro precisa ser liberado
	var base int
	t.do("nota: editor com foco", func() {
		a.info.show(cv.chat)
		sec().startEdit()
	})
	t.wait("nota: editor sem foco", 2000, func() bool {
		s := sec()
		return s != nil && s.tv != nil && s.tv.HasFocus()
	})
	t.do("", func() {
		base = aliveCount()
		watchAlive(sec().tv)
		a.info.hide()
	})
	t.wait("nota: editor fechado com foco não foi liberado", 6000, func() bool { return aliveCount() <= base })

	// memória: abrir os dados na nota, editar e cancelar, fechar — 100 vezes
	t.do("", func() {
		_, _ = a.st.SetContactNote(stFamilia, "Nota para medir a memória", time.Now().Unix())
		a.contactNoteChanged(stFamilia)
	})
	t.add(500, func() { t.report("nota: memória antes") })
	for i := 0; i < 100; i++ {
		t.add(15, func() {
			a.showContactNote(stFamilia)
			if s := sec(); s != nil {
				s.startEdit()
				s.show()
			}
			a.info.hide()
		})
		if (i+1)%50 == 0 {
			n := i + 1
			t.add(800, func() { t.report(fmt.Sprintf("nota: aberta/fechada %d vezes", n)) })
		}
	}
	t.do("", func() {
		_, _ = a.st.SetContactNote(stFamilia, "", 0)
		a.contactNoteChanged(stFamilia)
	})

	// --- recusar chamadas ---
	t.do("chamadas: interruptor desligado por padrão e grava", func() {
		a.showSettings("chats")
		s := a.dlg.settings
		t.ok(s != nil && s.rejectCalls != nil && !s.rejectCalls.Active(), "recusar chamadas deveria começar desligado")
		if s != nil && s.rejectCalls != nil {
			s.rejectCalls.SetActive(true)
		}
		v, _ := a.st.Setting(model.SetRejectCalls)
		t.ok(v == "1", "interruptor de recusar chamadas não gravou")
	})
	t.do("chamadas: persiste ao reabrir", func() {
		a.closePanels()
		delete(a.settings, model.SetRejectCalls)
		a.showSettings("chats")
		s := a.dlg.settings
		t.ok(s != nil && s.rejectCalls.Active(), "recusar chamadas não persistiu")
	})
	if h != nil {
		t.do("chamadas: ligada recusa uma vez (individual) e não recusa grupo", func() {
			n0, _ := h.Calls("rejectcall")
			id := h.SimulateCall(stCarla, false)
			m := t.msg(stCarla, id)
			t.ok(m != nil && m.Text == "Chamada de voz recusada", fmt.Sprintf("aviso da chamada recusada: %+v", m))
			id = h.SimulateCall(stFamilia, true)
			m = t.msg(stFamilia, id)
			t.ok(m != nil && m.Text == "Chamada de vídeo perdida", "chamada de grupo foi recusada")
			n1, _ := h.Calls("rejectcall")
			t.ok(n1 == n0+1, fmt.Sprintf("recusas: %d (esperada 1)", n1-n0))
		})
	}
	t.do("chamadas: desligar", func() {
		if s := a.dlg.settings; s != nil {
			s.rejectCalls.SetActive(false)
		}
		v, _ := a.st.Setting(model.SetRejectCalls)
		t.ok(v == "0", "desligar não gravou")
		if h != nil {
			n0, _ := h.Calls("rejectcall")
			id := h.SimulateCall(stCarla, false)
			m := t.msg(stCarla, id)
			n1, _ := h.Calls("rejectcall")
			t.ok(m != nil && m.Text == "Chamada de voz perdida" && n1 == n0, "desligada ainda recusa")
		}
		a.closePanels()
		a.closeChat()
	})
}
