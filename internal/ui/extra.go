package ui

import (
	"encoding/json"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"whats-go/internal/model"
)

// msgExtra junta os campos conhecidos de Message.Extra. JSON inválido ou campos de
// tipo errado resultam em zero (nunca em pânico).
type msgExtra struct {
	Link     *linkInfo   `json:"link"`
	Invite   *inviteInfo `json:"invite"` // convite de grupo recebido por mensagem
	Animated bool        `json:"animated"`
	Lottie   bool        `json:"lottie"`
	Sound    bool        `json:"sound"` // figurinha com som (tocado só com clique)
	Pending  bool        `json:"pending"`
	Live     bool        `json:"live"`
	Lat      float64     `json:"lat"`
	Lng      float64     `json:"lng"`
	Name     string      `json:"name"`
	Address  string      `json:"address"`
}

type linkInfo struct {
	URL   string `json:"url"`
	Title string `json:"title"`
	Desc  string `json:"desc"`
}

type inviteInfo struct {
	Group   string `json:"group"`
	Code    string `json:"code"`
	Exp     int64  `json:"exp"` // Unix; 0 = sem prazo
	Name    string `json:"name"`
	Caption string `json:"caption"`
}

func parseExtra(s string) msgExtra {
	var e msgExtra
	if s == "" || s[0] != '{' {
		return e
	}
	if err := json.Unmarshal([]byte(s), &e); err != nil {
		// decodifica campo a campo para aproveitar o que for válido
		var raw map[string]json.RawMessage
		if json.Unmarshal([]byte(s), &raw) != nil {
			return msgExtra{}
		}
		e = msgExtra{}
		for k, v := range raw {
			var one msgExtra
			b, _ := json.Marshal(map[string]json.RawMessage{k: v})
			if json.Unmarshal(b, &one) == nil {
				mergeExtra(&e, &one)
			}
		}
	}
	return e
}

func mergeExtra(dst, src *msgExtra) {
	if src.Link != nil {
		dst.Link = src.Link
	}
	if src.Invite != nil {
		dst.Invite = src.Invite
	}
	dst.Animated = dst.Animated || src.Animated
	dst.Lottie = dst.Lottie || src.Lottie
	dst.Sound = dst.Sound || src.Sound
	dst.Pending = dst.Pending || src.Pending
	dst.Live = dst.Live || src.Live
	if src.Lat != 0 {
		dst.Lat = src.Lat
	}
	if src.Lng != 0 {
		dst.Lng = src.Lng
	}
	if src.Name != "" {
		dst.Name = src.Name
	}
	if src.Address != "" {
		dst.Address = src.Address
	}
}

// linkCard é a prévia do link acima do texto (miniatura, título, descrição e domínio).
func (cv *chatView) linkCard(m *model.Message, l *linkInfo) gtk.Widgetter {
	card := hbox(8, "link-card")
	if t := thumbTexture(m.Thumb, false); t != nil {
		pic := gtk.NewPicture()
		pic.SetPaintable(t)
		pic.SetContentFit(gtk.ContentFitCover)
		pic.SetCanShrink(true)
		pic.SetSizeRequest(64, 64)
		pic.SetVAlign(gtk.AlignStart)
		pic.AddCSSClass("link-thumb")
		card.Append(pic)
	}
	col := vbox(2)
	col.SetHExpand(true)
	col.SetVAlign(gtk.AlignCenter)
	if l.Title != "" {
		t := wrapped(l.Title, "link-title")
		t.SetLines(2)
		t.SetEllipsize(pango.EllipsizeEnd)
		t.SetMaxWidthChars(min(40, cv.maxChars))
		col.Append(t)
	}
	if l.Desc != "" {
		d := wrapped(l.Desc, "link-desc")
		d.SetLines(2)
		d.SetEllipsize(pango.EllipsizeEnd)
		d.SetMaxWidthChars(min(40, cv.maxChars))
		col.Append(d)
	}
	if host := linkHost(l.URL); host != "" {
		col.Append(ellipsized(host, "link-host"))
	}
	card.Append(col)
	if u := l.URL; u != "" {
		if !strings.Contains(u, "://") {
			u = "https://" + u
		}
		if pu, err := url.Parse(u); err == nil && (pu.Scheme == "http" || pu.Scheme == "https") {
			clickable(card, func() { cv.a.openURI(u) })
			card.SetTooltipText(u)
		}
	}
	return card
}

func linkHost(u string) string {
	if u == "" {
		return ""
	}
	if !strings.Contains(u, "://") {
		u = "https://" + u
	}
	pu, err := url.Parse(u)
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(pu.Hostname(), "www.")
}

// textos muito longos aparecem cortados com "Ler mais" (como no WhatsApp)
const (
	longText = 3000 // a partir daqui corta
	cutText  = 1500 // quanto mostra antes de "Ler mais"
)

// cutLong devolve o texto cortado (em caracteres, sem quebrar emoji composto no meio
// de uma palavra) e se houve corte.
func cutLong(s string) (string, bool) {
	if utf8.RuneCountInString(s) <= longText {
		return s, false
	}
	rs := []rune(s)
	n := cutText
	// recua até um espaço próximo para não cortar palavra/emoji
	for i := n; i > n-80 && i > 0; i-- {
		if rs[i] == ' ' || rs[i] == '\n' {
			n = i
			break
		}
	}
	return strings.TrimRight(string(rs[:n]), " \n") + "…", true
}

// existingPath devolve p se o arquivo existe; senão "" (cai nas iniciais).
func existingPath(p string) string {
	if fileExists(p) {
		return p
	}
	return ""
}
