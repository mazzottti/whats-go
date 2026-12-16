// Package spell é o corretor ortográfico embutido, em Go puro: cada idioma é um índice FST
// (vellum) com todas as formas das palavras, gerado na compilação a partir dos dicionários
// do Hunspell (scripts/build-spell-dicts.sh) e mapeado do disco só enquanto o corretor
// está ligado. Este arquivo junta os idiomas (a palavra só está errada se estiver errada
// em todos), o dicionário pessoal e a ordem das sugestões; fst.go lê os índices e
// words.go escolhe as palavras a verificar.
package spell

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/blevesearch/vellum"
	"github.com/blevesearch/vellum/levenshtein"

	"whats-go/internal/i18n"
)

// ErrUnavailable: não há índice para o idioma pedido (ou a opção é "off").
var ErrUnavailable = errors.New("corretor ortográfico indisponível")

// dict é o índice de um idioma.
type dict interface {
	check(word string) bool
	// suggest devolve as palavras aceitas pelo autômato (sem ordem).
	suggest(a vellum.Automaton) []string
	close()
}

// Speller verifica palavras em um ou mais idiomas. Seguro para uso concorrente.
type Speller struct {
	mu       sync.Mutex
	dicts    []dict
	lev      [2]*levenshtein.LevenshteinAutomatonBuilder // até 1 e 2 edições; montados na 1ª sugestão
	personal map[string]bool                             // em minúsculas: vale em qualquer caixa
	path     string                                      // arquivo do dicionário pessoal ("" = só em memória)
}

// Open abre os índices da opção setting ("auto" = idioma do sistema, "pt", "en", "pt+en";
// "off" devolve ErrUnavailable) procurando em dirs, e lê o dicionário pessoal do arquivo
// personal (uma palavra por linha; pode não existir).
func Open(setting string, dirs []string, personal string) (*Speller, error) {
	var ds []dict
	seen := map[string]bool{}
	for _, l := range langs(setting) {
		p := findIndex(dirs, l)
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		if d, err := openFST(p); err == nil {
			ds = append(ds, d)
		}
	}
	if len(ds) == 0 {
		return nil, ErrUnavailable
	}
	s := &Speller{dicts: ds, personal: map[string]bool{}, path: personal}
	if b, err := os.ReadFile(personal); err == nil {
		for _, w := range strings.Fields(string(b)) {
			s.personal[strings.ToLower(w)] = true
		}
	}
	return s, nil
}

// Unavailable devolve "" se há algum índice em dirs, ou o motivo em uma linha.
func Unavailable(dirs []string) string {
	for _, d := range dirs {
		if m, _ := filepath.Glob(filepath.Join(d, "*"+indexExt)); len(m) > 0 {
			return ""
		}
	}
	return i18n.T("Os dicionários do corretor não foram encontrados nesta instalação.")
}

// langs traduz a opção em idiomas ("" = idioma do sistema).
func langs(setting string) []string {
	switch setting {
	case "off":
		return nil
	case "pt", "en":
		return []string{setting}
	case "pt+en":
		return []string{"pt", "en"}
	}
	return []string{""}
}

// Check diz se a palavra está certa em algum dos idiomas ou no dicionário pessoal.
func (s *Speller) Check(word string) bool {
	word = norm(word)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.personal[strings.ToLower(word)] {
		return true
	}
	for _, d := range s.dicts {
		if d.check(word) {
			return true
		}
	}
	return false
}

// Suggest devolve até n sugestões de todos os idiomas, as mais parecidas primeiro, com a
// caixa (maiúsculas) da palavra digitada.
func (s *Speller) Suggest(word string, n int) []string {
	word = norm(word)
	low := strings.ToLower(word)
	maxDist := uint8(2)
	if utf8.RuneCountInString(low) <= 4 { // palavra curta: a distância 2 casa com quase tudo
		maxDist = 1
	}
	s.mu.Lock()
	var cands []string
	if dfa := s.automaton(low, maxDist); dfa != nil {
		for _, d := range s.dicts {
			cands = append(cands, d.suggest(dfa)...)
		}
	}
	s.mu.Unlock()
	type scored struct {
		w    string
		cost float64
	}
	var out []scored
	seen := map[string]bool{low: true}
	for _, c := range cands {
		lc := strings.ToLower(c)
		if seen[lc] {
			continue
		}
		seen[lc] = true
		cost := editCost([]rune(low), []rune(lc))
		if first(lc) != first(low) { // quem erra raramente erra a primeira letra
			cost += 0.5
		}
		if strings.ContainsAny(lc, "-'") && !strings.ContainsAny(low, "-'") { // "transforma-o" para "transformaão"
			cost += 0.6
		}
		out = append(out, scored{matchCase(word, c), cost})
	}
	slices.SortStableFunc(out, func(a, b scored) int {
		switch {
		case a.cost < b.cost:
			return -1
		case a.cost > b.cost:
			return 1
		case len(a.w) != len(b.w):
			return len(a.w) - len(b.w)
		}
		return strings.Compare(a.w, b.w)
	})
	res := make([]string, 0, n)
	for _, o := range out[:min(n, len(out))] {
		res = append(res, o.w)
	}
	return res
}

