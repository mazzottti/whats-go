package ui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"whats-go/internal/model"
)

// Autoteste funcional (--selftest-ui): executa cada ação da interface por código,
// contra o backend demo, e confere o efeito no store e na árvore de widgets.

// selectableLabel devolve o primeiro rótulo selecionável dentro de w (nil se não houver).
func selectableLabel(w gtk.Widgetter) *gtk.Label {
	if l, ok := w.(*gtk.Label); ok && l.Selectable() {
		return l
	}
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if l := selectableLabel(c); l != nil {
			return l
		}
	}
	return nil
}

// findButton acha, dentro de w, o botão com este texto.
func findButton(w gtk.Widgetter, text string) *gtk.Button {
	if b, ok := w.(*gtk.Button); ok && b.Label() == text {
		return b
	}
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if b := findButton(c, text); b != nil {
			return b
		}
	}
	return nil
}

// uiHooks são os ganchos de teste do backend demo (internal/demo).
type uiHooks interface {
	FailNext(op string, err error)
	Calls(op string) (n, maxConcurrent int)
	Inject(ev model.Event)
	Incoming(chat, sender, text string) string
}

const (
	stCarla   = "5511987650002@s.whatsapp.net"
	stFamilia = "120363000000000001@g.us"
	stRobust  = "5511900000099@s.whatsapp.net"
	stEquipe  = "120363000000000002@g.us"
)

type uiTest struct {
	*selfTest
	h      uiHooks
	notes  []string // notificações interceptadas
	passed int
	tmp    string
}

// wait espera cond por até ms; se não acontecer, registra a falha desc.
func (t *uiTest) wait(desc string, ms int, cond func() bool) {
	n, max := 0, max(ms/40, 1)
	t.loop(40, max+1, func() bool {
		n++
		if cond() {
			t.passed++
			return true
		}
		if n > max {
			t.check(false, desc)
			return true
		}
		return false
	})
}

// do executa fn como um passo (com rótulo no log).
func (t *uiTest) do(what string, fn func()) {
	t.add(20, func() {
		if !t.quiet {
			fmt.Printf("[ui %5.1fs %3d MiB] %s\n", time.Since(t.t0).Seconds(), rssKB()/1024, what)
		}
		fn()
	})
}

func (t *uiTest) ok(cond bool, msg string) {
	t.check(cond, msg)
	if cond {
		t.passed++
	}
}

// action devolve a ação de menu com o rótulo dado (nil se não há).
func action(items []menuItem, lbl string) func() {
	for _, it := range items {
		if it.label == lbl {
			return it.fn
		}
	}
	return nil
}

func (t *uiTest) run(items []menuItem, lbl string) {
	fn := action(items, lbl)
	t.ok(fn != nil, "ação ausente no menu: "+lbl)
	if fn != nil {
		fn()
	}
}

func (t *uiTest) last(chat string) *model.Message {
	ms, _ := t.a.st.MessagesBefore(chat, nil, 1)
	if len(ms) == 0 {
		return nil
	}
	return &ms[0]
}

func (t *uiTest) msg(chat, id string) *model.Message {
	m, _ := t.a.st.Message(chat, id)
	return m
}

func (t *uiTest) chat(jid string) *model.Chat {
	c, _ := t.a.st.Chat(jid)
	return c
}

// lastIn devolve a última mensagem recebida (de outra pessoa) carregada na conversa aberta.
func (t *uiTest) lastIn() *msgRow {
	cv := t.a.chat
	for i := len(cv.rows) - 1; i >= 0; i-- {
		if r := cv.rows[i]; !r.m.FromMe && r.m.Type == model.TypeText {
			return r
		}
	}
	return nil
}

// find procura (no store) a mensagem mais recente de um tipo, em qualquer conversa.
func (t *uiTest) find(typ model.MsgType, cond func(*model.Message) bool) *model.Message {
	cs, _ := t.a.st.Chats(false)
	for _, c := range cs {
		if c.JID == stRobust {
			continue
		}
		ms, _ := t.a.st.MessagesBefore(c.JID, nil, 400)
		for i := len(ms) - 1; i >= 0; i-- {
			if ms[i].Type == typ && (cond == nil || cond(&ms[i])) {
				m := ms[i]
				return &m
			}
		}
	}
	return nil
}

func (t *uiTest) open(jid string, at *model.Message) {
	t.do("abre "+t.a.chatName(jid), func() { t.a.openChat(jid, at) })
	t.wait("a conversa não abriu: "+jid, 3000, func() bool {
		return t.a.chat.jid == jid && len(t.a.chat.rows) > 0 && !t.a.chat.loading
	})
}

func (t *uiTest) noError(what string) {
	t.add(10, func() {
		t.ok(t.a.lastError == "", what+": erro inesperado: "+t.a.lastError)
		t.a.lastError = ""
	})
}

func writePNG(path string, w, h int, c color.RGBA) error {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{c.R, uint8(x * 255 / w), uint8(y * 255 / h), 255})
		}
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, img)
}

