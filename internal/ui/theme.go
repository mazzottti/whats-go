package ui

import (
	_ "embed"
	"strings"
	"text/template"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

//go:embed style.css
var styleCSS string

// palette define as cores de um tema. Paleta própria, inspirada no layout do WhatsApp.
type palette struct {
	Dark                                    bool
	WinBg, SideBg, HeaderBg, ChatBg, Dots   string
	InBubble, OutBubble, Text, Text2, Text3 string
	Accent, AccentFg, Badge, BadgeFg        string
	Tick, TickRead, Divider, Hover, Select  string
	SearchBg, PillBg, PillFg, QuoteIn       string
	QuoteOut, Danger, Link, InputBg         string
	PopBg, Shadow, Banner, BannerFg         string
	// RailBg: fundo do trilho e da janela em volta da folha; BarBg: cabeçalhos e compositor
	RailBg, BarBg    string
	Senders, Avatars []string
	// OutLight: o balão enviado tem fundo escuro e pede texto claro mesmo no tema claro.
	OutLight         bool
	OutLink, OutWave string // cor de link e da onda de áudio dentro do balão enviado
}

// bubbleBlue é a cor alternativa do balão enviado (azul escuro).
const bubbleBlue = "#284686"

// accentBlueDark é o destaque do tema azul sobre fundo escuro.
const accentBlueDark = "#7ea6ff"

var lightPalette = palette{
	WinBg: "#e6e1d8", SideBg: "#ffffff", HeaderBg: "#f2f3f1", ChatBg: "#efe8df", Dots: "rgba(120,100,70,0.09)",
	InBubble: "#ffffff", OutBubble: "#dcf6cf", Text: "#17212b", Text2: "#637480", Text3: "#8a99a3",
	Accent: "#0f9d7a", AccentFg: "#ffffff", Badge: "#1fbf6a", BadgeFg: "#ffffff",
	Tick: "#8a99a3", TickRead: "#3aa7e0", Divider: "#e8ebe9", Hover: "#f4f5f4", Select: "#e9ecea",
	SearchBg: "#f0f2f1", PillBg: "#ffffff", PillFg: "#56656f", QuoteIn: "rgba(0,0,0,0.05)",
	QuoteOut: "rgba(15,90,40,0.08)", Danger: "#d6453d", Link: "#047bc4", InputBg: "#ffffff",
	PopBg: "#ffffff", Shadow: "rgba(0,0,0,0.13)", Banner: "#fdf3c4", BannerFg: "#5d4c00",
	RailBg: "#f2f1ee", BarBg: "#ffffff",
	Senders: []string{"#d14a3a", "#1d8a5c", "#a0522d", "#7b4fc4", "#c2185b", "#00838f", "#9e7b00",
		"#3b6fd6", "#e0662d", "#558b2f", "#ad3fa0", "#2e7d78"},
	Avatars: []string{"#e57373", "#64b5a6", "#7986cb", "#f0a35e", "#a1887f", "#4fa3d1", "#ba68c8",
		"#81b562", "#e3739b", "#5f9ea0"},
}

var darkPalette = palette{
	Dark:  true,
	WinBg: "#0c1317", SideBg: "#111a20", HeaderBg: "#1d2a31", ChatBg: "#0d151a", Dots: "rgba(255,255,255,0.035)",
	InBubble: "#1f2c33", OutBubble: "#0b5a48", Text: "#e7ecee", Text2: "#8c9ba4", Text3: "#6c7c85",
	Accent: "#1cb48b", AccentFg: "#0c1317", Badge: "#1cb48b", BadgeFg: "#0c1317",
	Tick: "#8c9ba4", TickRead: "#4fbcf0", Divider: "#202c33", Hover: "#1a252c", Select: "#26353d",
	SearchBg: "#1f2c33", PillBg: "#1a262d", PillFg: "#8c9ba4", QuoteIn: "rgba(255,255,255,0.06)",
	QuoteOut: "rgba(0,0,0,0.18)", Danger: "#f15c4f", Link: "#53bdeb", InputBg: "#26343c",
	PopBg: "#233138", Shadow: "rgba(0,0,0,0.45)", Banner: "#3d3a1c", BannerFg: "#f1e7a6",
	RailBg: "#1a242a", BarBg: "#1d2a31",
	Senders: []string{"#ff8a75", "#4fd1a0", "#e3a36f", "#b49af5", "#f47fae", "#4dd0dc", "#e6c454",
		"#7ea6ff", "#ff9f66", "#9bd16a", "#e08ad6", "#61c9bf"},
	Avatars: []string{"#b75656", "#3f8f82", "#5866a8", "#c27f3d", "#7d665e", "#3a7fa8", "#8f4f9c",
		"#5e8c45", "#b35575", "#477f80"},
}

type theme struct {
	a        *App
	forced   string
	bubble   string // "" (verde) ou "blue"
	dark     bool
	setting  bool // apply mexendo na preferência do GTK: ignora o aviso da própria mudança
	override bool // a preferência do GTK foi trocada por forced (o Automático precisa desfazer)
	pal      *palette
	provider *gtk.CSSProvider
}

func newTheme(a *App, forced, bubble string) *theme {
	t := &theme{a: a, forced: forced, bubble: bubble, provider: gtk.NewCSSProvider()}
	gtk.StyleContextAddProviderForDisplay(gdk.DisplayGetDefault(), t.provider, gtk.STYLE_PROVIDER_PRIORITY_APPLICATION)
	gtk.SettingsGetDefault().NotifyProperty(colorScheme, func() {
		reloadSystemTheme() // o GTK relê o tema mesmo quando o valor se repete
		if t.forced == "" && !t.setting && systemDark() != t.dark {
			t.apply()
		}
	})
	t.apply()
	return t
}

// reloadSystemTheme recarrega o tema GTK do sistema. Quando colorScheme muda, o GTK relê o tema
// sem os recursos dele: temas como o Yaru somem, e a janela fica com a barra e os botões genéricos.
func reloadSystemTheme() {
	const name = "gtk-theme-name"
	s := gtk.SettingsGetDefault()
	old := s.ObjectProperty(name)
	s.ResetProperty(name)
	if s.ObjectProperty(name) != old { // nome que não veio do sistema (settings.ini)
		s.SetObjectProperty(name, old)
	}
}

// colorScheme é a preferência clara/escura do GTK (≥ 4.20): vem do sistema, pelo portal, e o
// app a troca quando o tema é escolhido. A antiga gtk-application-prefer-dark-theme não serve:
// no GTK 4.24 ela escreve nesta e avisa mesmo sem mudança.
const colorScheme = "gtk-interface-color-scheme"

// systemDark consulta a preferência do sistema.
func systemDark() bool {
	s := gtk.SettingsGetDefault()
	switch s.ObjectProperty(colorScheme) {
	case gtk.InterfaceColorSchemeDark:
		return true
	case gtk.InterfaceColorSchemeLight:
		return false
	}
	if v, ok := s.ObjectProperty("gtk-theme-name").(string); ok && strings.Contains(strings.ToLower(v), "dark") {
		return true
	}
	return false
}

func (t *theme) apply() {
	s := gtk.SettingsGetDefault()
	t.setting = true
	if t.forced == "" {
		if t.override {
			s.ResetProperty(colorScheme)
			t.override = false
		}
		t.dark = systemDark()
	} else {
		t.dark = t.forced == "dark"
		v := gtk.InterfaceColorSchemeLight
		if t.dark {
			v = gtk.InterfaceColorSchemeDark
		}
		s.SetObjectProperty(colorScheme, v)
		t.override = true
	}
	t.setting = false
	pal := lightPalette // cópia: a variante de balão não altera a paleta base
	if t.dark {
		pal = darkPalette
	}
	pal.OutLink, pal.OutWave = pal.Link, pal.Accent
	if t.bubble == "blue" {
		pal.OutBubble, pal.OutLight = bubbleBlue, true
		pal.OutLink, pal.OutWave = "#a9d4ff", "#ffffff"
		// o azul vale para todo destaque: não lidas, botão de nova conversa, seleções
		pal.Accent, pal.AccentFg = bubbleBlue, "#ffffff"
		if t.dark { // sobre fundo escuro o azul do balão some: tom mais claro
			pal.Accent, pal.AccentFg = accentBlueDark, "#0c1317"
		}
		pal.Badge, pal.BadgeFg = pal.Accent, pal.AccentFg
	}
	t.pal = &pal
	var b strings.Builder
	tpl := template.Must(template.New("css").Parse(styleCSS))
	if err := tpl.Execute(&b, t.pal); err != nil {
		panic(err)
	}
	t.provider.LoadFromString(b.String())
	if t.a.win != nil {
		t.mark()
		t.a.win.QueueDraw()
		if t.a.chat != nil {
			t.a.chat.themeChanged()
		}
	}
}

// mark põe a classe do tema na janela principal (autoteste e CSS específico).
func (t *theme) mark() {
	if t.a.win == nil {
		return
	}
	if t.dark {
		t.a.win.RemoveCSSClass("theme-light")
		t.a.win.AddCSSClass("theme-dark")
	} else {
		t.a.win.RemoveCSSClass("theme-dark")
		t.a.win.AddCSSClass("theme-light")
	}
}

func (t *theme) toggle() {
	if t.dark {
		t.forced = "light"
	} else {
		t.forced = "dark"
	}
	t.apply()
}
