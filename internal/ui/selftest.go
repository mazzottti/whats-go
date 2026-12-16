package ui

import (
	"bufio"
	"fmt"
	"os"
	"runtime"
	"runtime/debug"
	"runtime/pprof"
	"strings"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
)

// rssKB lê o VmRSS do próprio processo.
func rssKB() int {
	f, err := os.Open("/proc/self/status")
	if err != nil {
		return 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if strings.HasPrefix(sc.Text(), "VmRSS:") {
			var kb int
			fmt.Sscanf(strings.TrimSpace(strings.TrimPrefix(sc.Text(), "VmRSS:")), "%d", &kb)
			return kb
		}
	}
	return 0
}

// selfTest é uma sequência de passos com espera entre eles, na thread principal.
type selfTest struct {
	a        *App
	steps    []stStep
	fail     []string
	skipped  []string
	t0       time.Time
	noFrames bool // a janela não está sendo desenhada (oculta, tela bloqueada)
	quiet    bool
}

type stStep struct {
	wait  time.Duration
	fn    func()
	until func() bool
	max   int
}

func (t *selfTest) add(ms int, fn func()) {
	t.steps = append(t.steps, stStep{wait: time.Duration(ms) * time.Millisecond, fn: fn})
}

// loop repete fn a cada ms até ela devolver true (ou max vezes).
func (t *selfTest) loop(ms, max int, fn func() bool) {
	t.steps = append(t.steps, stStep{wait: time.Duration(ms) * time.Millisecond})
	t.steps[len(t.steps)-1].until = fn
	t.steps[len(t.steps)-1].max = max
}

func (t *selfTest) next() {
	if len(t.steps) == 0 {
		return
	}
	s := t.steps[0]
	t.steps = t.steps[1:]
	if s.until != nil {
		n := 0
		coreglib.TimeoutAdd(uint(s.wait.Milliseconds()), func() bool {
			n++
			if s.until() || n >= s.max {
				t.next()
				return false
			}
			return true
		})
		return
	}
	coreglib.TimeoutAdd(uint(s.wait.Milliseconds()), func() {
		s.fn()
		t.next()
	})
}

func (t *selfTest) report(what string) {
	for i := 0; i < 3; i++ {
		runtime.GC()
	}
	debug.FreeOSMemory()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	cv := t.a.chat
	fmt.Printf("[autoteste %5.1fs] %-42s RSS=%6.1f MiB  heapGo=%5.1f MiB  linhas=%d  goroutines=%d\n",
		time.Since(t.t0).Seconds(), what, float64(rssKB())/1024, float64(ms.HeapAlloc)/(1<<20),
		len(cv.rows), runtime.NumGoroutine())
}

func (t *selfTest) check(cond bool, msg string) {
	if !cond {
		t.fail = append(t.fail, msg)
		fmt.Println("[autoteste] FALHA:", msg)
	}
}

// checkLayout é um check que depende de layout/desenho; sem frames vira "pulado".
func (t *selfTest) checkLayout(cond bool, msg string) {
	if t.noFrames {
		if !cond {
			t.skipped = append(t.skipped, msg)
			fmt.Println("[autoteste] PULADO (sem frames):", msg)
		}
		return
	}
	t.check(cond, msg)
}

// probeFrames pede um redesenho e confere se algum quadro foi pintado. Sem quadros a
// janela está oculta ou a tela está bloqueada: o layout não roda e as medidas não valem.
func (t *selfTest) probeFrames() {
	a := t.a
	f0 := a.frames
	t.add(10, func() {
		f0 = a.frames
		a.win.QueueDraw()
		if a.chat.jid != "" {
			a.chat.list.QueueResize()
		}
	})
	t.loop(50, 30, func() bool { return a.frames > f0 })
	t.add(10, func() {
		was := t.noFrames
		t.noFrames = a.frames == f0
		if t.noFrames && !was {
			fmt.Println("[autoteste] AVISO: a janela não está recebendo quadros (oculta, minimizada ou tela " +
				"bloqueada). Layout e medidas de posição não rodam; a paginação é exercitada por chamada direta " +
				"e os checks que dependem de desenho são marcados como PULADO.")
		}
	})
}

