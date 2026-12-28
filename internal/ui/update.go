package ui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

// Atualização pelo próprio app: consulta diária, faixa no topo da lista de conversas,
// instalação com progresso e reinício, e o modelo de transcrição. Sem Options.Updater, a.upd é nil
// e nada disto aparece. Tudo roda na thread principal, menos as chamadas ao model.Updater.

const (
	updateFirst = 5000          // ms depois de a janela abrir até a primeira consulta
	updateEvery = 5 * time.Hour // com o app aberto: nova consulta quando a janela ganha o foco
	updateRetry = time.Hour     // consulta automática que falhou: espera antes de tentar de novo

	// sem instalação pelo app, é aqui que o modelo é baixado à mão
	releasesPage = "https://github.com/mazzottti/whats-go/releases/latest"
)

type updates struct {
	a       *App
	up      model.Updater
	restart func()           // substituível no autoteste
	openURI func(uri string) // idem

	ready    bool // já passou o atraso da abertura
	checking bool
	manual   bool // a consulta em curso foi pedida: o erro aparece
	checked  bool // já houve resposta nesta abertura
	opened   bool // a consulta da abertura já foi pedida
	lastTry  time.Time
	checkErr string

	avail  *model.Update
	can    bool   // CanInstall
	hidden string // versão dispensada até a próxima abertura
	appErr string
	done   bool // versão nova já no disco: falta reiniciar

	modelSeen bool // já se sabe se o modelo está instalado
	noModel   bool // o modelo de transcrição não está instalado
	modelErr  string

	job *updateJob // uma instalação por vez (o app ou o modelo)
	bar *taskCard  // faixa na lista de conversas; criada no primeiro aviso
}

// updateJob é o download e a instalação em curso. O progresso chega de outra thread.
type updateJob struct {
	model       bool
	cancel      context.CancelFunc
	done, total atomic.Int64
	queued      atomic.Bool // já há uma atualização de tela marcada
}

// installing diz se o download acabou e o instalador do sistema assumiu.
func (j *updateJob) installing() bool {
	t := j.total.Load()
	return t > 0 && j.done.Load() >= t
}

func (j *updateJob) progress(done, total int64) {
	j.done.Store(done)
	if total > 0 {
		j.total.Store(total)
	}
}

func (j *updateJob) text() string {
	d, t := j.done.Load(), j.total.Load()
	switch {
	case j.installing():
		return i18n.T("Instalando: o sistema vai pedir a sua senha.")
	case d <= 0:
		return i18n.T("Baixando…")
	case t > 0:
		return fmt.Sprintf(i18n.T("Baixando: %s de %s"), humanSize(d), humanSize(t))
	}
	return fmt.Sprintf(i18n.T("Baixando: %s"), humanSize(d))
}

// frac é a fração baixada; fracPulse sem tamanho conhecido.
func (j *updateJob) frac() float64 {
	if t := j.total.Load(); t > 0 {
		return min(float64(j.done.Load())/float64(t), 1)
	}
	return fracPulse
}

// foundUpdate é a versão achada na última consulta, guardada para o aviso voltar na próxima
// abertura mesmo sem rede. Só vale para o programa que a consultou (From).
type foundUpdate struct {
	model.Update
	From string
}

func (a *App) setUpdater(up model.Updater) {
	if a.upd != nil && a.upd.bar != nil {
		a.sidebar.box.Remove(a.upd.bar.box)
	}
	a.upd = nil
	if up != nil {
		a.upd = &updates{a: a, up: up, restart: a.restart, openURI: a.openURI}
	}
}

// start marca a primeira consulta. As seguintes acontecem quando a janela ganha o foco
// (App.onActiveChanged), sem temporizador.
func (u *updates) start() {
	if u == nil {
		return
	}
	coreglib.TimeoutAdd(updateFirst, func() {
		u.ready = true
		u.auto()
	})
}

func (u *updates) busy() bool { return u.job != nil || u.done }

func (u *updates) last() time.Time {
	n, _ := strconv.ParseInt(u.a.setting(model.SetUpdateLast, "0"), 10, 64)
	return time.Unix(n, 0)
}

