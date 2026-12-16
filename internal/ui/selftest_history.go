package ui

import (
	"errors"
	"fmt"
	"math"
	"strings"
)

// Autoteste de "carregar mensagens mais antigas do celular" (backend demo: cada pedido
// grava 50 mensagens mais antigas depois de ~1 s; depois de 2 lotes responde vazio).

// histReady: pílula visível e no estado st.
func (t *uiTest) histReady(st string) bool {
	cv := t.a.chat
	return cv.histRow.Visible() && cv.histState() == st && !cv.loading && !cv.queued && !cv.hasPend
}

// readAnchor devolve a primeira linha visível e a distância da borda de baixo dela ao topo.
func (t *uiTest) readAnchor() (string, float64) {
	cv := t.a.chat
	v := cv.vadj.Value()
	for _, r := range cv.rows {
		if r.albumHead != nil || r.row == nil {
			continue
		}
		if b, ok := r.row.ComputeBounds(cv.col); ok && b.Height() > 0 {
			if bottom := float64(b.Y() + b.Height()); bottom > v {
				return r.m.ID, bottom - v
			}
		}
	}
	return "", 0
}

func (t *uiTest) rowOffset(id string) (float64, bool) {
	cv := t.a.chat
	r := cv.byID[id]
	if r == nil || r.row == nil {
		return 0, false
	}
	b, ok := r.row.ComputeBounds(cv.col)
	if !ok {
		return 0, false
	}
	return float64(b.Y()+b.Height()) - cv.vadj.Value(), true
}

func (t *uiTest) historyPhone() {
	a, h := t.a, t.h
	cv := a.chat
	if a.ex() == nil {
		t.ok(false, "histórico do celular: o demo não implementa model.Extras")
		return
	}
	// Equipe Dev tem 60 mensagens: abre com 50 e ainda há uma página local
	t.open(stEquipe, nil)
	t.add(300, func() {
		t.ok(cv.hasOlder, "Equipe Dev deveria ter mais mensagens locais ao abrir")
		t.ok(!cv.histRow.Visible(), "pílula do celular apareceu com histórico local ainda por ler")
	})
	t.scrollToTop()
	t.wait("pílula do celular não apareceu no fim do histórico local", 3000, func() bool { return t.histReady(histIdle) })
	t.do("pílula no topo, acima da primeira mensagem", func() {
		t.ok(cv.histLbl.Text() == histTextIdle, "texto da pílula: "+cv.histLbl.Text())
		t.ok(cv.histBtn.Sensitive(), "pílula inativa no estado inicial")
		if b, ok := cv.histRow.ComputeBounds(cv.col); ok {
			if r0, ok2 := cv.rows[0].row.ComputeBounds(cv.col); ok2 {
				t.checkLayout(b.Y()+b.Height() <= r0.Y(), "pílula não está acima da primeira mensagem")
			}
		}
	})

	var calls0, rows0 int
	var first0, anc string
	var off0 float64
	click := func(round int) {
		t.do(fmt.Sprintf("carregar do celular (lote %d)", round), func() {
			calls0, _ = h.Calls("history")
			rows0 = len(cv.rows)
			first0 = cv.rows[0].m.ID
			anc, off0 = t.readAnchor()
			cv.histBtn.Activate()
			cv.histBtn.Activate() // segundo clique durante o pedido: não pode duplicar
		})
		t.wait("pílula não mostrou \"Carregando do celular…\"", 800, func() bool {
			return cv.histState() == histBusy && cv.histLbl.Text() == histTextBusy && cv.histSpin.Visible() && !cv.histBtn.Sensitive()
		})
	}
	for round := 1; round <= 2; round++ {
		click(round)
		t.wait(fmt.Sprintf("lote %d do celular não entrou no topo", round), 4000, func() bool {
			return !cv.histBusy[cv.jid] && len(cv.rows) > 0 && cv.rows[0].m.ID != first0 &&
				strings.HasPrefix(cv.rows[0].m.ID, "3EB0HIST") && !cv.loading && !cv.hasPend
		})
		t.add(400, func() {
			n, _ := h.Calls("history")
			t.ok(n == calls0+1, fmt.Sprintf("clique duplo fez %d pedidos", n-calls0))
			t.ok(len(cv.rows) > rows0 && len(cv.rows) <= maxRows, fmt.Sprintf("linhas: %d antes, %d depois", rows0, len(cv.rows)))
			off, ok := t.rowOffset(anc)
			t.ok(anc != "" && ok, "linha de leitura sumiu depois do lote do celular")
			t.checkLayout(math.Abs(off-off0) <= 2, fmt.Sprintf("leitura pulou %.1f px ao entrar o lote %d", off-off0, round))
			fmt.Printf("[autoteste-ui] lote %d do celular: âncora desviou %.1f px\n", round, off-off0)
			t.ok(a.lastError == "", "erro inesperado: "+a.lastError)
		})
		// o lote tem 50 (uma página cheia): há de novo o que ler no banco antes da pílula
		t.scrollToTop()
		t.wait(fmt.Sprintf("pílula não voltou depois do lote %d", round), 3000, func() bool { return t.histReady(histIdle) })
	}
	click(3)
	t.wait("pílula não avisou o fim do histórico no celular", 4000, func() bool { return t.histReady(histEnd) })
	t.do("fim do histórico: aviso fixo, sem clique", func() {
		t.ok(cv.histLbl.Text() == histTextEnd, "texto do fim: "+cv.histLbl.Text())
		t.ok(!cv.histBtn.Sensitive(), "pílula de fim ainda clicável")
		n, _ := h.Calls("history")
		cv.requestHistory()
		n2, _ := h.Calls("history")
		t.ok(n2 == n, "pediu de novo depois do fim")
	})

	// erro (o demo devolve como o tempo esgotado do backend real); outra conversa
	lucas := "5531987650006@s.whatsapp.net"
	t.open(lucas, nil)
	t.wait("pílula não apareceu numa conversa curta", 2000, func() bool { return t.histReady(histIdle) })
	t.do("erro do celular vira aviso na pílula", func() {
		h.FailNext("history", errors.New("O celular não respondeu. Confira se ele está ligado e com internet."))
		cv.histBtn.Activate()
	})
	t.wait("erro não apareceu na pílula", 4000, func() bool {
		return t.histReady(histErr) && strings.HasPrefix(cv.histLbl.Text(), "O celular não respondeu")
	})
	t.do("depois do erro dá para tentar de novo", func() {
		t.ok(cv.histBtn.Sensitive(), "pílula com erro não permite tentar de novo")
		t.ok(cv.histEnd[stEquipe] && !cv.histEnd[lucas], "fim de uma conversa vazou para outra")
		cv.histBtn.Activate()
	})
	t.wait("nova tentativa não carregou", 4000, func() bool {
		return !cv.histBusy[lucas] && strings.HasPrefix(cv.rows[0].m.ID, "3EB0HIST") && cv.histErr[lucas] == ""
	})
	t.noError("histórico do celular")
}
