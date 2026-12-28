package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/diamondburned/gotk4/pkg/cairo"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"whats-go/internal/anim"
	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

// fillContent acrescenta ao balão o corpo específico do tipo da mensagem.
func (cv *chatView) fillContent(r *msgRow, bubble *gtk.Box) {
	m := &r.m
	ex := parseExtra(m.Extra)
	if ex.Pending {
		// mensagem ainda não decifrada: o celular reenvia depois
		ov := gtk.NewOverlay()
		l := wrapped("", "msg-text", "dim")
		l.SetMaxWidthChars(cv.maxChars)
		l.SetMarkup("<i>" + escape(i18n.T("Aguardando esta mensagem. Isso pode levar algum tempo.")) + "</i>" + metaSpace(m))
		ov.SetChild(l)
		ov.AddOverlay(cv.meta(r))
		bubble.Append(ov)
		return
	}
	if m.IsViewOnceMedia() {
		cv.viewOnceBox(r, bubble) // viewonce.go
		return
	}
	switch m.Type {
	case model.TypeText:
		if ex.Invite != nil && ex.Invite.Code != "" {
			cv.inviteBox(r, bubble, ex.Invite)
			break
		}
		if ex.Link != nil && (ex.Link.URL != "" || ex.Link.Title != "") {
			bubble.Append(cv.linkCard(m, ex.Link))
		}
		bubble.Append(cv.textWithMeta(r, m.Text))
	case model.TypeImage, model.TypeVideo, model.TypeGIF:
		media := cv.mediaBox(r)
		if m.Text != "" {
			bubble.Append(media)
			cap := cv.textWithMeta(r, m.Text)
			gtk.BaseWidget(cap).AddCSSClass("caption")
			bubble.Append(underWidth(media, cap))
		} else {
			ov := gtk.NewOverlay()
			ov.SetChild(media)
			foot := cv.meta(r)
			foot.AddCSSClass("media-footer")
			foot.SetMarginEnd(0)
			ov.AddOverlay(foot)
			bubble.Append(ov)
		}
	case model.TypeSticker:
		// horário sobreposto ao canto da figurinha (ou do marcador), não solto abaixo
		ov := gtk.NewOverlay()
		sb := cv.stickerBox(r, ex)
		gtk.BaseWidget(sb).SetHAlign(gtk.AlignStart)
		ov.SetChild(sb)
		foot := cv.meta(r)
		foot.AddCSSClass("sticker-footer")
		foot.SetHAlign(gtk.AlignEnd)
		foot.SetVAlign(gtk.AlignEnd)
		foot.SetMarginEnd(4)
		foot.SetMarginBottom(4)
		ov.AddOverlay(foot)
		ov.SetHAlign(gtk.AlignStart)
		bubble.Append(ov)
	case model.TypeVoice, model.TypeAudio:
		bubble.Append(cv.voiceBox(r))
	case model.TypeDocument:
		doc := cv.docBox(r)
		bubble.Append(doc)
		if m.Text != "" {
			bubble.Append(underWidth(doc, cv.textWithMeta(r, m.Text)))
		} else {
			bubble.Append(metaRow(cv.meta(r)))
		}
	case model.TypeLocation:
		cv.locationBox(r, bubble, ex)
	case model.TypeContact:
		cv.contactBox(r, bubble)
	case model.TypePoll:
		cv.pollBox(r, bubble)
	case model.TypeEvent:
		cv.eventBox(r, bubble) // events.go
	case model.TypeRevoked:
		txt := "🚫 Esta mensagem foi apagada"
		if m.FromMe {
			txt = "🚫 Você apagou esta mensagem"
		}
		ov := gtk.NewOverlay()
		l := wrapped("", "msg-text")
		l.SetMarkup(escape(i18n.T(txt)) + metaSpace(m))
		ov.SetChild(l)
		ov.AddOverlay(cv.meta(r))
		bubble.Append(ov)
	default:
		ov := gtk.NewOverlay()
		l := wrapped("", "msg-text", "dim")
		l.SetMaxWidthChars(cv.maxChars)
		txt := i18n.T("Esta mensagem não é suportada neste aplicativo. Veja no celular.")
		if m.Type == model.TypeUnsupported && strings.TrimSpace(m.Text) != "" {
			txt = i18n.Stored(m.Text) // ex.: visualização única, explicado pelo backend
		}
		l.SetMarkup("<i>" + escape(txt) + "</i>" + metaSpace(m))
		ov.SetChild(l)
		ov.AddOverlay(cv.meta(r))
		bubble.Append(ov)
	}
}

func metaRow(meta *gtk.Box) *gtk.Box {
	row := hbox(0)
	row.Append(spacer())
	row.Append(meta)
	row.SetMarginTop(2)
	return row
}

// --- imagem / vídeo / gif ----------------------------------------------------

// underWidth prende child (legenda, transcrição) à largura natural de ref (a mídia, o
// documento ou o tocador logo acima): o texto quebra e cresce para baixo em vez de alargar
// o balão. A área sem rolagem não repassa a largura do texto ao balão; a altura só dá para
// medir com o estilo aplicado, isto é, depois de entrar na janela.
func underWidth(ref, child gtk.Widgetter) *gtk.ScrolledWindow {
	sw := gtk.NewScrolledWindow()
	sw.SetPolicy(gtk.PolicyExternal, gtk.PolicyNever)
	sw.SetChild(child)
	c := gtk.BaseWidget(child)
	c.ConnectRealize(func() {
		_, w, _, _ := gtk.BaseWidget(ref).Measure(gtk.OrientationHorizontal, -1)
		_, h, _, _ := c.Measure(gtk.OrientationVertical, w)
		sw.SetSizeRequest(-1, h)
	})
	return sw
}