// scrollToTop rola até a mensagem mais antiga pelo valor do adjustment (como o usuário);
// sem frames, chama a carga diretamente (o adjustment não tem geometria).
func (t *selfTest) scrollToTop() {
	cv := t.a.chat
	t.loop(80, 900, func() bool {
		t.check(len(cv.rows) <= maxRows, fmt.Sprintf("linhas acima do teto: %d", len(cv.rows)))
		if cv.loading || cv.queued {
			return false
		}
		if !cv.hasOlder && (t.noFrames || cv.vadj.Value() < 1) {
			return true
		}
		if t.noFrames {
			cv.loadOlder()
			return false
		}
		if cv.vadj.Value() == 0 {
			cv.maybeLoad() // já no topo: a roda do mouse geraria "edge-overshot"
		} else {
			cv.vadj.SetValue(0)
		}
		return false
	})
}

// scrollToEnd volta até as mensagens mais novas.
func (t *selfTest) scrollToEnd() {
	cv := t.a.chat
	t.loop(80, 900, func() bool {
		if cv.loading || cv.queued {
			return false
		}
		if !cv.hasNewer && (t.noFrames || cv.stick) {
			return true
		}
		if t.noFrames {
			cv.loadNewer()
			return false
		}
		end := cv.vadj.Upper() - cv.vadj.PageSize()
		if cv.vadj.Value() >= end-1 {
			cv.maybeLoad()
		} else {
			cv.vadj.SetValue(end)
		}
		return false
	})
}

// finish imprime o resumo e define o código de saída: 2 = falha, 3 = inconclusivo (sem frames).
func (t *selfTest) finish() {
	a := t.a
	switch {
	case len(t.fail) > 0:
		fmt.Printf("[autoteste] %d falha(s)\n", len(t.fail))
		for _, f := range t.fail {
			fmt.Println("  -", f)
		}
		a.exitCode = 2
	case t.noFrames:
		fmt.Printf("[autoteste] OK na lógica, mas INCONCLUSIVO: janela sem frames (%d check(s) de layout pulados)\n", len(t.skipped))
		a.exitCode = 3
	default:
		fmt.Println("[autoteste] OK")
	}
	a.quit()
}

