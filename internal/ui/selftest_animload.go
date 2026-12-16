package ui

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"whats-go/internal/anim"
	"whats-go/internal/model"
)

// cpuTicks lê utime+stime do próprio processo (/proc/self/stat), em ticks do relógio (100/s).
func cpuTicks() int64 {
	b, err := os.ReadFile("/proc/self/stat")
	if err != nil {
		return 0
	}
	s := string(b)
	i := strings.LastIndexByte(s, ')')
	if i < 0 {
		return 0
	}
	f := strings.Fields(s[i+1:])
	if len(f) < 13 {
		return 0
	}
	u, _ := strconv.ParseInt(f[11], 10, 64)
	k, _ := strconv.ParseInt(f[12], 10, 64)
	return u + k
}

// animLoad mede RSS e CPU das figurinhas animadas na conversa grande (que, no demo, tem
// as animadas): parado, 1 animando, até o teto (4), e o seletor aberto/fechado 30 vezes
// com o mouse numa célula animada. Com a janela forçada em foco (Xvfb não dá foco).
func (t *selfTest) animLoad(big *string) { // ponteiro: o nome só é achado ao rodar
	a := t.a
	cv := a.chat
	an := a.anim
	if an == nil {
		return
	}
	on := true
	var saved *bool
	var first *model.Message
	t.add(200, func() {
		group := *big
		saved = a.activeOverride
		a.activeOverride = &on
		// a conversa grande do --selftest tem milhares de mensagens: procura página a página
		var cur *model.Cursor
		for first == nil {
			ms, _ := a.st.MessagesBefore(group, cur, 500)
			if len(ms) == 0 {
				break
			}
			for i := range ms {
				if ms[i].Type == model.TypeSticker && parseExtra(ms[i].Extra).Animated {
					first = &ms[i]
					break
				}
			}
			o := ms[0] // em ordem crescente: a primeira é a mais antiga
			if len(ms) > 1 && ms[len(ms)-1].TS < o.TS {
				o = ms[len(ms)-1]
			}
			cur = &model.Cursor{TS: o.TS, Seq: o.Seq}
		}
		if first == nil {
			fmt.Println("[autoteste] animadas: conversa sem figurinha animada; medição pulada")
			return
		}
		a.openChat(group, first)
	})
	t.add(4000, func() {}) // download do demo, conversão Lottie e layout
	measure := func(what string, setup func(), check func()) {
		var c0 int64
		var t0 time.Time
		var f0 int
		t.add(200, setup)
		t.add(1500, func() {
			c0, t0, f0 = cpuTicks(), time.Now(), an.frames
		})
		t.add(5000, func() {
			cpu := float64(cpuTicks()-c0) / 100 / time.Since(t0).Seconds() * 100
			t.report(what)
			fmt.Printf("[autoteste] %s: CPU %.1f%% de um núcleo; %d ativas; %d quadros em %.1fs; decodificadores %d\n",
				what, cpu, len(an.active), an.frames-f0, time.Since(t0).Seconds(), anim.Live())
			if check != nil {
				check()
			}
		})
	}
	measure("animadas: janela sem foco (parado)", func() {
		on = false
		an.queue()
	}, func() {
		t.check(len(an.active) == 0 && an.timer == 0, "animadas: animando com a janela sem foco")
	})
	measure("animadas: 1 animando", func() {
		on = true
		an.limit = 1
		an.queue()
	}, func() {
		t.checkLayout(len(an.active) == 1, fmt.Sprintf("animadas: %d ativas com teto 1", len(an.active)))
	})
	measure("animadas: várias (teto 4)", func() {
		an.limit = maxAnimating
		an.queue()
	}, func() {
		t.checkLayout(len(an.active) >= 2 && len(an.active) <= maxAnimating, fmt.Sprintf("animadas: %d ativas com teto %d", len(an.active), maxAnimating))
	})
	// seletor aberto/fechado 30 vezes, com o mouse na primeira célula animada
	var rss []float64
	for i := 1; i <= 30; i++ {
		t.add(80, func() { cv.composer.openStickers() })
		t.loop(50, 60, func() bool { return cv.composer.picker != nil && cv.composer.picker.ready })
		t.add(300, func() {
			if pk := cv.composer.picker; pk != nil {
				for _, cl := range pk.cells {
					if cl.ap != nil && cl.ap.path != "" {
						an.setHover(cl.ap, true)
						break
					}
				}
			}
		})
		t.add(400, func() { cv.composer.closePickers() })
		if i%10 == 0 {
			n := i
			t.add(1500, func() {
				t.report(fmt.Sprintf("animadas: seletor aberto/fechado %d vezes", n))
				rss = append(rss, float64(rssKB())/1024)
			})
		}
	}
	t.add(100, func() {
		if len(rss) == 3 {
			fmt.Printf("[autoteste] seletor com animada: RSS após 10/20/30 aberturas = %.1f / %.1f / %.1f MiB\n", rss[0], rss[1], rss[2])
			t.check(rss[2]-rss[0] < 10, fmt.Sprintf("seletor: RSS subiu %.1f MiB entre a 10ª e a 30ª abertura", rss[2]-rss[0]))
		}
		for _, ap := range an.pics {
			t.check(!ap.hover, "animadas: célula do seletor ficou registrada depois de fechar")
		}
		t.check(anim.Live() == len(an.active), fmt.Sprintf("animadas: %d decodificadores para %d ativas", anim.Live(), len(an.active)))
		fmt.Printf("[autoteste] animadas: decodificadores abertos/fechados na sessão = %d/%d\n", an.opened, an.closed)
		a.activeOverride = saved
		an.queue()
	})
}
