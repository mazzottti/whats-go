package ui

import (
	"reflect"
	"testing"
)

func TestSplitNote(t *testing.T) {
	cases := []struct {
		in   string
		want []textPart
	}{
		{"só texto *negrito*", []textPart{{text: "só texto *negrito*"}}},
		{"", nil},
		{"antes\n```go\nfunc main() {\n\tprintln(\"oi\")\n}\n```\ndepois", []textPart{
			{text: "antes"},
			{code: true, lang: "go", text: "func main() {\n\tprintln(\"oi\")\n}"},
			{text: "depois"},
		}},
		// sem legenda: a primeira linha não é nome de linguagem, ou não há nada depois dela
		{"```x := 1\ny := 2```", []textPart{{code: true, text: "x := 1\ny := 2"}}},
		{"```go```", []textPart{{code: true, text: "go"}}},
		{"```go\n```", []textPart{{code: true, text: "go"}}},
		{"```\n  recuo   e  espaços  \n\n```", []textPart{{code: true, text: "  recuo   e  espaços  \n"}}},
		{"```c++\nint x;\n```", []textPart{{code: true, lang: "c++", text: "int x;"}}},
		// dois blocos e texto entre eles; espaço em branco entre blocos não vira trecho
		{"```a```\n\n```b```", []textPart{{code: true, text: "a"}, {code: true, text: "b"}}},
		{"um ```a``` dois", []textPart{{text: "um "}, {code: true, text: "a"}, {text: " dois"}}},
		// checklist: só linhas "* item" fora de bloco; "*negrito*" continua texto
		{"Levar:\n* água\n* [x] *pão*\nfim", []textPart{{text: "Levar:"}, {check: true, text: "água"},
			{check: true, done: true, text: "*pão*"}, {text: "fim"}}},
		{"*negrito*\n* \n```\n* a\n```", []textPart{{text: "*negrito*\n* "}, {code: true, text: "* a"}}},
		// bloco não fechado fica como texto
		{"abre ```sem fechar", []textPart{{text: "abre ```sem fechar"}}},
	}
	for _, c := range cases {
		if got := splitNote(c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("splitNote(%q)\n  = %#v\nquer %#v", c.in, got, c.want)
		}
	}
}

func TestOpenFence(t *testing.T) {
	for in, want := range map[string]bool{
		"":                     false,
		"texto":                false,
		"```":                  true,
		"```go\nx := 1":        true,
		"```go\nx := 1\n```":   false,
		"```a```\n```b\nc":     true,
		"`inline` e ``duplo``": false,
	} {
		if got := openFence(in); got != want {
			t.Errorf("openFence(%q) = %v, quer %v", in, got, want)
		}
	}
}

func TestNoteSummary(t *testing.T) {
	for in, want := range map[string]string{
		"Conta:\n```python\ntotal = 4200\nprint(total)\n```": "Conta: total = 4200 print(total)",
		"*feito* e _conferido_":                              "feito e conferido",
		"abre ```sem fechar":                                 "abre sem fechar",
		"":                                                   "",
		"Comprar:\n* [x] pão\n* leite":                       "☑ 1/2 · Comprar: pão leite",
	} {
		if got := noteSummary(in); got != want {
			t.Errorf("noteSummary(%q) = %q, quer %q", in, got, want)
		}
	}
}

func TestSetCheck(t *testing.T) {
	in := "Lista\n* a\n```\n* código\n```\n* [x] b\n* [ ] c"
	for _, c := range []struct {
		k    int
		done bool
		want string
	}{
		{0, true, "Lista\n* [x] a\n```\n* código\n```\n* [x] b\n* [ ] c"},
		{1, false, "Lista\n* a\n```\n* código\n```\n* b\n* [ ] c"},
		{2, true, "Lista\n* a\n```\n* código\n```\n* [x] b\n* [x] c"},
		{3, true, in},
	} {
		if got := setCheck(in, c.k, c.done); got != c.want {
			t.Errorf("setCheck(%d, %v) = %q, quer %q", c.k, c.done, got, c.want)
		}
	}
}

func TestCheckLine(t *testing.T) {
	for in, want := range map[string][2]bool{
		"":             {false, false},
		"* ":           {true, true},
		"a\n* ":        {true, true},
		"* a":          {true, false},
		"* a\ntexto":   {false, false},
		"*negrito*":    {false, false},
		"x\n* [x] foi": {true, false},
	} {
		if item, empty := checkLine(in); item != want[0] || empty != want[1] {
			t.Errorf("checkLine(%q) = %v %v, quer %v", in, item, empty, want)
		}
	}
}