func (a *App) startSelfTestUI() {
	h, ok := a.be.(uiHooks)
	if !ok {
		fmt.Println("[autoteste-ui] FALHA: o backend não é o demo (use --demo)")
		a.exitCode = 2
		a.quit()
		return
	}
	t := &uiTest{selfTest: &selfTest{a: a, t0: time.Now()}, h: h}
	active := true
	a.activeOverride = &active
	a.notifier = func(id, title, body, chat string) { t.notes = append(t.notes, chat+"|"+body) }
	t.tmp = a.tempDir()
	cv := a.chat
	c := cv.composer
	var g0 int
	var id string
	var m0 *model.Message

	t.add(1200, func() {
		g0 = runtime.NumGoroutine()
		t.report("início")
	})
	t.probeFrames()

	// --- estados da conexão ---------------------------------------------------
	t.do("conexão: QR → sincronizando → conectado → desconectado → reconectado", func() {
		h.Inject(model.EvConn{State: model.ConnQR, QR: "2@autoteste,qr"})
	})
	t.wait("QR: tela de pareamento não apareceu", 1500, func() bool { return a.mainStack.VisibleChildName() == "qr" })
	t.do("", func() { h.Inject(model.EvConn{State: model.ConnSyncing}) })
	t.wait("sincronizando: faixa não apareceu", 1500, func() bool {
		return a.mainStack.VisibleChildName() == "main" && a.sidebar.banner.RevealChild() &&
			strings.HasPrefix(a.sidebar.bannerTitle.Text(), "Sincronizando")
	})
	t.do("", func() { h.Inject(model.EvConn{State: model.ConnConnected}) })
	t.wait("conectado: faixa não sumiu", 1500, func() bool { return !a.sidebar.banner.RevealChild() })
	t.do("", func() { h.Inject(model.EvConn{State: model.ConnDisconnected}) })
	t.wait("desconectado: faixa \"Sem conexão\" não apareceu", 1500, func() bool {
		return a.sidebar.banner.RevealChild() && strings.HasPrefix(a.sidebar.bannerTitle.Text(), "Sem conexão")
	})
	t.do("", func() { h.Inject(model.EvConn{State: model.ConnConnected}) })
	t.wait("reconectado: faixa não sumiu", 1500, func() bool { return !a.sidebar.banner.RevealChild() })

	// --- filtros --------------------------------------------------------------
	t.do("filtros Todas / Não lidas / Grupos", func() {
		a.sidebar.chips["unread"].SetActive(true)
		n := 0
		for _, j := range a.sidebar.order {
			if c := a.sidebar.chats[j]; c != nil {
				n++
				t.ok(c.Unread != 0 || j == a.sidebar.openJID, "filtro Não lidas mostrou conversa lida: "+c.Name)
			}
		}
		t.ok(n > 0, "filtro Não lidas vazio (o demo tem não lidas)")
		a.sidebar.chips["groups"].SetActive(true)
		n = 0
		for _, j := range a.sidebar.order {
			if c := a.sidebar.chats[j]; c != nil {
				n++
				t.ok(c.IsGroup, "filtro Grupos mostrou conversa individual: "+c.Name)
			}
		}
		t.ok(n > 0, "filtro Grupos vazio")
		a.sidebar.chips[""].SetActive(true)
		all, _ := a.st.Chats(false)
		cnt := 0
		for _, j := range a.sidebar.order {
			if a.sidebar.chats[j] != nil {
				cnt++
			}
		}
		t.ok(cnt == len(all), fmt.Sprintf("filtro Todas: %d de %d conversas", cnt, len(all)))
	})

	// --- conversa individual: enviar, responder, reagir, editar, apagar -----
	t.open(stCarla, nil)
	t.do("recebidas nunca mostram relógio/status", func() {
		for _, r := range cv.rows {
			if !r.m.FromMe && r.tk != nil {
				t.ok(false, "mensagem recebida com indicador de status: "+r.m.ID)
				return
			}
		}
		t.passed++
	})
	t.do("enviar texto", func() {
		c.setText("autoteste: olá")
		c.send()
	})
	t.wait("texto enviado não chegou ao store/à tela", 2500, func() bool {
		m := t.last(stCarla)
		return m != nil && m.FromMe && m.Text == "autoteste: olá" && cv.byID[m.ID] != nil
	})
	t.noError("enviar texto")
	copied := ""
	readClip := func() {
		copied = ""
		cb := gdk.DisplayGetDefault().Clipboard()
		cb.ReadTextAsync(context.Background(), func(res gio.AsyncResulter) { copied, _ = cb.ReadTextFinish(res) })
	}
	t.do("Ctrl+C copia o trecho selecionado na mensagem", func() {
		t.ok(!cv.onKey(gdk.KEY_c, gdk.ControlMask), "Ctrl+C sem seleção não ficou com o compositor")
		l := selectableLabel(cv.byID[t.last(stCarla).ID].bubble)
		if l == nil {
			t.ok(false, "rótulo da mensagem não encontrado")
			return
		}
		l.SelectRegion(0, 9)
		t.ok(!cv.onKey(gdk.KEY_c, 0), "a letra c sem Ctrl foi engolida")
		t.ok(cv.onKey(gdk.KEY_c, gdk.ControlMask), "Ctrl+C com trecho selecionado não foi tratado")
		readClip()
	})
	t.wait("Ctrl+C não copiou só o trecho", 2000, func() bool { return copied == "autoteste" })
	t.do("selecionar no compositor devolve o Ctrl+C a ele", func() {
		c.setText("rascunho")
		c.buf.SelectRange(c.buf.StartIter(), c.buf.EndIter())
	})
	t.wait("seleção da mensagem continuou ativa", 2000, func() bool { return !cv.onKey(gdk.KEY_c, gdk.ControlMask) })
	t.do("limpa o rascunho", func() { c.setText("") })
	t.do("responder citando", func() {
		r := t.lastIn()
		if r == nil {
			t.ok(false, "sem mensagem recebida para responder")
			return
		}
		id = r.m.ID
		t.ok(len(cv.messageActions(&r.m, "trecho")) > 1 && cv.messageActions(&r.m, "trecho")[1].label == "Copiar seleção",
			"com trecho selecionado o menu não oferece Copiar seleção")
		priv := false
		for _, it := range cv.messageActions(&r.m, "") {
			priv = priv || it.label == "Responder em particular"
		}
		t.ok(priv == isGroupJID(r.m.ChatJID), "Responder em particular: só em mensagem recebida de grupo")
		t.run(cv.messageActions(&r.m, ""), "Responder")
		t.ok(c.replyTo != nil && c.replyTo.ID == id, "Responder não preparou a citação")
		c.setText("autoteste: resposta")
		c.send()
	})
	t.wait("resposta sem citação no store", 2500, func() bool {
		m := t.last(stCarla)
		return m != nil && m.Text == "autoteste: resposta" && m.QuotedID == id
	})
	t.do("reagir", func() {
		r := cv.byID[id]
		cv.react(&r.m, "👍")
	})
	self := a.be.SelfJID()
	hasReact := func(e string) func() bool {
		return func() bool {
			m := t.msg(stCarla, id)
			for _, r := range m.Reactions {
				if r.SenderJID == self {
					return r.Emoji == e
				}
			}
			return e == ""
		}
	}
	t.wait("reação não gravada", 2500, hasReact("👍"))
	t.wait("reação não apareceu na linha", 2500, func() bool {
		r := cv.byID[id]
		return r != nil && cv.myReaction(&r.m) == "👍"
	})
	t.do("remover reação", func() { cv.react(&cv.byID[id].m, "") })
	t.wait("reação não removida", 2500, hasReact(""))
	t.do("editar", func() {
		m := t.last(stCarla)
		id = m.ID
		t.run(cv.messageActions(m, ""), "Editar")
		t.ok(c.editing != nil, "Editar não entrou no modo de edição")
		c.setText("autoteste: resposta editada")
		c.send()
	})
	t.wait("edição não gravada", 2500, func() bool {
		m := t.msg(stCarla, id)
		return m != nil && m.Edited && m.Text == "autoteste: resposta editada"
	})
	t.do("favoritar", func() { t.run(cv.messageActions(&cv.byID[id].m, ""), "Favoritar") })
	t.wait("favorita não gravada", 2500, func() bool { return t.msg(stCarla, id).Starred })
	t.do("lista de favoritas", func() { a.showStarred("") })
	t.wait("lista de favoritas vazia", 2000, func() bool { return a.dlg.starred != nil && a.dlg.starredN > 0 })
	t.do("abrir favorita", func() {
		ms, _ := a.st.Starred("", 200)
		i := -1
		for k := range ms {
			if ms[k].ID == id {
				i = k
			}
		}
		t.ok(i >= 0, "favorita fora da lista")
		if row := a.dlg.starred.RowAtIndex(max(i, 0)); row != nil {
			a.closeChat()
			row.Activate()
		}
	})
	t.wait("abrir favorita não posicionou na mensagem", 3000, func() bool {
		return cv.jid == stCarla && cv.byID[id] != nil
	})
	t.do("favoritas: painel na coluna esquerda", func() {
		p := a.dlg.starredPnl
		t.ok(p != nil && !p.closed && a.left.VisibleChildName() == p.name, "painel de favoritas não ficou à mostra ao abrir a mensagem")
		t.ok(a.rail.active == "chats" && a.rail.btns["starred"] == nil, "favoritas: trilho deveria destacar Conversas: "+a.rail.active)
		a.rail.btns["chats"].Activate()
	})
	t.wait("Conversas no trilho não voltou à lista", 1500, func() bool {
		return a.dlg.starredPnl == nil && len(a.panels) == 0 && a.left.VisibleChildName() == "chats" && a.rail.active == "chats"
	})
	t.do("encaminhar para Família", func() {
		t.run(cv.messageActions(&cv.byID[id].m, ""), "Encaminhar")
		p := a.dlg.forward
		if p == nil {
			t.ok(false, "diálogo de encaminhar não abriu")
			return
		}
		i := p.index(stFamilia)
		t.ok(i >= 0, "Família não está na lista de encaminhar")
		p.activate(i)
		a.dlg.forwardBtn.Activate()
	})
	t.wait("encaminhada não chegou ao destino", 2500, func() bool {
		m := t.last(stFamilia)
		return m != nil && m.Forwarded && m.Text == "autoteste: resposta editada"
	})
	t.do("apagar para todos", func() {
		t.run(cv.messageActions(&cv.byID[id].m, ""), "Apagar para todos")
		if t.a.dlg.confirmOK == nil {
			t.ok(false, "confirmação não apareceu")
			return
		}
		a.dlg.confirmOK.Activate()
	})
	t.wait("apagar para todos não revogou", 2500, func() bool {
		m := t.msg(stCarla, id)
		return m != nil && m.Type == model.TypeRevoked
	})
	t.do("apagar para mim", func() {
		m := t.last(stCarla)
		for m != nil && m.ID == id {
			ms, _ := a.st.MessagesBefore(stCarla, &model.Cursor{TS: m.TS, Seq: m.Seq}, 1)
			m = &ms[0]
		}
		id = m.ID
		t.run(cv.messageActions(m, ""), "Apagar para mim")
		if a.dlg.confirmOK != nil {
			a.dlg.confirmOK.Activate()
		}
	})
	t.wait("apagar para mim não removeu do store/da tela", 2500, func() bool {
		return t.msg(stCarla, id) == nil && cv.byID[id] == nil
	})
	t.noError("ações de mensagem")

	// --- erro do backend vira aviso legível; ações automáticas ficam quietas -----
	t.do("erro ao enviar vira aviso em pt-BR", func() {
		h.FailNext("send", errors.New("websocket not connected"))
		c.setText("autoteste: vai falhar")
		c.send()
	})
	t.wait("erro de envio não virou aviso", 2000, func() bool {
		return strings.Contains(a.lastError, "Não foi possível enviar a mensagem") &&
			strings.Contains(a.lastError, "sem conexão")
	})
	t.do("erro em ação automática (marcar como lida) não mostra aviso", func() {
		a.lastError = ""
		_ = a.st.SetUnread(stCarla, 2)
		h.FailNext("read", errors.New("websocket not connected"))
		a.closeChat()
		a.openChat(stCarla, nil)
	})
	t.wait("MarkRead automático não foi chamado", 2000, func() bool { return a.quietErrors > 0 })
	t.do("", func() { t.ok(a.lastError == "", "ação automática mostrou aviso: "+a.lastError) })

	// --- rascunho por conversa ------------------------------------------------
	t.do("rascunho guardado ao trocar de conversa", func() {
		c.setText("rascunho da Carla")
		a.openChat(stFamilia, nil)
	})
	t.wait("Família não abriu", 3000, func() bool { return cv.jid == stFamilia && len(cv.rows) > 0 })
	t.do("", func() {
		t.ok(c.text() == "", "rascunho vazou para outra conversa: "+c.text())
		a.openChat(stCarla, nil)
	})
	t.wait("rascunho perdido", 3000, func() bool { return cv.jid == stCarla && c.text() == "rascunho da Carla" })
	t.do("", func() { c.setText("") })

	// --- anexos: imagem e documento com legenda, colar imagem ------------------
	img := filepath.Join(t.tmp, "autoteste.png")
	doc := filepath.Join(t.tmp, "relatorio.pdf")
	t.do("anexar imagem com legenda", func() {
		t.ok(writePNG(img, 320, 200, color.RGBA{200, 0, 0, 255}) == nil, "não gravou a imagem de teste")
		d := c.attachFile(img, "", false)
		if d == nil {
			t.ok(false, "pré-visualização do anexo não abriu")
			return
		}
		d.caption.SetText("legenda da imagem")
		d.send()
	})
	t.wait("imagem não enviada", 3000, func() bool {
		m := t.last(stCarla)
		return m != nil && m.Type == model.TypeImage && m.Text == "legenda da imagem" && cv.byID[m.ID] != nil
	})
	t.do("anexar documento com legenda", func() {
		_ = os.WriteFile(doc, []byte("%PDF-1.4 autoteste"), 0o644)
		d := c.attachFile(doc, "", false)
		if d == nil {
			t.ok(false, "pré-visualização do documento não abriu")
			return
		}
		d.caption.SetText("segue o relatório")
		d.send()
	})
	t.wait("documento não enviado", 3000, func() bool {
		m := t.last(stCarla)
		return m != nil && m.Type == model.TypeDocument && m.Text == "segue o relatório" && m.FileName == "relatorio.pdf"
	})
	var pasted string
	t.do("colar imagem (cancelar apaga o temporário)", func() {
		tex := pngTexture(img)
		if tex == nil {
			t.ok(false, "textura de teste inválida")
			return
		}
		d := c.attachFile(a.saveTempTexture(tex), "", true)
		if d == nil {
			t.ok(false, "colar imagem não abriu a pré-visualização")
			return
		}
		for p := range a.tempFiles {
			pasted = p
		}
		t.ok(fileExists(pasted) && strings.HasPrefix(pasted, t.tmp), "imagem colada fora do diretório temporário do app: "+pasted)
		a.closeWindow(d.win)
	})
	t.wait("cancelar a colagem não apagou o temporário", 1500, func() bool { return pasted != "" && !fileExists(pasted) })
	t.do("colar imagem e enviar", func() {
		d := c.attachFile(a.saveTempTexture(pngTexture(img)), "", true)
		if d == nil {
			t.ok(false, "colar imagem não abriu a pré-visualização")
			return
		}
		d.caption.SetText("colada")
		d.send()
	})
	t.wait("imagem colada não enviada", 3000, func() bool {
		m := t.last(stCarla)
		return m != nil && m.Type == model.TypeImage && m.Text == "colada" && fileExists(m.MediaPath)
	})
	t.noError("anexos")

	// --- vários arquivos de uma vez e visualização única ----------------------
	t.envio()

	// --- voz: gravar, enviar, tocar, pausar, velocidade, transcrever ----------
	t.do("gravar voz", func() { c.startRecording() })
	t.add(1300, func() {
		t.ok(c.recStop != nil, "gravação não começou")
		c.stopRecording(false)
	})
	t.wait("mensagem de voz não enviada", 3000, func() bool {
		m := t.last(stCarla)
		return m != nil && m.Type == model.TypeVoice && m.Duration >= 1 && cv.byID[m.ID] != nil
	})
	t.do("tocar áudio", func() {
		m := t.last(stCarla)
		id = m.ID
		cv.togglePlay(cv.byID[id])
	})
	t.wait("áudio não começou a tocar", 2000, func() bool { return cv.audio != nil && cv.audio.id == id && cv.audio.playing })
	t.add(300, func() {
		cv.togglePlay(cv.byID[id])
		t.ok(cv.audio != nil && !cv.audio.playing && cv.audio.offset > 0, "pausar não parou o áudio")
		cv.cycleSpeed(cv.byID[id])
		t.ok(cv.audio.speed == 1.5, fmt.Sprintf("velocidade não mudou (%.1f)", cv.audio.speed))
		cv.togglePlay(cv.byID[id])
		t.ok(cv.audio.playing, "retomar não tocou")
		cv.stopAudio()
	})
	t.do("transcrever", func() { cv.transcribe(cv.byID[id]) })
	t.add(200, func() {
		t.ok(cv.trBusy[id], "transcrição não ficou marcada como em andamento")
		// a linha é refeita quando o download termina: o estado tem de sobreviver
		cv.rebuild(cv.indexOf(id))
		cv.transcribe(cv.byID[id]) // segundo clique não pode disparar outra transcrição
		t.ok(cv.trBusy[id], "refazer a linha perdeu o estado da transcrição")
	})
	t.wait("transcrição não gravada", 4000, func() bool {
		m := t.msg(stCarla, id)
		return m != nil && m.Transcript != ""
	})
	t.add(100, func() { t.ok(!cv.trBusy[id], "transcrição concluída continua marcada como em andamento") })
	t.noError("voz")

	// --- download de mídia (erro e repetição) e visualizador ------------------
	t.do("procura imagem não baixada", func() {
		m0 = t.find(model.TypeImage, func(m *model.Message) bool { return !fileExists(m.MediaPath) })
		t.ok(m0 != nil, "nenhuma imagem não baixada no demo")
		if m0 != nil {
			a.openChat(m0.ChatJID, m0)
		}
	})
	t.wait("não posicionou na imagem", 3000, func() bool { return m0 != nil && cv.byID[m0.ID] != nil && !cv.loading })
	t.do("download com erro mostra \"tentar de novo\"", func() {
		h.FailNext("download", errors.New("context deadline exceeded"))
		mm := cv.byID[m0.ID].m
		cv.download(&mm, nil)
		t.ok(cv.dl[m0.ID] == dlBusy, "download não marcou \"baixando\"")
	})
	t.wait("erro de download não registrado", 2500, func() bool {
		return cv.dl[m0.ID] == dlError && strings.Contains(a.lastError, "baixar a mídia")
	})
	t.do("abrir a mídia baixa e mostra no visualizador", func() {
		a.lastError = ""
		cv.openMedia(cv.byID[m0.ID])
	})
	t.wait("visualizador não mostrou a imagem", 4000, func() bool {
		v := a.dlg.viewer
		return v != nil && v.tex != nil && v.m.ID == m0.ID
	})
	t.wait("mídia baixada não gravada", 2000, func() bool { return fileExists(t.msg(m0.ChatJID, m0.ID).MediaPath) })
	t.wait("vizinhas no visualizador não encontradas", 3000, func() bool {
		v := a.dlg.viewer
		return v != nil && (v.prev != nil || v.next != nil)
	})
	var first string
	t.do("visualizador: navegar, ampliar, fechar", func() {
		v := a.dlg.viewer
		first = v.m.ID
		v.key(gdk.KEY_plus, 0)
		t.ok(v.zoom > 1, "ampliar não mudou o zoom")
		v.key(gdk.KEY_0, 0)
		t.ok(v.zoom == 1, "0 não voltou ao ajuste")
		v.zoomAt(4, 100, 100)
	})
	still := 0 // conferências seguidas sem animação: o GTK já redimensionou a imagem
	settled := func() bool {
		if v := a.dlg.viewer; v == nil || v.tick != 0 || v.shown != v.zoom {
			still = 0
		} else {
			still++
		}
		return still > 3
	}
	t.wait("animação do zoom não terminou", 3000, settled)
	var px, py float64 // ponto da imagem sob o cursor, em fração da largura e da altura
	under := func(v *viewer) (float64, float64) {
		h, w := v.scroll.HAdjustment(), v.scroll.VAdjustment()
		return (h.Value() + v.ax) / h.Upper(), (w.Value() + v.ay) / w.Upper()
	}
	t.do("visualizador: arrastar a imagem ampliada", func() {
		v := a.dlg.viewer
		h, w := v.scroll.HAdjustment(), v.scroll.VAdjustment()
		t.ok(h.Upper() > h.PageSize() && w.Upper() > w.PageSize(), "imagem ampliada não passou da área visível")
		v.panTo(60, 40)
		t.ok(h.Value() == 60 && w.Value() == 40, fmt.Sprintf("arrastar não moveu a imagem: %v, %v", h.Value(), w.Value()))
		v.panTo(-500, 1e6)
		t.ok(h.Value() == 0 && w.Value() == w.Upper()-w.PageSize(), "arrastar passou da borda da imagem")
		v.panTo((h.Upper()-h.PageSize())/2, (w.Upper()-w.PageSize())/2)
		still, v.ax, v.ay = 0, 200, 150
		px, py = under(v)
		v.zoomAt(6, 200, 150)
	})
	t.wait("segundo zoom não terminou", 3000, settled)
	t.do("visualizador: zoom segue o cursor", func() {
		v := a.dlg.viewer
		x, y := under(v)
		t.ok(math.Abs(x-px) < 0.005 && math.Abs(y-py) < 0.005, fmt.Sprintf("o ponto sob o cursor saiu do lugar: %.3f,%.3f → %.3f,%.3f", px, py, x, y))
		if v.prev != nil {
			v.key(gdk.KEY_Left, 0)
		} else {
			v.key(gdk.KEY_Right, 0)
		}
	})
	t.wait("navegar no visualizador não trocou a mídia", 5000, func() bool {
		v := a.dlg.viewer
		return v != nil && v.m.ID != first && (v.tex != nil || v.vid.File() != nil)
	})
	t.do("", func() {
		v := a.dlg.viewer
		v.key(gdk.KEY_Escape, 0)
		t.ok(v.closed && v.tex == nil && v.pic.Paintable() == nil, "fechar o visualizador não soltou a textura")
	})

	// --- álbum de fotos/vídeos ------------------------------------------------------
	t.albums()

	// --- enquete ------------------------------------------------------------------
	t.do("votar em enquete", func() {
		m0 = t.find(model.TypePoll, nil)
		t.ok(m0 != nil, "nenhuma enquete no demo")
		if m0 != nil {
			a.openChat(m0.ChatJID, m0)
		}
	})
	t.wait("enquete não carregada", 3000, func() bool { return m0 != nil && cv.byID[m0.ID] != nil })
	var opt string
	t.do("", func() {
		var p pollData
		_ = json.Unmarshal([]byte(m0.Extra), &p)
		if len(p.Options) == 0 {
			t.ok(false, "enquete sem opções")
			return
		}
		opt = p.Options[len(p.Options)-1].Name
		cv.vote(&cv.byID[m0.ID].m, opt)
	})
	t.wait("voto não gravado", 2500, func() bool {
		var p pollData
		_ = json.Unmarshal([]byte(t.msg(m0.ChatJID, m0.ID).Extra), &p)
		for _, o := range p.Options {
			if o.Name == opt {
				for _, v := range o.Voters {
					if v == self {
						return true
					}
				}
			}
		}
		return false
	})
	t.wait("voto não apareceu na linha", 2500, func() bool {
		r := cv.byID[m0.ID]
		return r != nil && strings.Contains(r.m.Extra, self)
	})

	// --- busca de conversas e de mensagens --------------------------------------
	var deep *model.Message
	var prevList *gtk.ListBox
	t.do("busca de conversas", func() {
		a.closeChat()
		a.sidebar.search.SetText("Carla")
	})
	t.wait("busca de conversas sem resultado", 2500, func() bool {
		l := a.sidebar.resultsList
		return l != nil && l.RowAtIndex(1) != nil && a.sidebar.stack.VisibleChildName() == "search"
	})
	t.do("abrir resultado de conversa", func() { a.sidebar.resultsList.RowAtIndex(1).Activate() })
	t.wait("resultado não abriu a conversa", 2500, func() bool { return cv.jid == stCarla })
	t.do("busca de mensagem antiga (fora da janela carregada)", func() {
		ms, _ := a.st.MessagesBefore(stFamilia, nil, 1500)
		for i := range ms {
			if ms[i].Type == model.TypeText && !ms[i].FromMe {
				m := ms[i]
				deep = &m
				break
			}
		}
		if deep == nil {
			t.ok(false, "sem mensagem antiga na Família")
			return
		}
		deep.Text += " xilofonezebra"
		_ = a.st.UpdateMessage(deep)
		prevList = a.sidebar.resultsList
		a.sidebar.search.SetText("xilofonezebra")
	})
	t.wait("busca de mensagens sem resultado", 2500, func() bool {
		l := a.sidebar.resultsList
		return l != nil && l != prevList && l.RowAtIndex(1) != nil
	})
	t.do("abrir resultado de mensagem", func() { a.sidebar.resultsList.RowAtIndex(1).Activate() })
	t.wait("resultado não posicionou na mensagem", 4000, func() bool {
		return deep != nil && cv.jid == stFamilia && cv.byID[deep.ID] != nil && !cv.loading
	})
	t.do("", func() { a.sidebar.clearSearch() })

	// --- busca dentro da conversa ---------------------------------------------
	t.do("Ctrl+F: busca na conversa", func() {
		a.openChat(stFamilia, nil)
	})
	t.wait("Família não abriu no fim", 3000, func() bool { return cv.jid == stFamilia && !cv.hasNewer && len(cv.rows) > 0 })
	t.do("", func() {
		a.app.ActivateAction("search", nil)
		t.ok(cv.find.visible(), "Ctrl+F não abriu a busca na conversa")
		cv.find.entry.SetText("xilofonezebra")
	})
	t.wait("busca na conversa sem resultado", 3000, func() bool { return len(cv.find.hits) == 1 })
	t.wait("busca na conversa não pulou para a mensagem", 4000, func() bool {
		return cv.byID[deep.ID] != nil && cv.find.re != nil && !cv.loading
	})
	t.do("", func() {
		t.ok(strings.Contains(cv.find.count.Text(), "1 de 1"), "contador da busca: "+cv.find.count.Text())
		cv.find.close()
		t.ok(!cv.find.visible() && cv.find.re == nil, "fechar a busca não limpou o destaque")
	})

	// --- menções -------------------------------------------------------------
	t.do("menção: @ sugere participantes", func() {
		a.openChat(stFamilia, nil)
		c.setText("oi @")
		c.buf.PlaceCursor(c.buf.EndIter())
		c.onChanged()
	})
	t.wait("lista de menções não apareceu", 3000, func() bool { return c.mentionsOpen() && len(c.mItems) > 0 })
	var mj string
	t.do("", func() {
		mj = c.mItems[0].JID
		name := c.mItems[0].Name
		c.pickMention(0)
		t.ok(strings.Contains(c.text(), "@"+name), "menção não inserida: "+c.text())
		c.send()
	})
	t.wait("menção não enviada em SendOpts.Mentions", 2500, func() bool {
		m := t.last(stFamilia)
		if m == nil || !m.FromMe || !strings.HasPrefix(m.Text, "oi @") {
			return false
		}
		for _, j := range m.Mentions {
			if j == mj {
				return true
			}
		}
		return false
	})

	// --- eventos com a conversa aberta e fechada; notificações ---------------
	t.do("mensagem nova na conversa aberta (em foco): sem notificação", func() {
		t.notes = nil
		cv.scrollToBottom()
		id = h.Incoming(stFamilia, "5511987650001@s.whatsapp.net", "autoteste: chegou agora")
	})
	t.wait("mensagem nova não apareceu na conversa aberta", 2500, func() bool { return cv.byID[id] != nil })
	t.do("", func() { t.ok(len(t.notes) == 0, "notificou com a conversa aberta e em foco") })
	t.do("sem foco: notifica", func() {
		active = false
		id = h.Incoming(stFamilia, "5511987650001@s.whatsapp.net", "autoteste: *sem* _foco_\n"+strings.Repeat("texto longo ", 40))
	})
	t.wait("não notificou com a janela sem foco", 2500, func() bool { return len(t.notes) == 1 })
	t.do("", func() {
		_, body, _ := strings.Cut(t.notes[0], "|")
		t.ok(strings.Contains(body, "autoteste: sem foco texto longo") && !strings.ContainsAny(body, "*_\n"),
			"notificação com marcadores de estilo ou quebra de linha: "+body)
		t.ok(len([]rune(body)) < notifyMaxRunes+20, "notificação com texto longo demais")
	})
	t.do("ao ganhar foco com não lidas, marca como lida", func() {
		t.ok(t.chat(stFamilia).Unread > 0, "mensagem sem foco não contou como não lida")
		active = true
		a.onActiveChanged(true)
	})
	t.wait("ganhar foco não marcou como lida", 2500, func() bool { return t.chat(stFamilia).Unread == 0 })
	var keep float64
	t.do("longe do fim: mensagem nova não pula e conta no botão", func() {
		active = false
		cv.vadj.SetValue(max(cv.vadj.Value()-1500, 0))
	})
	t.add(400, func() {
		keep = cv.vadj.Value()
		t.ok(!cv.stick, "ainda grudado no fim depois de rolar para cima")
		h.Incoming(stFamilia, "5511987650001@s.whatsapp.net", "autoteste: longe do fim")
	})
	t.wait("botão \"ir para o fim\" sem contador", 2500, func() bool {
		return cv.fab.Visible() && cv.fabCount == 1 && cv.fabBadge.text() == "1"
	})
	t.add(300, func() {
		d := cv.vadj.Value() - keep
		t.checkLayout(d > -2 && d < 2, fmt.Sprintf("mensagem nova moveu a leitura em %.0f px", d))
		cv.scrollToBottom()
	})
	t.wait("\"ir para o fim\" não voltou ao fim", 2500, func() bool {
		return cv.stick && cv.fabCount == 0 && (t.noFrames || !cv.fab.Visible())
	})
	t.do("no fim: mensagem nova é seguida", func() {
		id = h.Incoming(stFamilia, "5511987650001@s.whatsapp.net", "autoteste: no fim")
	})
	t.add(500, func() {
		end := cv.vadj.Upper() - cv.vadj.PageSize()
		t.ok(cv.byID[id] != nil, "mensagem no fim não apareceu")
		t.checkLayout(cv.vadj.Value() >= end-2, fmt.Sprintf("não seguiu a mensagem nova (valor %.0f, fim %.0f)", cv.vadj.Value(), end))
		active = true
	})
	t.do("conversa silenciada: não notifica", func() {
		t.notes = nil
		_ = a.st.SetChatFlags(stCarla, nil, ptr(int64(-1)), nil)
		h.Incoming(stCarla, stCarla, "autoteste: silenciada")
	})
	t.add(600, func() {
		t.ok(len(t.notes) == 0, "notificou conversa silenciada")
		_ = a.st.SetChatFlags(stCarla, nil, ptr(int64(0)), nil)
		active = true
	})
	t.do("digitando e presença com a conversa aberta", func() {
		h.Inject(model.EvTyping{ChatJID: stFamilia, SenderJID: "5511987650001@s.whatsapp.net", Typing: true})
	})
	t.wait("balão \"digitando\" não apareceu", 2000, func() bool { return cv.typBox.Visible() })
	t.do("", func() { h.Inject(model.EvTyping{ChatJID: stFamilia, SenderJID: "5511987650001@s.whatsapp.net"}) })
	t.wait("balão \"digitando\" não sumiu", 2000, func() bool { return !cv.typBox.Visible() })
	t.do("", func() { a.openChat(stCarla, nil) })
	t.wait("Carla não abriu", 3000, func() bool { return cv.jid == stCarla })
	t.do("", func() { h.Inject(model.EvPresence{JID: stCarla, Online: true}) })
	t.wait("presença \"online\" não apareceu", 2000, func() bool { return cv.hSub.Text() == "online" })
	t.do("mensagem em conversa fechada sobe na lista (abaixo das fixadas)", func() {
		h.Incoming(stEquipe, "5511987650003@s.whatsapp.net", "autoteste: conversa fechada")
	})
	t.wait("conversa fechada não subiu na lista", 2500, func() bool {
		for _, j := range a.sidebar.order {
			if c := a.sidebar.chats[j]; c != nil && !c.Pinned {
				return j == stEquipe && strings.Contains(c.LastPreview, "conversa fechada")
			}
		}
		return false
	})
	t.do("EvChatsReset com a conversa aberta", func() { h.Inject(model.EvChatsReset{}) })
	t.wait("EvChatsReset fechou a conversa", 1500, func() bool { return cv.jid == stCarla && len(a.sidebar.order) > 0 })

	// --- menu da conversa ------------------------------------------------------
	t.do("fixar, silenciar, arquivar, desarquivar, marcar não lida", func() {
		_ = a.st.SetChatFlags(stCarla, ptr(false), nil, nil)
		t.run(a.sidebar.chatActions(stCarla), "Fixar conversa")
	})
	t.wait("fixar não gravou", 2000, func() bool { return t.chat(stCarla).Pinned })
	t.do("", func() { t.run(a.sidebar.chatActions(stCarla), "Silenciar por 8 horas") })
	t.wait("silenciar não gravou", 2000, func() bool { return t.chat(stCarla).MutedUntil > time.Now().Unix() })
	t.do("", func() { t.run(a.sidebar.chatActions(stCarla), "Reativar notificações") })
	t.wait("reativar não gravou", 2000, func() bool { return t.chat(stCarla).MutedUntil == 0 })
	t.do("", func() { t.run(a.sidebar.chatActions(stCarla), "Arquivar conversa") })
	t.wait("arquivar não gravou/não saiu da lista", 2000, func() bool {
		return t.chat(stCarla).Archived && a.sidebar.chats[stCarla] == nil
	})
	t.do("", func() {
		a.sidebar.setArchived(true)
		t.ok(a.sidebar.chats[stCarla] != nil, "arquivada não aparece em Arquivadas")
		t.run(a.sidebar.chatActions(stCarla), "Desarquivar conversa")
	})
	t.wait("desarquivar não gravou", 2000, func() bool { return !t.chat(stCarla).Archived })
	t.do("", func() {
		a.sidebar.setArchived(false)
		a.openChat(stCarla, nil)
		t.run(a.sidebar.chatActions(stCarla), "Marcar como não lida")
	})
	t.wait("marcar não lida não gravou ou não fechou a conversa", 2000, func() bool {
		return t.chat(stCarla).Unread == -1 && cv.jid == ""
	})
	t.do("", func() { t.run(a.sidebar.chatActions(stCarla), "Marcar como lida") })
	t.wait("marcar como lida não gravou", 2000, func() bool { return t.chat(stCarla).Unread == 0 })
	t.noError("menu da conversa")

	// --- nova conversa; apagar conversa aberta --------------------------------
	t.do("nova conversa", func() { a.showNewChat() })
	t.wait("lista de contatos não carregou", 2500, func() bool { return a.dlg.newChat != nil })
	var nj string
	t.do("", func() {
		p := a.dlg.newChat
		nj = p.items[len(p.items)-1].jid
		p.activate(len(p.items) - 1)
	})
	t.wait("nova conversa não abriu", 2500, func() bool { return cv.jid == nj && a.dlg.newChat == nil })
	t.do("apagar conversa (aberta) pelo menu", func() {
		t.run(a.sidebar.chatActions(stCarla), "Apagar conversa")
		a.openChat(stCarla, nil)
	})
	t.do("", func() {
		if a.dlg.confirmOK == nil {
			t.ok(false, "confirmação de apagar conversa não apareceu")
			return
		}
		a.dlg.confirmOK.Activate()
	})
	t.wait("apagar conversa não removeu/não fechou", 2500, func() bool {
		return t.chat(stCarla) == nil && cv.jid == "" && a.sidebar.chats[stCarla] == nil
	})
	t.do("EvChat{Deleted} com a conversa aberta fecha", func() {
		a.openChat(stFamilia, nil)
		h.Inject(model.EvChat{JID: stFamilia, Deleted: true})
	})
	t.wait("EvChat{Deleted} não fechou a conversa", 2000, func() bool { return cv.jid == "" })

	// --- conversa de robustez: dados malformados -------------------------------
	t.open(stRobust, nil)
	t.do("robustez: rolar até o topo sem pânico", func() {
		ms, _ := a.st.MessagesBefore(stRobust, nil, 500)
		t.ok(len(cv.rows) == len(ms), fmt.Sprintf("robustez: %d linhas para %d mensagens", len(cv.rows), len(ms)))
		for _, r := range cv.rows {
			if !r.m.FromMe && r.tk != nil {
				t.ok(false, "recebida com status na robustez")
			}
		}
	})
	t.scrollToTop()
	t.add(400, func() {
		t.ok(a.win.Width() > 0, "janela sem largura")
		a.win.SetDefaultSize(700, 700)
	})
	// como o usuário arrastando a borda: ao ficar estreita, as margens diminuem e
	// a largura mínima cai; o segundo pedido chega aos 700
	t.add(400, func() { a.win.SetDefaultSize(700, 700) })
	t.add(400, func() {})
	t.add(100, func() {
		// texto de 10 mil caracteres e nomes enormes não podem alargar a janela
		t.checkLayout(a.win.Width() <= 720, fmt.Sprintf("janela estreita (700) cresceu para %d px: %s", a.win.Width(), widestPath(a.win)))
		t.checkLayout(cv.box.Width() > 300, fmt.Sprintf("conversa espremida na janela estreita: %d px", cv.box.Width()))
		a.win.SetDefaultSize(a.o.Width, a.o.Height) // o resto roda no tamanho normal
	})

	// --- carregar mensagens mais antigas do celular ---------------------------
	t.historyPhone()

	// --- recursos extras (grupos, contato, perfil, status, configurações…) -------
	t.extras(&active)

	// --- corretor ortográfico -------------------------------------------------
	t.spell()

	// --- tarefas ---------------------------------------------------------------
	t.tasks()
	t.release()

	// --- mensagens fixadas e temporárias guardadas -------------------------------
	t.pins()

	// --- seletor de emojis e figurinhas ---------------------------------------
	t.stickers()

	// --- figurinhas animadas e com som ------------------------------------------
	t.animations(&active)

	// --- abrir nas não lidas ----------------------------------------------------
	t.unreadOpen()

	// --- prévia da lista lateral depois de responder -----------------------------
	t.sidebarPreview()

	// --- nota do contato e recusa de chamadas ------------------------------------
	t.contato()

	// --- dados de quem escreve ou participa do grupo -----------------------------
	t.person()

	// --- janela e dados do contato: a largura não pode oscilar -------------------
	t.resizeStable()

	// --- eventos (selftest_events.go) --------------------------------------------
	t.events()
	// --- etiquetas das conversas ------------------------------------------------
	t.labels()

	// --- visualização única (selftest_unica.go) ----------------------------------
	t.unica()

	// --- atualização pelo app (selftest_atualiza.go) -------------------------------
	t.atualiza()

	// --- vazamentos e encerramento --------------------------------------------
	t.do("logout: volta ao QR e fecha a conversa", func() {
		h.Inject(model.EvConn{State: model.ConnLoggedOut})
	})
	t.wait("logout não voltou ao QR", 2000, func() bool { return a.mainStack.VisibleChildName() == "qr" && cv.jid == "" })
	t.pairByCode()
	t.add(1500, func() {
		t.ok(len(cv.timers) == 0, fmt.Sprintf("%d temporizador(es) vivo(s) com a conversa fechada", len(cv.timers)))
		n, mx := h.Calls("avatar")
		t.ok(mx <= avatarWorkers, fmt.Sprintf("fotos: %d pedidas ao mesmo tempo (limite %d)", mx, avatarWorkers))
		fmt.Printf("[autoteste-ui] fotos pedidas: %d (máx. simultâneas %d)\n", n, mx)
		g := runtime.NumGoroutine()
		t.ok(g <= g0+3, fmt.Sprintf("goroutines: %d no início, %d no fim", g0, g))
		t.report("fim")
		fmt.Printf("[autoteste-ui] %d verificações OK, %d falha(s)\n", t.passed, len(t.fail))
		t.finish()
	})
	t.next()
}

