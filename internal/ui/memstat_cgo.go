package ui

// Diagnóstico da memória nativa (malloc da glibc): o GC do Go não vê nada disso.

// #cgo LDFLAGS: -ldl
// #include <malloc.h>
// #include <stdlib.h>
// #include <dlfcn.h>
//
// // Com LD_PRELOAD=libjemalloc.so.2 e MALLOC_CONF=prof:true, grava o perfil de alocação.
// static int wm_prof_dump(void) {
//   int (*ctl)(const char *, void *, size_t *, void *, size_t) = dlsym(RTLD_DEFAULT, "mallctl");
//   if (!ctl) return -1;
//   return ctl("prof.dump", NULL, NULL, NULL, 0);
// }
//
// static size_t wm_malloc_inuse(void) { struct mallinfo2 m = mallinfo2(); return m.uordblks + m.hblkhd; }
// static size_t wm_malloc_free(void)  { struct mallinfo2 m = mallinfo2(); return m.fordblks; }
// static int    wm_malloc_trim(void)  { return malloc_trim(0); }
import "C"

import (
	"bufio"
	"os"
	"strings"
)

// mallocInUse devolve os bytes em uso no malloc nativo (todas as arenas) e os bytes livres
// retidos pelo alocador (fragmentação: memória já solta pelo programa, ainda no processo).
func mallocInUse() (inUse, free int64) {
	return int64(C.wm_malloc_inuse()), int64(C.wm_malloc_free())
}

// profDump grava o perfil do jemalloc (diagnóstico; só com LD_PRELOAD do jemalloc).
func profDump() int { return int(C.wm_prof_dump()) }

// mallocTrim devolve ao SO as páginas livres de todas as arenas do malloc.
func mallocTrim() { C.wm_malloc_trim() }

// heapKB lê o RSS do segmento [heap] (arena principal do malloc, usada pela thread do GTK).
func heapKB() int {
	f, err := os.Open("/proc/self/smaps")
	if err != nil {
		return 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	in := false
	for sc.Scan() {
		l := sc.Text()
		if strings.HasSuffix(l, "[heap]") {
			in = true
			continue
		}
		if in && strings.HasPrefix(l, "Rss:") {
			var kb int
			for _, f := range strings.Fields(l)[1:2] {
				for _, ch := range f {
					kb = kb*10 + int(ch-'0')
				}
			}
			return kb
		}
	}
	return 0
}
