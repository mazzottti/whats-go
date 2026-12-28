package ui

import (
	"fmt"
	"hash/fnv"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

var weekdays = []string{"domingo", "segunda-feira", "terça-feira", "quarta-feira", "quinta-feira", "sexta-feira", "sábado"}
var months = []string{"janeiro", "fevereiro", "março", "abril", "maio", "junho", "julho", "agosto", "setembro", "outubro", "novembro", "dezembro"}

func weekdayName(d time.Weekday) string { return i18n.T(weekdays[d]) }
func monthName(m time.Month) string     { return i18n.T(months[m-1]) }

// dayMonth: "15 de dezembro" ou "December 15".
func dayMonth(t time.Time) string {
	if i18n.English() {
		return fmt.Sprintf("%s %d", monthName(t.Month()), t.Day())
	}
	return fmt.Sprintf("%d de %s", t.Day(), monthName(t.Month()))
}

// shortDate: "02/12/2026"; em inglês, sem a dúvida entre dia e mês: "Dec 2, 2026".
func shortDate(t time.Time) string {
	if i18n.English() {
		return t.Format("Jan 2, 2006")
	}
	return t.Format("02/01/2006")
}

func dayStart(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
}

// daysAgo: 0 = hoje, 1 = ontem...
func daysAgo(ts int64) int {
	now := dayStart(time.Now())
	d := dayStart(time.Unix(ts, 0))
	return int(now.Sub(d).Hours()/24 + 0.5)
}

// listTime formata o horário da lista de conversas: "14:32", "Ontem", "terça-feira", "02/12/2026".
func listTime(ts int64) string {
	if ts <= 0 {
		return ""
	}
	t := time.Unix(ts, 0)
	switch n := daysAgo(ts); {
	case n <= 0:
		return t.Format("15:04")
	case n == 1:
		return i18n.T("Ontem")
	case n < 7:
		return weekdayName(t.Weekday())
	}
	return shortDate(t)
}

// dateLabel formata o separador de data da conversa.
func dateLabel(ts int64) string {
	t := time.Unix(ts, 0)
	switch n := daysAgo(ts); {
	case n <= 0:
		return i18n.T("Hoje")
	case n == 1:
		return i18n.T("Ontem")
	case n < 7:
		w := weekdayName(t.Weekday())
		return strings.ToUpper(w[:1]) + w[1:]
	}
	if t.Year() == time.Now().Year() {
		return dayMonth(t)
	}
	return shortDate(t)
}

func clockTime(ts int64) string { return time.Unix(ts, 0).Format("15:04") }

func lastSeenText(ts int64) string {
	if ts <= 0 {
		return ""
	}
	t := time.Unix(ts, 0)
	switch n := daysAgo(ts); {
	case n <= 0:
		return fmt.Sprintf(i18n.T("visto por último hoje às %s"), t.Format("15:04"))
	case n == 1:
		return fmt.Sprintf(i18n.T("visto por último ontem às %s"), t.Format("15:04"))
	}
	return fmt.Sprintf(i18n.T("visto por último em %s às %s"), shortDate(t), t.Format("15:04"))
}

func fullDate(ts int64) string {
	t := time.Unix(ts, 0)
	return fmt.Sprintf(i18n.T("%s às %s"), shortDate(t), t.Format("15:04"))
}

// humanSize formata bytes ("2,4 MB"; em inglês, "2.4 MB").
func humanSize(n int64) string {
	switch {
	case n <= 0:
		return ""
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%d kB", n/1024)
	case n < 1024*1024*1024:
		return decimal(fmt.Sprintf("%.1f MB", float64(n)/(1024*1024)))
	}
	return decimal(fmt.Sprintf("%.1f GB", float64(n)/(1024*1024*1024)))
}

// decimal põe a vírgula decimal do português num número já formatado.
func decimal(s string) string {
	if i18n.English() {
		return s
	}
	return strings.Replace(s, ".", ",", 1)
}

func duration(sec int) string {
	if sec < 0 {
		sec = 0
	}
	if sec >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", sec/3600, sec/60%60, sec%60)
	}
	return fmt.Sprintf("%d:%02d", sec/60, sec%60)
}

// phoneOf extrai um número legível do JID.
func phoneOf(jid string) string {
	user := jid
	if i := strings.IndexByte(jid, '@'); i >= 0 {
		user = jid[:i]
	}
	if i := strings.IndexByte(user, ':'); i >= 0 {
		user = user[:i]
	}
	if strings.HasSuffix(jid, "@s.whatsapp.net") && len(user) >= 12 && strings.HasPrefix(user, "55") {
		// +55 11 98765-4321
		ddd, rest := user[2:4], user[4:]
		if len(rest) > 4 {
			return "+55 " + ddd + " " + rest[:len(rest)-4] + "-" + rest[len(rest)-4:]
		}
	}
	if _, err := strconv.Atoi(user); err == nil {
		return "+" + user
	}
	return user
}

func isGroupJID(jid string) bool { return strings.HasSuffix(jid, "@g.us") }

// initials devolve até duas iniciais do nome (ignora emojis e símbolos).
func initials(name string) string {
	var out []rune
	for _, w := range strings.Fields(name) {
		for _, r := range w {
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				out = append(out, unicode.ToUpper(r))
				break
			}
		}
		if len(out) == 2 {
			break
		}
	}
	if len(out) == 0 {
		return "#"
	}
	return string(out)
}