// auto faz a consulta automática, se estiver ligada: sempre ao abrir o app e, com ele aberto,
// de novo a cada updateEvery.
func (u *updates) auto() {
	if u == nil || !u.ready || u.checking || u.busy() || !u.a.settingOn(model.SetUpdateCheck, true) {
		return
	}
	if !u.opened {
		u.opened = true
		u.check(false)
		return
	}
	if age := time.Since(u.last()); age >= 0 && age < updateEvery {
		return
	}
	if time.Since(u.lastTry) >= updateRetry {
		u.check(false)
	}
}

// restoreFound traz de volta a versão achada na última consulta.
func (u *updates) restoreFound() {
	var f foundUpdate
	s := u.a.setting(model.SetUpdateFound, "")
	if s == "" || json.Unmarshal([]byte(s), &f) != nil || f.Version == "" || f.From != u.a.o.Version {
		return
	}
	inBackground(func() (bool, error) { return u.up.CanInstall(), nil }, func(can bool, _ error) {
		if u.avail == nil && !u.busy() {
			u.avail, u.can = &f.Update, can
			u.refresh()
		}
	})
}

// check consulta a última versão. manual: pedida em Sobre, com o erro à vista.
func (u *updates) check(manual bool) {
	if u.busy() {
		return
	}
	u.manual = u.manual || manual
	if u.checking {
		u.refresh()
		return
	}
	u.checking, u.checkErr, u.lastTry = true, "", time.Now()
	u.refresh()
	var can bool
	inBackground(func() (*model.Update, error) {
		ctx, cancel := u.a.opCtx(30 * time.Second)
		defer cancel()
		v, err := u.up.Check(ctx)
		if v != nil {
			can = u.up.CanInstall()
		}
		return v, err
	}, func(v *model.Update, err error) {
		manual := u.manual
		u.checking, u.manual = false, false
		if err != nil {
			log.Printf("atualização: consulta: %v", err)
			if manual {
				u.checkErr = updateErr(err)
			} else if u.avail == nil {
				u.restoreFound() // sem rede: o aviso da versão já achada antes continua
			}
			u.refresh()
			return
		}
		u.checked = true
		found := ""
		if v != nil {
			b, _ := json.Marshal(foundUpdate{*v, u.a.o.Version})
			found = string(b)
		}
		u.a.setSettingQuiet(model.SetUpdateLast, strconv.FormatInt(time.Now().Unix(), 10))
		u.a.setSettingQuiet(model.SetUpdateFound, found)
		if !u.busy() { // uma instalação começada durante a consulta continua com a versão dela
			u.avail, u.can = v, can
		}
		u.refresh()
	})
}

// updateErr descreve o erro; friendlyErr toma números como 404 por mídia vencida.
func updateErr(err error) string {
	s := friendlyErr(err)
	if s == i18n.T("a mídia não está mais disponível no servidor") {
		s = i18n.T(err.Error())
	}
	r, n := utf8.DecodeRuneInString(s) // aqui o motivo é uma frase à parte, com maiúscula
	return string(unicode.ToUpper(r)) + s[n:]
}

// install instala a versão achada; sem permissão para isso, abre a página dela.
func (u *updates) install() {
	v := u.avail
	if v == nil || u.busy() {
		return
	}
	if !u.can {
		u.openURI(v.Page)
		return
	}
	u.appErr = ""
	u.run(false, v.Size, func(ctx context.Context, progress func(done, total int64)) error {
		return u.up.Install(ctx, v, progress)
	})
}

func (u *updates) installModel() {
	if u.busy() {
		return
	}
	if !u.can {
		u.openURI(releasesPage)
		return
	}
	u.modelErr = ""
	u.run(true, 0, u.up.InstallModel)
}

func (u *updates) run(isModel bool, size int64, fn func(context.Context, func(done, total int64)) error) {
	// fora de a.ctx: sair do app não pode interromper o instalador no meio
	ctx, cancel := context.WithCancel(context.Background())
	j := &updateJob{model: isModel, cancel: cancel}
	j.total.Store(size)
	u.job = j
	u.refresh()
	inBackground(func() (struct{}, error) {
		return struct{}{}, fn(ctx, func(done, total int64) {
			j.progress(done, total)
			if j.queued.CompareAndSwap(false, true) {
				coreglib.TimeoutAdd(200, func() {
					j.queued.Store(false)
					if u.job == j {
						u.refresh()
					}
				})
			}
		})
	}, func(_ struct{}, err error) {
		canceled := errors.Is(err, model.ErrUpdateCanceled) || ctx.Err() != nil
		cancel()
		u.job = nil
		msg := ""
		if err != nil && !canceled {
			log.Printf("atualização: instalação: %v", err)
			msg = updateErr(err)
		}
		if isModel {
			u.modelErr = msg
			if err == nil {
				u.noModel = false
				u.a.toast.show(i18n.T("Modelo instalado: a transcrição já funciona"))
				u.a.autoTranscribe()
			}
		} else {
			u.appErr = msg
			u.done = err == nil
		}
		u.refresh()
		if !isModel && err == nil && !u.a.unsent() {
			u.restart()
		}
	})
}

