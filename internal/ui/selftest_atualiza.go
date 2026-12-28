package ui

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"whats-go/internal/model"
)

// Autoteste da atualização pelo app (update.go), com o atualizador falso (demo/update.go).

// updHooks são os ganchos do atualizador falso.
type updHooks interface {
	model.Updater
	SetNext(v *model.Update)
	SetCanInstall(on bool)
	SetModel(on bool)
	Hold(on bool)
	FailNext(op string, err error)
	Calls(op string) int
}

var demoUpdate = &model.Update{Version: "9.8.7", Page: "https://github.com/mazzottti/whats-go/releases/tag/v9.8.7", Size: 62 << 20}

// demoUpdater devolve o atualizador falso do backend demo (nil fora dele).
func (a *App) demoUpdater() updHooks {
	b, ok := a.be.(interface{ Updater() model.Updater })
	if !ok {
		return nil
	}
	h, _ := b.Updater().(updHooks)
	return h
}

func (t *uiTest) atualiza() {
	a := t.a
	h := a.demoUpdater()
	if h == nil {
		t.do("atualização", func() { t.ok(false, "o backend demo não tem atualizador") })
		return
	}
	restarts, opened := 0, ""
	set := func(k, v string) {
		_ = a.st.SetSetting(k, v)
		delete(a.settings, k)
	}
	// reopen simula a abertura do app, já passado o atraso da primeira consulta
	reopen := func() {
		a.setUpdater(h)
		a.upd.restart = func() { restarts++ }
		a.upd.openURI = func(uri string) { opened = uri }
		a.upd.ready = true
		a.upd.auto()
	}
	stale := func() { set(model.SetUpdateLast, "0") }
	bar := func() *taskCard {
		if b := a.upd.bar; b != nil && b.box.Visible() {
			return b
		}
		return nil
	}
	has := func(text string) func() bool {
		return func() bool { b := bar(); return b != nil && labelHas(b.box, text) }
	}
	idle := func() bool { return !a.upd.checking && a.upd.job == nil }
	click := func(b *gtk.Button, what string) {
		t.ok(b != nil && b.Visible() && b.Sensitive(), "botão indisponível: "+what)
		if b != nil && b.Visible() && b.Sensitive() {
			b.Emit("clicked")
		}
	}
	barAct := func(what string) {
		if b := bar(); b != nil {
			t.ok(b.act.Label() == what, "botão da faixa: "+b.act.Label()+", esperado "+what)
			click(b.act, what)
		} else {
			t.ok(false, "sem faixa para clicar em "+what)
		}
	}
	n := 0

	t.do("atualização: sem atualizador, nada aparece", func() {
		for _, k := range []string{model.SetUpdateCheck, model.SetUpdateLast, model.SetUpdateSkip, model.SetUpdateFound} {
			set(k, "")
		}
		a.closePanels()
		a.setUpdater(nil)
		a.showSettings("about")
		s := a.dlg.settings
		t.ok(s != nil && s.updCard == nil && s.updAuto == nil && s.modelAbout == nil && len(s.modelCards) == 0, "Configurações mostram a atualização sem atualizador")
		a.closePanels()
	})
	t.do("atualização: consulta sem versão nova", func() {
		n = h.Calls("check")
		reopen()
		t.ok(a.upd.checking, "a consulta automática não começou")
	})
	t.wait("a consulta não terminou", 3000, func() bool { return idle() && a.upd.checked })
	t.do("atualização: sem versão nova não há aviso; consulta ao abrir e depois a cada 5 horas", func() {
		t.ok(bar() == nil && a.upd.bar == nil, "aviso sem versão nova")
		v, _ := a.st.Setting(model.SetUpdateLast)
		ts, _ := strconv.ParseInt(v, 10, 64)
		t.ok(time.Since(time.Unix(ts, 0)) < time.Minute, "instante da consulta não gravado: "+v)
		a.upd.auto()
		t.ok(!a.upd.checking && h.Calls("check") == n+1, "consultou de novo antes de 5 horas com o app aberto")
		set(model.SetUpdateLast, strconv.FormatInt(time.Now().Add(-6*time.Hour).Unix(), 10))
		a.upd.lastTry = time.Now().Add(-6 * time.Hour)
		a.upd.auto()
		t.ok(a.upd.checking, "não consultou de novo depois de 5 horas com o app aberto")
	})
	t.wait("a consulta das 5 horas não terminou", 3000, func() bool { return idle() })
	t.do("atualização: abrir o app consulta de novo; chave desligada não consulta", func() {
		reopen()
		t.ok(a.upd.checking, "abrir o app não consultou")
	})
	t.wait("a consulta da abertura não terminou", 3000, func() bool { return idle() })
	t.do("", func() {
		h.SetNext(demoUpdate)
		stale()
		set(model.SetUpdateCheck, "0")
		reopen()
		t.ok(!a.upd.checking, "consultou com a chave desligada")
		set(model.SetUpdateCheck, "")
	})

	// --- falha na consulta automática ---
	t.do("atualização: falha na consulta automática", func() {
		h.FailNext("check", errors.New("no such host"))
		reopen()
	})
	t.wait("a consulta com falha não terminou", 3000, func() bool { return idle() })
	t.do("atualização: a falha automática é silenciosa e espera para tentar de novo", func() {
		t.ok(a.upd.checkErr == "" && a.lastError == "" && bar() == nil, "a falha automática apareceu")
		a.upd.auto()
		t.ok(!a.upd.checking, "tentou de novo logo depois da falha")
	})

	// --- aviso e dispensa ---
	t.do("atualização: versão nova", reopen)
	t.wait("o aviso da versão nova não apareceu", 3000, has("Whats-Go 9.8.7 disponível"))
	t.do("atualização: aviso com Atualizar, Ver novidades e dispensar", func() {
		b := bar()
		if b == nil {
			return
		}
		t.ok(b.act.Label() == "Atualizar" && b.alt.Label() == "Ver novidades", "botões do aviso: "+b.act.Label()+", "+b.alt.Label())
		click(b.alt, "Ver novidades")
		t.ok(opened == demoUpdate.Page, "Ver novidades abriu "+opened)
		click(b.close, "Dispensar")
		t.ok(a.curPop != nil && labelHas(a.curPop, "Agora não") && labelHas(a.curPop, "Não avisar desta versão"), "menu de dispensar incompleto")
		a.closePopup()
		t.run(a.upd.dismissItems(), "Agora não")
		t.ok(bar() == nil, "Agora não deixou o aviso")
		n = h.Calls("check")
		reopen()
	})
	t.wait("o aviso não voltou na abertura seguinte", 3000, has("9.8.7"))
	t.do("atualização: não avisar desta versão", func() {
		t.ok(h.Calls("check") == n+1, "abrir o app de novo não consultou")
		t.run(a.upd.dismissItems(), "Não avisar desta versão")
		v, _ := a.st.Setting(model.SetUpdateSkip)
		t.ok(v == "9.8.7" && bar() == nil, "Não avisar desta versão: gravou "+v)
		stale()
		reopen()
	})
	t.wait("a consulta não achou a versão recusada", 3000, func() bool { return idle() && a.upd.avail != nil })
	t.do("atualização: a versão recusada não avisa; a seguinte avisa", func() {
		t.ok(bar() == nil, "a versão recusada voltou a avisar")
		set(model.SetUpdateSkip, "9.8.6")
		a.upd.refresh()
		t.ok(bar() != nil, "recusar uma versão escondeu outra")
	})

	// --- instalação ---
	t.do("atualização: Atualizar", func() {
		n = h.Calls("install")
		h.Hold(true)
		barAct("Atualizar")
	})
	t.wait("o progresso não apareceu", 4000, has("Baixando: 27,9 MB de 62,0 MB"))
	t.do("atualização: progresso, sem segunda instalação, cancelar o download", func() {
		b := bar()
		if b == nil {
			return
		}
		t.ok(b.bar.Visible() && b.bar.Fraction() > 0.4 && b.bar.Fraction() < 0.5, fmt.Sprintf("barra em %.2f", b.bar.Fraction()))
		t.ok(!b.act.Visible() && !b.close.Visible(), "a faixa oferece Atualizar ou dispensar durante a instalação")
		a.upd.install()
		a.upd.installModel()
		a.upd.check(true)
		t.ok(h.Calls("install") == n+1 && h.Calls("model") == 0 && !a.upd.checking, "começou outra instalação ou consulta")
		click(b.alt, "Cancelar")
	})
	t.wait("cancelar o download não voltou ao aviso", 3000, func() bool { return idle() && has("9.8.7 disponível")() })
	t.do("atualização: senha negada", func() {
		h.Hold(false)
		h.FailNext("install", model.ErrUpdateCanceled)
		barAct("Atualizar")
	})
	t.wait("não avisou que o sistema pede a senha", 5000, func() bool {
		return has("o sistema vai pedir a sua senha")() && !bar().alt.Visible()
	})
	t.wait("senha negada não voltou ao aviso", 3000, func() bool { return idle() && has("9.8.7 disponível")() })
	t.do("atualização: falha na instalação", func() {
		t.ok(a.upd.appErr == "" && a.lastError == "" && restarts == 0, "senha negada virou erro ou reinício")
		h.FailNext("install", errors.New("connection reset"))
		barAct("Atualizar")
	})
	t.wait("a falha não apareceu", 6000, func() bool {
		return idle() && has("Não foi possível atualizar")() && has("Falha de rede")()
	})
	t.do("atualização: tentar de novo, com texto não enviado", func() {
		t.ok(restarts == 0, "reiniciou depois da falha")
		a.openChat(stCarla, nil)
		a.chat.composer.setText("texto não enviado")
		barAct("Tentar de novo")
	})
	t.wait("com texto não enviado, não ofereceu o reinício", 6000, func() bool { return idle() && has("Whats-Go 9.8.7 instalado")() })
	t.do("atualização: reiniciar quando a pessoa quiser", func() {
		t.ok(restarts == 0, "reiniciou com texto não enviado")
		barAct("Reiniciar")
		t.ok(restarts == 1, "Reiniciar não pediu o reinício")
		a.chat.composer.setText("")
		a.closeChat()
		clear(a.chat.composer.drafts)
		a.chat.composer.draftOrd = nil
		reopen()
	})
	t.wait("o aviso não voltou", 3000, has("9.8.7 disponível"))
	t.do("atualização: instala até o fim", func() { barAct("Atualizar") })
	t.wait("instalar não pediu o reinício", 6000, func() bool { return restarts == 2 })

	// --- sistema que não instala pelo app ---
	t.do("atualização: sistema sem instalação pelo app", func() {
		h.SetCanInstall(false)
		reopen()
	})
	t.wait("o aviso não apareceu sem instalação pelo app", 3000, has("9.8.7 disponível"))
	t.do("atualização: o botão só abre a página", func() {
		opened, n = "", h.Calls("install")
		barAct("Baixar")
		t.ok(opened == demoUpdate.Page && h.Calls("install") == n && a.upd.job == nil, "Baixar não abriu só a página: "+opened)
		h.SetCanInstall(true)
	})

	// --- Sobre ---
	about := func() *taskCard {
		if s := a.dlg.settings; s != nil {
			return s.updCard
		}
		return nil
	}
	aboutHas := func(text string) func() bool {
		return func() bool { c := about(); return c != nil && labelHas(c.box, text) }
	}
	t.do("atualização: Sobre", func() {
		h.SetNext(nil)
		stale()
		set(model.SetUpdateCheck, "0")
		reopen()
		a.showSettings("about")
		s := a.dlg.settings
		if s == nil || s.updCard == nil || s.updAuto == nil {
			t.ok(false, "Sobre sem a atualização")
			return
		}
		t.ok(!s.updAuto.Active(), "a chave não mostra a consulta desligada")
		h.FailNext("check", errors.New("no such host"))
		t.ok(s.updCard.act.Label() == "Procurar atualizações", "botão de Sobre: "+s.updCard.act.Label())
		click(s.updCard.act, "Procurar atualizações")
		t.ok(!s.updCard.act.Sensitive(), "Procurar continua ligado durante a consulta")
	})
	t.wait("Sobre não mostrou a falha da consulta", 3000, func() bool {
		return aboutHas("Não foi possível procurar")() && aboutHas("Falha de rede")()
	})
	t.do("atualização: procurar de novo", func() { click(about().act, "Procurar atualizações") })
	t.wait("Sobre não disse que é a mais recente", 3000, aboutHas("Você está na versão mais recente"))
	t.do("atualização: a chave grava e, ligada, consulta", func() {
		h.SetNext(demoUpdate)
		stale()
		a.upd.lastTry = time.Time{}
		a.dlg.settings.updAuto.SetActive(true)
		v, _ := a.st.Setting(model.SetUpdateCheck)
		t.ok(v == "1", "ligar a chave gravou "+v)
	})
	t.wait("Sobre não mostrou a versão nova", 3000, func() bool {
		return aboutHas("Versão 9.8.7 disponível")() && aboutHas("62,0 MB")() && about().act.Label() == "Atualizar"
	})
	t.do("atualização: desligar a chave grava", func() {
		a.dlg.settings.updAuto.SetActive(false)
		v, _ := a.st.Setting(model.SetUpdateCheck)
		t.ok(v == "0", "desligar a chave gravou "+v)
		a.closePanels()
	})

	// --- modelo de transcrição ---
	var voice *model.Message
	model1 := func() *taskCard {
		if s := a.dlg.settings; s != nil && len(s.modelCards) == 2 {
			return s.modelCards[1] // Conversas; o primeiro é o de Idioma
		}
		return nil
	}
	sobre := func() *taskCard {
		if s := a.dlg.settings; s != nil && s.modelAbout != nil && s.modelAbout.box.Visible() {
			return s.modelAbout
		}
		return nil
	}
	instalado := func() bool {
		c := sobre()
		return c != nil && c.title.Text() == "Modelo de transcrição" && c.text.Text() == "Instalado" && !c.acts.Visible() && !c.bar.Visible()
	}
	t.do("modelo de transcrição: Sobre, instalado", func() {
		h.SetNext(nil)
		reopen()
		a.showSettings("about")
		t.ok(sobre() == nil, "Sobre diz o estado do modelo antes de saber")
	})
	t.wait("Sobre não mostrou o modelo como instalado", 3000, instalado)
	t.do("modelo de transcrição: Sobre, ausente", func() {
		a.closePanels()
		h.SetModel(false)
		a.showSettings("about")
	})
	t.wait("Sobre não ofereceu baixar o modelo", 3000, func() bool {
		c := sobre()
		return c != nil && labelHas(c.box, "≈ 500 MB") && c.act.Visible() && c.act.Label() == "Baixar"
	})
	t.do("modelo de transcrição: baixar em Sobre", func() {
		if c := sobre(); c != nil {
			click(c.act, "Baixar")
		}
	})
	t.wait("Sobre não mostrou o progresso do modelo", 4000, func() bool {
		c := sobre()
		return c != nil && c.bar.Visible() && labelHas(c.box, "Baixando: ")
	})
	t.wait("Sobre não passou a Instalado depois de baixar", 6000, func() bool { return idle() && h.ModelInstalled() && instalado() })
	t.do("modelo de transcrição: sem instalação pelo app", func() {
		a.closePanels()
		h.SetModel(false)
		h.SetCanInstall(false)
		opened, n = "", h.Calls("model")
		a.showSettings("about")
	})
	t.wait("Sobre não ofereceu o modelo sem instalação pelo app", 3000, func() bool { c := sobre(); return c != nil && c.act.Visible() && !a.upd.can })
	t.do("modelo de transcrição: o botão só abre a página", func() {
		if c := sobre(); c != nil {
			click(c.act, "Baixar")
		}
		t.ok(opened == releasesPage && h.Calls("model") == n, "Baixar o modelo não abriu só a página: "+opened)
		a.closePanels()
		h.SetModel(true)
		h.SetCanInstall(true)
	})
	t.do("modelo de transcrição: instalado, não é oferecido", func() {
		voice = t.find(model.TypeVoice, func(m *model.Message) bool { return m.Transcript == "" && !m.ViewOnce })
		t.ok(voice != nil, "sem mensagem de voz para transcrever")
		h.SetNext(nil)
		reopen()
		a.showSettings("chats")
	})
	t.add(300, func() {
		c := model1()
		t.ok(c != nil && !c.box.Visible(), "modelo instalado foi oferecido")
		a.closePanels()
		h.SetModel(false)
		if voice != nil {
			a.openChat(voice.ChatJID, voice)
		}
	})
	t.wait("a mensagem de voz não abriu", 4000, func() bool { return voice != nil && a.chat.byID[voice.ID] != nil })
	t.do("modelo de transcrição: transcrever sem ele", func() {
		if voice == nil || a.chat.byID[voice.ID] == nil {
			return
		}
		a.dlg.confirmOK = nil
		t.h.FailNext("transcribe", errors.New("media: modelo do whisper não encontrado"))
		a.chat.transcribe(a.chat.byID[voice.ID])
	})
	t.wait("transcrever sem o modelo não ofereceu baixá-lo", 3000, func() bool {
		return a.dlg.confirmOK != nil && strings.Contains(a.dlg.confirmWin.Title(), "modelo de transcrição")
	})
	t.do("modelo de transcrição: baixar, com falha", func() {
		if a.dlg.confirmOK == nil {
			return
		}
		h.FailNext("model", errors.New("connection reset"))
		a.dlg.confirmOK.Emit("clicked")
		t.ok(a.dlg.settings != nil && a.dlg.settings.current == "chats", "não mostrou o andamento em Conversas")
	})
	t.wait("o progresso do modelo não apareceu", 4000, func() bool {
		c := model1()
		return c != nil && c.box.Visible() && c.bar.Visible() && labelHas(c.box, "Baixando: ")
	})
	t.wait("a falha do modelo não apareceu", 5000, func() bool {
		c := model1()
		return idle() && c != nil && labelHas(c.box, "Não foi possível instalar o modelo") && labelHas(c.box, "Falha de rede")
	})
	t.do("modelo de transcrição: tentar de novo", func() {
		if c := model1(); c != nil {
			click(c.act, "Tentar de novo")
		}
	})
	t.wait("o modelo não foi instalado", 6000, func() bool {
		c := model1()
		return idle() && h.ModelInstalled() && c != nil && !c.box.Visible()
	})
	t.do("modelo de transcrição: transcreve sem reiniciar", func() {
		t.ok(restarts == 2, "o modelo pediu reinício")
		a.closePanels()
		if voice != nil && a.chat.byID[voice.ID] != nil {
			a.chat.transcribe(a.chat.byID[voice.ID])
		}
	})
	t.wait("não transcreveu depois de instalar o modelo", 5000, func() bool {
		return voice != nil && t.msg(voice.ChatJID, voice.ID).Transcript != ""
	})
	t.do("atualização: arruma", func() {
		set(model.SetUpdateCheck, "")
		a.closeChat()
		a.setUpdater(a.o.Updater)
	})
	t.noError("atualização")
}