func hashIndex(s string, n int) int {
	h := fnv.New32a()
	h.Write([]byte(s))
	return int(h.Sum32() % uint32(n))
}

// previewText resume uma mensagem (citações, notificações, busca).
func previewText(m *model.Message) string {
	if m.IsViewOnceMedia() {
		return i18n.Stored(model.ViewOnceLabel(m.Type)) // sem legenda nem miniatura
	}
	switch m.Type {
	case model.TypeImage:
		return withCaption("📷 ", i18n.T("Foto"), m.Text)
	case model.TypeVideo:
		return withCaption("🎥 ", i18n.T("Vídeo"), m.Text)
	case model.TypeGIF:
		return withCaption("", "GIF", m.Text)
	case model.TypeVoice:
		return "🎤 " + i18n.T("Mensagem de voz") + " (" + duration(m.Duration) + ")"
	case model.TypeAudio:
		return "🎵 " + orStr(m.FileName, i18n.T("Áudio"))
	case model.TypeDocument:
		return "📄 " + orStr(m.FileName, i18n.T("Documento"))
	case model.TypeSticker:
		return i18n.T("Figurinha")
	case model.TypeLocation:
		return "📍 " + i18n.T("Localização")
	case model.TypeContact:
		return "👤 " + i18n.T("Contato")
	case model.TypePoll:
		return "📊 " + m.Text
	case model.TypeEvent:
		return fmt.Sprintf(i18n.T("Evento: %s"), m.Text)
	case model.TypeRevoked:
		return "🚫 " + i18n.T("Esta mensagem foi apagada")
	case model.TypeUnsupported:
		return i18n.T("Mensagem não suportada")
	case model.TypeSystem:
		return i18n.Stored(m.Text)
	}
	return m.Text
}

func withCaption(icon, def, caption string) string {
	if caption != "" {
		return icon + caption
	}
	return icon + def
}

func orStr(s, d string) string {
	if s != "" {
		return s
	}
	return d
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// objPtr identifica um objeto GTK (wrappers Go não são estáveis para comparação).
func objPtr(o coreglib.Objector) uintptr {
	if o == nil {
		return 0
	}
	return coreglib.InternObject(o).Native()
}

// --- pequenos construtores de widgets -------------------------------------

func label(text string, classes ...string) *gtk.Label {
	l := gtk.NewLabel(text)
	l.SetXAlign(0)
	for _, c := range classes {
		l.AddCSSClass(c)
	}
	return l
}

func ellipsized(text string, classes ...string) *gtk.Label {
	l := label(text, classes...)
	l.SetEllipsize(pango.EllipsizeEnd)
	l.SetSingleLineMode(true)
	l.SetWidthChars(1)
	return l
}

func wrapped(text string, classes ...string) *gtk.Label {
	l := label(text, classes...)
	l.SetWrap(true)
	l.SetWrapMode(pango.WrapWordChar)
	return l
}

func iconButton(icon, tooltip string, fn func()) *gtk.Button {
	b := gtk.NewButtonFromIconName(icon)
	b.AddCSSClass("flat")
	b.AddCSSClass("icon-btn")
	b.SetVAlign(gtk.AlignCenter) // sem esticar na altura da barra: o fundo do hover fica redondo
	if tooltip != "" {
		b.SetTooltipText(tooltip)
	}
	if fn != nil {
		b.ConnectClicked(fn)
	}
	return b
}

func icon(name string, size int, classes ...string) *gtk.Image {
	im := gtk.NewImageFromIconName(name)
	im.SetPixelSize(size)
	for _, c := range classes {
		im.AddCSSClass(c)
	}
	return im
}

func hbox(spacing int, classes ...string) *gtk.Box {
	b := gtk.NewBox(gtk.OrientationHorizontal, spacing)
	for _, c := range classes {
		b.AddCSSClass(c)
	}
	return b
}

func vbox(spacing int, classes ...string) *gtk.Box {
	b := gtk.NewBox(gtk.OrientationVertical, spacing)
	for _, c := range classes {
		b.AddCSSClass(c)
	}
	return b
}

func spacer() *gtk.Box {
	b := gtk.NewBox(gtk.OrientationHorizontal, 0)
	b.SetHExpand(true)
	return b
}

func fileExists(p string) bool {
	if p == "" {
		return false
	}
	_, err := os.Stat(p)
	return err == nil
}

// clickable adiciona um clique esquerdo ao widget.
func clickable(w gtk.Widgetter, fn func()) {
	g := gtk.NewGestureClick()
	g.SetButton(1)
	g.ConnectReleased(func(n int, x, y float64) {
		g.SetState(gtk.EventSequenceClaimed)
		fn()
	})
	gtk.BaseWidget(w).AddController(g)
	gtk.BaseWidget(w).SetCursorFromName("pointer")
}

// onRightClick chama fn com as coordenadas no widget (botão direito ou toque longo).
func onRightClick(w gtk.Widgetter, fn func(x, y float64)) {
	g := gtk.NewGestureClick()
	g.SetButton(3)
	g.SetPropagationPhase(gtk.PhaseCapture)
	g.ConnectPressed(func(n int, x, y float64) {
		g.SetState(gtk.EventSequenceClaimed)
		fn(x, y)
	})
	gtk.BaseWidget(w).AddController(g)
	lp := gtk.NewGestureLongPress()
	lp.ConnectPressed(func(x, y float64) { fn(x, y) })
	gtk.BaseWidget(w).AddController(lp)
}
