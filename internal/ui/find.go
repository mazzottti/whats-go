package ui

import (
	"fmt"
	"html"
	"regexp"
	"strings"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

// findBar é a busca dentro da conversa aberta (Ctrl+F ou lupa do cabeçalho).
// Os resultados vêm do Store (mais recentes primeiro); a navegação salta para a
// mensagem mesmo quando ela está fora da janela carregada (relê em volta dela).
type findBar struct {
	cv    *chatView
	rev   *gtk.Revealer
	entry *gtk.SearchEntry
	count *gtk.Label
	up    *gtk.Button
	down  *gtk.Button

	q     string
	re    *regexp.Regexp // destaque nas linhas carregadas; nil = sem busca
	hits  []model.Message
	idx   int
	seq   int
	timer coreglib.SourceHandle
}

func newFindBar(cv *chatView) *findBar {
	f := &findBar{cv: cv}
	f.rev = gtk.NewRevealer()
	f.rev.SetTransitionType(gtk.RevealerTransitionTypeSlideDown)
	bar := hbox(6, "find-bar")
	f.entry = gtk.NewSearchEntry()
	f.entry.SetHExpand(true)
	f.entry.SetObjectProperty("placeholder-text", i18n.T("Pesquisar nesta conversa"))
	setAccessibleLabel(f.entry, i18n.T("Pesquisar nesta conversa"))
	f.entry.ConnectSearchChanged(f.onChanged)
	f.entry.ConnectActivate(func() { f.step(+1) })
	f.entry.ConnectNextMatch(func() { f.step(+1) })
	f.entry.ConnectPreviousMatch(func() { f.step(-1) })
	f.entry.ConnectStopSearch(func() { f.close() })
	kc := gtk.NewEventControllerKey()
	kc.SetPropagationPhase(gtk.PhaseCapture)
	kc.ConnectKeyPressed(func(keyval, keycode uint, state gdk.ModifierType) bool {
		switch keyval {
		case gdk.KEY_Return, gdk.KEY_KP_Enter:
			if state&gdk.ShiftMask != 0 {
				f.step(-1)
				return true
			}
		case gdk.KEY_Escape:
			f.close()
			cv.composer.focus()
			return true
		}
		return false
	})
	f.entry.AddController(kc)
	bar.Append(f.entry)
	f.count = label("", "find-count")
	f.count.SetVAlign(gtk.AlignCenter)
	bar.Append(f.count)
	f.up = iconButton("go-up-symbolic", i18n.T("Ocorrência mais antiga (Enter)"), func() { f.step(+1) })
	f.down = iconButton("go-down-symbolic", i18n.T("Ocorrência mais recente (Shift+Enter)"), func() { f.step(-1) })
	bar.Append(f.up)
	bar.Append(f.down)
	bar.Append(iconButton("window-close-symbolic", i18n.T("Fechar a pesquisa (Esc)"), func() {
		f.close()
		cv.composer.focus()
	}))
	f.rev.SetChild(bar)
	f.update()
	return f
}

func (f *findBar) visible() bool { return f.rev.RevealChild() }

func (f *findBar) open() {
	if f.cv.jid == "" {
		return
	}
	f.rev.SetRevealChild(true)
	f.entry.GrabFocus()
	if f.entry.Text() != "" {
		f.entry.SelectRegion(0, -1)
	}
}

// close esconde a barra e tira o destaque das linhas.
func (f *findBar) close() bool {
	was := f.rev.RevealChild() || f.re != nil
	f.rev.SetRevealChild(false)
	if f.timer != 0 {
		coreglib.SourceRemove(f.timer)
		f.timer = 0
	}
	f.seq++
	old := f.re
	f.q, f.re, f.hits, f.idx = "", nil, nil, 0
	if f.entry.Text() != "" {
		f.entry.SetText("")
		if f.timer != 0 {
			coreglib.SourceRemove(f.timer)
			f.timer = 0
		}
	}
	f.rehighlight(old)
	f.update()
	return was
}

func (f *findBar) onChanged() {
	if f.timer != 0 {
		coreglib.SourceRemove(f.timer)
	}
	f.timer = coreglib.TimeoutAdd(250, func() {
		f.timer = 0
		f.search(strings.TrimSpace(f.entry.Text()))
	})
}

// search consulta o Store fora da thread principal e salta para a ocorrência mais recente.
func (f *findBar) search(q string) {
	cv := f.cv
	old := f.re
	f.seq++
	seq := f.seq
	f.q = q
	f.hits, f.idx = nil, 0
	if q == "" || cv.jid == "" {
		f.re = nil
		f.rehighlight(old)
		f.update()
		return
	}
	f.re = regexp.MustCompile("(?i)" + regexp.QuoteMeta(q))
	f.rehighlight(old)
	jid := cv.jid
	f.count.SetText("…")
	inBackground(func() ([]model.Message, error) {
		return cv.a.st.SearchMessages(q, jid, 500)
	}, func(ms []model.Message, err error) {
		if seq != f.seq || cv.jid != jid {
			return
		}
		if err != nil {
			cv.a.showError("pesquisar", err)
		}
		f.hits = ms
		f.idx = 0
		f.update()
		if len(ms) > 0 {
			f.jump()
		}
	})
}

// step: +1 = mais antiga (subindo), -1 = mais recente.
func (f *findBar) step(d int) {
	if len(f.hits) == 0 {
		return
	}
	i := f.idx + d
	if i < 0 || i >= len(f.hits) {
		return
	}
	f.idx = i
	f.update()
	f.jump()
}

func (f *findBar) jump() {
	m := f.hits[f.idx]
	cv := f.cv
	if cv.byID[m.ID] != nil {
		cv.revealRow(m.ID)
		return
	}
	cv.loadAround(m)
}

func (f *findBar) update() {
	n := len(f.hits)
	switch {
	case f.q == "":
		f.count.SetText("")
	case n == 0:
		f.count.SetText(i18n.T("Nenhum resultado"))
	default:
		f.count.SetText(fmt.Sprintf(i18n.T("%d de %d"), f.idx+1, n))
	}
	f.up.SetSensitive(n > 0 && f.idx < n-1)
	f.down.SetSensitive(n > 0 && f.idx > 0)
}

// current devolve o ID da ocorrência atual ("" se não há).
func (f *findBar) current() string {
	if f.idx < len(f.hits) {
		return f.hits[f.idx].ID
	}
	return ""
}

// rehighlight refaz as linhas carregadas cujo texto casa com a busca antiga ou a nova.
func (f *findBar) rehighlight(old *regexp.Regexp) {
	cv := f.cv
	for i, r := range cv.rows {
		t := r.m.Text
		if t == "" {
			continue
		}
		if (old != nil && old.MatchString(t)) || (f.re != nil && f.re.MatchString(t)) {
			cv.rebuild(i)
		}
	}
}

var reTag = regexp.MustCompile(`<[^>]*>`)

// highlightMarkup destaca re nos trechos de texto de uma marcação Pango já pronta,
// sem tocar nas tags nem quebrar entidades (&amp; etc.).
func highlightMarkup(markup string, re *regexp.Regexp) string {
	if re == nil {
		return markup
	}
	var out strings.Builder
	last := 0
	seg := func(s string) {
		raw := html.UnescapeString(s)
		pos := 0
		for _, m := range re.FindAllStringIndex(raw, -1) {
			if m[1] <= m[0] {
				continue
			}
			out.WriteString(escape(raw[pos:m[0]]))
			out.WriteString(`<span background="#ffd54f" foreground="#1b1b1b">` + escape(raw[m[0]:m[1]]) + `</span>`)
			pos = m[1]
		}
		out.WriteString(escape(raw[pos:]))
	}
	for _, m := range reTag.FindAllStringIndex(markup, -1) {
		seg(markup[last:m[0]])
		out.WriteString(markup[m[0]:m[1]])
		last = m[1]
	}
	seg(markup[last:])
	return out.String()
}