func (a *App) startSelfTest() {
	t := &selfTest{a: a, t0: time.Now()}
	cv := a.chat
	var big string
	var jids []string

	t.add(1500, func() {
		t.report("início: lista de conversas parada")
		for _, j := range a.sidebar.order {
			if j == archivedKey {
				continue
			}
			jids = append(jids, j)
			if big == "" && strings.Contains(a.sidebar.chats[j].Name, "Família") {
				big = j
			}
		}
		if big == "" && len(jids) > 0 {
			big = jids[0]
		}
		t.check(len(jids) >= 10, fmt.Sprintf("poucas conversas na lista: %d", len(jids)))
		a.openChat(big, nil)
	})
	t.probeFrames()
	t.add(1500, func() {
		t.report("conversa grande aberta (últimas 50)")
		t.check(len(cv.rows) > 0 && len(cv.rows) <= pageSize, fmt.Sprintf("linhas ao abrir: %d", len(cv.rows)))
	})
	// posição de leitura preservada ao carregar a página anterior (sem "pulo")
	var anchorID string
	var anchorOff float64
	t.add(100, func() {
		cv.loading = true // segura a carga enquanto posiciona
		cv.vadj.SetValue(max(0, cv.vadj.Upper()-cv.vadj.PageSize()-1500))
	})
	t.add(400, func() {
		cv.vadj.SetValue(300)
	})
	t.add(300, func() {
		anchorID, anchorOff = firstVisible(cv)
		cv.loading = false
		cv.maybeLoad()
	})
	t.add(700, func() {
		r := cv.byID[anchorID]
		ok := false
		d := 0.0
		if r != nil && r.row != nil {
			if b, okb := r.row.ComputeBounds(cv.col); okb {
				d = float64(b.Y()+b.Height()) - cv.vadj.Value() - anchorOff
				ok = d <= 2 && d >= -2
			}
		}
		t.checkLayout(anchorID != "" && ok, fmt.Sprintf("posição de leitura mudou %.1f px ao carregar mensagens antigas", d))
		fmt.Printf("[autoteste] âncora: desvio %.1f px (estimativa corrigida %d vez(es), último ajuste %.1f px)\n",
			d, cv.statFixes, cv.lastFix)
	})
	// rola para o topo várias vezes: pagina para trás e respeita o teto de linhas
	t.scrollToTop()
	var oldest int64
	t.add(800, func() {
		if len(cv.rows) > 0 {
			oldest = cv.rows[0].m.TS
		}
		t.report(fmt.Sprintf("após rolar ao topo (%d cargas, %d cortes)", cv.statLoads, cv.statTrims))
		t.check(!cv.hasOlder, "não chegou à mensagem mais antiga")
		t.check(cv.hasNewer, "deveria ter descartado as mais novas (hasNewer)")
		t.check(time.Since(time.Unix(oldest, 0)) > 20*24*time.Hour, "não paginou para trás o suficiente")
		fmt.Printf("[autoteste] mensagem mais antiga carregada: %s; ainda há mais antigas: %v\n",
			time.Unix(oldest, 0).Format("02/01/2006 15:04"), cv.hasOlder)
	})
	// volta para baixo até o fim (relê do banco o que foi descartado)
	t.scrollToEnd()
	t.add(800, func() {
		t.report("após rolar de volta ao fim")
		t.check(!cv.hasNewer, "não voltou até as mensagens mais novas")
		t.check(len(cv.rows) <= maxRows, "teto de linhas na volta")
	})
	// envia mensagens pelo compositor
	for i := 1; i <= 10; i++ {
		n := i
		t.add(150, func() {
			cv.composer.setText(fmt.Sprintf("Mensagem de teste %d *negrito* _itálico_", n))
			cv.composer.send()
		})
	}
	t.add(2500, func() {
		last := cv.rows[len(cv.rows)-1].m
		t.check(last.FromMe && strings.HasPrefix(last.Text, "Mensagem de teste 10"), "última mensagem enviada não apareceu")
		t.report("após enviar 10 mensagens")
	})
	switches := func(n int) {
		for i := 0; i < n; i++ {
			k := i
			t.add(120, func() {
				if len(jids) > 0 {
					a.openChat(jids[k%len(jids)], nil)
				}
			})
		}
	}
	switches(50)
	t.add(2500, func() { t.report("após trocar de conversa 50 vezes") })
	switches(50)
	t.add(2500, func() { t.report("após trocar de conversa 100 vezes") })
	switches(100)
	t.add(2500, func() { t.report("após trocar de conversa 200 vezes") })
	t.screensLoop(big)
	t.animLoad(&big)
	t.add(300, func() { a.openChat(big, nil) })
	t.add(800, func() {})
	t.scrollToTop()
	t.add(1500, func() { t.report("conversa grande de novo, rolada ao topo") })
	t.add(200, func() { a.closeChat() })
	t.add(2500, func() { t.report("fim: conversa fechada, lista parada") })
	t.add(100, func() {
		if p := os.Getenv("WM_HEAPPROF"); p != "" {
			runtime.GC()
			if f, err := os.Create(p); err == nil {
				_ = pprof.WriteHeapProfile(f)
				f.Close()
			}
		}
		fmt.Printf("[autoteste] quadros pintados: %d; posições aplicadas sem layout: %d\n", a.frames, cv.statStale)
		t.finish()
	})
	t.next()
}

