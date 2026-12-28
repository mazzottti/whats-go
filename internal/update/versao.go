package update

import (
	"cmp"
	"regexp"
	"strconv"
)

// versao é X.Y.Z, com ou sem sufixo ("1.3.0-dev"). O sufixo só marca compilação de
// desenvolvimento, que vem antes da versão publicada de mesmo número.
type versao struct {
	n   [3]int
	dev bool
}

var reVersao = regexp.MustCompile(`^(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})(-[0-9A-Za-z.-]+)?$`)

func lerVersao(s string) (versao, bool) {
	m := reVersao.FindStringSubmatch(s)
	if m == nil {
		return versao{}, false
	}
	v := versao{dev: m[4] != ""}
	for i := range v.n {
		v.n[i], _ = strconv.Atoi(m[i+1])
	}
	return v, true
}

// lerPublicada aceita só X.Y.Z, sem sufixo.
func lerPublicada(s string) (versao, bool) {
	v, ok := lerVersao(s)
	return v, ok && !v.dev
}

// compara devolve <0, 0 ou >0, campo a campo como número.
func (v versao) compara(o versao) int {
	for i := range v.n {
		if c := cmp.Compare(v.n[i], o.n[i]); c != 0 {
			return c
		}
	}
	switch {
	case v.dev == o.dev:
		return 0
	case v.dev:
		return -1
	}
	return 1
}
