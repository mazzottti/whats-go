package ui

import (
	"os"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

// Visualização única (ver internal/model/viewonce.go). O balão é só um cartão, sem miniatura:
// a recebida abre no visualizador uma vez (ao fechar, o arquivo é apagado e o cartão diz
// "Aberta"); com "Rever mensagens de visualização única" ligada, abre quantas vezes quiser. A
// minha só mostra o cartão, como no celular. Áudio: o cartão pede para ouvir no celular.

func viewOnceAudio(t model.MsgType) bool { return t == model.TypeVoice || t == model.TypeAudio }

// viewOnceKeep diz se a chave de rever está ligada (Configurações › Privacidade).
func (a *App) viewOnceKeep() bool { return a.settingOn(model.SetViewOnceKeep, false) }

// viewOnceBox desenha o cartão da mensagem de visualização única.
func (cv *chatView) viewOnceBox(r *msgRow, bubble *gtk.Box) {
	m := &r.m
	opened := m.ViewOnceOpened()
	canOpen := !m.FromMe && !opened && !viewOnceAudio(m.Type)
	card := hbox(10, "vo-card")
	card.Append(viewOnceBadge(opened))
	col := vbox(1)
	col.SetHExpand(true)
	col.SetVAlign(gtk.AlignCenter)
	title := i18n.Stored(model.ViewOnceLabel(m.Type))
	if opened {
		title = i18n.T("Aberta")
	}
	tl := ellipsized(title, "vo-title")
	tl.SetXAlign(0)
	col.Append(tl)
	if !m.FromMe && !opened && viewOnceAudio(m.Type) {
		sl := wrapped(i18n.T("Ouça no celular"), "vo-sub", "dim")
		sl.SetXAlign(0)
		col.Append(sl)
	}
	card.Append(col)
	card.Append(cv.meta(r))
	if opened {
		card.AddCSSClass("opened")
	}
	if canOpen {
		clickable(card, func() { cv.openViewOnce(r) })
	}
	bubble.Append(card)
}

// viewOnceBadge é o círculo tracejado com "1" (aberta: só o círculo).
func viewOnceBadge(opened bool) gtk.Widgetter {
	b := vbox(0, "vo-badge")
	b.SetHAlign(gtk.AlignCenter)
	b.SetVAlign(gtk.AlignCenter)
	if opened {
		b.AddCSSClass("opened")
		return b
	}
	n := label("1", "vo-badge-n")
	n.SetHExpand(true)
	n.SetVExpand(true)
	n.SetHAlign(gtk.AlignCenter)
	n.SetVAlign(gtk.AlignCenter)
	b.Append(n)
	return b
}

// openViewOnce abre a mensagem no visualizador, que baixa se preciso.
func (cv *chatView) openViewOnce(r *msgRow) {
	m := r.m
	if m.FromMe || m.ViewOnceOpened() || viewOnceAudio(m.Type) {
		return
	}
	cv.a.showMedia(&m, m.MediaPath)
}

// viewOnceShown roda quando o visualizador mostra a mensagem: sem a chave de rever, marca
// como aberta (o arquivo é apagado ao sair dela, em viewOnceLeave).
func (v *viewer) viewOnceShown(path string) {
	m := v.m
	if !m.IsViewOnceMedia() || m.FromMe || v.a.viewOnceKeep() {
		return
	}
	v.voPath = path
	op, ok := v.a.be.(model.ViewOnceOpener)
	if !ok {
		return
	}
	a := v.a
	inBackground(func() (struct{}, error) {
		ctx, cancel := a.opCtx(30 * time.Second)
		defer cancel()
		return struct{}{}, op.MarkViewOnceOpened(ctx, m.ChatJID, m.ID)
	}, func(_ struct{}, err error) {
		if err != nil {
			a.showError("marcar a mensagem como aberta", err)
		}
	})
}

// viewOnceLeave apaga o arquivo da visualização única que estava aberta (fechar ou trocar).
func (v *viewer) viewOnceLeave() {
	if v.voPath == "" {
		return
	}
	v.release() // solta a textura e o vídeo antes de apagar
	_ = os.Remove(v.voPath)
	v.voPath = ""
}

// buildViewOnce põe em Configurações › Privacidade a chave de rever as mensagens de
// visualização única (só deste computador; nada muda para quem enviou).
func (s *settingsUI) buildViewOnce(a *App, box *gtk.Box) {
	s.voKeep = newSwitch(a.viewOnceKeep())
	box.Append(settingRow(i18n.T("Rever mensagens de visualização única"),
		i18n.T("Fotos e vídeos de visualização única que você receber podem ser abertos mais de uma vez neste computador. Quem enviou continua vendo a mensagem como de visualização única."),
		s.voKeep))
	s.bindSwitch(a, s.voKeep, model.SetViewOnceKeep, nil)
}