func (cv *chatView) mediaBox(r *msgRow) gtk.Widgetter {
	m := &r.m
	w, h := fitSize(m.Width, m.Height, 300, 330, 140)
	pic := gtk.NewPicture()
	pic.SetContentFit(gtk.ContentFitCover)
	pic.SetCanShrink(true)
	pic.SetSizeRequest(w, h)
	pic.SetHAlign(gtk.AlignStart)
	downloaded := m.Type == model.TypeImage && fileExists(m.MediaPath)
	var tex gdk.Paintabler
	if downloaded {
		if t := fileTexture(m.MediaPath, w, h); t != nil {
			tex = t
		}
	}
	if tex == nil {
		if t := thumbTexture(m.Thumb, true); t != nil {
			tex = t
		}
	}
	if tex != nil {
		pic.SetPaintable(tex)
	}
	ov := gtk.NewOverlay()
	ov.SetChild(pic)
	ov.SetOverflow(gtk.OverflowHidden)
	ov.AddCSSClass("media-pic")
	ov.SetHAlign(gtk.AlignStart)
	switch m.Type {
	case model.TypeVideo, model.TypeGIF:
		play := vbox(0, "play-overlay")
		play.SetHAlign(gtk.AlignCenter)
		play.SetVAlign(gtk.AlignCenter)
		ic := icon("media-playback-start-symbolic", 26)
		ic.SetVExpand(true)
		play.Append(ic)
		ov.AddOverlay(play)
		if m.Type == model.TypeGIF {
			b := label("GIF", "media-badge")
			b.SetHAlign(gtk.AlignStart)
			b.SetVAlign(gtk.AlignStart)
			ov.AddOverlay(b)
		} else if m.Duration > 0 {
			d := hbox(4, "media-dur")
			d.Append(icon("camera-video-symbolic", 14))
			d.Append(label(duration(m.Duration)))
			d.SetHAlign(gtk.AlignStart)
			d.SetVAlign(gtk.AlignEnd)
			ov.AddOverlay(d)
		}
	case model.TypeImage:
		if !downloaded {
			ov.AddOverlay(cv.dlPill(m))
		}
	}
	if (m.Type == model.TypeVideo || m.Type == model.TypeGIF) && cv.dl[m.ID] != dlNone {
		ov.AddOverlay(cv.dlPill(m))
	}
	clickable(ov, func() { cv.openMedia(r) })
	return ov
}

// dlPill é a pílula sobre a mídia: baixar (tamanho), baixando (girando) ou erro.
func (cv *chatView) dlPill(m *model.Message) gtk.Widgetter {
	p := hbox(6, "dl-pill")
	switch cv.dl[m.ID] {
	case dlBusy:
		sp := gtk.NewSpinner()
		sp.SetSizeRequest(18, 18)
		sp.Start()
		p.Append(sp)
		p.Append(label(i18n.T("Baixando…")))
		p.AddCSSClass("busy")
	case dlError:
		p.Append(icon("view-refresh-symbolic", 16))
		p.Append(label(i18n.T("Tentar de novo")))
		p.AddCSSClass("error")
		p.SetTooltipText(i18n.T("Não foi possível baixar. Clique para tentar de novo."))
	default:
		p.Append(icon(iconDownload, 16))
		if s := humanSize(m.FileSize); s != "" {
			p.Append(label(s))
		}
	}
	p.SetHAlign(gtk.AlignCenter)
	p.SetVAlign(gtk.AlignCenter)
	p.SetCanTarget(false)
	return p
}

// openMedia baixa (se preciso) e abre a mídia no visualizador ou no app padrão.
func (cv *chatView) openMedia(r *msgRow) {
	m := r.m
	if fileExists(m.MediaPath) {
		cv.a.showMedia(&m, m.MediaPath)
		return
	}
	cv.download(&m, func(path string) {
		m.MediaPath = path
		cv.a.showMedia(&m, path)
	})
}

// download chama Backend.DownloadMedia fora da thread principal. O estado (baixando/erro)
// fica em cv.dl e aparece na linha; done só roda se a conversa ainda é a mesma.
func (cv *chatView) download(m *model.Message, done func(string)) {
	chat, id := m.ChatJID, m.ID
	if cv.dl[id] == dlBusy {
		return
	}
	a := cv.a
	cv.dl[id] = dlBusy
	cv.rebuildID(id)
	inBackground(func() (string, error) {
		ctx, cancel := context.WithTimeout(a.ctx, 3*time.Minute)
		defer cancel()
		p, err := a.be.DownloadMedia(ctx, chat, id)
		if err == nil && !fileExists(p) {
			err = fs.ErrNotExist
		}
		return p, err
	}, func(path string, err error) {
		if cv.jid != chat {
			return
		}
		if err != nil {
			cv.dl[id] = dlError
			cv.rebuildID(id)
			a.showError("baixar a mídia", err)
			return
		}
		delete(cv.dl, id)
		if r := cv.byID[id]; r != nil && r.m.MediaPath != path {
			r.m.MediaPath = path
			cv.rebuildID(id)
		} else {
			cv.rebuildID(id)
		}
		if done != nil {
			done(path)
		}
	})
}

