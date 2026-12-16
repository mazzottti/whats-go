package ui

// Teste de regressão de memória (flag oculta --stress, com --simulate ou --demo): imita o uso
// real por alguns minutos — eventos chegando o tempo todo (o backend do --simulate injeta
// mensagens, recibos, presença e "digitando"), conversas abertas e fechadas, a lista de
// conversas rolada de ponta a ponta — e mede a cada intervalo o RSS, o segmento [heap]
// (malloc nativo da thread do GTK) e o malloc em uso. Falha se a memória nativa tiver
// tendência de alta na segunda metade do teste.
//
// WM_STRESS_OFF="open,scroll,older,notify,stickers" desliga ações da interface (isolar causas por eliminação).

import (
	"fmt"
	"math/rand"
	"os"
	"runtime"
	"strings"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

type stressSample struct {
	t                 time.Duration
	rss, heap         int   // KiB
	inUse, free, goHp int64 // bytes
}

func (a *App) startStress() {
	dur := a.o.Stress
	off := map[string]bool{}
	for _, k := range strings.Split(os.Getenv("WM_STRESS_OFF"), ",") {
		off[strings.TrimSpace(k)] = true
	}
	if off["notify"] {
		a.notifier = func(id, title, body, chatJID string) {}
	}
	rnd := rand.New(rand.NewSource(1))
	t0 := time.Now()
	var samples []stressSample
	every := 20 * time.Second
	if dur < 3*time.Minute {
		every = 10 * time.Second
	}
	opens, scrolls := 0, 0
	sample := func(what string) {
		var ms runtime.MemStats
		runtime.ReadMemStats(&ms)
		in, fr := mallocInUse()
		s := stressSample{t: time.Since(t0), rss: rssKB(), heap: heapKB(), inUse: in, free: fr, goHp: int64(ms.HeapAlloc)}
		samples = append(samples, s)
		fmt.Printf("[estresse %5.0fs] %-10s RSS=%6.1f MiB  [heap]=%6.1f MiB  malloc em uso=%6.1f livre=%5.1f MiB  heapGo=%5.1f MiB  aberturas=%d rolagens=%d linhas=%d  linhas da lista criadas/descartadas/liberadas=%d/%d/%d fotos decodificadas=%d\n",
			s.t.Seconds(), what, float64(s.rss)/1024, float64(s.heap)/1024, float64(s.inUse)/(1<<20), float64(s.free)/(1<<20),
			float64(s.goHp)/(1<<20), opens, scrolls, len(a.chat.rows), a.sidebar.setups, a.sidebar.teardowns, a.sidebar.released, a.avatars.decodes)
	}
	coreglib.TimeoutAdd(1500, func() { sample("início") })

	// abre conversas aleatórias; de vez em quando fecha ou rola para as antigas
	if !off["open"] {
		coreglib.TimeoutAdd(2500, func() bool {
			if time.Since(t0) > dur {
				return false
			}
			order := a.sidebar.order
			if len(order) == 0 {
				return true
			}
			opens++
			switch {
			case opens%5 == 0:
				a.closeChat()
			default:
				j := order[rnd.Intn(len(order))]
				if j != archivedKey {
					a.openChat(j, nil)
				}
				if !off["older"] && opens%3 == 0 {
					coreglib.TimeoutAdd(900, func() {
						if a.chat.jid != "" && a.chat.hasOlder && !a.chat.loading {
							a.chat.loadOlder()
						}
					})
				}
			}
			return true
		})
	}
	// abre e fecha o seletor de figurinhas (miniaturas decodificadas e liberadas a cada vez)
	if !off["stickers"] {
		coreglib.TimeoutAdd(1900, func() bool {
			if time.Since(t0) > dur {
				a.chat.composer.closePickers()
				return false
			}
			c := a.chat.composer
			if c.picker != nil {
				c.closePickers()
			} else if c.jid != "" {
				c.openStickers()
			}
			return true
		})
	}
	// rola a lista de conversas para posições aleatórias (religa linhas e avatares)
	if !off["scroll"] {
		coreglib.TimeoutAdd(700, func() bool {
			if time.Since(t0) > dur {
				return false
			}
			if n := len(a.sidebar.order); n > 0 {
				scrolls++
				a.sidebar.view.ScrollTo(uint(rnd.Intn(n)), gtk.ListScrollNone, nil)
			}
			return true
		})
	}
	coreglib.TimeoutAdd(uint(every.Milliseconds()), func() bool {
		if time.Since(t0) <= dur {
			sample("")
			return true
		}
		a.stressFinish(samples)
		return false
	})
}

// stressFinish espera a carga parar (o backend do --simulate também para após a duração),
// fecha a conversa, coleta e avalia. Critérios:
//   - tendência: o malloc em uso e o [heap] não sobem mais que 12 MiB da metade ao fim da carga;
//   - repouso: 15 s depois, o malloc em uso volta a menos de 25 MiB acima do início.
func (a *App) stressFinish(samples []stressSample) {
	a.closeChat()
	if os.Getenv("WM_JEPROF") != "" {
		fmt.Println("[estresse] perfil do jemalloc:", profDump())
	}
	rest := 0
	coreglib.TimeoutAdd(5000, func() bool {
		rest++
		a.sweep(14)
		if rest < 3 {
			return true
		}
		coreglib.TimeoutAdd(1500, func() { a.stressVerdict(samples) })
		return false
	})
}

func (a *App) stressVerdict(samples []stressSample) {
	in, fr := mallocInUse()
	fmt.Printf("[estresse] repouso (15 s sem eventos, conversa fechada, coletado): RSS=%.1f MiB [heap]=%.1f MiB malloc em uso=%.1f livre=%.1f MiB\n",
		float64(rssKB())/1024, float64(heapKB())/1024, float64(in)/(1<<20), float64(fr)/(1<<20))
	mallocTrim()
	fmt.Printf("[estresse] após malloc_trim: RSS=%.1f MiB [heap]=%.1f MiB\n", float64(rssKB())/1024, float64(heapKB())/1024)
	if len(samples) < 4 {
		fmt.Println("[estresse] amostras insuficientes (laço principal travado?)")
		a.exitCode = 3
		a.quit()
		return
	}
	first, mid, last := samples[0], samples[len(samples)/2], samples[len(samples)-1]
	dIn := float64(last.inUse-mid.inUse) / (1 << 20)
	dHeap := float64(last.heap-mid.heap) / 1024
	dRSS := float64(last.rss-mid.rss) / 1024
	dRest := float64(in-first.inUse) / (1 << 20)
	fmt.Printf("[estresse] da metade ao fim da carga (%.1f min): RSS %+.1f MiB, [heap] %+.1f MiB, malloc em uso %+.1f MiB; repouso vs. início: malloc em uso %+.1f MiB\n",
		(last.t - mid.t).Minutes(), dRSS, dHeap, dIn, dRest)
	if dIn > 12 || dHeap > 12 || dRest > 25 {
		fmt.Println("[estresse] FALHA: memória nativa com tendência de alta")
		a.exitCode = 2
	} else {
		fmt.Println("[estresse] OK")
	}
	a.quit()
}
