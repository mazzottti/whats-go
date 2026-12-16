package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	qrcode "github.com/skip2/go-qrcode"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

// pairView é a tela de pareamento por QR code.
type pairView struct {
	a      *App
	box    *gtk.Box
	qrPic  *gtk.Picture
	qrStk  *gtk.Stack
	status *gtk.Label

	// pareamento por código (número de telefone)
	left      *gtk.Stack // qr | phone | code
	phone     *gtk.Entry
	phoneBtn  *gtk.Button
	phoneSpin *gtk.Spinner
	phoneErr  *gtk.Label
	code      *gtk.Label
	codeFor   *gtk.Label
	seq       int
}

func newPairView(a *App) *pairView {
	p := &pairView{a: a}
	p.box = vbox(0, "pair-view")
	ov := gtk.NewOverlay()
	ov.SetVExpand(true)
	bg := vbox(0)
	band := vbox(0, "pair-band")
	brand := hbox(10, "pair-brand")
	brand.SetMarginStart(40)
	brand.Append(icon(model.AppID, 28))
	brand.Append(label("WHATS-GO"))
	band.Append(brand)
	bg.Append(band)
	ov.SetChild(bg)

	card := hbox(56, "pair-card")
	card.SetHAlign(gtk.AlignCenter)
	card.SetVAlign(gtk.AlignStart)
	card.SetMarginTop(96)
	left := vbox(22)
	left.SetVAlign(gtk.AlignStart)
	p.left = gtk.NewStack()
	p.left.SetVAlign(gtk.AlignStart)
	p.left.SetHhomogeneous(false)
	p.left.SetVhomogeneous(false)
	p.left.SetTransitionType(gtk.StackTransitionTypeCrossfade)
	t := wrapped(i18n.T("Use o Whats-Go no seu computador"), "pair-title")
	t.SetMaxWidthChars(28)
	left.Append(t)
	steps := []string{
		"Abra o WhatsApp no seu celular",
		"Toque em <b>Mais opções</b> ⋮ no Android ou em <b>Configurações</b> no iPhone",
		"Toque em <b>Aparelhos conectados</b> e, depois, em <b>Conectar um aparelho</b>",
		"Aponte o celular para esta tela para escanear o QR code",
	}
	ol := vbox(16)
	for i, s := range steps {
		row := hbox(6)
		n := label(fmt.Sprintf("%d.", i+1), "pair-step-n")
		n.SetVAlign(gtk.AlignStart)
		row.Append(n)
		l := wrapped("", "pair-step")
		l.SetMarkup(i18n.T(s))
		l.SetMaxWidthChars(40)
		row.Append(l)
		ol.Append(row)
	}
	left.Append(ol)
	p.status = wrapped(i18n.T("O QR code é atualizado automaticamente. Mantenha esta janela aberta."), "pair-status")
	p.status.SetMaxWidthChars(44)
	p.status.SetMarginTop(12)
	left.Append(p.status)
	if a.ex() != nil {
		lb := gtk.NewButtonWithLabel(i18n.T("Conectar com número de telefone"))
		lb.AddCSSClass("flat")
		lb.AddCSSClass("pair-link")
		lb.SetHAlign(gtk.AlignStart)
		lb.ConnectClicked(p.showPhone)
		left.Append(lb)
	}
	p.left.AddNamed(left, "qr")
	if a.ex() != nil {
		p.left.AddNamed(p.buildPhone(), "phone")
		p.left.AddNamed(p.buildCode(), "code")
	}
	card.Append(p.left)

	p.qrStk = gtk.NewStack()
	p.qrStk.SetVAlign(gtk.AlignStart)
	sp := gtk.NewSpinner()
	sp.SetSizeRequest(48, 48)
	sp.Start()
	wait := vbox(12)
	wait.SetSizeRequest(264, 264)
	wait.SetVAlign(gtk.AlignCenter)
	sp.SetVExpand(true)
	sp.SetVAlign(gtk.AlignEnd)
	wait.Append(sp)
	wl := label(i18n.T("Gerando QR code…"), "dim")
	wl.SetXAlign(0.5)
	wl.SetVExpand(true)
	wl.SetVAlign(gtk.AlignStart)
	wait.Append(wl)
	p.qrStk.AddNamed(wait, "wait")
	p.qrPic = gtk.NewPicture()
	p.qrPic.SetSizeRequest(264, 264)
	p.qrPic.SetCanShrink(false)
	frame := vbox(0, "pair-qr")
	frame.Append(p.qrPic)
	frame.SetHAlign(gtk.AlignCenter)
	p.qrStk.AddNamed(frame, "qr")
	card.Append(p.qrStk)
	ov.AddOverlay(card)
	p.box.Append(ov)
	return p
}

// buildPhone monta a página "digite o número".
func (p *pairView) buildPhone() gtk.Widgetter {
	box := vbox(18)
	box.SetSizeRequest(420, -1)
	t := wrapped(i18n.T("Conectar com número de telefone"), "pair-title")
	t.SetMaxWidthChars(28)
	box.Append(t)
	d := wrapped(i18n.T("Digite o número do celular que tem o WhatsApp, com DDD (e o código do país, se não for do Brasil)."), "pair-step")
	d.SetMaxWidthChars(40)
	box.Append(d)
	p.phone = gtk.NewEntry()
	p.phone.SetPlaceholderText("+55 11 98765-4321")
	p.phone.SetInputPurpose(gtk.InputPurposePhone)
	p.phone.AddCSSClass("wm-search")
	p.phone.AddCSSClass("pair-phone")
	setAccessibleLabel(p.phone, i18n.T("Número de telefone"))
	p.phone.ConnectActivate(p.requestCode)
	box.Append(p.phone)
	p.phoneErr = wrapped("", "pair-error")
	p.phoneErr.SetMaxWidthChars(44)
	p.phoneErr.SetVisible(false)
	box.Append(p.phoneErr)
	row := hbox(12)
	p.phoneBtn = gtk.NewButtonWithLabel(i18n.T("Avançar"))
	p.phoneBtn.AddCSSClass("primary")
	p.phoneBtn.ConnectClicked(p.requestCode)
	row.Append(p.phoneBtn)
	p.phoneSpin = gtk.NewSpinner()
	row.Append(p.phoneSpin)
	box.Append(row)
	back := gtk.NewButtonWithLabel(i18n.T("Voltar ao QR code"))
	back.AddCSSClass("flat")
	back.AddCSSClass("pair-link")
	back.SetHAlign(gtk.AlignStart)
	back.ConnectClicked(p.showQR)
	box.Append(back)
	return box
}