func (cv *chatView) stickerBox(r *msgRow, ex msgExtra) gtk.Widgetter {
	m := &r.m
	const side = 150
	pic := gtk.NewPicture()
	pic.SetContentFit(gtk.ContentFitContain)
	pic.SetSizeRequest(side, side)
	pic.SetCanShrink(true)
	// imagem a mostrar: o arquivo (WebP) ou, para Lottie, a conversão em cache
	img := m.MediaPath
	if ex.Lottie {
		img = animWebPFor(m.MediaPath, true)
		if img == "" && fileExists(m.MediaPath) {
			id := m.ID
			cv.a.convertLottie(m.MediaPath, func() { cv.rebuildID(id) }, nil)
		}
	}
	// animada sem o arquivo ainda (histórico): a miniatura aparece já e o arquivo vem para animar
	if (ex.Animated || ex.Lottie) && !fileExists(m.MediaPath) {
		cv.autoDownload(m)
	}
	var tex gdk.Paintabler
	fromFile := false
	if fileExists(img) {
		if t := fileTexture(img, side, side); t != nil {
			tex, fromFile = t, true
		}
	}
	if tex == nil {
		if t := thumbTexture(m.Thumb, false); t != nil {
			tex = t
		}
	}
	var w gtk.Widgetter
	if tex != nil {
		pic.SetPaintable(tex)
		// animada: o animador toca quando estiver visível (anim.go); senão, fica o 1º quadro
		if fromFile {
			if p := animWebPFor(img, false); p != "" {
				cv.a.anim.attach(pic, p, side, cv.scroll, nil)
			}
		}
		if ex.Lottie && !fromFile && anim.RendererMissing() {
			pic.SetTooltipText(anim.ErrNoRenderer.Error())
		}
		w = pic
	} else {
		// sem imagem: marcador e download automático (pequeno)
		ph := vbox(4, "sticker-placeholder")
		ph.SetSizeRequest(side, side)
		ic := icon(iconSticker, 48, "dim")
		ic.SetVExpand(true)
		ic.SetVAlign(gtk.AlignEnd)
		ph.Append(ic)
		txt := "Figurinha"
		if ex.Lottie || ex.Animated {
			txt = "Figurinha animada"
		}
		l := label(i18n.T(txt), "dim")
		l.SetXAlign(0.5)
		l.SetVExpand(true)
		l.SetVAlign(gtk.AlignStart)
		ph.Append(l)
		if !fileExists(m.MediaPath) {
			cv.autoDownload(m)
		}
		w = ph
	}
	if !ex.Sound {
		return w
	}
	// figurinha com som: só toca com o clique (chega muda, como no celular)
	ov := gtk.NewOverlay()
	ov.SetChild(w)
	b := gtk.NewButtonFromIconName(iconSound)
	b.AddCSSClass("flat")
	b.AddCSSClass("sticker-sound")
	b.SetHAlign(gtk.AlignStart)
	b.SetVAlign(gtk.AlignEnd)
	b.ConnectClicked(func() { cv.toggleStickerSound(r) })
	r.sound = b
	cv.syncSound(r)
	ov.AddOverlay(b)
	return ov
}

// --- som da figurinha ------------------------------------------------------------

// stickerSound é o som de figurinha tocando (ou sendo baixado) na conversa aberta.
type stickerSound struct {
	id      string
	stop    func()
	loading bool
}

func (cv *chatView) toggleStickerSound(r *msgRow) {
	id, chat := r.m.ID, r.m.ChatJID
	if s := cv.sound; s != nil && s.id == id {
		cv.stopSound()
		return
	}
	cv.stopSound()
	cv.stopAudio() // um som por vez: para a mensagem de voz que estiver tocando
	a := cv.a
	sb, ok := a.be.(model.Stickers)
	if !ok || a.o.Media == nil {
		a.toast.show(i18n.T("Reprodução de áudio indisponível nesta versão"))
		return
	}
	st := &stickerSound{id: id, loading: true}
	cv.sound = st
	cv.syncSoundID(id)
	inBackground(func() (string, error) {
		ctx, cancel := context.WithTimeout(a.ctx, time.Minute)
		defer cancel()
		return sb.StickerSound(ctx, chat, id)
	}, func(p string, err error) {
		if cv.sound != st { // parado ou trocado no meio do download
			return
		}
		if err == nil {
			st.stop, err = a.o.Media.Play(p, 0, 1, func() {
				coreglib.IdleAdd(func() {
					if cv.sound == st {
						cv.sound = nil
						cv.syncSoundID(id)
					}
				})
			})
		}
		if err != nil {
			cv.sound = nil
			cv.syncSoundID(id)
			a.toast.show(fmt.Sprintf(i18n.T("Não foi possível tocar o som da figurinha: %s"), friendlyErr(err)))
			return
		}
		st.loading = false
		cv.syncSoundID(id)
	})
}

// stopSound para o som de figurinha (troca de conversa, outro áudio, clique de novo).
func (cv *chatView) stopSound() {
	s := cv.sound
	if s == nil {
		return
	}
	cv.sound = nil
	if s.stop != nil {
		s.stop()
	}
	cv.syncSoundID(s.id)
}

func (cv *chatView) syncSoundID(id string) {
	if r := cv.byID[id]; r != nil {
		cv.syncSound(r)
	}
}

// syncSound mostra no botão o estado: tocar, baixando ou parar.
func (cv *chatView) syncSound(r *msgRow) {
	b := r.sound
	if b == nil {
		return
	}
	s := cv.sound
	switch {
	case s != nil && s.id == r.m.ID && s.loading:
		sp := gtk.NewSpinner()
		sp.SetSizeRequest(16, 16)
		sp.Start()
		b.SetChild(sp)
		b.SetTooltipText(i18n.T("Baixando o som…"))
		setAccessibleLabel(b, i18n.T("Parar o som da figurinha"))
	case s != nil && s.id == r.m.ID:
		b.SetIconName(iconStop)
		b.AddCSSClass("playing")
		b.SetTooltipText(i18n.T("Parar o som"))
		setAccessibleLabel(b, i18n.T("Parar o som da figurinha"))
	default:
		b.SetIconName(iconSound)
		b.RemoveCSSClass("playing")
		b.SetTooltipText(i18n.T("Tocar o som da figurinha"))
		setAccessibleLabel(b, i18n.T("Tocar o som da figurinha"))
	}
}

// autoDownload baixa figurinhas visíveis em segundo plano (no máximo 2 por vez,
// uma tentativa por mensagem na sessão da conversa).
func (cv *chatView) autoDownload(m *model.Message) {
	if cv.autoDL[m.ID] || len(m.MediaMeta) == 0 && cv.a.o.Tools != nil {
		return
	}
	cv.autoDL[m.ID] = true
	chat, id := m.ChatJID, m.ID
	a := cv.a
	a.bg.Add(1)
	go func() {
		defer a.bg.Done()
		a.dlSem <- struct{}{}
		defer func() { <-a.dlSem }()
		if a.ctx.Err() != nil {
			return
		}
		ctx, cancel := context.WithTimeout(a.ctx, time.Minute)
		defer cancel()
		_, _ = a.be.DownloadMedia(ctx, chat, id) // o backend avisa por EvMessageChanged
	}()
}

