package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"whats-go/internal/anim"
	"whats-go/internal/model"
)

// animations confere as figurinhas animadas (anim.go): quadros avançam só quando visíveis e
// com a janela em foco; param fora da tela, sem foco e com animações desligadas no GTK;
// arquivo corrompido ou enorme fica parado sem derrubar nada; o som só toca com clique; no
// seletor anima só a célula sob o mouse; tudo é liberado ao sair.
// WM_ANIM_SHOTS=<pasta> grava duas capturas da janela em instantes diferentes.
func (t *uiTest) animations(active *bool) {
	a := t.a
	cv := a.chat
	an := a.anim
	var first *model.Message // primeira das figurinhas animadas da Família (demo)
	var webp, snd *model.Message
	var lottie []*model.Message
	t.do("animadas: localizar as figurinhas do demo", func() {
		ms, _ := a.st.MessagesBefore(stFamilia, nil, 500)
		for i := range ms {
			m := &ms[i]
			if m.Type != model.TypeSticker {
				continue
			}
			ex := parseExtra(m.Extra)
			switch {
			case ex.Lottie:
				lottie = append(lottie, m)
			case ex.Animated && ex.Sound:
				snd = m
			case ex.Animated:
				webp = m
			}
			if ex.Animated && first == nil {
				first = m
			}
		}
		t.ok(webp != nil && snd != nil && len(lottie) == 2, "animadas: o demo deveria ter WebP, WebP com som e 2 Lottie")
	})
	t.add(10, func() {
		if first != nil {
			a.openChat(stFamilia, first)
		}
	})
	t.wait("animadas: a Família não abriu", 3000, func() bool { return cv.jid == stFamilia && cv.byID[webpID(webp)] != nil })
	t.add(300, func() { cv.scrollToMessage(webpID(webp)) })
	// o demo "baixa" as figurinhas visíveis; a linha é refeita com o arquivo
	t.wait("animadas: o WebP animado não chegou a animar", 6000, func() bool {
		ap := t.apFor(webp)
		return ap != nil && an.active[ap.key] == ap && ap.frames >= 3
	})
	t.do("animadas: estado", func() {
		path := ""
		if r := cv.byID[webpID(webp)]; r != nil {
			path = r.m.MediaPath
		}
		fmt.Printf("[ui] animadas: registradas=%d ativas=%d rodando=%v quadros=%d arquivo=%q\n",
			len(an.pics), len(an.active), an.running(), an.frames, path)
		for _, m := range []*model.Message{webp, snd} {
			if m != nil {
				sm, _ := a.st.Message(m.ChatJID, m.ID)
				fmt.Printf("[ui] animadas: %s linha=%v banco=%q\n", m.ID, cv.byID[m.ID] != nil, sm.MediaPath)
			}
		}
		for _, ap := range an.pics {
			r, ok := ap.pic.ComputeBounds(cv.scroll)
			var y, h float32
			if ok {
				y, h = r.Y(), r.Height()
			}
			fmt.Printf("[ui] animadas: registrada %s ativa=%v quebrada=%v mapeada=%v visível=%v y=%.0f h=%.0f dec=%v hover=%v\n", filepath.Base(ap.path),
				an.active[ap.key] != nil, ap.broken, ap.pic.Mapped(), an.visible(ap), y, h, ap.dec != nil, ap.hover)
		}
	})
	var f0 int
	t.do("animadas: quadros avançam com a figurinha visível e a janela em foco", func() {
		if t.apFor(webp) == nil {
			t.ok(false, "animadas: WebP animado não registrado")
			return
		}
		f0 = t.apFor(webp).frames
		t.ok(len(an.active) <= an.limit, fmt.Sprintf("animadas: %d animando (teto %d)", len(an.active), an.limit))
		t.ok(anim.Live() == len(an.active), fmt.Sprintf("animadas: %d decodificadores abertos para %d ativas", anim.Live(), len(an.active)))
		t.ok(an.timer != 0, "animadas: sem temporizador com figurinha animando")
	})
	t.add(500, func() {
		if ap := t.apFor(webp); ap == nil || ap.frames < f0+3 {
			t.ok(false, fmt.Sprintf("animadas: quadros não avançaram a partir de %d", f0))
		}
	})
	// capturas em dois instantes (quadros diferentes); o nó de desenho só existe entre
	// quadros, então tenta de novo por um tempo curto
	if dir := os.Getenv("WM_ANIM_SHOTS"); dir != "" {
		for _, n := range []string{"anim-1.png", "anim-2.png"} {
			path := filepath.Join(dir, n)
			t.wait("animadas: captura "+n, 2000, func() bool { return a.saveScreenshot(path) == nil })
			t.add(350, func() {})
		}
	}
	t.wait("animadas: a figurinha com som não animou", 3000, func() bool {
		ap := t.apFor(snd)
		return ap != nil && ap.frames > 0
	})

	// janela sem foco: para tudo (nenhum decodificador, nenhum temporizador)
	t.do("animadas: janela sem foco para tudo", func() {
		*active = false
		an.queue()
	})
	t.wait("animadas: continuou animando sem foco", 1000, func() bool {
		return len(an.active) == 0 && an.timer == 0 && anim.Live() == 0
	})
	t.do("", func() { f0 = an.frames })
	t.add(400, func() { t.ok(an.frames == f0, "animadas: quadros avançaram com a janela sem foco") })
	t.do("animadas: foco de volta retoma", func() {
		*active = true
		an.queue()
	})
	t.wait("animadas: não retomou com o foco", 2000, func() bool { return len(an.active) > 0 && an.timer != 0 })

	// gtk-enable-animations desligado: para; religado: volta
	t.do("animadas: animações desligadas no GTK", func() {
		gtk.SettingsGetDefault().SetObjectProperty("gtk-enable-animations", false)
	})
	t.wait("animadas: ignorou gtk-enable-animations", 1000, func() bool { return len(an.active) == 0 && an.timer == 0 })
	t.do("", func() { gtk.SettingsGetDefault().SetObjectProperty("gtk-enable-animations", true) })
	t.wait("animadas: não voltou com as animações religadas", 2000, func() bool { return len(an.active) > 0 })

	// som: nunca sozinho; o clique toca e o segundo clique para
	t.do("animadas: som da figurinha só com clique", func() {
		t.ok(cv.sound == nil, "animadas: som tocando sem clique")
		r := cv.byID[snd.ID]
		t.ok(r != nil && r.sound != nil, "animadas: figurinha com som sem botão")
		w := cv.byID[webpID(webp)]
		t.ok(w != nil && w.sound == nil, "animadas: botão de som em figurinha sem som")
		if r != nil && r.sound != nil {
			r.sound.Activate()
		}
	})
	t.wait("animadas: o som não começou", 3000, func() bool {
		s := cv.sound
		r := cv.byID[snd.ID]
		return s != nil && !s.loading && s.stop != nil && r != nil && r.sound.HasCSSClass("playing")
	})
	t.do("animadas: segundo clique para o som", func() { cv.byID[snd.ID].sound.Activate() })
	t.wait("animadas: o som não parou", 1000, func() bool {
		r := cv.byID[snd.ID]
		return cv.sound == nil && r != nil && !r.sound.HasCSSClass("playing")
	})

	// Lottie: com a rlottie, converte e anima; sem ela, fica parada com a dica
	for i := range 2 { // uma por vez: só as visíveis são convertidas e animadas
		t.do("", func() {
			if i < len(lottie) {
				cv.scrollToMessage(lottie[i].ID)
			}
		})
		t.wait("animadas: Lottie não converteu nem ficou parada", 15000, func() bool {
			if anim.RendererMissing() || i >= len(lottie) {
				return true
			}
			ap := t.apFor(lottie[i])
			return ap != nil && ap.frames > 0
		})
	}
	t.do("animadas: Lottie (resultado)", func() {
		if anim.RendererMissing() {
			fmt.Println("[ui] animadas: rlottie ausente; Lottie fica no primeiro quadro (dica:", anim.ErrNoRenderer.Error()+")")
		} else {
			fmt.Println("[ui] animadas: Lottie convertida para WebP e animando")
		}
	})

	// fora da tela: rolar até o fim tira as figurinhas da área visível
	t.do("animadas: rolar para fora da tela para", func() { cv.scrollToBottom() })
	t.wait("animadas: continuou animando fora da tela", 4000, func() bool {
		for _, ap := range an.active {
			if strings.Contains(ap.path, webpID(webp)) || strings.Contains(ap.path, snd.ID) {
				return false
			}
		}
		return true
	})

	// arquivos quebrados (conversa de robustez): ficam parados, o app segue
	var broken []*model.Message
	t.do("animadas: arquivos corrompidos/enormes", func() {
		ms, _ := a.st.MessagesBefore(stRobust, nil, 500)
		for i := range ms {
			if strings.Contains(ms[i].Extra, `"demo":`) {
				broken = append(broken, &ms[i])
			}
		}
		t.ok(len(broken) == 3, fmt.Sprintf("animadas: %d figurinhas quebradas no demo (esperado 3)", len(broken)))
		if len(broken) > 0 {
			a.openChat(stRobust, broken[0])
		}
	})
	t.wait("animadas: arquivos quebrados não chegaram", 6000, func() bool {
		if cv.jid != stRobust {
			return false
		}
		for _, m := range broken {
			if sm, _ := a.st.Message(m.ChatJID, m.ID); sm == nil || !fileExists(sm.MediaPath) || cv.byID[m.ID] == nil {
				return false
			}
		}
		return true
	})
	t.add(600, func() {
		// ficam no marcador (sem miniatura), nenhum decodificador aberto para eles
		for _, m := range broken {
			r := cv.byID[m.ID]
			if r == nil {
				continue
			}
			t.ok(t.apFor(&r.m) == nil, "animadas: arquivo quebrado registrado para animar: "+m.Extra)
			t.ok(findText(r.row, "Figurinha animada"), "animadas: arquivo quebrado sem o marcador: "+m.Extra)
		}
		t.ok(anim.Live() == len(an.active), "animadas: decodificador sobrando depois dos quebrados")
	})

	// sair: tudo liberado
	t.do("animadas: fechar a conversa libera tudo", func() { a.closeChat() })
	t.wait("animadas: recursos não liberados ao sair", 2000, func() bool {
		return len(an.pics) == 0 && len(an.active) == 0 && an.timer == 0 && anim.Live() == 0
	})

	// seletor: só a célula sob o mouse anima
	var cell *stkCell
	t.open(stFamilia, nil)
	t.do("animadas: seletor de figurinhas", func() {
		cv.composer.stickerCat = catFav // as animadas do demo estão no topo das favoritas
		cv.composer.openStickers()
	})
	t.wait("animadas: seletor sem célula animada", 6000, func() bool {
		pk := cv.composer.picker
		if pk == nil || !pk.ready {
			return false
		}
		for _, cl := range pk.cells {
			if cl.ap != nil && cl.ap.path != "" && cl.ap.pic.Mapped() {
				cell = cl
				return true
			}
		}
		return false
	})
	t.do("animadas: seletor parado sem o mouse", func() {
		for _, ap := range an.active {
			t.ok(!ap.hover, "animadas: célula do seletor animando sem o mouse em cima")
		}
		if cell != nil {
			an.setHover(cell.ap, true)
		}
	})
	t.wait("animadas: célula sob o mouse não animou", 2000, func() bool { return cell != nil && cell.ap.frames >= 3 })
	t.do("animadas: mouse sai, célula para", func() {
		if cell != nil {
			an.setHover(cell.ap, false)
		}
	})
	t.wait("animadas: célula continuou animando sem o mouse", 1000, func() bool { return cell == nil || an.active[cell.ap.key] == nil })
	t.do("animadas: fechar o seletor libera", func() {
		cell = nil
		cv.composer.closePickers()
	})
	t.wait("animadas: seletor fechado deixou decodificador", 2000, func() bool {
		for _, ap := range an.pics {
			if ap.hover {
				return false
			}
		}
		return cv.composer.picker == nil && anim.Live() == len(an.active)
	})
	t.noError("figurinhas animadas")
}

// webpID devolve o ID da mensagem (vazio se nil).
func webpID(m *model.Message) string {
	if m == nil {
		return ""
	}
	return m.ID
}

// apFor acha a figurinha animada registrada para a mensagem (nil se não está na tela).
func (t *uiTest) apFor(m *model.Message) *animPic {
	if m == nil {
		return nil
	}
	r := t.a.chat.byID[m.ID]
	if r == nil || r.m.MediaPath == "" {
		return nil
	}
	for _, ap := range t.a.anim.pics {
		if ap.path == r.m.MediaPath || ap.path == anim.WebPPath(r.m.MediaPath) {
			return ap
		}
	}
	return nil
}
