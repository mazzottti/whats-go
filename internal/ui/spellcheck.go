package ui

// #cgo pkg-config: gtk4
// #include <gtk/gtk.h>
// #include <stdint.h>
//
// // O gotk4 não converte enum nem GdkRGBA em propriedade; a etiqueta nasce aqui.
// static void wm_spell_tag(uintptr_t buf) {
//   GdkRGBA red = {0.90, 0.22, 0.21, 1};
//   gtk_text_buffer_create_tag(GTK_TEXT_BUFFER((void *)buf), "wg-spell",
//                              "underline", PANGO_UNDERLINE_ERROR, "underline-rgba", &red, NULL);
// }
import "C"

import (
	"strings"
	"unicode"
	"unicode/utf8"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
	"whats-go/internal/spell"
)

const (
	spellDelay = 250  // ms sem digitar antes de verificar
	spellChunk = 4000 // caracteres por volta do laço principal (texto colado grande)
)

// speller sublinha as palavras erradas do compositor. Nunca troca texto sozinho: só quando
// o usuário escolhe uma sugestão no menu do botão direito. A etiqueta vive só no buffer:
// text() lê o texto puro, então nada disso vai para o envio nem para o rascunho.
type speller struct {
	c        *composer
	tag      *gtk.TextTag
	from, to *gtk.TextMark // trecho alterado ainda não verificado (as marcas acompanham a edição)
	dirty    bool
	timer    coreglib.SourceHandle
	sp       *spell.Speller // aberto no primeiro uso; fechado ao desligar a opção
	lang     string         // opção com que sp foi aberto
	failed   string         // opção sem dicionário: não tenta de novo até mudar
	held     [2]int         // palavra sob o cursor, deixada sem marca até o cursor sair dela
}

func newSpeller(c *composer) *speller {
	s := &speller{c: c, held: [2]int{-1, -1}}
	buf := c.buf
	C.wm_spell_tag(C.uintptr_t(objPtr(buf)))
	s.tag = buf.TagTable().Lookup("wg-spell")
	start, _ := buf.Bounds()
	s.from = buf.CreateMark("", start, true)
	s.to = buf.CreateMark("", start, false)
	// antes da edição: a marca "to" (gravidade à direita) passa para depois do texto inserido
	buf.ConnectInsertText(func(at *gtk.TextIter, _ string, _ int) { s.touch(at, at, spellDelay) })
	buf.ConnectDeleteRange(func(a, b *gtk.TextIter) { s.touch(a, b, spellDelay) })
	buf.NotifyProperty("cursor-position", s.cursorMoved)
	g := gtk.NewGestureClick()
	g.SetButton(3)
	g.SetPropagationPhase(gtk.PhaseCapture)
	g.ConnectPressed(func(_ int, x, y float64) {
		if s.menu(x, y) {
			g.SetState(gtk.EventSequenceClaimed)
		}
	})
	c.tv.AddController(g)
	return s
}

func (s *speller) setting() string { return s.c.a.setting(model.SetSpellLang, "auto") }

// touch junta [a, b] ao trecho pendente e agenda a verificação.
func (s *speller) touch(a, b *gtk.TextIter, delay uint) {
	if s.sp == nil && s.setting() == "off" {
		return
	}
	buf := s.c.buf
	if !s.dirty || a.Compare(buf.IterAtMark(s.from)) < 0 {
		buf.MoveMark(s.from, a)
	}
	if !s.dirty || b.Compare(buf.IterAtMark(s.to)) > 0 {
		buf.MoveMark(s.to, b)
	}
	s.dirty = true
	if s.timer != 0 {
		coreglib.SourceRemove(s.timer)
	}
	s.timer = coreglib.TimeoutAdd(delay, func() {
		s.timer = 0
		s.run()
	})
}

// touchAll agenda a verificação do texto inteiro.
func (s *speller) touchAll(delay uint) {
	a, b := s.c.buf.Bounds()
	s.touch(a, b, delay)
}

