package ui

import (
	"fmt"
	"html"
	"regexp"
	"strings"
	"unicode"
)

func escape(s string) string { return html.EscapeString(s) }

var (
	reURL     = regexp.MustCompile(`(?i)\b(?:https?://|www\.)[^\s<>"]+[^\s<>".,;:!?)\]'"]`)
	reMention = regexp.MustCompile(`@(\d{6,15})\b`)
	reMono    = regexp.MustCompile("```([\\s\\S]+?)```")
)

// estilo do WhatsApp: marcador, tag Pango.
type wstyle struct {
	re  *regexp.Regexp
	tag string
}

var wstyles = []wstyle{
	{regexp.MustCompile(`(^|[\s(>])\*([^\s*](?:[^*\n]*[^\s*])?)\*($|[\s).,!?:;<])`), "b"},
	{regexp.MustCompile(`(^|[\s(>])_([^\s_](?:[^_\n]*[^\s_])?)_($|[\s).,!?:;<])`), "i"},
	{regexp.MustCompile(`(^|[\s(>])~([^\s~](?:[^~\n]*[^\s~])?)~($|[\s).,!?:;<])`), "s"},
	{regexp.MustCompile("(^|[\\s(>])`([^`\\n]+)`($|[\\s).,!?:;<])"), "tt"},
}

// applyStyles aplica os estilos recursivamente, sempre aninhando direito
// (o texto já vem escapado).
func applyStyles(s string, styles []wstyle) string {
	if s == "" || len(styles) == 0 {
		return s
	}
	st := styles[0]
	loc := st.re.FindStringSubmatchIndex(s)
	if loc == nil {
		return applyStyles(s, styles[1:])
	}
	pre := s[:loc[3]]         // até o fim do grupo 1
	inner := s[loc[4]:loc[5]] // grupo 2
	post := s[loc[6]:]        // a partir do grupo 3
	return applyStyles(pre, styles[1:]) +
		"<" + st.tag + ">" + applyStyles(inner, styles[1:]) + "</" + st.tag + ">" +
		applyStyles(post, styles)
}

// plainStyles tira os marcadores de estilo do WhatsApp (*negrito*, _itálico_, ~riscado~,
// `mono`) e deixa só o texto: para onde não há marcação (notificações do sistema, prévia
// na lista de conversas).
func plainStyles(s string) string {
	s = strings.ReplaceAll(s, "```", "")
	for _, st := range wstyles {
		for st.re.MatchString(s) {
			s = st.re.ReplaceAllString(s, "${1}${2}${3}")
		}
	}
	return s
}

// formatMarkup converte texto do WhatsApp em marcação Pango: estilos, links e menções.
// names resolve JIDs mencionados (número → nome).
func formatMarkup(text string, names func(num string) string, mentionColor string) string {
	var out strings.Builder
	// blocos ``` mono ``` primeiro (sem formatação interna)
	last := 0
	for _, m := range reMono.FindAllStringSubmatchIndex(text, -1) {
		out.WriteString(formatInline(text[last:m[0]], names, mentionColor))
		out.WriteString("<tt>" + escape(text[m[2]:m[3]]) + "</tt>")
		last = m[1]
	}
	out.WriteString(formatInline(text[last:], names, mentionColor))
	return out.String()
}

func formatInline(s string, names func(string) string, mentionColor string) string {
	if s == "" {
		return ""
	}
	type tok struct {
		a, b int
		kind byte // 'u' url, 'm' menção
	}
	var toks []tok
	for _, m := range reURL.FindAllStringIndex(s, -1) {
		toks = append(toks, tok{m[0], m[1], 'u'})
	}
	for _, m := range reMention.FindAllStringIndex(s, -1) {
		overlap := false
		for _, t := range toks {
			if m[0] < t.b && m[1] > t.a {
				overlap = true
			}
		}
		if !overlap {
			toks = append(toks, tok{m[0], m[1], 'm'})
		}
	}
	// ordena por posição
	for i := 1; i < len(toks); i++ {
		for j := i; j > 0 && toks[j].a < toks[j-1].a; j-- {
			toks[j], toks[j-1] = toks[j-1], toks[j]
		}
	}
	var out strings.Builder
	pos := 0
	plain := func(t string) { out.WriteString(applyStyles(escape(t), wstyles)) }
	for _, t := range toks {
		plain(s[pos:t.a])
		frag := s[t.a:t.b]
		switch t.kind {
		case 'u':
			href := frag
			if !strings.Contains(strings.ToLower(href), "://") {
				href = "https://" + href
			}
			out.WriteString(`<a href="` + escape(href) + `">` + escape(frag) + `</a>`)
		case 'm':
			name := frag
			if names != nil {
				if n := names(frag[1:]); n != "" {
					name = "@" + n
				}
			}
			out.WriteString(`<span foreground="` + mentionColor + `" weight="600">` + escape(name) + `</span>`)
		}
		pos = t.b
	}
	plain(s[pos:])
	return out.String()
}

