package spell

import (
	"bufio"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/blevesearch/vellum"
)

// Formato do índice (scripts/spelldict): chave = forma da palavra em UTF-8, valor 0 ou
// valNoSuggest; as chaves que começam com breakPrefix guardam os padrões BREAK do
// Hunspell (onde uma palavra com hífen pode ser dividida e verificada por partes).
const (
	indexExt     = ".fst"
	valNoSuggest = 1
	breakPrefix  = "\x01"
	maxCands     = 3000 // teto de candidatos por busca de sugestões
)

// país preferido de cada idioma quando o do sistema não serve
var defaultRegion = map[string]string{"pt": "pt_BR", "en": "en_US"}

type fstDict struct {
	f      *vellum.FST
	breaks []string
}

func openFST(path string) (*fstDict, error) {
	f, err := vellum.Open(path)
	if err != nil {
		return nil, err
	}
	d := &fstDict{f: f}
	it, err := f.Iterator([]byte(breakPrefix), []byte{breakPrefix[0] + 1})
	for err == nil {
		k, _ := it.Current()
		d.breaks = append(d.breaks, string(k[1:]))
		err = it.Next()
	}
	return d, nil
}

// WriteIndex grava o índice de um idioma em path (usado por scripts/spelldict). words vem
// em ordem crescente de bytes, sem repetição; noSuggest[i] marca as palavras aceitas que
// não devem ser sugeridas; breaks são os padrões BREAK do .aff.
func WriteIndex(path string, words []string, noSuggest []bool, breaks []string) error {
	tmp := path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	w := bufio.NewWriterSize(f, 1<<20)
	b, err := vellum.New(w, nil)
	if err != nil {
		f.Close()
		return err
	}
	bs := slices.Clone(breaks)
	slices.Sort(bs)
	for _, k := range slices.Compact(bs) { // breakPrefix vem antes de qualquer letra
		if err == nil {
			err = b.Insert([]byte(breakPrefix+k), 0)
		}
	}
	for i, k := range words {
		var v uint64
		if noSuggest[i] {
			v = valNoSuggest
		}
		if err == nil {
			err = b.Insert([]byte(k), v)
		}
	}
	for _, step := range []func() error{b.Close, w.Flush, f.Close} {
		if e := step(); err == nil {
			err = e
		}
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (d *fstDict) has(w string) bool {
	ok, _ := d.f.Contains([]byte(w))
	return ok
}

// check segue o Hunspell: aceita a forma exata; "Casa" e "CASA" valem se "casa" existe;
// e palavras com hífen podem ser divididas nos padrões BREAK do idioma.
func (d *fstDict) check(w string) bool { return d.checkDepth(w, 0) }

func (d *fstDict) checkDepth(w string, depth int) bool {
	if w == "" || d.has(w) {
		return w != ""
	}
	low := strings.ToLower(w)
	if low != w {
		r, n := utf8.DecodeRuneInString(w)
		title := string(r) + strings.ToLower(w[n:])
		if unicode.IsUpper(r) && (title == w || strings.ToUpper(w) == w) && (d.has(low) || d.has(title)) {
			return true
		}
	}
	if depth > 3 {
		return false
	}
	for _, b := range d.breaks {
		switch {
		case strings.HasPrefix(b, "^"):
			if rest, ok := strings.CutPrefix(w, b[1:]); ok && d.checkDepth(rest, depth+1) {
				return true
			}
		case strings.HasSuffix(b, "$"):
			if rest, ok := strings.CutSuffix(w, b[:len(b)-1]); ok && d.checkDepth(rest, depth+1) {
				return true
			}
		default:
			for i := strings.Index(w, b); i > 0 && i+len(b) < len(w); {
				if d.checkDepth(w[:i], depth+1) && d.checkDepth(w[i+len(b):], depth+1) {
					return true
				}
				j := strings.Index(w[i+1:], b)
				if j < 0 {
					break
				}
				i += 1 + j
			}
		}
	}
	return false
}

func (d *fstDict) suggest(a vellum.Automaton) []string {
	var out []string
	it, err := d.f.Search(a, nil, nil)
	for err == nil && len(out) < maxCands {
		k, v := it.Current()
		if v != valNoSuggest && k[0] != breakPrefix[0] {
			out = append(out, string(k))
		}
		err = it.Next()
	}
	return out
}

func (d *fstDict) close() { d.f.Close() }

// sysLang devolve o idioma do sistema ("pt_BR"), ou "" se não houver (C/POSIX).
func sysLang() string {
	for _, k := range []string{"LANGUAGE", "LC_ALL", "LC_MESSAGES", "LANG"} {
		v, _, _ := strings.Cut(os.Getenv(k), ":")
		v, _, _ = strings.Cut(v, ".")
		v, _, _ = strings.Cut(v, "@")
		if v != "" && v != "C" && v != "POSIX" {
			return v
		}
	}
	return ""
}

// findIndex devolve o índice de lang ("pt", "pt_BR" ou "" para o idioma do sistema),
// preferindo o país do sistema e depois o padrão do idioma; "" se não houver.
func findIndex(dirs []string, lang string) string {
	sys := sysLang()
	if lang == "" {
		lang = sys
	}
	lb, _, _ := strings.Cut(lang, "_")
	if lb == "" {
		return ""
	}
	var names []string
	if lang != lb {
		names = append(names, lang)
	}
	if sb, _, _ := strings.Cut(sys, "_"); sb == lb {
		names = append(names, sys)
	}
	names = append(names, defaultRegion[lb], lb)
	for _, n := range names {
		for _, d := range dirs {
			if p := filepath.Join(d, n+indexExt); n != "" && fileExists(p) {
				return p
			}
		}
	}
	for _, d := range dirs { // qualquer país do mesmo idioma
		if m, _ := filepath.Glob(filepath.Join(d, lb+"_*"+indexExt)); len(m) > 0 {
			return m[0]
		}
	}
	return ""
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}
