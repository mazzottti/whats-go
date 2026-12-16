// spelldict gera os índices do corretor ortográfico (internal/spell) a partir de
// dicionários do Hunspell (.aff + .dic): expande todas as formas (prefixos, sufixos e o
// cruzamento dos dois) e grava um FST (vellum) por idioma. Roda só na máquina de build;
// veja scripts/build-spell-dicts.sh.
//
// Uso: go run ./scripts/spelldict -src /usr/share/hunspell -out build/spell pt_BR en_US
// O formato do índice é o de spell.WriteIndex.
//
// Cobre o que os dicionários pt_BR e en_US usam: FLAG UTF-8 ou de um caractere, PFX/SFX
// (classe de continuação só NOSUGGEST), FORBIDDENWORD, NOSUGGEST, ONLYINCOMPOUND (fica de fora: só
// serve aos números ordinais do inglês, que o corretor não verifica) e BREAK. Qualquer
// outra coisa que mude a expansão interrompe a geração em vez de gerar um índice errado.
package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"whats-go/internal/spell"
)

func main() {
	src := flag.String("src", "/usr/share/hunspell", "pasta com os .aff/.dic")
	out := flag.String("out", "build/spell", "pasta de saída dos .fst")
	flag.Parse()
	if flag.NArg() == 0 {
		fmt.Fprintln(os.Stderr, "uso: spelldict [-src pasta] [-out pasta] pt_BR en_US ...")
		os.Exit(2)
	}
	if err := os.MkdirAll(*out, 0o755); err != nil {
		fail(err)
	}
	for _, lang := range flag.Args() {
		t0 := time.Now()
		n, err := build(filepath.Join(*src, lang), filepath.Join(*out, lang+".fst"))
		if err != nil {
			fail(fmt.Errorf("%s: %w", lang, err))
		}
		st, _ := os.Stat(filepath.Join(*out, lang+".fst"))
		fmt.Printf("%s: %d formas, %.1f MB, %v\n", lang, n, float64(st.Size())/1e6, time.Since(t0).Round(time.Millisecond))
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "spelldict:", err)
	os.Exit(1)
}

// cond é uma condição de afixo: uma classe de caracteres por posição.
type cond []charClass

type charClass struct {
	neg bool
	set string // "" = qualquer caractere (".")
}

func parseCond(s string) (cond, error) {
	var c cond
	rs := []rune(s)
	for i := 0; i < len(rs); i++ {
		switch rs[i] {
		case '.':
			c = append(c, charClass{})
		case '[':
			j := slices.Index(rs[i:], ']')
			if j < 0 {
				return nil, fmt.Errorf("condição sem ]: %q", s)
			}
			body := rs[i+1 : i+j]
			neg := len(body) > 0 && body[0] == '^'
			if neg {
				body = body[1:]
			}
			c = append(c, charClass{neg, string(body)})
			i += j
		default:
			c = append(c, charClass{false, string(rs[i])})
		}
	}
	return c, nil
}

// match confere a condição contra rs (já recortado no tamanho da condição).
func (c cond) match(rs []rune) bool {
	if len(rs) != len(c) {
		return false
	}
	for i, k := range c {
		if k.set == "" && !k.neg {
			continue
		}
		if strings.ContainsRune(k.set, rs[i]) == k.neg {
			return false
		}
	}
	return true
}

type affix struct {
	strip, add []rune
	cond       cond
	noSug      bool
}

type affixClass struct {
	cross   bool
	entries []affix
}

type affFile struct {
	pfx, sfx                         map[rune]*affixClass
	forbidden, nosuggest, onlyInComp rune
	breaks                           []string
}

func readAff(path string) (*affFile, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	a := &affFile{pfx: map[rune]*affixClass{}, sfx: map[rune]*affixClass{}}
	breaks := -1 // -1 = sem BREAK no arquivo (vale o padrão do Hunspell)
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for ln := 1; sc.Scan(); ln++ {
		fs := strings.Fields(strings.TrimPrefix(sc.Text(), "\ufeff"))
		if len(fs) < 2 || strings.HasPrefix(fs[0], "#") {
			continue
		}
		flagOf := func(s string) rune { r := []rune(s); return r[0] }
		switch fs[0] {
		case "SET":
			if fs[1] != "UTF-8" {
				return nil, fmt.Errorf("codificação %s não suportada", fs[1])
			}
		case "FLAG":
			if fs[1] != "UTF-8" {
				return nil, fmt.Errorf("FLAG %s não suportado", fs[1])
			}
		case "FORBIDDENWORD":
			a.forbidden = flagOf(fs[1])
		case "NOSUGGEST":
			a.nosuggest = flagOf(fs[1])
		case "ONLYINCOMPOUND":
			a.onlyInComp = flagOf(fs[1])
		case "BREAK":
			if breaks < 0 {
				breaks = 0
				if n, err := strconv.Atoi(fs[1]); err == nil && n > 0 {
					continue
				}
			}
			a.breaks = append(a.breaks, fs[1])
		case "NEEDAFFIX", "CIRCUMFIX", "KEEPCASE", "COMPOUNDFLAG", "COMPOUNDBEGIN", "IGNORE", "FULLSTRIP", "COMPLEXPREFIXES":
			return nil, fmt.Errorf("linha %d: %s não suportado", ln, fs[0])
		case "PFX", "SFX":
			m := a.sfx
			if fs[0] == "PFX" {
				m = a.pfx
			}
			fl := flagOf(fs[1])
			cl := m[fl]
			if cl == nil { // cabeçalho: PFX flag Y|N quantidade
				if len(fs) < 4 {
					return nil, fmt.Errorf("linha %d: cabeçalho de afixo incompleto", ln)
				}
				m[fl] = &affixClass{cross: fs[2] == "Y"}
				continue
			}
			if len(fs) < 4 {
				return nil, fmt.Errorf("linha %d: afixo incompleto", ln)
			}
			add, cont, _ := strings.Cut(fs[3], "/")
			e := affix{strip: zero(fs[2]), add: zero(add)}
			for _, c := range cont { // classes de continuação: só NOSUGGEST (siglas de estados no pt_BR)
				if c != a.nosuggest || c == 0 {
					return nil, fmt.Errorf("linha %d: classe de continuação não suportada", ln)
				}
				e.noSug = true
			}
			cs := "."
			if len(fs) > 4 {
				cs = fs[4]
			}
			if e.cond, err = parseCond(cs); err != nil {
				return nil, fmt.Errorf("linha %d: %w", ln, err)
			}
			cl.entries = append(cl.entries, e)
		}
	}
	if breaks < 0 {
		a.breaks = []string{"-", "^-", "-$"}
	}
	return a, sc.Err()
}