// cancelJob interrompe o download; depois que o instalador assume, só ele cancela.
func (u *updates) cancelJob() {
	if u.job != nil && !u.job.installing() {
		u.job.cancel()
	}
}

// unsent diz se há texto, anexo ou gravação que o reinício perderia.
func (a *App) unsent() bool {
	c := a.chat.composer
	if strings.TrimSpace(c.text()) != "" || len(c.drafts) > 0 || c.recStop != nil {
		return true
	}
	if d := a.dlg.attach; d != nil && !d.closed {
		return true
	}
	t := a.dlg.tasks
	return t != nil && t.detail != nil && strings.TrimSpace(t.detail.grow.text()) != ""
}

// --- modelo de transcrição ------------------------------------------------------------

var errNoSpeechModel = errors.New("o modelo de transcrição não está instalado")

// modelMissing pode ser chamado de qualquer goroutine (nunca da thread principal).
// Um modelo posto à mão na pasta de dados também vale: a transcrição o acha (media.WhisperModel).
func (u *updates) modelMissing() bool {
	if u == nil || u.up.ModelInstalled() {
		return false
	}
	if t, ok := u.a.o.Tools.(interface{ WhisperModel() (string, error) }); ok && u.a.o.Tools != nil {
		if _, err := t.WhisperModel(); err == nil {
			return false
		}
	}
	return true
}

// loadModel confere o modelo ao abrir as configurações.
func (u *updates) loadModel() {
	if u == nil {
		return
	}
	var can bool
	inBackground(func() (bool, error) {
		can = u.up.CanInstall()
		return u.modelMissing(), nil
	}, func(missing bool, _ error) {
		u.noModel, u.can, u.modelSeen = missing, can, true
		u.refresh()
	})
}

// offerModel oferece o modelo a quem mandou transcrever sem ele.
func (u *updates) offerModel() {
	if u.job != nil && u.job.model {
		u.a.showSettings("chats") // já está baixando: mostra o andamento
		return
	}
	u.a.confirm(i18n.T("Baixar o modelo de transcrição?"),
		i18n.T("Para transcrever áudios neste computador é preciso baixar o modelo (≈ 500 MB) uma única vez."),
		i18n.T("Baixar"), func() {
			u.a.showSettings("chats")
			// o loadModel de showSettings ainda não respondeu: confere aqui se dá para instalar
			inBackground(func() (bool, error) { return u.up.CanInstall(), nil }, func(can bool, _ error) {
				u.noModel, u.can = true, can
				u.installModel()
			})
		})
}

// --- telas --------------------------------------------------------------------------

const (
	fracNone  = -1
	fracPulse = -2
)

// taskCard mostra título, explicação, barra de progresso e até dois botões. É a faixa da lista
// de conversas, a linha de Sobre e a do modelo de transcrição.
type taskCard struct {
	box          *gtk.Box
	title, text  *gtk.Label
	bar          *gtk.ProgressBar
	acts         *gtk.Box
	act, alt     *gtk.Button
	close        *gtk.Button // só na faixa
	onAct, onAlt func()
}

// cardState é o que um taskCard mostra; texto vazio esconde a parte.
type cardState struct {
	title, text  string
	frac         float64
	act, alt     string
	onAct, onAlt func()
	off          bool // act visível, mas desligado
}