// --- voz e áudio ---------------------------------------------------------------

type voiceUI struct {
	play     *gtk.Button
	wave     *gtk.DrawingArea
	dur      *gtk.Label
	speed    *gtk.Button
	speedTxt *inkText // "1×", "1,5×": centrado pela tinta, como os contadores
	progress *float64 // separado: a função de desenho não pode capturar widgets
	total    int
}

type audioState struct {
	chat, id string
	path     string
	stop     func()
	started  time.Time
	offset   float64 // segundos já tocados antes do último play
	speed    float64
	dur      float64
	playing  bool
	tick     coreglib.SourceHandle
}

func (cv *chatView) voiceBox(r *msgRow) gtk.Widgetter {
	m := &r.m
	v := &voiceUI{total: m.Duration, progress: new(float64)}
	r.voice = v
	outer := vbox(0, "voice")
	if m.Type == model.TypeAudio && m.FileName != "" {
		fn := ellipsized(m.FileName, "doc-name")
		fn.SetMarginBottom(2)
		outer.Append(fn)
	}
	row := hbox(8)
	if m.Type == model.TypeVoice {
		av := newAvatar(46)
		jid, name := m.SenderJID, m.SenderName
		if m.FromMe {
			jid, name = cv.a.be.SelfJID(), i18n.T("Você")
		}
		path := ""
		if c, _ := cv.a.st.Chat(jid); c != nil {
			path = c.AvatarPath
		}
		av.set(cv.a, jid, cv.a.senderName(jid, name), path)
		avo := gtk.NewOverlay()
		avo.SetChild(av.box)
		mic := icon(iconMic, 14, "voice-avatar-mic")
		mic.SetHAlign(gtk.AlignEnd)
		mic.SetVAlign(gtk.AlignEnd)
		avo.AddOverlay(mic)
		if !m.FromMe {
			if isGroupJID(m.ChatJID) {
				clickable(avo, func() { cv.a.showPerson(jid, name) })
			}
			row.Append(avo)
		} else {
			defer row.Append(avo)
		}
	} else {
		ic := vbox(0, "avatar", "av3")
		ic.SetSizeRequest(46, 46)
		ic.SetVAlign(gtk.AlignCenter)
		hp := icon("audio-headphones-symbolic", 22)
		hp.SetVExpand(true)
		hp.AddCSSClass("white")
		ic.Append(hp)
		row.Append(ic)
	}
	v.play = gtk.NewButtonFromIconName("media-playback-start-symbolic")
	v.play.AddCSSClass("flat")
	v.play.AddCSSClass("play-btn")
	v.play.SetVAlign(gtk.AlignCenter)
	v.play.SetTooltipText(i18n.T("Reproduzir"))
	setAccessibleLabel(v.play, i18n.T("Reproduzir"))
	switch cv.dl[m.ID] {
	case dlBusy:
		sp := gtk.NewSpinner()
		sp.Start()
		v.play.SetChild(sp)
		v.play.SetSensitive(false)
		v.play.SetTooltipText(i18n.T("Baixando…"))
	case dlError:
		v.play.SetIconName("view-refresh-symbolic")
		v.play.SetTooltipText(i18n.T("Não foi possível baixar. Clique para tentar de novo."))
		setAccessibleLabel(v.play, i18n.T("Tentar baixar de novo"))
	}
	v.play.ConnectClicked(func() { cv.togglePlay(r) })
	row.Append(v.play)

	col := vbox(2)
	col.SetVAlign(gtk.AlignCenter)
	v.wave = gtk.NewDrawingArea()
	v.wave.SetContentWidth(190)
	v.wave.SetContentHeight(28)
	wf := m.Waveform
	accent := cv.a.theme.pal.Accent
	if m.FromMe {
		accent = cv.a.theme.pal.OutWave
	}
	prog := v.progress
	v.wave.SetDrawFunc(func(da *gtk.DrawingArea, cr *cairo.Context, w, h int) {
		drawWave(da, cr, w, h, wf, *prog, accent)
	})
	seek := gtk.NewGestureClick()
	seek.ConnectPressed(func(n int, x, y float64) {
		if w := v.wave.Width(); w > 0 {
			cv.seek(r, x/float64(w))
		}
	})
	v.wave.AddController(seek)
	col.Append(v.wave)
	bot := hbox(4)
	v.dur = label(duration(m.Duration), "voice-dur")
	bot.Append(v.dur)
	bot.Append(spacer())
	bot.Append(cv.meta(r))
	col.Append(bot)
	row.Append(col)

	v.speedTxt = newInkText()
	v.speedTxt.setText("1×") // i18n: não traduz
	v.speed = gtk.NewButton()
	v.speed.SetChild(v.speedTxt.da)
	v.speed.SetTooltipText(i18n.T("Velocidade de reprodução"))
	v.speed.AddCSSClass("flat")
	v.speed.AddCSSClass("speed-btn")
	v.speed.SetVAlign(gtk.AlignCenter)
	v.speed.SetVisible(false)
	v.speed.ConnectClicked(func() { cv.cycleSpeed(r) })
	row.Append(v.speed)
	outer.Append(row)

	// estado de reprodução atual (a linha pode ter sido refeita)
	if st := cv.audio; st != nil && st.id == m.ID {
		cv.syncVoice(v, st)
	}

	// transcrição
	if m.Transcript != "" {
		t := wrapped(m.Transcript, "transcript")
		t.SetSelectable(true)
		outer.Append(underWidth(row, t))
	} else {
		// voz e também arquivo de áudio: áudio encaminhado chega sem a marca de mensagem de voz
		tb := gtk.NewButtonWithLabel(i18n.T("Transcrever"))
		tb.AddCSSClass("flat")
		tb.AddCSSClass("link-btn")
		tb.SetHAlign(gtk.AlignStart)
		if cv.trBusy[m.ID] { // a linha pode ser refeita no meio (download concluído)
			tb.SetSensitive(false)
			tb.SetLabel(i18n.T("Transcrevendo…"))
		}
		tb.ConnectClicked(func() { cv.transcribe(r) })
		outer.Append(tb)
	}
	return outer
}