// buildCode monta a página com o código de 8 caracteres.
func (p *pairView) buildCode() gtk.Widgetter {
	box := vbox(16)
	box.SetSizeRequest(420, -1)
	t := wrapped(i18n.T("Digite este código no celular"), "pair-title")
	t.SetMaxWidthChars(28)
	box.Append(t)
	p.codeFor = wrapped("", "pair-status")
	box.Append(p.codeFor)
	p.code = label("", "pair-code")
	p.code.SetSelectable(false)
	p.code.SetXAlign(0.5)
	box.Append(p.code)
	steps := []string{
		"Abra o WhatsApp no celular",
		"No celular: <b>Aparelhos conectados</b> → <b>Conectar aparelho</b> → <b>Conectar com número de telefone</b>",
		"Digite o código acima. Ele expira em poucos minutos.",
	}
	for i, s := range steps {
		row := hbox(6)
		n := label(fmt.Sprintf("%d.", i+1), "pair-step-n")
		n.SetVAlign(gtk.AlignStart)
		row.Append(n)
		l := wrapped("", "pair-step")
		l.SetMarkup(i18n.T(s))
		l.SetMaxWidthChars(40)
		row.Append(l)
		box.Append(row)
	}
	back := gtk.NewButtonWithLabel(i18n.T("Voltar ao QR code"))
	back.AddCSSClass("flat")
	back.AddCSSClass("pair-link")
	back.SetHAlign(gtk.AlignStart)
	back.ConnectClicked(p.showQR)
	box.Append(back)
	return box
}

func (p *pairView) showPhone() {
	p.seq++
	p.phoneErr.SetVisible(false)
	p.phoneSpin.Stop()
	p.phoneBtn.SetSensitive(true)
	p.left.SetVisibleChildName("phone")
	p.qrStk.SetVisible(false)
	p.phone.GrabFocus()
}

func (p *pairView) showQR() {
	p.seq++
	if p.left.ChildByName("phone") != nil {
		p.phoneSpin.Stop()
	}
	p.left.SetVisibleChildName("qr")
	p.qrStk.SetVisible(true)
}

// requestCode pede o código de pareamento ao backend (PairPhone).
func (p *pairView) requestCode() {
	ex := p.a.ex()
	num := strings.TrimSpace(p.phone.Text())
	if ex == nil || !p.phoneBtn.Sensitive() {
		return
	}
	if num == "" {
		p.phoneErr.SetText(i18n.T("Digite o número de telefone."))
		p.phoneErr.SetVisible(true)
		return
	}
	p.seq++
	seq := p.seq
	p.phoneErr.SetVisible(false)
	p.phoneBtn.SetSensitive(false)
	p.phoneSpin.Start()
	inBackground(func() (string, error) {
		ctx, cancel := p.a.opCtx(60 * time.Second)
		defer cancel()
		return ex.PairPhone(ctx, num)
	}, func(code string, err error) {
		if seq != p.seq {
			return
		}
		p.phoneSpin.Stop()
		p.phoneBtn.SetSensitive(true)
		if err != nil {
			p.phoneErr.SetText(fmt.Sprintf(i18n.T("Não foi possível gerar o código: %s"), friendlyErr(err)))
			p.phoneErr.SetVisible(true)
			return
		}
		p.code.SetText(code)
		p.codeFor.SetText(fmt.Sprintf(i18n.T("Código para %s"), num))
		p.left.SetVisibleChildName("code")
	})
}

// setQR desenha o código (vazio = aguardando).
func (p *pairView) setQR(code string) {
	if code == "" {
		p.qrPic.SetPaintable(nil)
		p.qrStk.SetVisibleChildName("wait")
		return
	}
	if tex := qrTexture(code, 264); tex != nil {
		p.qrPic.SetPaintable(tex)
		p.qrStk.SetVisibleChildName("qr")
	}
}

// qrTexture renderiza o QR em módulos nítidos (sem interpolação borrada).
func qrTexture(code string, side int) *gdk.MemoryTexture {
	q, err := qrcode.New(code, qrcode.Medium)
	if err != nil {
		return nil
	}
	q.DisableBorder = true
	bm := q.Bitmap()
	n := len(bm)
	if n == 0 {
		return nil
	}
	scale := side / n
	if scale < 1 {
		scale = 1
	}
	px := n * scale
	buf := make([]byte, px*px*4)
	for y := 0; y < px; y++ {
		for x := 0; x < px; x++ {
			o := (y*px + x) * 4
			if bm[y/scale][x/scale] {
				buf[o], buf[o+1], buf[o+2] = 0x12, 0x1b, 0x21
			} else {
				buf[o], buf[o+1], buf[o+2] = 255, 255, 255
			}
			buf[o+3] = 255
		}
	}
	return gdk.NewMemoryTexture(px, px, gdk.MemoryR8G8B8A8, glib.NewBytes(buf), uint(px*4))
}
