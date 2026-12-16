package ui

import (
	_ "embed"
	"fmt"
	"os"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// Ícones próprios (SVG simbólicos, recoloridos pelo GTK com a cor do tema).
// Para alterar: edite icons/*.svg e rode `go generate ./internal/ui`.

//go:generate glib-compile-resources --sourcedir=icons --target=icons/icons.gresource icons/icons.gresource.xml

//go:embed icons/icons.gresource
var iconsGResource []byte

const (
	iconResourcePath = "/app/whatsgo/WhatsGo/icons"
	iconSticker      = "wg-sticker-symbolic"
	// próprios porque os do tema (Yaru) ficam até ~0,7 px fora do centro da caixa
	iconMic      = "wg-mic-symbolic"
	iconAdd      = "wg-add-symbolic"
	iconDownload = "wg-download-symbolic"
	iconSound    = "wg-sound-symbolic"
	iconStop     = "wg-stop-symbolic"
	iconCode     = "wg-code-symbolic" // bloco de código nas anotações das tarefas
	iconImage    = "wg-image-symbolic"
	iconCheck    = "wg-check-symbolic" // item de checklist nas anotações
	iconSend     = "wg-send-symbolic"  // gravar a anotação
	// categorias do seletor de figurinhas (Recebidas usa iconDownload)
	iconRecent = "wg-recent-symbolic"
	iconStar   = "wg-star-symbolic"
	iconTop    = "wg-top-symbolic"
	iconLabel  = "wg-label-symbolic" // etiquetas das conversas (labels.go)

	iconLanguage = "wg-language-symbolic" // globo: seção Idioma das configurações
)

var iconsRegistered bool

// registerIcons registra o recurso embutido e o adiciona ao tema de ícones do display.
func registerIcons() {
	if iconsRegistered {
		return
	}
	iconsRegistered = true
	res, err := gio.NewResourceFromData(glib.NewBytes(iconsGResource))
	if err != nil {
		fmt.Fprintln(os.Stderr, "ui: ícones próprios:", err) // i18n: não traduz
		return
	}
	gio.ResourcesRegister(res)
	if d := gdk.DisplayGetDefault(); d != nil {
		gtk.IconThemeGetForDisplay(d).AddResourcePath(iconResourcePath)
	}
}
