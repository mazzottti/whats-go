package ui

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"whats-go/internal/i18n"
)

// Prévia de link no compositor: ao digitar/colar uma URL, busca título, descrição e
// miniatura (Extras.LinkPreview) depois de uma pausa, um pedido por vez (o anterior é
// cancelado). O envio continua por SendText: o backend real anexa a prévia em cache.

const linkDebounce = 900 // ms

var reLinkURL = regexp.MustCompile(`(?i)\b(?:https?://|www\.)[^\s<>"']+`)

// firstURL devolve a primeira URL http(s) do texto (sem pontuação final), ou "".
func firstURL(s string) string {
	m := reLinkURL.FindString(s)
	if m == "" {
		return ""
	}
	m = strings.TrimRight(m, ".,;:!?)]}…")
	if strings.HasPrefix(strings.ToLower(m), "www.") {
		m = "https://" + m
	}
	u, err := url.Parse(m)
	if err != nil || u.Hostname() == "" || !strings.Contains(u.Hostname(), ".") {
		return ""
	}
	return m
}

type linkPrev struct {
	rev       *gtk.Revealer
	box       *gtk.Box
	url       string // URL em busca ou mostrada
	dismissed string // fechada pelo usuário (não volta enquanto o texto a contiver)
	shown     bool
	timer     coreglib.SourceHandle
	cancel    context.CancelFunc
	seq       int
}

func (c *composer) buildLinkPrev() {
	lp := &c.lp
	lp.rev = gtk.NewRevealer()
	lp.rev.SetTransitionType(gtk.RevealerTransitionTypeSlideUp)
	lp.box = hbox(10, "link-compose")
	lp.rev.SetChild(lp.box)
}

// checkLink roda a cada mudança no texto.
func (c *composer) checkLink() {
	lp := &c.lp
	if c.a.ex() == nil || lp.rev == nil {
		return
	}
	u := firstURL(c.text())
	if u == "" || c.editing != nil {
		c.hideLink()
		lp.dismissed = ""
		return
	}
	if u == lp.url || u == lp.dismissed {
		return
	}
	if lp.timer != 0 {
		coreglib.SourceRemove(lp.timer)
	}
	lp.timer = coreglib.TimeoutAdd(linkDebounce, func() {
		lp.timer = 0
		c.fetchLink(u)
	})
}

func (c *composer) fetchLink(u string) {
	lp := &c.lp
	ex := c.a.ex()
	if ex == nil || firstURL(c.text()) != u {
		return
	}
	if lp.cancel != nil {
		lp.cancel() // um pedido por vez
	}
	ctx, cancel := context.WithTimeout(c.a.ctx, 20*time.Second)
	lp.cancel = cancel
	lp.seq++
	seq := lp.seq
	lp.url = u
	c.showLinkLoading(u)
	type res struct {
		title, desc string
		thumb       []byte
	}
	inBackground(func() (res, error) {
		t, d, th, err := ex.LinkPreview(ctx, u)
		return res{t, d, th}, err
	}, func(r res, err error) {
		if seq != lp.seq {
			return
		}
		cancel()
		lp.cancel = nil
		if err != nil || (r.title == "" && r.desc == "") {
			c.a.quietErrors++ // automático: sem aviso
			c.hideLinkCard()
			return
		}
		c.showLinkCard(u, r.title, r.desc, r.thumb)
	})
}

func (c *composer) showLinkLoading(u string) {
	lp := &c.lp
	removeAll(lp.box)
	sp := gtk.NewSpinner()
	sp.Start()
	lp.box.Append(sp)
	l := ellipsized(fmt.Sprintf(i18n.T("Carregando a prévia de %s…"), linkHost(u)), "link-desc")
	l.SetHExpand(true)
	lp.box.Append(l)
	lp.box.Append(iconButton("window-close-symbolic", i18n.T("Sem prévia"), c.dismissLink))
	lp.shown = false
	lp.rev.SetRevealChild(true)
}

func (c *composer) showLinkCard(u, title, desc string, thumb []byte) {
	lp := &c.lp
	removeAll(lp.box)
	if t := thumbTexture(thumb, false); t != nil {
		pic := gtk.NewPicture()
		pic.SetPaintable(t)
		pic.SetContentFit(gtk.ContentFitCover)
		pic.SetCanShrink(true)
		pic.SetSizeRequest(64, 64)
		pic.AddCSSClass("link-thumb")
		lp.box.Append(pic)
	}
	col := vbox(2)
	col.SetHExpand(true)
	col.SetVAlign(gtk.AlignCenter)
	if title != "" {
		col.Append(ellipsized(title, "link-title"))
	}
	if desc != "" {
		d := wrapped(desc, "link-desc")
		d.SetLines(2)
		d.SetEllipsize(pango.EllipsizeEnd)
		d.SetWidthChars(1)
		col.Append(d)
	}
	col.Append(ellipsized(linkHost(u), "link-host"))
	lp.box.Append(col)
	cl := iconButton("window-close-symbolic", i18n.T("Remover a prévia"), c.dismissLink)
	cl.SetVAlign(gtk.AlignStart)
	lp.box.Append(cl)
	lp.shown = true
	lp.rev.SetRevealChild(true)
}

// dismissLink fecha a prévia desta URL (o texto continua).
func (c *composer) dismissLink() {
	c.lp.dismissed = c.lp.url
	c.hideLink()
}

// hideLink cancela a busca e esconde o cartão.
func (c *composer) hideLink() {
	lp := &c.lp
	if lp.rev == nil {
		return
	}
	if lp.timer != 0 {
		coreglib.SourceRemove(lp.timer)
		lp.timer = 0
	}
	if lp.cancel != nil {
		lp.cancel()
		lp.cancel = nil
	}
	lp.seq++
	lp.url = ""
	c.hideLinkCard()
}

func (c *composer) hideLinkCard() {
	lp := &c.lp
	lp.shown = false
	if lp.rev.RevealChild() || lp.box.FirstChild() != nil {
		lp.rev.SetRevealChild(false)
		removeAll(lp.box)
	}
}