// cursorMoved: a palavra deixada sem marca por estar sob o cursor é verificada quando ele sai.
func (s *speller) cursorMoved() {
	if s.held[0] < 0 {
		return
	}
	cur := s.c.buf.IterAtMark(s.c.buf.GetInsert()).Offset()
	if cur < s.held[0] || cur > s.held[1] {
		buf := s.c.buf
		n := buf.CharCount()
		a, b := buf.IterAtOffset(min(s.held[0], n)), buf.IterAtOffset(min(s.held[1], n))
		s.held = [2]int{-1, -1}
		s.touch(a, b, spellDelay)
	}
}

// ready abre o dicionário da opção atual, se preciso. false = corretor desligado.
func (s *speller) ready() bool {
	want := s.setting()
	if s.sp != nil && s.lang == want {
		return true
	}
	s.release()
	if want == "off" || want == s.failed {
		return false
	}
	sp, err := spell.Open(want, s.c.a.o.SpellDirs, s.c.a.o.SpellPersonal)
	if err != nil {
		s.failed = want // sem dicionário para o idioma: desliga em silêncio
		return false
	}
	s.sp, s.lang = sp, want
	return true
}

// release fecha o dicionário e tira todas as marcas.
func (s *speller) release() {
	if s.sp != nil {
		s.sp.Close()
		s.sp, s.lang = nil, ""
	}
	a, b := s.c.buf.Bounds()
	s.c.buf.RemoveTag(s.tag, a, b)
	s.held = [2]int{-1, -1}
}

// apply vale a opção de Configurações na hora: desliga, ou troca o idioma e reverifica.
func (s *speller) apply() {
	s.failed = ""
	if s.setting() == "off" {
		if s.timer != 0 {
			coreglib.SourceRemove(s.timer)
			s.timer = 0
		}
		s.dirty = false
		s.release()
		return
	}
	if s.sp != nil && s.lang != s.setting() {
		s.release() // libera já; o novo abre no próximo uso
	}
	if s.c.buf.CharCount() > 0 {
		s.touchAll(0)
	}
}

// run verifica o trecho pendente, uma fatia por volta do laço principal.
func (s *speller) run() {
	buf := s.c.buf
	if !s.dirty || buf.CharCount() == 0 || !s.ready() {
		s.dirty = false
		return
	}
	start := buf.IterAtMark(s.from)
	start.SetLineOffset(0)
	end := buf.IterAtMark(s.to)
	if !end.EndsLine() {
		end.ForwardToLineEnd()
	}
	more := false
	if end.Offset()-start.Offset() > spellChunk {
		end = buf.IterAtOffset(start.Offset() + spellChunk)
		for !end.IsEnd() && !unicode.IsSpace(rune(end.Char())) { // não corta palavra
			end.ForwardChar()
		}
		more = end.Compare(buf.IterAtMark(s.to)) < 0
	}
	s.check(start, end)
	if more {
		buf.MoveMark(s.from, end)
		s.timer = coreglib.IdleAdd(func() {
			s.timer = 0
			s.run()
		})
		return
	}
	s.dirty = false
}

// check refaz as marcas de [start, end).
func (s *speller) check(start, end *gtk.TextIter) {
	buf := s.c.buf
	buf.RemoveTag(s.tag, start, end)
	base, last := start.Offset(), end.Offset()
	if s.held[0] >= base && s.held[1] <= last {
		s.held = [2]int{-1, -1}
	}
	code := false // começa dentro de um bloco ``` aberto antes?
	if base > 0 {
		b, _ := buf.Bounds()
		code = strings.Count(buf.Slice(b, start, true), "```")%2 == 1
	}
	text := buf.Slice(start, end, true)
	cur := buf.IterAtMark(buf.GetInsert()).Offset()
	typing := s.c.tv.IsFocus() // cursor no campo (mesmo com a janela fora de foco)
	skip := s.c.mentionSpans(text)
	spell.Words(text, code, func(w string, a, b int) {
		for _, m := range skip {
			if a >= m[0] && b <= m[1] {
				return
			}
		}
		a, b = a+base, b+base
		if typing && cur >= a && cur <= b {
			s.held = [2]int{a, b}
			return
		}
		if !s.sp.Check(w) {
			buf.ApplyTag(s.tag, buf.IterAtOffset(a), buf.IterAtOffset(b))
		}
	})
}

