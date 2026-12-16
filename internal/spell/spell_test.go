package spell

import (
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func words(text string) []string {
	var out []string
	Words(text, false, func(w string, _, _ int) { out = append(out, w) })
	return out
}

func TestWordsSkips(t *testing.T) {
	cases := map[string][]string{
		"Oi, tudo bme?": {"Oi", "tudo", "bme"},
		"Veja https://exemplo.com e www.x.org já": {"Veja", "já"},
		"fale com @Pai ou ana@mail.com hoje":      {"fale", "com", "ou", "hoje"},
		"são 15h30 de 2026, sala B2":              {"são", "de", "sala"},
		"use `go buld` e ```\nfoo barr\n``` fim":  {"use", "fim"},
		"o ONU e a NASA, mas não ABSURDAMENTE":    {"mas", "não", "ABSURDAMENTE"},
		"guarda-chuva don't d’água 😀ola":          {"guarda-chuva", "don't", "d’água", "ola"},
		"acabou-se -- fim- 'aspas'":               {"acabou-se", "fim", "aspas"},
		"veja exemplo.com.br, e.g. isso":          {"veja", "isso"},
	}
	for in, want := range cases {
		if got := words(in); !reflect.DeepEqual(got, want) {
			t.Errorf("Words(%q) = %q, quer %q", in, got, want)
		}
	}
}

func TestWordsOffsets(t *testing.T) {
	var got [][2]int
	Words("ação é bom", false, func(_ string, s, e int) { got = append(got, [2]int{s, e}) })
	if want := [][2]int{{0, 4}, {7, 10}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("offsets %v, quer %v", got, want)
	}
}

func TestWordsCodeBlockState(t *testing.T) {
	if !Words("antes ```\ncódigo", false, func(string, int, int) {}) {
		t.Fatal("deveria terminar dentro do bloco")
	}
	if got := wordsIn("dentro ``` fora", true); !reflect.DeepEqual(got, []string{"fora"}) {
		t.Fatalf("começando no bloco: %q", got)
	}
}

func wordsIn(text string, code bool) []string {
	var out []string
	Words(text, code, func(w string, _, _ int) { out = append(out, w) })
	return out
}

// writeIndex grava um índice pequeno em dir/name.fst ("!" no fim da palavra: não sugerir).
func writeIndex(t *testing.T, dir, name string, words []string, breaks ...string) {
	t.Helper()
	ns := map[string]bool{}
	for i, w := range words {
		w, no := strings.CutSuffix(w, "!")
		words[i], ns[w] = w, no
	}
	slices.Sort(words)
	noSug := make([]bool, len(words))
	for i, w := range words {
		noSug[i] = ns[w]
	}
	if err := WriteIndex(filepath.Join(dir, name+indexExt), words, noSug, breaks); err != nil {
		t.Fatal(err)
	}
}

func setLang(t *testing.T, lang string) {
	t.Setenv("LANGUAGE", "")
	t.Setenv("LC_ALL", "")
	t.Setenv("LC_MESSAGES", "")
	t.Setenv("LANG", lang)
}

func testDirs(t *testing.T) []string {
	dir := t.TempDir()
	writeIndex(t, dir, "pt_BR", []string{"tudo", "bem", "atrasado", "chegar", "reunião", "amanhã",
		"Brasil", "guarda-chuva", "fazê-lo", "ex", "presidente", "palavrão!"}, "^ex-")
	writeIndex(t, dir, "en_US", []string{"the", "meeting", "is", "tomorrow", "don't", "I'm", "well", "known"},
		"-", "^-", "-$")
	return []string{filepath.Join(dir, "nada"), dir}
}

func expect(t *testing.T, s *Speller, cases map[string]bool) {
	t.Helper()
	for w, want := range cases {
		if s.Check(w) != want {
			t.Errorf("Check(%q) = %v, quer %v", w, !want, want)
		}
	}
}

func TestLanguages(t *testing.T) {
	dirs := testDirs(t)
	setLang(t, "pt_BR.UTF-8")
	pt, err := Open("auto", dirs, "")
	if err != nil {
		t.Fatal(err)
	}
	defer pt.Close()
	expect(t, pt, map[string]bool{"tudo": true, "Tudo": true, "TUDO": true, "bme": false, "meeting": false,
		"Brasil": true, "BRASIL": true, "brasil": false, "guarda-chuva": true, "fazê-lo": true,
		"ex-presidente": true, "bem-tudo": false, "tUdo": false})
	en, err := Open("en", dirs, "")
	if err != nil {
		t.Fatal(err)
	}
	defer en.Close()
	expect(t, en, map[string]bool{"meeting": true, "don't": true, "don’t": true, "I'm": true,
		"well-known": true, "tudo": false, "tomorow": false})
	both, err := Open("pt+en", dirs, "")
	if err != nil {
		t.Fatal(err)
	}
	defer both.Close()
	expect(t, both, map[string]bool{"tudo": true, "meeting": true, "tomorow": false, "atrazado": false})
}

func TestSuggest(t *testing.T) {
	both, err := Open("pt+en", testDirs(t), "")
	if err != nil {
		t.Fatal(err)
	}
	defer both.Close()
	for w, want := range map[string]string{"tomorow": "tomorrow", "atrazado": "atrasado", "bme": "bem",
		"Tudoo": "Tudo", "REUNIAO": "REUNIÃO", "amanha": "amanhã"} {
		if got := both.Suggest(w, 5); len(got) == 0 || got[0] != want {
			t.Errorf("Suggest(%q) = %q, quer %q primeiro", w, got, want)
		}
	}
	for _, s := range both.Suggest("palavrao", 5) {
		if s == "palavrão" {
			t.Error("palavra marcada \"sem sugestão\" foi sugerida")
		}
	}
}

func TestPersonalDictionary(t *testing.T) {
	dirs := testDirs(t)
	path := filepath.Join(t.TempDir(), "sub", "pessoal.txt")
	s, err := Open("pt", dirs, path)
	if err != nil {
		t.Fatal(err)
	}
	if s.Check("Mazzotti") {
		t.Fatal("palavra fora do dicionário aceita")
	}
	if err := s.Add("Mazzotti"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = Open("en", dirs, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	expect(t, s, map[string]bool{"Mazzotti": true, "MAZZOTTI": true, "Mazoti": false})
}

func TestUnavailable(t *testing.T) {
	setLang(t, "pt_BR.UTF-8")
	empty := []string{t.TempDir()}
	for _, set := range []string{"auto", "pt", "pt+en", "off"} {
		if s, err := Open(set, empty, ""); s != nil || err != ErrUnavailable {
			t.Errorf("%s sem índice: %v %v", set, s, err)
		}
	}
	if Unavailable(empty) == "" || Unavailable(testDirs(t)) != "" {
		t.Error("Unavailable não reflete a presença dos índices")
	}
	dirs := testDirs(t)
	setLang(t, "de_DE.UTF-8") // automático num idioma sem índice: desliga
	if s, err := Open("auto", dirs, ""); s != nil || err != ErrUnavailable {
		t.Errorf("automático em alemão: %v %v", s, err)
	}
	setLang(t, "pt_PT.UTF-8") // outro país do mesmo idioma serve
	if s, err := Open("auto", dirs, ""); err != nil {
		t.Errorf("automático em pt_PT: %v", err)
	} else {
		s.Close()
	}
}
