// Package i18n traduz os textos da interface. O texto em português do código é a chave; o
// inglês fica nas tabelas en_*.go. Texto sem tradução aparece em português.
package i18n

import (
	"os"
	"strings"
)

// Idiomas da interface.
const (
	PT = "pt"
	EN = "en"
)

var (
	lang   = PT
	table  map[string]string          // nil em português
	tables []func() map[string]string // registradas pelos en_*.go; montadas só em inglês
	system string                     // idioma do sistema antes de Set trocar LANGUAGE
	forced bool
)

func init() { use(SystemLang()) }

func register(t func() map[string]string) { tables = append(tables, t) }

// T devolve s no idioma da interface. Não use em variável de pacote: o idioma ainda não
// foi escolhido quando ela é criada.
func T(s string) string {
	if t, ok := table[s]; ok {
		return t
	}
	return s
}

// N é T com singular e plural ("1 conversa", "2 conversas").
func N(n int, one, many string) string {
	if n == 1 {
		return T(one)
	}
	return T(many)
}

// English diz se a interface está em inglês (datas e números).
func English() bool { return lang == EN }

// Lang é o idioma em uso.
func Lang() string { return lang }

// Set escolhe o idioma: PT, EN ou "" (o do sistema). Vale também para os textos do próprio
// GTK, que seguem LANGUAGE. Chame antes de criar a interface.
func Set(l string) {
	if l != PT && l != EN {
		use(SystemLang())
		return
	}
	if l != SystemLang() {
		system, forced = Locale(), true
		os.Setenv("LANGUAGE", map[string]string{PT: "pt_BR", EN: "en"}[l])
	}
	use(l)
}

func use(l string) {
	lang, table = l, nil
	if l != EN {
		return
	}
	table = map[string]string{}
	for _, t := range tables {
		for k, v := range t() {
			table[k] = v
		}
	}
}

// SystemLang é o idioma da interface que corresponde ao sistema: português, ou inglês para
// qualquer outro. Sem idioma definido (C/POSIX), português.
func SystemLang() string {
	if l := Locale(); l != "" && !strings.HasPrefix(l, "pt") {
		return EN
	}
	return PT
}

// Locale devolve o idioma do sistema ("pt_BR"), ou "" se não houver (C/POSIX).
func Locale() string {
	if forced {
		return system
	}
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