func newTaskCard(titleClass, textClass string, classes ...string) *taskCard {
	c := &taskCard{box: vbox(4, classes...)}
	c.title = wrapped("", titleClass)
	c.title.SetHExpand(true)
	c.box.Append(c.title)
	c.text = wrapped("", textClass)
	c.box.Append(c.text)
	c.bar = gtk.NewProgressBar()
	c.bar.AddCSSClass("poll")
	c.bar.SetPulseStep(0.15)
	c.box.Append(c.bar)
	c.acts = hbox(8, "card-acts")
	c.act = gtk.NewButton()
	c.act.AddCSSClass("primary")
	c.act.ConnectClicked(func() { c.onAct() })
	c.acts.Append(c.act)
	c.alt = gtk.NewButton()
	c.alt.AddCSSClass("secondary")
	c.alt.ConnectClicked(func() { c.onAlt() })
	c.acts.Append(c.alt)
	c.box.Append(c.acts)
	return c
}

func (c *taskCard) set(s cardState) {
	c.title.SetText(s.title)
	c.text.SetText(s.text)
	c.text.SetVisible(s.text != "")
	c.bar.SetVisible(s.frac != fracNone)
	if s.frac == fracPulse {
		c.bar.Pulse()
	} else if s.frac >= 0 {
		c.bar.SetFraction(s.frac)
	}
	setBtn := func(b *gtk.Button, text string) {
		b.SetVisible(text != "")
		if text != "" && b.Label() != text {
			b.SetLabel(text)
		}
	}
	setBtn(c.act, s.act)
	setBtn(c.alt, s.alt)
	c.act.SetSensitive(!s.off)
	c.onAct, c.onAlt = s.onAct, s.onAlt
	c.acts.SetVisible(s.act != "" || s.alt != "")
}

// running é o estado de uma instalação em curso.
func (u *updates) running(title string) cardState {
	s := cardState{title: title, text: u.job.text(), frac: u.job.frac()}
	// sem tamanho conhecido não dá para saber se o instalador já assumiu: não oferece cancelar
	if u.job.total.Load() > 0 && !u.job.installing() {
		s.alt, s.onAlt = i18n.T("Cancelar"), u.cancelJob
	}
	return s
}

// appState é o estado da atualização quando há versão nova (faixa e Sobre).
func (u *updates) appState() cardState {
	v := u.avail
	news := func() { u.openURI(v.Page) }
	s := cardState{frac: fracNone, act: i18n.T("Atualizar"), onAct: u.install,
		alt: i18n.T("Ver novidades"), onAlt: news, off: u.job != nil}
	switch {
	case u.done:
		return cardState{title: fmt.Sprintf(i18n.T("Whats-Go %s instalado"), v.Version), frac: fracNone,
			text: i18n.T("Há mensagem não enviada. Reinicie quando puder para usar a versão nova."),
			act:  i18n.T("Reiniciar"), onAct: func() { u.restart() }}
	case u.job != nil && !u.job.model:
		return u.running(fmt.Sprintf(i18n.T("Atualizando para a versão %s"), v.Version))
	case u.appErr != "":
		s.title, s.text = i18n.T("Não foi possível atualizar"), u.appErr
		s.act = i18n.T("Tentar de novo")
	default:
		s.title = fmt.Sprintf(i18n.T("Whats-Go %s disponível"), v.Version)
		if !u.can {
			s.act, s.alt = i18n.T("Baixar"), ""
		}
	}
	return s
}

// refresh redesenha a faixa e, se abertas, as configurações.
func (u *updates) refresh() {
	if u == nil {
		return
	}
	u.refreshBar()
	s := u.a.dlg.settings
	if s == nil || s.closed {
		return
	}
	if s.updCard != nil {
		s.updCard.set(u.aboutState())
	}
	offer := u.noModel || (u.job != nil && u.job.model)
	for _, c := range s.modelCards {
		c.box.SetVisible(offer)
		c.set(u.modelState())
	}
	if s.modelAbout != nil {
		s.modelAbout.box.SetVisible(offer || u.modelSeen)
		s.modelAbout.set(u.modelState())
	}
}

func (u *updates) refreshBar() {
	v := u.avail
	active := u.done || (u.job != nil && !u.job.model)
	show := v != nil && (active || (v.Version != u.hidden && v.Version != u.a.setting(model.SetUpdateSkip, "")))
	if !show {
		if u.bar != nil {
			u.bar.box.SetVisible(false)
		}
		return
	}
	if u.bar == nil {
		u.bar = newTaskCard("banner-title", "", "banner", "update-bar")
		u.bar.box.Remove(u.bar.title)
		head := hbox(4)
		head.Append(u.bar.title)
		u.bar.close = iconButton("window-close-symbolic", i18n.T("Dispensar"), u.dismissMenu)
		setAccessibleLabel(u.bar.close, i18n.T("Dispensar"))
		head.Append(u.bar.close)
		u.bar.box.Prepend(head)
		sb := u.a.sidebar
		sb.box.InsertChildAfter(u.bar.box, sb.banner)
	}
	u.bar.set(u.appState())
	u.bar.close.SetVisible(!active)
	u.bar.box.SetVisible(true)
}

