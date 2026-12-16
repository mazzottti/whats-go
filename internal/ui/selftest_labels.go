package ui

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"sort"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"whats-go/internal/model"
)

// labels confere as etiquetas: pílulas nas linhas (com "+N"), filtros na fileira de Todas,
// janelinha do menu da conversa (marcar, contagens, criar, renomear, trocar a cor, excluir
// com confirmação), falha de envio ao celular e liberação da janelinha ao fechar.
func (t *uiTest) labels() {
	a := t.a
	s := a.sidebar
	lb := a.labels()
	t.ok(lb != nil, "etiquetas: backend demo sem model.Labels")
	if lb == nil {
		return
	}
	byName := func(name string) *model.Label {
		ls, _ := lb.Labels()
		for _, l := range ls {
			if l.Name == name {
				return &l
			}
		}
		return nil
	}
	marked := func(jid, id string) bool {
		cl, _ := lb.ChatLabels()
		return slices.Contains(cl[jid], id)
	}
	// wantOrder: conversas (não arquivadas) com a etiqueta, como a lista deve mostrar
	wantOrder := func(id string) []string {
		cl, _ := lb.ChatLabels()
		var out []string
		for jid, ids := range cl {
			if c := t.chat(jid); c != nil && !c.Archived && slices.Contains(ids, id) {
				out = append(out, jid)
			}
		}
		sort.Strings(out)
		return out
	}
	sorted := func(v []string) []string { v = slices.Clone(v); sort.Strings(v); return v }
	// tagsOK: em toda linha ligada, pílulas visíveis + "+N" = etiquetas da conversa
	tagsOK := func() (int, string) {
		cl, _ := lb.ChatLabels()
		rows := 0
		for _, r := range s.rows {
			if r.jid == "" || r.jid == archivedKey {
				continue
			}
			want := len(cl[r.jid])
			got := 0
			if r.tags != nil && r.tags.box.Visible() {
				for _, p := range r.tags.pills {
					if p.Visible() {
						got++
					}
				}
				if r.tags.more.Visible() {
					var n int
					fmt.Sscanf(r.tags.more.Text(), "+%d", &n)
					got += n
				}
			}
			if got != want {
				return rows, fmt.Sprintf("%s: %d etiquetas na linha, %d no banco", r.jid, got, want)
			}
			if want > 0 {
				rows++
			}
		}
		return rows, ""
	}
	chip := func(id string) *gtk.ToggleButton { return s.lab.chips[id] }
	dlg := func() *labelDialog { return s.lab.dlg }

	t.do("etiquetas: filtros e pílulas do demo", func() {
		a.closeChat()
		s.setArchived(false)
		s.search.SetText("")
	})
	t.wait("etiquetas: filtros do demo não apareceram", 3000, func() bool {
		return len(s.lab.chips) == 4 && s.lab.scroll.Visible() && chip(byName("Trabalho").ID) != nil
	})
	t.add(100, func() {
		n, bad := tagsOK()
		t.ok(bad == "", "etiquetas: "+bad)
		t.ok(n > 0, "etiquetas: nenhuma linha com pílulas")
		t.ok(s.chips[""].Active(), "etiquetas: Todas não está marcado")
	})

	// filtro por etiqueta: só as conversas marcadas, sem a linha das arquivadas
	work := byName("Trabalho")
	t.do("etiquetas: filtrar por Trabalho", func() { chip(work.ID).SetActive(true) })
	t.wait("etiquetas: filtro Trabalho", 2000, func() bool {
		return slices.Equal(sorted(s.order), wantOrder(work.ID)) && !s.chips[""].Active()
	})
	t.wait("etiquetas: pílula Trabalho ausente nas linhas do filtro", 2000, func() bool {
		for _, r := range s.rows {
			if slices.Contains(s.order, r.jid) && r.tags != nil && r.tags.box.Visible() && r.tags.pills[0].Visible() &&
				r.tags.pills[0].Text() == "Trabalho" && r.tags.pills[0].HasCSSClass(labelClass(work.Color)) {
				return true
			}
		}
		return false
	})
	t.add(50, func() {
		_, bad := tagsOK()
		t.ok(bad == "", "etiquetas no filtro: "+bad)
	})

	// janelinha pelo menu da conversa: caixas e contagens
	t.do("etiquetas: abrir pelo menu da conversa", func() { t.run(s.chatActions(stCarla), labelMenuText) })
	t.wait("etiquetas: janelinha não abriu", 2000, func() bool { return dlg() != nil && len(dlg().rows) == 4 })
	countsOK := func() string {
		ls, _ := lb.Labels()
		d := dlg()
		for _, l := range ls {
			r := d.rows[l.ID]
			if r == nil {
				return "linha ausente: " + l.Name
			}
			if r.count != nil && r.count.Text() != labelCount(l.Count) {
				return fmt.Sprintf("%s: %q, esperado %q", l.Name, r.count.Text(), labelCount(l.Count))
			}
			if r.check != nil && r.check.Active() != marked(d.jid, l.ID) {
				return "caixa de " + l.Name + " diferente do banco"
			}
		}
		return ""
	}
	t.add(50, func() { t.ok(countsOK() == "", "etiquetas: "+countsOK()) })

	// marcar e desmarcar
	trip := byName("Viagem")
	var tripN int
	t.do("etiquetas: marcar Viagem", func() {
		tripN = trip.Count
		dlg().rows[trip.ID].check.SetActive(true)
	})
	t.wait("etiquetas: Viagem não marcada", 2000, func() bool {
		r := dlg().rows[trip.ID]
		return marked(stCarla, trip.ID) && r.count.Text() == labelCount(tripN+1) && r.check.Active()
	})
	t.add(50, func() { t.ok(countsOK() == "", "etiquetas depois de marcar: "+countsOK()) })
	t.do("etiquetas: desmarcar Viagem", func() { dlg().rows[trip.ID].check.SetActive(false) })
	t.wait("etiquetas: Viagem não desmarcada", 2000, func() bool {
		return !marked(stCarla, trip.ID) && dlg().rows[trip.ID].count.Text() == labelCount(tripN)
	})

	// criar (já marca a conversa)
	t.do("etiquetas: nova etiqueta", func() {
		d := dlg()
		d.form = true
		d.fillFoot()
		d.newEntry.SetText("Autoteste")
		d.swatches[5].SetActive(true)
		d.newBtn.Activate()
	})
	var mine string
	t.wait("etiquetas: etiqueta nova não criada/marcada", 2000, func() bool {
		l := byName("Autoteste")
		if l == nil || l.Color != 5 || !marked(stCarla, l.ID) || chip(l.ID) == nil || dlg().rows[l.ID] == nil {
			return false
		}
		mine = l.ID
		return chip(l.ID).HasCSSClass("label-c5") && dlg().rows[l.ID].check.Active()
	})
	t.noError("etiquetas: criar")
	t.do("etiquetas: filtrar pela nova", func() { chip(mine).SetActive(true) })
	t.wait("etiquetas: filtro da nova", 2000, func() bool { return slices.Equal(s.order, []string{stCarla}) })

	// renomear e trocar a cor (modo de edição)
	t.do("etiquetas: renomear", func() {
		d := dlg()
		d.edit = true
		d.fill()
		e := d.rows[mine].entry
		e.SetText("Autoteste 2")
		e.Emit("activate") // Enter
	})
	t.wait("etiquetas: não renomeou", 2000, func() bool {
		l := byName("Autoteste 2")
		return l != nil && chip(mine) != nil && chip(mine).Label() == "Autoteste 2" && chip(mine).Active() &&
			s.filter == labelFilterPrefix+mine
	})
	t.do("etiquetas: trocar a cor pela paleta", func() { dlg().rows[mine].dot.Activate() })
	t.wait("etiquetas: paleta não abriu", 2000, func() bool { return a.curPop != nil })
	t.do("", func() {
		// popover → caixa → paleta (top) → 3º tom
		pal := gtk.BaseWidget(gtk.BaseWidget(a.curPop.Child()).FirstChild())
		b := pal.FirstChild()
		for i := 0; i < 2 && b != nil; i++ {
			b = gtk.BaseWidget(b).NextSibling()
		}
		if btn, ok := b.(*gtk.Button); ok {
			btn.Activate()
		} else {
			t.ok(false, "etiquetas: botão da paleta não encontrado")
		}
	})
	t.wait("etiquetas: cor não trocou", 2000, func() bool {
		l := byName("Autoteste 2")
		return l != nil && l.Color == 2 && chip(mine).HasCSSClass("label-c2") && !chip(mine).HasCSSClass("label-c5")
	})
	t.do("etiquetas: concluir a edição", func() { dlg().finishEdit() })
	t.wait("etiquetas: Concluir não voltou às caixas", 1000, func() bool { r := dlg().rows[mine]; return r != nil && r.check != nil })
	t.noError("etiquetas: editar")

	// falha de envio ao celular: vale aqui e avisa
	t.do("etiquetas: falha de envio", func() {
		t.h.FailNext("label", errors.New("sem rede"))
		dlg().rows[trip.ID].check.SetActive(true)
	})
	t.toastHas("etiquetas: falha de envio sem aviso", 2000, "não recebeu")
	t.add(50, func() {
		t.ok(marked(stCarla, trip.ID), "etiquetas: marcação perdida na falha de envio")
		t.ok(a.lastError == "", "etiquetas: falha de envio virou erro: "+a.lastError)
	})
	t.do("", func() { dlg().rows[trip.ID].check.SetActive(false) })
	t.wait("etiquetas: Viagem não desmarcada (2)", 2000, func() bool { return !marked(stCarla, trip.ID) })

	// excluir com confirmação: o filtro dela volta para Todas
	t.do("etiquetas: excluir", func() {
		d := dlg()
		d.edit = true
		d.fill()
		d.rows[mine].del.Activate()
	})
	t.yes("excluir etiqueta")
	t.wait("etiquetas: não excluiu", 2000, func() bool {
		return byName("Autoteste 2") == nil && chip(mine) == nil && dlg().rows[mine] == nil && s.filter == "" &&
			s.chips[""].Active() && slices.Contains(s.order, stCarla)
	})
	t.do("", func() { dlg().finishEdit() })
	t.add(100, func() {
		t.ok(countsOK() == "", "etiquetas no fim: "+countsOK())
		_, bad := tagsOK()
		t.ok(bad == "", "etiquetas no fim: "+bad)
	})
	t.noError("etiquetas: excluir")

	// fechar libera a janelinha
	var base int
	t.do("etiquetas: fechar libera", func() {
		base = aliveCount()
		watchAlive(dlg().list)
		a.closeWindow(dlg().win)
	})
	t.wait("etiquetas: janelinha não foi liberada", 4000, func() bool { return dlg() == nil && aliveCount() <= base })

	if os.Getenv("WM_LABEL_MEM") != "" {
		t.labelMem()
	}
}

// labelMem mede o RSS abrindo e fechando a janelinha 100 vezes (alternando os modos). Só com
// WM_LABEL_MEM=1.
func (t *uiTest) labelMem() {
	a, s := t.a, t.a.sidebar
	t.add(500, func() { t.report("etiquetas: memória antes") })
	for i := 0; i < 100; i++ {
		i := i
		t.add(30, func() {
			s.showLabels(stCarla)
			if d := s.lab.dlg; d != nil {
				switch i % 3 {
				case 1:
					d.edit = true
					d.fill()
				case 2:
					d.form = true
					d.fillFoot()
				}
			}
		})
		t.add(30, func() {
			if d := s.lab.dlg; d != nil {
				a.closeWindow(d.win)
			}
		})
		if (i+1)%25 == 0 {
			n := i + 1
			t.add(800, func() { t.report(fmt.Sprintf("etiquetas: aberta/fechada %d vezes", n)) })
		}
	}
	t.add(1000, func() { t.report("etiquetas: memória depois") })
}
