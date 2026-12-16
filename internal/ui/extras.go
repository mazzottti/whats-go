package ui

import (
	"context"
	"strings"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

// Recursos opcionais (model.Extras) e configurações persistidas (Store.Setting).

// ex devolve os recursos extras do backend, ou nil se ele não os oferece.
func (a *App) ex() model.Extras {
	e, _ := a.be.(model.Extras)
	return e
}

// opCtx: contexto para uma operação de rede pedida pelo usuário.
func (a *App) opCtx(d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(a.ctx, d)
}

// runThen é como run, mas chama done (na thread principal) se der certo.
func (a *App) runThen(action string, fn func() error, done func()) {
	a.bg.Add(1)
	go func() {
		defer a.bg.Done()
		err := fn()
		coreglib.IdleAdd(func() {
			if err != nil {
				a.showError(action, err)
				return
			}
			if done != nil {
				done()
			}
		})
	}()
}

// setting lê uma configuração (com cache em memória); def se não houver.
func (a *App) setting(key, def string) string {
	if a.settings == nil {
		a.settings = map[string]string{}
	}
	v, ok := a.settings[key]
	if !ok {
		v, _ = a.st.Setting(key)
		a.settings[key] = v
	}
	if v == "" {
		return def
	}
	return v
}

// settingOn lê uma configuração "1"/"0".
func (a *App) settingOn(key string, def bool) bool {
	d := "0"
	if def {
		d = "1"
	}
	return a.setting(key, d) == "1"
}

// setSetting grava a configuração no store e no cache.
func (a *App) setSetting(key, value string) {
	if a.setSettingQuiet(key, value) {
		a.dlg.settings.saved() // confirma no rodapé das configurações, se estiverem abertas
	}
}

// setSettingQuiet grava sem confirmar no rodapé (quem chama confirma depois, ou não é o usuário).
func (a *App) setSettingQuiet(key, value string) bool {
	if a.settings == nil {
		a.settings = map[string]string{}
	}
	if err := a.st.SetSetting(key, value); err != nil {
		a.showError("salvar a configuração", err)
		return false
	}
	a.settings[key] = value
	return true
}

func boolStr(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

// setTheme aplica e grava o tema ("", "light", "dark").
func (a *App) setTheme(v string) {
	a.setSetting(model.SetTheme, v)
	a.theme.forced = v
	a.theme.apply()
}

// setBubbleColor aplica e grava a cor do balão enviado ("" = verde, "blue" = azul escuro).
func (a *App) setBubbleColor(v string) {
	a.setSetting(model.SetBubbleColor, v)
	a.theme.bubble = v
	a.theme.apply()
}

// beep toca o som de notificação (bip do sistema); substituível no autoteste.
func (a *App) beep() {
	if a.beeper != nil {
		a.beeper()
		return
	}
	if d := gdk.DisplayGetDefault(); d != nil {
		d.Beep()
	}
}

// --- mensagens temporárias (cache por conversa) -----------------------------------

var ephemLabels = []struct {
	secs int
	name string
}{{0, "Desativadas"}, {86400, "24 horas"}, {604800, "7 dias"}, {7776000, "90 dias"}}

func ephemName(secs int) string {
	for _, e := range ephemLabels {
		if e.secs == secs {
			return i18n.T(e.name)
		}
	}
	return i18n.T("Ativadas")
}

// noteEphemeral guarda o temporizador conhecido da conversa e atualiza o cabeçalho.
func (a *App) noteEphemeral(jid string, secs int) {
	if len(a.ephem) > 512 {
		clear(a.ephem)
	}
	a.ephem[jid] = secs
	if a.chat.jid == jid {
		a.chat.refreshHeader()
	}
}

// wantEphemeral consulta (uma vez por sessão, em silêncio) o temporizador da conversa.
func (a *App) wantEphemeral(jid string) {
	ex := a.ex()
	if ex == nil || jid == "" {
		return
	}
	if _, ok := a.ephem[jid]; ok || a.ephemAsked[jid] {
		return
	}
	if len(a.ephemAsked) > 1024 {
		clear(a.ephemAsked)
	}
	a.ephemAsked[jid] = true
	a.bg.Add(1)
	go func() {
		defer a.bg.Done()
		ctx, cancel := a.opCtx(45 * time.Second)
		defer cancel()
		p, err := ex.ContactProfile(ctx, jid)
		coreglib.IdleAdd(func() {
			if err != nil || p == nil {
				a.quietErrors++
				return
			}
			a.noteEphemeral(jid, p.Ephemeral)
		})
	}()
}

// --- transcrição automática (uma por vez) -------------------------------------------

type trJob struct{ chat, id string }

// autoTranscribe enfileira as mensagens de voz recebidas sem transcrição da conversa aberta.
func (a *App) autoTranscribe() {
	if !a.settingOn(model.SetAutoTranscribe, false) || a.chat.jid == "" {
		return
	}
	jid := a.chat.jid
	a.trQueue = a.trQueue[:0]
	n := 0
	for i := len(a.chat.rows) - 1; i >= 0 && n < 10; i-- {
		m := &a.chat.rows[i].m
		if autoTranscribable(m) {
			a.trQueue = append(a.trQueue, trJob{jid, m.ID})
			n++
		}
	}
	a.pumpTranscribe()
}

// autoTranscribable: voz recebida, ou áudio encaminhado no formato de mensagem de voz (ogg/opus;
// o encaminhamento tira a marca de voz). Arquivos de música ficam só com o botão manual.
func autoTranscribable(m *model.Message) bool {
	if m.FromMe || m.Transcript != "" {
		return false
	}
	return m.Type == model.TypeVoice ||
		(m.Type == model.TypeAudio && m.Forwarded && strings.Contains(m.Mime, "ogg"))
}

func (a *App) pumpTranscribe() {
	if a.trRunning || len(a.trQueue) == 0 {
		return
	}
	j := a.trQueue[0]
	a.trQueue = a.trQueue[1:]
	if j.chat != a.chat.jid { // trocou de conversa: descarta
		a.pumpTranscribe()
		return
	}
	a.trRunning = true
	a.chat.setTranscribing(j.chat, j.id, true)
	inBackground(func() (string, error) {
		ctx, cancel := a.opCtx(5 * time.Minute)
		defer cancel()
		return a.be.Transcribe(ctx, j.chat, j.id)
	}, func(_ string, err error) {
		a.trRunning = false
		a.chat.setTranscribing(j.chat, j.id, false)
		if err != nil {
			a.quietErrors++
		}
		a.pumpTranscribe()
	})
}

// closeAuxWindows fecha os painéis da coluna esquerda (configurações, perfil, status,
// favoritas) e as janelas auxiliares abertas.
func (a *App) closeAuxWindows() {
	a.closePanels()
	main := objPtr(a.win)
	for _, w := range gtk.WindowListToplevels() {
		if win, ok := w.(*gtk.Window); ok && objPtr(win) != main && win.Visible() {
			a.closeWindow(win)
		}
	}
}