func ptr[T any](v T) *T { return &v }

func pngTexture(path string) *gdk.Texture {
	t, err := gdk.NewTextureFromFilename(path)
	if err != nil {
		return nil
	}
	return t
}

// widestPath descreve a cadeia de widgets que define a largura mínima de w (diagnóstico).
func widestPath(w gtk.Widgetter) string {
	var out []string
	for w != nil {
		b := gtk.BaseWidget(w)
		m, _, _, _ := b.Measure(gtk.OrientationHorizontal, -1)
		out = append(out, fmt.Sprintf("%s.%s=%d", b.CSSName(), strings.Join(b.CSSClasses(), "."), m))
		w = nil
		wide := -1
		for c := b.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			if !gtk.BaseWidget(c).Visible() {
				continue
			}
			if cm, _, _, _ := gtk.BaseWidget(c).Measure(gtk.OrientationHorizontal, -1); cm > wide {
				w, wide = c, cm
			}
		}
	}
	return strings.Join(out, " > ")
}

// resizeStable encolhe a janela aos poucos com os dados da conversa abertos: em cada largura o
// modo estreito (updateNarrow) muda no máximo uma vez e para.
func (t *uiTest) resizeStable() {
	a := t.a
	flips := 0
	var sig coreglib.SignalHandle
	narrow := false
	t.open(stFamilia, nil)
	t.do("largura: dados da conversa abertos", func() {
		a.info.show(a.chat.chat)
		narrow = a.win.HasCSSClass("narrow")
		sig = a.win.NotifyProperty("css-classes", func() {
			if on := a.win.HasCSSClass("narrow"); on != narrow {
				narrow = on
				flips++
			}
		})
	})
	for w := 1340; w >= 1000; w -= 20 {
		t.add(10, func() { flips = 0; a.win.SetDefaultSize(w, 800) })
		t.add(350, func() {
			t.ok(flips <= 1, fmt.Sprintf("largura %d: o modo estreito trocou %d vezes", w, flips))
		})
	}
	t.do("largura: volta ao normal", func() {
		a.win.HandlerDisconnect(sig)
		a.info.hide()
		a.win.SetDefaultSize(a.o.Width, a.o.Height)
	})
	t.add(600, func() {}) // os balões são refeitos um pouco depois (onWidthChanged)
}