// emojiOnly diz se o texto é só de 1 a 3 emojis (exibidos grandes, como no WhatsApp).
func emojiOnly(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return false
	}
	count := 0
	prevJoin := true
	for _, r := range s {
		switch {
		case r == 0x200d: // ZWJ
			prevJoin = true
			continue
		case r == 0xfe0f || (r >= 0x1f3fb && r <= 0x1f3ff) || (r >= 0xe0020 && r <= 0xe007f):
			continue // seletores e tons de pele
		case unicode.IsSpace(r):
			continue
		case r >= 0x1f000 || (r >= 0x2600 && r <= 0x27bf) || (r >= 0x2190 && r <= 0x21ff) || r == 0x2764 || r == 0x2b50 || (r >= 0x1f1e6 && r <= 0x1f1ff):
			if !prevJoin {
				count++
			} else if count == 0 {
				count = 1
			}
			prevJoin = false
		default:
			return false
		}
	}
	return count >= 1 && count <= 3
}

// textPart é um trecho de uma anotação: texto comum (com estilos do WhatsApp), bloco ``` de
// código ou item de checklist (uma linha "* item"; "* [x] item" quando feito).
type textPart struct {
	code bool
	text string
	lang string // legenda do bloco ("go", "python"…); "" se não houver

	check, done bool
}

// reLang é uma primeira linha de bloco que é só o nome de uma linguagem (```go).
var reLang = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_+#.-]{0,19}$`)

// reCheck é uma linha de checklist: marca de feito (opcional) e o texto do item.
var reCheck = regexp.MustCompile(`^\* (?:\[([xX ]?)\] )?(\S.*)$`)

// splitNote separa a anotação em trechos comuns, itens de checklist e blocos ```. Tira as quebras de linha que
// encostam nos marcadores (```\ncódigo\n```) e, se a primeira linha do bloco for só um nome
// de linguagem seguido de código, passa-a para lang. Trechos comuns vazios não entram.
func splitNote(s string) []textPart {
	var out []textPart
	text := func(t string) {
		if t = strings.Trim(t, "\n"); strings.TrimSpace(t) != "" {
			out = append(out, textPart{text: t})
		}
	}
	plain := func(t string) {
		lines := strings.Split(t, "\n")
		from := 0
		for i, l := range lines {
			if m := reCheck.FindStringSubmatch(l); m != nil {
				text(strings.Join(lines[from:i], "\n"))
				out = append(out, textPart{check: true, done: strings.EqualFold(m[1], "x"), text: m[2]})
				from = i + 1
			}
		}
		text(strings.Join(lines[from:], "\n"))
	}
	last := 0
	for _, m := range reMono.FindAllStringSubmatchIndex(s, -1) {
		plain(s[last:m[0]])
		code, lang := s[m[2]:m[3]], ""
		if i := strings.IndexByte(code, '\n'); i > 0 && reLang.MatchString(strings.TrimSpace(code[:i])) &&
			strings.TrimSpace(code[i+1:]) != "" {
			lang, code = strings.TrimSpace(code[:i]), code[i+1:]
		}
		code = strings.TrimSuffix(strings.TrimPrefix(code, "\n"), "\n")
		out = append(out, textPart{code: true, text: code, lang: lang})
		last = m[1]
	}
	plain(s[last:])
	return out
}

// setCheck marca ou desmarca o k-ésimo item de checklist (de 0, na ordem de splitNote) e
// devolve o texto novo; o resto fica igual.
func setCheck(s string, k int, done bool) string {
	var b strings.Builder
	plain := func(t string) {
		lines := strings.Split(t, "\n")
		for i, l := range lines {
			m := reCheck.FindStringSubmatch(l)
			if m == nil {
				continue
			}
			if k == 0 {
				lines[i] = checkMark + m[2]
				if done {
					lines[i] = checkMark + "[x] " + m[2]
				}
			}
			k--
		}
		b.WriteString(strings.Join(lines, "\n"))
	}
	last := 0
	for _, m := range reMono.FindAllStringIndex(s, -1) {
		plain(s[last:m[0]])
		b.WriteString(s[m[0]:m[1]])
		last = m[1]
	}
	plain(s[last:])
	return b.String()
}

// checkMark começa uma linha de checklist.
const checkMark = "* "

// checkLine olha a linha em que termina before (o texto até o cursor): item diz se ela é de
// checklist e empty, se ainda não tem texto (ali o Enter encerra a lista).
func checkLine(before string) (item, empty bool) {
	l := before[strings.LastIndexByte(before, '\n')+1:]
	return strings.HasPrefix(l, checkMark), strings.TrimSpace(l) == "*"
}

// openFence diz se há um bloco ``` aberto e ainda não fechado no texto (o que vem antes do
// cursor): ali o Enter quebra a linha em vez de gravar.
func openFence(before string) bool { return strings.Count(before, "```")%2 == 1 }

// noteSummary é a anotação numa linha só, sem marcadores nem legenda de linguagem (lista
// de tarefas); com checklist, começa pelo andamento ("☑ 1/3 · ").
func noteSummary(s string) string {
	parts := splitNote(s)
	if len(parts) == 0 {
		return oneLine(plainStyles(s))
	}
	txt := make([]string, 0, len(parts))
	items, done := 0, 0
	for _, p := range parts {
		if p.check {
			items++
			if p.done {
				done++
			}
		}
		if p.code {
			txt = append(txt, p.text)
		} else {
			txt = append(txt, plainStyles(p.text))
		}
	}
	sum := oneLine(strings.Join(txt, " "))
	if items > 0 {
		sum = fmt.Sprintf("☑ %d/%d · %s", done, items, sum)
	}
	return sum
}