// drawWave desenha as barras da forma de onda; a parte já tocada fica na cor de destaque.
func drawWave(da *gtk.DrawingArea, cr *cairo.Context, w, h int, wf []byte, progress float64, accentHex string) {
	fg := da.Color()
	var acc gdk.RGBA = gdk.NewRGBA(0, 0.6, 0.5, 1)
	acc.Parse(accentHex)
	n := len(wf)
	bars := w / 4
	if bars < 8 {
		bars = 8
	}
	for i := 0; i < bars; i++ {
		v := 0.25
		if n > 0 {
			v = float64(wf[i*n/bars]) / 100
		}
		if v < 0.12 {
			v = 0.12
		}
		bh := v * float64(h-2)
		x := float64(i)*4 + 1
		y := (float64(h) - bh) / 2
		if float64(i)/float64(bars) < progress {
			cr.SetSourceRGBA(float64(acc.Red()), float64(acc.Green()), float64(acc.Blue()), 1)
		} else {
			cr.SetSourceRGBA(float64(fg.Red()), float64(fg.Green()), float64(fg.Blue()), 0.38)
		}
		roundRect(cr, x, y, 2.4, bh, 1.2)
		cr.Fill()
	}
}

func roundRect(cr *cairo.Context, x, y, w, h, r float64) {
	if h < 2*r {
		r = h / 2
	}
	cr.NewSubPath()
	cr.Arc(x+w-r, y+r, r, -1.5708, 0)
	cr.Arc(x+w-r, y+h-r, r, 0, 1.5708)
	cr.Arc(x+r, y+h-r, r, 1.5708, 3.14159)
	cr.Arc(x+r, y+r, r, 3.14159, 4.71239)
	cr.ClosePath()
}

func (cv *chatView) togglePlay(r *msgRow) {
	st := cv.audio
	if st != nil && st.id == r.m.ID {
		if st.playing {
			cv.pauseAudio()
		} else {
			cv.startAudio(st.offset)
		}
		return
	}
	cv.stopAudio()
	cv.stopSound()
	if cv.a.o.Media == nil {
		cv.a.toast.show(i18n.T("Reprodução de áudio indisponível nesta versão"))
		return
	}
	m := r.m
	begin := func(path string) {
		if path == "" || cv.jid != m.ChatJID {
			return
		}
		cv.audio = &audioState{chat: m.ChatJID, id: m.ID, path: path, speed: 1, dur: float64(max(m.Duration, 1))}
		cv.startAudio(0)
	}
	if fileExists(m.MediaPath) {
		begin(m.MediaPath)
		return
	}
	cv.download(&m, begin)
}

func (cv *chatView) startAudio(offset float64) {
	st := cv.audio
	if st == nil {
		return
	}
	if offset >= st.dur {
		offset = 0
	}
	if st.stop != nil {
		st.stop()
		st.stop = nil
	}
	id := st.id
	stop, err := cv.a.o.Media.Play(st.path, offset, st.speed, func() {
		coreglib.IdleAdd(func() {
			if cv.audio != nil && cv.audio.id == id && cv.audio.playing {
				cv.audio.playing = false
				cv.audio.offset = 0
				cv.audio.stop = nil
				cv.stopTick()
				cv.updateVoice()
			}
		})
	})
	if err != nil {
		cv.a.toast.show(fmt.Sprintf(i18n.T("Erro ao tocar áudio: %s"), err.Error()))
		return
	}
	st.stop = stop
	st.offset = offset
	st.started = time.Now()
	st.playing = true
	cv.stopTick()
	st.tick = coreglib.TimeoutAdd(100, func() bool {
		cv.updateVoice()
		return true
	})
	cv.updateVoice()
}

func (cv *chatView) position() float64 {
	st := cv.audio
	if st == nil {
		return 0
	}
	if !st.playing {
		return st.offset
	}
	return min(st.dur, st.offset+time.Since(st.started).Seconds()*st.speed)
}

func (cv *chatView) pauseAudio() {
	st := cv.audio
	if st == nil || !st.playing {
		return
	}
	st.offset = cv.position()
	st.playing = false
	if st.stop != nil {
		st.stop()
		st.stop = nil
	}
	cv.stopTick()
	cv.updateVoice()
}

func (cv *chatView) stopTick() {
	if cv.audio != nil && cv.audio.tick != 0 {
		coreglib.SourceRemove(cv.audio.tick)
		cv.audio.tick = 0
	}
}

func (cv *chatView) stopAudio() {
	if cv.audio == nil {
		return
	}
	if cv.audio.stop != nil {
		cv.audio.stop()
	}
	cv.stopTick()
	old := cv.audio
	cv.audio = nil
	if r := cv.byID[old.id]; r != nil && r.voice != nil {
		*r.voice.progress = 0
		r.voice.play.SetIconName("media-playback-start-symbolic")
		r.voice.dur.SetText(duration(r.voice.total))
		r.voice.speed.SetVisible(false)
		r.voice.wave.QueueDraw()
	}
}

func (cv *chatView) seek(r *msgRow, frac float64) {
	if cv.audio == nil || cv.audio.id != r.m.ID {
		cv.togglePlay(r)
		return
	}
	pos := frac * cv.audio.dur
	if cv.audio.playing {
		cv.startAudio(pos)
	} else {
		cv.audio.offset = pos
		cv.updateVoice()
	}
}