// mentionSpans devolve onde estão as menções escolhidas na lista ("@Ana Clara"), em
// caracteres de text: o sobrenome não é verificado.
func (c *composer) mentionSpans(text string) [][2]int {
	var out [][2]int
	for n := range c.mentions {
		at := "@" + n
		for i := 0; ; {
			j := strings.Index(text[i:], at)
			if j < 0 {
				break
			}
			a := utf8.RuneCountInString(text[:i+j])
			out = append(out, [2]int{a, a + utf8.RuneCountInString(at)})
			i += j + len(at)
		}
	}
	return out
}

// menu abre as sugestões se o clique direito caiu numa palavra marcada.
func (s *speller) menu(x, y float64) bool {
	tv := s.c.tv
	if s.sp == nil {
		return false
	}
	bx, by := tv.WindowToBufferCoords(gtk.TextWindowWidget, int(x), int(y))
	it, ok := tv.IterAtLocation(bx, by)
	if !ok || !it.HasTag(s.tag) {
		return false // fora de palavra marcada: menu padrão do campo
	}
	a, b := it.Copy(), it.Copy()
	if !a.StartsTag(s.tag) {
		a.BackwardToTagToggle(s.tag)
	}
	b.ForwardToTagToggle(s.tag)
	s.c.a.popup(tv, x, y, nil, s.menuItems(a.Offset(), b.Offset()))
	return true
}

// menuItems: até 5 sugestões, "Adicionar ao dicionário" e as ações de edição do campo.
func (s *speller) menuItems(a, b int) []menuItem {
	buf := s.c.buf
	word := buf.Slice(buf.IterAtOffset(a), buf.IterAtOffset(b), true)
	var items []menuItem
	for _, sug := range s.sp.Suggest(word, 5) {
		items = append(items, menuItem{label: sug, fn: func() { s.replace(a, b, word, sug) }})
	}
	if len(items) == 0 {
		items = append(items, menuItem{label: i18n.T("Sem sugestões")})
	}
	items = append(items, menuItem{}, menuItem{label: i18n.T("Adicionar ao dicionário"), icon: "list-add-symbolic", fn: func() {
		if err := s.sp.Add(word); err != nil {
			s.c.a.showError("salvar no dicionário pessoal", err)
		}
		s.touchAll(0)
	}}, menuItem{})
	tv := s.c.tv
	for _, e := range []struct{ label, icon, action string }{
		{"Recortar", "edit-cut-symbolic", "clipboard.cut"},
		{"Copiar", "edit-copy-symbolic", "clipboard.copy"},
		{"Colar", "edit-paste-symbolic", "clipboard.paste"},
		{"Selecionar tudo", "edit-select-all-symbolic", "selection.select-all"},
	} {
		items = append(items, menuItem{label: i18n.T(e.label), icon: e.icon, fn: func() { tv.ActivateAction(e.action, nil) }})
	}
	return items
}

// replace troca a palavra pela sugestão escolhida (se o texto não mudou desde o clique).
func (s *speller) replace(a, b int, word, sug string) {
	buf := s.c.buf
	if b > buf.CharCount() {
		return
	}
	start, end := buf.IterAtOffset(a), buf.IterAtOffset(b)
	if buf.Slice(start, end, true) != word {
		return
	}
	buf.BeginUserAction()
	buf.Delete(start, end)
	buf.Insert(start, sug)
	buf.EndUserAction()
}
