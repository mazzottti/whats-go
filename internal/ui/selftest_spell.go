package ui

import (
	"fmt"
	"os"
	"strings"
	"unicode/utf8"

	"whats-go/internal/model"
)

const spellPhrase = "Oi, tudo bme? Vou chegar atrazado, the meeting is tomorow. Veja https://exemplo.com e fale com @Pai"

// spell confere o corretor: marcas, o que não é marcado, sugestão, dicionário pessoal,
// texto enviado e rascunho sem alteração, troca de idioma e desligar na hora.
func (t *uiTest) spell() {
	a := t.a
	c := a.chat.composer
	sp := c.spell
	// marked diz se a palavra (primeira ocorrência) está sublinhada
	marked := func(w string) bool {
		i := strings.Index(c.text(), w)
		if i < 0 {
			return false
		}
		return c.buf.IterAtOffset(utf8.RuneCountInString(c.text()[:i]) + 1).HasTag(sp.tag)
	}
	anyMark := func() bool {
		it, _ := c.buf.Bounds()
		return it.HasTag(sp.tag) || it.ForwardToTagToggle(sp.tag)
	}
	setLang := func(v string) {
		a.setSetting(model.SetSpellLang, v)
		sp.apply()
	}

	t.open(stFamilia, nil)
	t.do("corretor: frase com erros em português e inglês", func() {
		setLang("pt+en")
		c.setText(spellPhrase)
	})
	t.wait("corretor: erros não sublinhados (bme, atrazado, tomorow)", 2000, func() bool {
		return marked("bme") && marked("atrazado") && marked("tomorow")
	})
	t.do("corretor: palavras certas, URL e menção sem marca", func() {
		for _, w := range []string{"tudo", "chegar", "meeting", "Veja", "https", "exemplo", "Pai"} {
			t.ok(!marked(w), "corretor: marcou "+w)
		}
		t.ok(sp.sp != nil, "corretor: dicionário não foi carregado")
	})
	t.do("corretor: sugestão troca a palavra", func() {
		i := utf8.RuneCountInString(spellPhrase[:strings.Index(spellPhrase, "bme")])
		items := sp.menuItems(i, i+3)
		t.ok(len(items) > 0 && items[0].label == "bem", fmt.Sprintf("corretor: 1ª sugestão para bme: %q", items[0].label))
		t.run(items, "bem")
		t.ok(c.text() == strings.Replace(spellPhrase, "bme", "bem", 1), "corretor: sugestão não trocou só a palavra: "+c.text())
	})
	t.wait("corretor: palavra corrigida continua marcada", 2000, func() bool { return !marked("bem") && marked("atrazado") })
	t.do("corretor: adicionar ao dicionário pessoal", func() {
		i := utf8.RuneCountInString(c.text()[:strings.Index(c.text(), "atrazado")])
		t.run(sp.menuItems(i, i+8), "Adicionar ao dicionário")
		b, err := os.ReadFile(a.o.SpellPersonal)
		t.ok(err == nil && strings.Contains(string(b), "atrazado\n"), "corretor: dicionário pessoal não gravado em "+a.o.SpellPersonal)
		if x := os.Getenv("XDG_DATA_HOME"); x != "" {
			t.ok(strings.HasPrefix(a.o.SpellPersonal, x+"/"), "corretor: dicionário pessoal fora do XDG_DATA_HOME: "+a.o.SpellPersonal)
		}
	})
	t.wait("corretor: palavra adicionada continua marcada", 2000, func() bool { return !marked("atrazado") && marked("tomorow") })
	t.do("corretor: rascunho e envio saem sem alteração", func() {
		want := c.text()
		c.saveDraft()
		t.ok(c.drafts[stFamilia] == want, "corretor: rascunho alterado")
		c.dropDraft(stFamilia)
		c.send()
	})
	t.wait("corretor: texto enviado diferente do digitado", 2500, func() bool {
		m := t.last(stFamilia)
		return m != nil && m.FromMe && m.Text == strings.NewReplacer("bme", "bem").Replace(spellPhrase)
	})
	t.do("corretor: trocar para inglês vale na hora", func() {
		c.setText(spellPhrase)
		setLang("en")
	})
	t.wait("corretor: em inglês, \"tudo\" deveria ser erro e \"meeting\" não", 2000, func() bool {
		return marked("tudo") && !marked("meeting") && marked("tomorow")
	})
	t.do("corretor: trocar para português vale na hora", func() { setLang("pt") })
	t.wait("corretor: em português, \"meeting\" deveria ser erro e \"tudo\" não", 2000, func() bool {
		return marked("meeting") && !marked("tudo") && marked("bme")
	})
	t.do("corretor: Desligado tira as marcas e libera o dicionário", func() {
		setLang("off")
		t.ok(!anyMark(), "corretor: marcas ficaram com a opção Desligado")
		t.ok(sp.sp == nil, "corretor: dicionário continua aberto com a opção Desligado")
		c.setText(spellPhrase + " outra")
	})
	t.add(400, func() { t.ok(!anyMark() && sp.sp == nil, "corretor: Desligado ainda verificou o texto") })
	t.do("corretor: palavra sob o cursor só é marcada quando ele sai", func() {
		setLang("pt+en")
		c.focus()
		c.setText("vou xegar logo")
		c.buf.PlaceCursor(c.buf.IterAtOffset(len("vou xeg")))
	})
	t.add(600, func() {
		t.ok(c.tv.IsFocus(), "corretor: campo de texto sem foco")
		t.ok(!marked("xegar"), "corretor: marcou a palavra que está sendo digitada")
		c.buf.PlaceCursor(c.buf.EndIter())
	})
	t.wait("corretor: palavra não marcada depois que o cursor saiu", 2000, func() bool { return marked("xegar") })
	t.do("corretor: texto colado grande é verificado em fatias", func() {
		c.setText(strings.Repeat(spellPhrase+"\n", 400)) // ~40 mil caracteres
	})
	t.wait("corretor: fim do texto grande não verificado", 5000, func() bool {
		end := c.buf.EndIter()
		end.BackwardChars(len(spellPhrase) - strings.Index(spellPhrase, "tomorow")) // frase em ASCII
		return !sp.dirty && end.HasTag(sp.tag)
	})
	t.do("corretor: volta ao padrão", func() {
		t.ok(a.win.Height() <= a.o.Height+100, fmt.Sprintf("texto grande colado esticou a janela para %d px", a.win.Height()))
		setLang("auto")
		c.setText("")
	})
}