// automaton monta o autômato das palavras a até maxDist (1 ou 2) edições de w, com
// transposição. Chamar com s.mu travado.
func (s *Speller) automaton(w string, maxDist uint8) vellum.Automaton {
	b := &s.lev[maxDist-1]
	if *b == nil {
		var err error
		if *b, err = levenshtein.NewLevenshteinAutomatonBuilder(maxDist, true); err != nil {
			return nil
		}
	}
	dfa, err := (*b).BuildDfa(w, maxDist)
	if err != nil {
		return nil
	}
	return dfa
}

// Add aceita a palavra daqui em diante e a acrescenta ao arquivo do dicionário pessoal.
func (s *Speller) Add(word string) error {
	word = norm(strings.TrimSpace(word))
	s.mu.Lock()
	defer s.mu.Unlock()
	if word == "" || s.personal[strings.ToLower(word)] {
		return nil
	}
	s.personal[strings.ToLower(word)] = true
	if s.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(s.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(word + "\n")
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// Close fecha os índices (desfaz o mapeamento). Depois disso o Speller não pode ser usado.
func (s *Speller) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range s.dicts {
		d.close()
	}
	s.dicts = nil
	s.lev = [2]*levenshtein.LevenshteinAutomatonBuilder{}
}

// norm troca o apóstrofo tipográfico pelo simples (o dos dicionários).
func norm(w string) string { return strings.ReplaceAll(w, "’", "'") }

func first(s string) rune {
	r, _ := utf8.DecodeRuneInString(s)
	return r
}

// matchCase aplica à sugestão a caixa da palavra digitada (Tudo, TUDO).
func matchCase(typed, sug string) string {
	r, _ := utf8.DecodeRuneInString(typed)
	switch {
	case utf8.RuneCountInString(typed) > 1 && strings.ToUpper(typed) == typed:
		return strings.ToUpper(sug)
	case unicode.IsUpper(r):
		s, n := utf8.DecodeRuneInString(sug)
		return string(unicode.ToUpper(s)) + sug[n:]
	}
	return sug
}

// editCost é a distância de edição com pesos de erro de digitação: trocar só o acento
// custa 0,25; inverter duas letras vizinhas ou dobrar/desdobrar uma letra, 0,5; trocar por
// letra de som parecido (s/z, g/j...), também 0,5; por uma tecla vizinha, 0,75; o resto, 1.
func editCost(a, b []rune) float64 {
	d := make([][]float64, len(a)+1)
	for i := range d {
		d[i] = make([]float64, len(b)+1)
		d[i][0] = float64(i)
	}
	for j := range d[0] {
		d[0][j] = float64(j)
	}
	for i := 1; i <= len(a); i++ {
		for j := 1; j <= len(b); j++ {
			sub := 1.0
			switch {
			case a[i-1] == b[j-1]:
				sub = 0
			case unaccent(a[i-1]) == unaccent(b[j-1]):
				sub = 0.25
			case similar(unaccent(a[i-1]), unaccent(b[j-1])):
				sub = 0.5
			case neighbors(unaccent(a[i-1]), unaccent(b[j-1])):
				sub = 0.75
			}
			del, ins := 1.0, 1.0
			if i > 1 && a[i-1] == a[i-2] {
				del = 0.5 // letra dobrada a mais
			}
			if j > 1 && b[j-1] == b[j-2] {
				ins = 0.5 // letra dobrada que faltou
			}
			c := min(d[i-1][j-1]+sub, d[i-1][j]+del, d[i][j-1]+ins)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				c = min(c, d[i-2][j-2]+0.5)
			}
			d[i][j] = c
		}
	}
	return d[len(a)][len(b)]
}

var unaccented = map[rune]rune{'á': 'a', 'à': 'a', 'â': 'a', 'ã': 'a', 'ä': 'a', 'é': 'e', 'è': 'e',
	'ê': 'e', 'ë': 'e', 'í': 'i', 'ì': 'i', 'î': 'i', 'ï': 'i', 'ó': 'o', 'ò': 'o', 'ô': 'o', 'õ': 'o',
	'ö': 'o', 'ú': 'u', 'ù': 'u', 'û': 'u', 'ü': 'u', 'ç': 'c', 'ñ': 'n'}

// unaccent tira o acento de uma letra minúscula (á → a, ç → c).
func unaccent(r rune) rune {
	if b, ok := unaccented[r]; ok {
		return b
	}
	return r
}

// neighbors diz se as duas letras são teclas vizinhas na mesma fileira do teclado.
func neighbors(a, b rune) bool {
	for _, row := range []string{"qwertyuiop", "asdfghjklç", "zxcvbnm"} { // i18n: não traduz
		if i := strings.IndexRune(row, a); i >= 0 {
			j := strings.IndexRune(row, b)
			return j >= 0 && (i-j == 1 || j-i == 1)
		}
	}
	return false
}

// similar diz se as letras costumam ser trocadas por soarem parecido.
func similar(a, b rune) bool {
	for _, p := range []string{"sz", "sc", "cç", "sç", "ck", "gj", "iy", "uw", "xz"} { // i18n: não traduz
		if strings.ContainsRune(p, a) && strings.ContainsRune(p, b) && a != b {
			return true
		}
	}
	return false
}