func (cv *chatView) cycleSpeed(r *msgRow) {
	st := cv.audio
	if st == nil || st.id != r.m.ID {
		return
	}
	switch st.speed {
	case 1:
		st.speed = 1.5
	case 1.5:
		st.speed = 2
	default:
		st.speed = 1
	}
	if st.playing {
		cv.startAudio(cv.position())
	} else {
		cv.updateVoice()
	}
}

func (cv *chatView) updateVoice() {
	st := cv.audio
	if st == nil {
		return
	}
	if r := cv.byID[st.id]; r != nil && r.voice != nil {
		cv.syncVoice(r.voice, st)
	}
}

func (cv *chatView) syncVoice(v *voiceUI, st *audioState) {
	pos := cv.position()
	*v.progress = pos / st.dur
	if st.playing {
		v.play.SetIconName("media-playback-pause-symbolic")
	} else {
		v.play.SetIconName("media-playback-start-symbolic")
	}
	v.dur.SetText(duration(int(pos + 0.5)))
	v.speed.SetVisible(true)
	speed := fmt.Sprintf("%g×", st.speed) // i18n: não traduz
	if !i18n.English() {
		speed = strings.Replace(speed, ".", ",", 1)
	}
	v.speedTxt.setText(speed)
	v.wave.QueueDraw()
}

// setTranscribing marca a transcrição em andamento e refaz a linha: o estado fica em cv, e não
// no botão, porque a linha é refeita quando o download do áudio termina.
func (cv *chatView) setTranscribing(chat, id string, on bool) {
	if cv.jid != chat || cv.trBusy[id] == on {
		return
	}
	if on {
		cv.trBusy[id] = true
	} else {
		delete(cv.trBusy, id)
	}
	if i := cv.indexOf(id); i >= 0 {
		cv.rebuild(i)
	}
}

func (cv *chatView) transcribe(r *msgRow) {
	chat, id := r.m.ChatJID, r.m.ID
	if cv.trBusy[id] {
		return
	}
	a := cv.a
	cv.setTranscribing(chat, id, true)
	inBackground(func() (string, error) {
		ctx, cancel := context.WithTimeout(a.ctx, 5*time.Minute)
		defer cancel()
		text, err := a.be.Transcribe(ctx, chat, id)
		if err != nil && a.upd.modelMissing() {
			err = errNoSpeechModel
		}
		return text, err
	}, func(text string, err error) {
		if err == errNoSpeechModel {
			cv.setTranscribing(chat, id, false)
			a.upd.offerModel()
			return
		}
		if err != nil {
			a.toast.show(fmt.Sprintf(i18n.T("Não foi possível transcrever: %s"), err.Error()))
			cv.setTranscribing(chat, id, false)
			return
		}
		// o backend grava no store e emite EvMessageChanged; garante a atualização mesmo assim
		if cv.jid == chat {
			delete(cv.trBusy, id)
			if row := cv.byID[id]; row != nil {
				if row.m.Transcript == "" {
					row.m.Transcript = text
				}
				if i := cv.indexOf(id); i >= 0 {
					cv.rebuild(i)
				}
			}
		}
	})
}

// --- documento ---------------------------------------------------------------

func docKind(name, mime string) (ext, class string) {
	e := strings.TrimPrefix(strings.ToLower(filepath.Ext(name)), ".")
	switch {
	case e == "pdf" || strings.Contains(mime, "pdf"):
		return "PDF", "pdf"
	case e == "xls" || e == "xlsx" || e == "csv" || e == "ods":
		return strings.ToUpper(e), "xls"
	case e == "doc" || e == "docx" || e == "odt" || e == "txt":
		return strings.ToUpper(e), "doc"
	case e == "zip" || e == "rar" || e == "7z" || e == "gz":
		return strings.ToUpper(e), "zip"
	case e != "" && len(e) <= 4:
		return strings.ToUpper(e), ""
	}
	return i18n.T("ARQ"), ""
}

func (cv *chatView) docBox(r *msgRow) gtk.Widgetter {
	m := &r.m
	box := hbox(10, "doc-box")
	ext, cls := docKind(m.FileName, m.Mime)
	badge := newInkText("doc-ext")
	badge.setText(ext)
	if cls != "" {
		badge.da.AddCSSClass(cls)
	}
	badge.da.SetVAlign(gtk.AlignCenter)
	box.Append(badge.da)
	col := vbox(2)
	col.SetHExpand(true)
	col.SetVAlign(gtk.AlignCenter)
	name := label(orStr(m.FileName, i18n.T("Documento")), "doc-name")
	name.SetEllipsize(pango.EllipsizeMiddle)
	name.SetMaxWidthChars(32)
	name.SetWidthChars(18)
	col.Append(name)
	info := ext
	if s := humanSize(m.FileSize); s != "" {
		info += " • " + s
	}
	infoL := label(info, "doc-info")
	col.Append(infoL)
	box.Append(col)
	switch {
	case cv.dl[m.ID] == dlBusy:
		sp := gtk.NewSpinner()
		sp.SetSizeRequest(20, 20)
		sp.Start()
		box.Append(sp)
		info = i18n.T("Baixando…")
	case cv.dl[m.ID] == dlError:
		box.Append(icon("view-refresh-symbolic", 20, "danger"))
		info = i18n.T("Falha ao baixar — clique para tentar de novo")
	case fileExists(m.MediaPath):
		box.Append(icon("document-open-symbolic", 20, "dim"))
	default:
		box.Append(icon(iconDownload, 20, "dim"))
	}
	infoL.SetText(info)
	box.SetSizeRequest(270, -1)
	clickable(box, func() {
		mm := r.m
		if fileExists(mm.MediaPath) {
			cv.a.openExternal(mm.MediaPath)
			return
		}
		cv.download(&mm, func(p string) { cv.a.openExternal(p) })
	})
	return box
}