// person abre os dados de um participante com e sem conversa e volta aos dados do grupo.
func (t *uiTest) person() {
	a := t.a
	const stranger = "5511900001234@s.whatsapp.net"
	var who string
	t.open(stFamilia, nil)
	t.do("participante: nome clicável no balão", func() {
		for _, r := range a.chat.rows {
			if r.bubble == nil {
				continue
			}
			if l := findClass(r.bubble, "sender"); l != nil {
				t.ok(gtk.BaseWidget(l).HasCSSClass("click"), "nome do participante não é clicável")
				who = r.m.SenderJID
				break
			}
		}
		t.ok(who != "", "nenhum balão com nome no grupo")
		a.showPerson(who, "")
		t.ok(a.info.visible() && a.info.jid == who && a.info.from == "", "clique no nome não abriu os dados da pessoa")
	})
	t.infoReady("dados do participante não carregaram", &who)
	t.do("participante: pelo painel do grupo, volta a ele", func() {
		a.toggleInfo()
		t.ok(a.info.visible() && a.info.jid == stFamilia, "cabeçalho não trocou para os dados do grupo")
		a.showPerson(stranger, "Fulano")
		t.ok(a.info.jid == stranger && a.info.from == stFamilia, "dados de quem não tem conversa não abriram")
		t.ok(t.chat(stranger) == nil, "ver os dados criou uma conversa")
	})
	t.add(600, func() {
		a.info.closeBtn.Emit("clicked")
		t.ok(a.info.visible() && a.info.jid == stFamilia && a.info.from == "", "voltar não mostrou os dados do grupo")
		a.info.hide()
	})
	t.noError("dados do participante")
}