func zero(s string) []rune {
	if s == "0" {
		return nil
	}
	return []rune(s)
}

// applySfx devolve a forma com o sufixo, ou nil se a condição não casa.
func applySfx(w []rune, e affix) []rune {
	n := len(e.cond)
	if len(w) < len(e.strip) || len(w) < n || len(w) == len(e.strip) && len(e.add) == 0 {
		return nil
	}
	if !slices.Equal(w[len(w)-len(e.strip):], e.strip) || !e.cond.match(w[len(w)-n:]) {
		return nil
	}
	return append(slices.Clone(w[:len(w)-len(e.strip)]), e.add...)
}

func applyPfx(w []rune, e affix) []rune {
	n := len(e.cond)
	if len(w) < len(e.strip) || len(w) < n || len(w) == len(e.strip) && len(e.add) == 0 {
		return nil
	}
	if !slices.Equal(w[:len(e.strip)], e.strip) || !e.cond.match(w[:n]) {
		return nil
	}
	return append(slices.Clone(e.add), w[len(e.strip):]...)
}

type form struct {
	w     string
	noSug bool // aceita, mas não aparece nas sugestões
}

// build expande o dicionário base (.aff/.dic) e grava o FST em out.
func build(base, out string) (int, error) {
	a, err := readAff(base + ".aff")
	if err != nil {
		return 0, err
	}
	f, err := os.Open(base + ".dic")
	if err != nil {
		return 0, err
	}
	defer f.Close()
	var forms []form
	forbidden := map[string]bool{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	sc.Scan() // primeira linha: quantidade de entradas
	for sc.Scan() {
		line, _, _ := strings.Cut(strings.TrimSpace(sc.Text()), "\t")
		line, _, _ = strings.Cut(line, " ")
		word, flags, _ := strings.Cut(line, "/")
		if word == "" {
			continue
		}
		fl := []rune(flags)
		if a.forbidden != 0 && slices.Contains(fl, a.forbidden) {
			forbidden[word] = true
			continue
		}
		if a.onlyInComp != 0 && slices.Contains(fl, a.onlyInComp) {
			continue
		}
		rootNoSug := a.nosuggest != 0 && slices.Contains(fl, a.nosuggest)
		w := []rune(word)
		add := func(r []rune, noSug bool) { forms = append(forms, form{string(r), rootNoSug || noSug}) }
		add(w, false)
		type applied struct {
			w     []rune
			cross bool
		}
		var sfxd []applied
		for _, c := range fl {
			if cl := a.sfx[c]; cl != nil {
				for _, e := range cl.entries {
					if r := applySfx(w, e); r != nil {
						add(r, e.noSug)
						sfxd = append(sfxd, applied{r, cl.cross && !e.noSug})
					}
				}
			}
		}
		for _, c := range fl {
			cl := a.pfx[c]
			if cl == nil {
				continue
			}
			for _, e := range cl.entries {
				r := applyPfx(w, e)
				if r == nil {
					continue
				}
				add(r, e.noSug)
				if !cl.cross || e.noSug {
					continue
				}
				for _, s := range sfxd { // prefixo + sufixo: a condição do prefixo vale para a raiz
					if s.cross && len(s.w) >= len(e.strip) {
						add(append(slices.Clone(e.add), s.w[len(e.strip):]...), false)
					}
				}
			}
		}
	}
	if err := sc.Err(); err != nil {
		return 0, err
	}
	slices.SortFunc(forms, func(x, y form) int {
		if c := strings.Compare(x.w, y.w); c != 0 {
			return c
		}
		if x.noSug == y.noSug {
			return 0
		}
		if y.noSug { // a forma sugerível vence a repetida "sem sugestão"
			return -1
		}
		return 1
	})
	forms = slices.CompactFunc(forms, func(x, y form) bool { return x.w == y.w })
	words := make([]string, 0, len(forms))
	noSug := make([]bool, 0, len(forms))
	for _, fm := range forms {
		if !forbidden[fm.w] {
			words = append(words, fm.w)
			noSug = append(noSug, fm.noSug)
		}
	}
	return len(words), spell.WriteIndex(out, words, noSug, a.breaks)
}
