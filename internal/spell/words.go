package spell

import (
	"strings"
	"unicode"
)

// Words chama fn para cada palavra de text que deve ser verificada, com o início e o fim
// em caracteres (runas). code diz se text começa dentro de um bloco ``` (o chamador sabe).
// Ficam de fora: trechos entre crases, URLs, e-mails, menções (@...), números e palavras
// com dígitos, siglas curtas em maiúsculas e letras sozinhas. Devolve se text termina
// dentro de um bloco de código.
func Words(text string, code bool, fn func(word string, start, end int)) bool {
	var (
		pos   int    // posição atual em runas
		ticks int    // crases que abriram o trecho de código atual
		chunk []rune // trecho sem espaços em análise
		at    int    // início do trecho
	)
	if code {
		ticks = 3
	}
	flush := func() {
		if len(chunk) > 0 && !skipChunk(chunk) {
			chunkWords(chunk, at, fn)
		}
		chunk = chunk[:0]
	}
	rs := []rune(text)
	for i := 0; i < len(rs); {
		r := rs[i]
		if r == '`' {
			n := 1
			for i+n < len(rs) && rs[i+n] == '`' {
				n++
			}
			flush()
			switch {
			case ticks == 0:
				ticks = n
			case ticks == n:
				ticks = 0
			}
			i += n
			pos += n
			continue
		}
		switch {
		case ticks > 0:
			if r == '\n' && ticks < 3 { // crase simples não passa da linha
				ticks = 0
			}
		case unicode.IsSpace(r):
			flush()
		default:
			if len(chunk) == 0 {
				at = pos
			}
			chunk = append(chunk, r)
		}
		i++
		pos++
	}
	flush()
	return ticks >= 3
}

// skipChunk: o trecho inteiro (entre espaços) é URL, e-mail, menção ou caminho.
func skipChunk(c []rune) bool {
	s := string(c)
	if strings.ContainsAny(s, "@/\\") || strings.Contains(strings.ToLower(s), "www.") {
		return true
	}
	// domínio ou abreviação com ponto no meio (exemplo.com, e.g.)
	for i := 1; i+1 < len(c); i++ {
		if c[i] == '.' && isWordRune(c[i-1]) && isWordRune(c[i+1]) {
			return true
		}
	}
	return false
}

func isWordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) }

// chunkWords separa as palavras de um trecho: letras unidas por hífen ou apóstrofo.
func chunkWords(c []rune, at int, fn func(string, int, int)) {
	for i := 0; i < len(c); {
		if !isWordRune(c[i]) {
			i++
			continue
		}
		j := i
		for j < len(c) && (isWordRune(c[j]) || (isJoiner(c[j]) && j+1 < len(c) && isWordRune(c[j+1]))) {
			j++
		}
		if w := c[i:j]; wanted(w) {
			fn(string(w), at+i, at+j)
		}
		i = j
	}
}

func isJoiner(r rune) bool { return r == '-' || r == '\'' || r == '’' }

// wanted: fora números, palavras com dígitos, letras sozinhas e siglas curtas.
func wanted(w []rune) bool {
	if len(w) < 2 {
		return false
	}
	upper := true
	for _, r := range w {
		if unicode.IsDigit(r) {
			return false
		}
		if unicode.IsLower(r) {
			upper = false
		}
	}
	return !(upper && len(w) <= 6)
}
