package ui

import (
	"fmt"
	"image/color"
	"path/filepath"
	"strings"

	"whats-go/internal/model"
)

// sidebarPreview confere o TEXTO MOSTRADO na linha da lista lateral depois de responder:
// a própria mensagem (tique + texto, sem "Você:") substitui a última da outra pessoa, para
// cada tipo de envio, com a conversa aberta, no topo, fixada, em grupo e aberta pela busca.
func (t *uiTest) sidebarPreview() {
	a := t.a
	s := a.sidebar
	cv := a.chat
	shown := func(jid string) (string, bool, bool) {
		for _, r := range s.rows {
			if r.jid == jid {
				return r.preview.Text(), r.tick.da.Visible(), true
			}
		}
		return "", false, false
	}
	png := filepath.Join(t.tmp, "previa.png")
	_ = writePNG(png, 64, 48, color.RGBA{200, 40, 40, 255})
	var sticker string
	n := 0
	// incoming: a outra pessoa fala por último; send: envia (com a conversa aberta);
	// want: trecho que tem de aparecer na prévia
	check := func(where, jid string, send func(in string), want string) {
		n++
		k := n
		var in string
		t.do(fmt.Sprintf("prévia: %s — %s", where, want), func() {
			sender := "5511987650001@s.whatsapp.net"
			if !strings.HasSuffix(jid, "@g.us") {
				sender = jid
			}
			in = t.h.Incoming(jid, sender, fmt.Sprintf("autoteste: pergunta %d", k))
		})
		t.wait(fmt.Sprintf("prévia %s: a mensagem da pessoa não apareceu na lista", where), 2000, func() bool {
			txt, tick, ok := shown(jid)
			return ok && strings.Contains(txt, fmt.Sprintf("pergunta %d", k)) && !tick
		})
		t.do("", func() { send(in) })
		t.wait(fmt.Sprintf("prévia %s: a resposta (%s) não apareceu na lista", where, want), 3000, func() bool {
			txt, tick, ok := shown(jid)
			return ok && strings.Contains(txt, want) && tick && !strings.HasPrefix(txt, "Você")
		})
		t.do("", func() {
			txt, tick, ok := shown(jid)
			c := t.chat(jid)
			t.ok(ok && c != nil && c.LastFromMe && txt == s.previewLine(c) && tick,
				fmt.Sprintf("prévia %s: mostrado %q (tique %v), banco %q", where, txt, tick, c.LastPreview))
		})
	}
	text := func(jid, msg string) func(string) {
		return func(string) {
			if cv.jid != jid {
				a.openChat(jid, nil)
			}
			cv.composer.setText(msg)
			cv.composer.send()
		}
	}
	t.do("prévia: preparar", func() {
		if m := t.find(model.TypeSticker, func(m *model.Message) bool { return fileExists(m.MediaPath) }); m != nil {
			sticker = m.MediaPath
		}
		t.ok(sticker != "", "prévia: sem figurinha baixada no demo")
		a.openChat(stCarla, nil)
	})
	// conversa aberta (individual): cada tipo
	check("aberta", stCarla, text(stCarla, "autoteste: resposta em texto"), "resposta em texto")
	check("aberta, citando", stCarla, func(in string) {
		if m := t.msg(stCarla, in); m != nil {
			cv.composer.setReply(m)
		}
		cv.composer.setText("autoteste: resposta citada")
		cv.composer.send()
	}, "resposta citada")
	check("aberta, foto", stCarla, func(string) {
		a.run("enviar", func() error {
			return a.be.SendMedia(stCarla, png, model.TypeImage, "autoteste: legenda", model.SendOpts{})
		})
	}, "legenda")
	check("aberta, figurinha", stCarla, func(string) {
		a.run("enviar", func() error { return a.be.SendMedia(stCarla, sticker, model.TypeSticker, "", model.SendOpts{}) })
	}, "Figurinha")
	check("aberta, encaminhada", stCarla, func(in string) {
		a.run("encaminhar", func() error { return a.be.ForwardMessage(stCarla, in, stCarla) })
	}, "pergunta") // a própria pergunta, encaminhada de volta: agora minha
	// grupo fixado (Família)
	check("grupo fixado", stFamilia, text(stFamilia, "autoteste: resposta no grupo fixado"), "resposta no grupo fixado")
	// resposta em particular a uma mensagem do grupo
	check("resposta em particular", stCarla, func(string) {
		l := t.last(stFamilia)
		if l == nil {
			return
		}
		o := model.SendOpts{}
		quoteOpts(&o, l, stCarla)
		a.run("enviar", func() error { return a.be.SendText(stCarla, "autoteste: em particular", o) })
	}, "em particular")
	check("grupo", stEquipe, text(stEquipe, "autoteste: resposta no grupo"), "resposta no grupo")
	// conversa já no topo da lista (a primeira não fixada: a Equipe, que recebeu a última
	// resposta acima), com outra conversa aberta
	t.do("prévia: Equipe no topo, outra conversa aberta", func() {
		top := ""
		for _, j := range s.order {
			if c := s.chats[j]; c != nil && !c.Pinned {
				top = j
				break
			}
		}
		t.ok(top == stEquipe, "prévia: a Equipe deveria estar no topo: "+top)
		a.openChat(stFamilia, nil)
	})
	check("no topo, outra aberta", stEquipe, func(string) {
		a.run("enviar", func() error { return a.be.SendText(stEquipe, "autoteste: no topo", model.SendOpts{}) })
	}, "no topo")
	// aberta pela busca: a prévia na lista de resultados acompanha a resposta
	t.do("prévia: abrir pela busca", func() {
		a.closeChat()
		s.search.SetText("987650002") // pelo número (JID)
	})
	t.wait("prévia: a busca não achou a Carla", 2000, func() bool { return s.hitPrev[stCarla] != nil })
	t.do("", func() {
		a.openChat(stCarla, nil)
		cv.composer.setText("autoteste: resposta com a busca aberta")
		cv.composer.send()
	})
	t.wait("prévia: resultado da busca ficou com a prévia antiga", 3000, func() bool {
		l := s.hitPrev[stCarla]
		return l != nil && strings.Contains(l.Text(), "resposta com a busca aberta")
	})
	t.do("prévia: fechar a busca", func() { s.search.SetText("") })
	t.wait("prévia: lista não voltou com a resposta", 3000, func() bool {
		txt, tick, ok := shown(stCarla)
		return s.stack.VisibleChildName() == "list" && ok && tick && strings.Contains(txt, "resposta com a busca aberta")
	})
	t.noError("prévia da lista lateral")
}