// firstVisible devolve a primeira linha visível e sua distância ao topo da área.
func firstVisible(cv *chatView) (string, float64) {
	v := cv.vadj.Value()
	for _, r := range cv.rows {
		if r.albumHead != nil {
			continue // membro oculto de álbum
		}
		b, ok := r.row.ComputeBounds(cv.col)
		if !ok || b.Height() <= 0 {
			continue
		}
		if bottom := float64(b.Y() + b.Height()); bottom > v {
			return r.m.ID, bottom - v
		}
	}
	return "", 0
}

// screensLoop abre e fecha 30 vezes cada tela nova (configurações, perfil, dados do
// grupo, visualizador de status, tarefas, detalhe da tarefa) e mede o RSS a cada 10: não pode crescer sem parar.
func (t *selfTest) screensLoop(group string) {
	a := t.a
	if a.ex() == nil {
		return
	}
	var rss []float64
	mark := func(what string) {
		t.add(1500, func() {
			t.report(what)
			rss = append(rss, float64(rssKB())/1024)
		})
	}
	screen := func(name string, open func(), close func()) {
		for i := 1; i <= 30; i++ {
			t.add(80, open)
			t.add(700, close)
			if i%10 == 0 {
				mark(fmt.Sprintf("%s aberta/fechada %d vezes", name, i))
			}
		}
	}
	t.add(300, func() { a.openChat(group, nil) })
	mark("antes das telas novas")
	screen("configurações", func() { a.showSettings("privacy") }, func() {
		if s := a.dlg.settings; s != nil {
			s.panel.close()
		}
	})
	screen("perfil", func() { a.showProfile() }, func() {
		if u := a.dlg.profile; u != nil {
			u.panel.close()
		}
	})
	screen("dados do grupo", func() {
		if c := a.chat.chat; c != nil {
			a.info.show(c)
		}
	}, func() { a.info.hide() })
	n := 0
	screen("visualizador de status", func() {
		fs, _ := a.ex().StatusFeeds()
		if len(fs) > 0 {
			n++
			a.openStatusViewer(fs, n%len(fs), 0)
		}
	}, func() {
		if v := a.dlg.statusView; v != nil {
			v.close()
		}
	})
	screen("tarefas", a.showTasks, func() {
		if u := a.dlg.tasks; u != nil {
			u.p.close()
		}
	})
	// detalhe da tarefa (alternando entre as pendentes): fechar deixa o aviso das tarefas
	screen("detalhe da tarefa", func() {
		if a.dlg.tasks == nil {
			a.showTasks()
		}
		if u := a.dlg.tasks; u != nil && len(u.pend) > 0 {
			n++
			u.openDetail(a, u.pend[n%len(u.pend)])
		}
	}, func() {
		if u := a.dlg.tasks; u != nil {
			u.closeDetail(a)
		}
	})
	t.add(100, func() {
		if u := a.dlg.tasks; u != nil {
			u.p.close()
		}
	})
	names := []string{"configurações", "perfil", "dados do grupo", "visualizador de status", "tarefas", "detalhe da tarefa"}
	t.add(100, func() {
		// sem crescimento contínuo: da 10ª à 30ª abertura cada tela sobe menos de 10 MiB
		for k, name := range names {
			if 3+3*k >= len(rss) {
				break
			}
			d := rss[3+3*k] - rss[1+3*k]
			t.check(d < 10, fmt.Sprintf("%s: RSS subiu %.1f MiB entre a 10ª e a 30ª abertura", name, d))
			fmt.Printf("[autoteste] %s: RSS após 10/20/30 aberturas = %.1f / %.1f / %.1f MiB\n", name, rss[1+3*k], rss[2+3*k], rss[3+3*k])
		}
		fmt.Printf("[autoteste] telas novas: RSS %.1f → %.1f MiB\n", rss[0], rss[len(rss)-1])
	})
}