// saveMediaAs baixa (se preciso) e copia a mídia para onde o usuário escolher.
func (cv *chatView) saveMediaAs(m *model.Message) {
	mm := *m
	save := func(src string) {
		if src == "" {
			return
		}
		d := gtk.NewFileDialog()
		d.SetTitle(i18n.T("Salvar como…"))
		name := mm.FileName
		if name == "" {
			name = filepath.Base(src)
		}
		d.SetInitialName(name)
		d.Save(context.Background(), &cv.a.win.Window, func(res gio.AsyncResulter) {
			f, err := d.SaveFinish(res)
			if err != nil || f == nil {
				return
			}
			dst := f.Path()
			go func() {
				err := copyFile(src, dst)
				coreglib.IdleAdd(func() {
					if err != nil {
						cv.a.toast.show(fmt.Sprintf(i18n.T("Erro ao salvar: %s"), err.Error()))
					} else {
						cv.a.toast.show(fmt.Sprintf(i18n.T("Salvo em %s"), dst))
					}
				})
			}()
		})
	}
	if fileExists(mm.MediaPath) {
		save(mm.MediaPath)
		return
	}
	cv.download(&mm, save)
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// --- localização, contato e enquete ---------------------------------------------

func (cv *chatView) locationBox(r *msgRow, bubble *gtk.Box, ex msgExtra) {
	m := &r.m
	bubble.AddCSSClass("media")
	pic := gtk.NewPicture()
	pic.SetContentFit(gtk.ContentFitCover)
	pic.SetCanShrink(true)
	pic.SetSizeRequest(270, 150)
	if t := thumbTexture(m.Thumb, false); t != nil {
		pic.SetPaintable(t)
	}
	ov := gtk.NewOverlay()
	ov.SetChild(pic)
	ov.SetOverflow(gtk.OverflowHidden)
	ov.AddCSSClass("media-pic")
	pin := icon("mark-location-symbolic", 30, "danger")
	pin.SetHAlign(gtk.AlignCenter)
	pin.SetVAlign(gtk.AlignCenter)
	if len(m.Thumb) == 0 {
		ov.AddOverlay(pin)
	}
	if ex.Live {
		lv := hbox(4, "media-badge", "live")
		lv.Append(icon("mark-location-symbolic", 12))
		lv.Append(label(i18n.T("Ao vivo")))
		lv.SetHAlign(gtk.AlignStart)
		lv.SetVAlign(gtk.AlignStart)
		ov.AddOverlay(lv)
	}
	bubble.Append(ov)
	txt := vbox(1)
	txt.SetMarginStart(6)
	txt.SetMarginEnd(6)
	txt.SetMarginTop(4)
	if ex.Name != "" {
		n := wrapped(ex.Name, "loc-name")
		n.SetMaxWidthChars(34)
		txt.Append(n)
	}
	if ex.Address != "" {
		ad := wrapped(ex.Address, "loc-addr")
		ad.SetMaxWidthChars(38)
		txt.Append(ad)
	}
	if ex.Live {
		txt.Append(label(i18n.T("Localização em tempo real"), "loc-name"))
	}
	if ex.Name == "" && ex.Address == "" {
		txt.Append(label(fmt.Sprintf("%.5f, %.5f", ex.Lat, ex.Lng), "loc-addr"))
	}
	if strings.TrimSpace(m.Text) != "" {
		c := wrapped(m.Text, "msg-text")
		c.SetMaxWidthChars(38)
		c.SetSelectable(true)
		txt.Append(c)
	}
	txt.Append(metaRow(cv.meta(r)))
	bubble.Append(txt)
	url := fmt.Sprintf("https://www.openstreetmap.org/?mlat=%.6f&mlon=%.6f#map=17/%.6f/%.6f", ex.Lat, ex.Lng, ex.Lat, ex.Lng)
	clickable(ov, func() { cv.a.openURI(url) })
	ov.SetTooltipText(i18n.T("Abrir no mapa"))
}

var reTel = regexp.MustCompile(`(?m)^TEL[^:]*:(.+)$`)

func (cv *chatView) contactBox(r *msgRow, bubble *gtk.Box) {
	m := &r.m
	var ex struct {
		Contacts []struct{ Name, Vcard string } `json:"contacts"`
	}
	_ = json.Unmarshal([]byte(m.Extra), &ex)
	card := vbox(4, "contact-card")
	name, phone := i18n.T("Contato"), ""
	if len(ex.Contacts) > 0 {
		name = ex.Contacts[0].Name
		if mm := reTel.FindStringSubmatch(ex.Contacts[0].Vcard); mm != nil {
			phone = strings.TrimSpace(mm[1])
		}
	}
	if len(ex.Contacts) > 1 {
		name = fmt.Sprintf(i18n.N(len(ex.Contacts)-1, "%s e mais %d contato", "%s e mais %d contatos"), name, len(ex.Contacts)-1)
	}
	row := hbox(10)
	av := newAvatar(42)
	av.set(cv.a, "contact:"+name, name, "")
	row.Append(av.box)
	col := vbox(1)
	col.SetVAlign(gtk.AlignCenter)
	col.Append(label(name, "loc-name"))
	if phone != "" {
		col.Append(label(phone, "loc-addr"))
	}
	row.Append(col)
	row.SetSizeRequest(240, -1)
	card.Append(row)
	card.Append(metaRow(cv.meta(r)))
	bubble.Append(card)
	if phone != "" {
		digits := strings.Map(func(c rune) rune {
			if c >= '0' && c <= '9' {
				return c
			}
			return -1
		}, phone)
		sep := hbox(0, "card-sep")
		bubble.Append(sep)
		b := gtk.NewButtonWithLabel(i18n.T("Conversar"))
		b.AddCSSClass("flat")
		b.AddCSSClass("card-btn")
		jid := digits + "@s.whatsapp.net"
		b.ConnectClicked(func() {
			_ = cv.a.st.EnsureChat(jid, name, false)
			cv.a.sidebar.chatChanged(jid, false)
			cv.a.openChat(jid, nil)
		})
		bubble.Append(b)
	}
}

// inviteBox é o cartão do convite de grupo recebido por mensagem, com o botão de entrar.
func (cv *chatView) inviteBox(r *msgRow, bubble *gtk.Box, iv *inviteInfo) {
	m := &r.m
	card := vbox(4, "contact-card")
	row := hbox(10)
	av := newAvatar(42)
	av.set(cv.a, "invite:"+iv.Group, iv.Name, "")
	row.Append(av.box)
	col := vbox(1)
	col.SetVAlign(gtk.AlignCenter)
	col.Append(label(iv.Name, "loc-name"))
	col.Append(label(i18n.T("Convite de grupo"), "loc-addr"))
	row.Append(col)
	row.SetSizeRequest(240, -1)
	card.Append(row)
	if iv.Caption != "" {
		card.Append(underWidth(row, cv.textWithMeta(r, iv.Caption)))
	} else {
		card.Append(metaRow(cv.meta(r)))
	}
	bubble.Append(card)
	ex := cv.a.ex()
	if m.FromMe || ex == nil {
		return
	}
	bubble.Append(hbox(0, "card-sep"))
	b := gtk.NewButtonWithLabel(i18n.T("Entrar no grupo"))
	b.AddCSSClass("flat")
	b.AddCSSClass("card-btn")
	bubble.Append(b)
	if iv.Exp > 0 && iv.Exp < time.Now().Unix() {
		b.SetLabel(i18n.T("Convite expirado"))
		b.SetSensitive(false)
		return
	}
	group, by, code, exp, name := iv.Group, m.SenderJID, iv.Code, iv.Exp, iv.Name
	b.ConnectClicked(func() {
		b.SetSensitive(false)
		inBackground(func() (string, error) {
			ctx, cancel := cv.a.opCtx(60 * time.Second)
			defer cancel()
			return ex.JoinGroupInvite(ctx, group, by, code, exp)
		}, func(jid string, err error) {
			b.SetSensitive(true)
			if err != nil {
				cv.a.showError("entrar no grupo", err)
				return
			}
			cv.a.openOrCreate(jid, name, true)
		})
	})
}

type pollData struct {
	Options []struct {
		Name   string   `json:"name"`
		Voters []string `json:"voters"`
	} `json:"options"`
	Max int `json:"max"`
}

// vote marca/desmarca a opção name da enquete m (como um clique na opção).
func (cv *chatView) vote(m *model.Message, name string) {
	var p pollData
	_ = json.Unmarshal([]byte(m.Extra), &p)
	self := cv.a.be.SelfJID()
	var mine []string
	voted := false
	for _, o := range p.Options {
		for _, v := range o.Voters {
			if v == self {
				mine = append(mine, o.Name)
				voted = voted || o.Name == name
			}
		}
	}
	var sel []string
	if voted {
		for _, n := range mine {
			if n != name {
				sel = append(sel, n)
			}
		}
	} else if p.Max == 1 {
		sel = []string{name}
	} else {
		sel = append(append(sel, mine...), name)
	}
	chat, id := m.ChatJID, m.ID
	cv.a.run("votar", func() error { return cv.a.be.VotePoll(chat, id, sel) })
}

func (cv *chatView) pollBox(r *msgRow, bubble *gtk.Box) {
	m := &r.m
	var p pollData
	_ = json.Unmarshal([]byte(m.Extra), &p)
	box := vbox(2)
	box.SetSizeRequest(280, -1)
	t := wrapped(m.Text, "poll-title")
	t.SetMaxWidthChars(40)
	box.Append(t)
	hint := "Selecione uma opção"
	if p.Max != 1 {
		hint = "Selecione uma ou mais opções"
	}
	box.Append(label(i18n.T(hint), "poll-hint"))
	total := 0
	for _, o := range p.Options {
		total += len(o.Voters)
	}
	self := cv.a.be.SelfJID()
	var mine []string
	for _, o := range p.Options {
		for _, v := range o.Voters {
			if v == self {
				mine = append(mine, o.Name)
			}
		}
	}
	for _, o := range p.Options {
		opt := vbox(4, "poll-option")
		row := hbox(10)
		chk := vbox(0, "poll-check")
		chk.SetVAlign(gtk.AlignCenter)
		voted := false
		for _, n := range mine {
			if n == o.Name {
				voted = true
			}
		}
		if voted {
			chk.AddCSSClass("on")
		}
		row.Append(chk)
		n := wrapped(o.Name, "poll-option-name")
		n.SetHExpand(true)
		row.Append(n)
		row.Append(label(fmt.Sprint(len(o.Voters)), "poll-count"))
		opt.Append(row)
		bar := gtk.NewProgressBar()
		bar.AddCSSClass("poll")
		if total > 0 {
			bar.SetFraction(float64(len(o.Voters)) / float64(total))
		}
		bar.SetMarginStart(26)
		opt.Append(bar)
		name, mm := o.Name, *m
		clickable(opt, func() { cv.vote(&mm, name) })
		box.Append(opt)
	}
	votes := i18n.T("Nenhum voto")
	if total > 0 {
		votes = fmt.Sprintf(i18n.N(total, "%d voto", "%d votos"), total)
	}
	foot := hbox(0)
	foot.Append(label(votes, "poll-hint"))
	foot.Append(spacer())
	foot.Append(cv.meta(r))
	foot.SetMarginTop(4)
	box.Append(foot)
	bubble.Append(box)
}

// --- abrir externamente ------------------------------------------------------

func (a *App) openExternal(path string) {
	if path == "" {
		return
	}
	l := gtk.NewFileLauncher(gio.NewFileForPath(path))
	l.Launch(context.Background(), &a.win.Window, func(res gio.AsyncResulter) {
		if err := l.LaunchFinish(res); err != nil {
			a.toast.show(fmt.Sprintf(i18n.T("Não foi possível abrir: %s"), err.Error()))
		}
	})
}

func (a *App) openURI(uri string) {
	gtk.NewURILauncher(uri).Launch(context.Background(), &a.win.Window, nil)
}