func (u *updates) dismissItems() []menuItem {
	return []menuItem{
		{label: i18n.T("Agora não"), fn: func() {
			u.hidden = u.avail.Version
			u.refresh()
		}},
		{label: i18n.T("Não avisar desta versão"), fn: func() {
			u.a.setSettingQuiet(model.SetUpdateSkip, u.avail.Version)
			u.refresh()
		}},
	}
}

func (u *updates) dismissMenu() {
	b := u.bar.close
	u.a.popup(b, 0, float64(b.Height()), nil, u.dismissItems())
}

func (u *updates) aboutState() cardState {
	if u.avail != nil {
		s := u.appState()
		if u.job == nil && !u.done && u.appErr == "" {
			s.title = fmt.Sprintf(i18n.T("Versão %s disponível"), u.avail.Version)
			if n := humanSize(u.avail.Size); n != "" {
				s.text = fmt.Sprintf(i18n.T("Download de %s"), n)
			}
		}
		return s
	}
	s := cardState{title: i18n.T("Atualizações"), frac: fracNone, act: i18n.T("Procurar atualizações"),
		onAct: func() { u.check(true) }, off: u.checking || u.busy()}
	switch {
	case u.checking:
		s.title = i18n.T("Procurando atualizações…")
	case u.checkErr != "":
		s.title, s.text = i18n.T("Não foi possível procurar atualizações"), u.checkErr
	case u.checked:
		s.title = i18n.T("Você está na versão mais recente")
	}
	if last := u.last().Unix(); s.text == "" && last > 0 {
		s.text = fmt.Sprintf(i18n.T("Última consulta: %s"), fullDate(last))
	}
	return s
}

func (u *updates) modelState() cardState {
	if u.job != nil && u.job.model {
		return u.running(i18n.T("Modelo de transcrição"))
	}
	if !u.noModel {
		return cardState{title: i18n.T("Modelo de transcrição"), text: i18n.T("Instalado"), frac: fracNone}
	}
	s := cardState{title: i18n.T("Baixar modelo de transcrição (≈ 500 MB)"), text: i18n.T("Sem ele, os áudios não podem ser transcritos neste computador."),
		frac: fracNone, act: i18n.T("Baixar"), onAct: u.installModel, off: u.busy()}
	if u.modelErr != "" {
		s.title, s.text = i18n.T("Não foi possível instalar o modelo de transcrição"), u.modelErr
		s.act = i18n.T("Tentar de novo")
	}
	return s
}

// buildUpdates acrescenta a Sobre o estado da atualização, a chave da consulta automática e o estado
// do modelo de transcrição.
func (s *settingsUI) buildUpdates(a *App, box *gtk.Box) {
	if a.upd == nil {
		return
	}
	s.updCard = newTaskCard("set-title", "set-sub", "set-row")
	box.Append(s.updCard.box)
	s.updAuto = newSwitch(a.settingOn(model.SetUpdateCheck, true))
	row := settingRow(i18n.T("Procurar atualizações automaticamente"),
		i18n.T("Consulta o GitHub ao abrir e a cada 5 horas, sem enviar seus dados."), s.updAuto)
	box.Append(row)
	s.modelAbout = newModelCard(box)
	s.modelAbout.box.SetMarginBottom(16)
	s.bindSwitch(a, s.updAuto, model.SetUpdateCheck, func(on bool) {
		if on {
			a.upd.auto()
		}
	})
}

// newModelCard cria a linha do modelo de transcrição, escondida até se saber se ele está instalado.
func newModelCard(box *gtk.Box) *taskCard {
	c := newTaskCard("set-title", "set-sub", "set-row")
	c.box.SetVisible(false)
	box.Append(c.box)
	return c
}

// buildModel acrescenta a oferta do modelo de transcrição, que só aparece quando ele falta.
func (s *settingsUI) buildModel(a *App, box *gtk.Box) {
	if a.upd == nil {
		return
	}
	s.modelCards = append(s.modelCards, newModelCard(box))
}
