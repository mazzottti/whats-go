package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

// unreadOpen confere a abertura na primeira não lida (loadLatest/loadUnread): separador
// acima da mensagem certa (só contam as de outros, sem sistema nem apagadas), perto do
// topo com contexto acima; poucas não lidas que cabem na tela ficam no fim; a marcação de
// lida na abertura não apaga o separador nem move a tela; mensagem nova durante a leitura
// não arrasta; o botão de descer leva ao fim. WM_ANIM_SHOTS=<pasta> grava capturas.
func (t *uiTest) unreadOpen() {
	a := t.a
	cv := a.chat
	const chat = stFamilia
	sepY := func(id string) (float64, bool) {
		r := cv.byID[id]
		if r == nil || r.row == nil {
			return 0, false
		}
		b, ok := r.row.ComputeBounds(cv.col)
		if !ok || b.Height() <= 0 {
			return 0, false
		}
		return float64(b.Y()) - cv.vadj.Value(), true
	}
	t.do("não lidas: memória no início", func() { t.report("não lidas: início") })
	for _, n := range []int{3, 49, 50, 51, 120, 5000} {
		n := n
		var firstID string
		var t0 time.Time
		var y0 float64
		t.do(fmt.Sprintf("não lidas: abrir com %d", n), func() {
			a.closeChat()
			_ = a.st.SetUnread(chat, n)
			m, _ := a.st.FirstUnread(chat, n)
			t.ok(m != nil, "não lidas: FirstUnread sem resultado")
			if m != nil {
				firstID = m.ID
			}
			t0 = time.Now()
			a.openChat(chat, nil)
			fmt.Printf("[ui] não lidas %d: abertura em %.1f ms, %d linhas\n", n, float64(time.Since(t0).Microseconds())/1000, len(cv.rows))
		})
		t.wait(fmt.Sprintf("não lidas %d: separador não apareceu", n), 3000, func() bool {
			r := cv.byID[firstID]
			return r != nil && r.unreadSep == n && !cv.settling
		})
		t.add(200, func() {
			y, ok := sepY(firstID)
			v, up, page := cv.vadj.Value(), cv.vadj.Upper(), cv.vadj.PageSize()
			atEnd := v+page >= up-2 && !cv.hasNewer
			ctx := unreadContext(page)
			// ou o separador está perto do topo (com contexto lido acima), ou tudo cabe e está no fim
			near := ok && y >= ctx-4 && y <= ctx+4
			fits := ok && atEnd && y >= 0 && y < page
			t.ok(near || fits, fmt.Sprintf("não lidas %d: separador a %.0f px do topo (contexto %.0f, fim=%v)", n, y, ctx, atEnd))
			t.ok(t.chat(chat).Unread == 0, fmt.Sprintf("não lidas %d: abertura não marcou como lida", n))
			if v+page < up-fabDistance || cv.hasNewer {
				t.ok(cv.fab.Visible(), fmt.Sprintf("não lidas %d: botão de descer escondido", n))
				t.ok(cv.fabCount == n, fmt.Sprintf("não lidas %d: botão com %d (esperado %d)", n, cv.fabCount, n))
			}
			for _, r := range cv.rows {
				if r.bubble != nil && r.bubble.HasCSSClass("flash") {
					t.ok(false, fmt.Sprintf("não lidas %d: destaque (flash) na abertura", n))
					break
				}
			}
			y0 = y
			if dir := os.Getenv("WM_ANIM_SHOTS"); dir != "" && (n == 3 || n == 120) {
				_ = a.saveScreenshot(filepath.Join(dir, fmt.Sprintf("naolidas-%d.png", n)))
			}
		})
		// o contador zerado (MarkRead) e o tempo não mexem no separador nem na posição
		t.add(700, func() {
			y, ok := sepY(firstID)
			r := cv.byID[firstID]
			t.ok(r != nil && r.unreadSep == n, fmt.Sprintf("não lidas %d: separador sumiu depois de marcar como lida", n))
			t.ok(ok && y > y0-2 && y < y0+2, fmt.Sprintf("não lidas %d: tela mexeu sozinha (%.0f → %.0f)", n, y0, y))
		})
	}

	t.do("não lidas: memória após abrir 6 vezes", func() { t.report("não lidas: após abrir 6 vezes") })
	// mensagem nova durante a leitura (120 não lidas, longe do fim): não arrasta, soma no botão
	var firstID string
	var v0 float64
	var fab0 int
	t.do("não lidas: mensagem nova durante a leitura", func() {
		a.closeChat()
		_ = a.st.SetUnread(chat, 120)
		m, _ := a.st.FirstUnread(chat, 120)
		firstID = m.ID
		a.openChat(chat, nil)
	})
	t.wait("não lidas 120: não assentou", 3000, func() bool { return cv.byID[firstID] != nil && !cv.settling })
	t.add(200, func() {
		v0, fab0 = cv.vadj.Value(), cv.fabCount
		t.h.Incoming(chat, "5511987650001@s.whatsapp.net", "autoteste: chegou durante a leitura")
	})
	t.add(600, func() {
		t.ok(cv.vadj.Value() > v0-2 && cv.vadj.Value() < v0+2, fmt.Sprintf("não lidas: mensagem nova arrastou a tela (%.0f → %.0f)", v0, cv.vadj.Value()))
		t.ok(cv.fabCount == fab0+1, fmt.Sprintf("não lidas: botão não somou a nova (%d → %d)", fab0, cv.fabCount))
		t.ok(cv.fab.Visible() && cv.fabBadge.da.Visible(), "não lidas: botão de descer sem a contagem")
	})
	// rolar para baixo carrega as mais novas até o fim
	t.loop(80, 400, func() bool {
		if cv.loading || cv.queued || cv.hasPend {
			return false
		}
		end := cv.vadj.Upper() - cv.vadj.PageSize()
		if !cv.hasNewer && cv.vadj.Value() >= end-1 {
			return true
		}
		cv.vadj.SetValue(end)
		return false
	})
	t.add(300, func() {
		t.ok(!cv.hasNewer, "não lidas: rolar para baixo não chegou às mais novas")
		l := cv.rows[len(cv.rows)-1].m
		t.ok(l.Text == "autoteste: chegou durante a leitura", "não lidas: a última linha não é a mensagem nova: "+l.Text)
		t.ok(cv.byID[firstID] == nil || cv.byID[firstID].unreadSep == 120, "não lidas: separador mudou ao rolar")
	})
	t.do("não lidas: memória após rolar até o fim", func() { t.report("não lidas: após rolar até o fim") })
	// botão de descer: de volta ao separador e clique leva ao fim
	t.do("não lidas: botão de descer leva ao fim", func() {
		a.closeChat()
		_ = a.st.SetUnread(chat, 120)
		a.openChat(chat, nil)
	})
	t.wait("não lidas: não assentou", 3000, func() bool { return len(cv.rows) > 0 && !cv.settling })
	t.add(200, func() {
		t.ok(cv.hasNewer, "não lidas 120: deveria abrir longe do fim")
		cv.fab.Activate()
	})
	t.wait("não lidas: botão de descer não levou ao fim", 3000, func() bool {
		v, up, page := cv.vadj.Value(), cv.vadj.Upper(), cv.vadj.PageSize()
		return !cv.hasNewer && cv.stick && v+page >= up-2 && !cv.settling
	})
	// enviar continua levando ao fim
	t.do("não lidas: enviar leva ao fim", func() {
		a.closeChat()
		_ = a.st.SetUnread(chat, 120)
		a.openChat(chat, nil)
	})
	t.wait("não lidas: não assentou", 3000, func() bool { return len(cv.rows) > 0 && !cv.settling })
	t.do("", func() {
		cv.composer.setText("autoteste: resposta depois das não lidas")
		cv.composer.send()
	})
	t.wait("não lidas: envio não levou ao fim", 3000, func() bool {
		if cv.hasNewer || len(cv.rows) == 0 {
			return false
		}
		v, up, page := cv.vadj.Value(), cv.vadj.Upper(), cv.vadj.PageSize()
		return cv.rows[len(cv.rows)-1].m.Text == "autoteste: resposta depois das não lidas" && v+page >= up-2
	})
	// sem não lidas e marcada à mão (-1): abre no fim, como antes
	for _, n := range []int{0, -1} {
		n := n
		t.do(fmt.Sprintf("não lidas: abrir com %d (no fim)", n), func() {
			a.closeChat()
			_ = a.st.SetUnread(chat, n)
			t0 := time.Now()
			a.openChat(chat, nil)
			fmt.Printf("[ui] não lidas %d: abertura em %.1f ms, %d linhas\n", n, float64(time.Since(t0).Microseconds())/1000, len(cv.rows))
		})
		t.wait(fmt.Sprintf("não lidas %d: não abriu no fim", n), 3000, func() bool {
			v, up, page := cv.vadj.Value(), cv.vadj.Upper(), cv.vadj.PageSize()
			return len(cv.rows) > 0 && !cv.settling && cv.stick && v+page >= up-2
		})
		t.do("", func() {
			for _, r := range cv.rows {
				t.ok(r.unreadSep == 0, fmt.Sprintf("não lidas %d: separador sem não lidas", n))
			}
		})
	}
	t.do("não lidas: memória", func() {
		runtime.GC()
		t.report("não lidas: fim")
	})
	t.noError("abertura nas não lidas")
}
