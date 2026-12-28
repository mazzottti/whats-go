package ui

import (
	"fmt"
	"image/color"
	"path/filepath"
	"strings"

	"whats-go/internal/model"
)

// envio confere a pré-visualização de vários arquivos (fila, remover, uma legenda só, limite
// de 30, temporários colados), a memória depois de fechar com fotos grandes e o envio com
// visualização única. Roda na conversa da Carla, logo depois dos anexos.
func (t *uiTest) envio() {
	a := t.a
	c := a.chat.composer
	var p [3]string
	var d *attachDialog
	t.do("vários arquivos: prévia com 3 fotos", func() {
		for i := range p {
			p[i] = filepath.Join(t.tmp, fmt.Sprintf("envio-%d.png", i+1))
			t.ok(writePNG(p[i], 240, 160, color.RGBA{uint8(60 * (i + 1)), 0, 0, 255}) == nil, "não gravou a imagem de teste")
		}
		d = c.attachFiles(p[:], "")
		if d == nil {
			t.ok(false, "prévia de vários arquivos não abriu")
			return
		}
		t.ok(len(d.items) == 3 && d.stripWrap.Visible(), "fila de miniaturas ausente com 3 arquivos")
		t.ok(d.items[0].btn != nil && d.items[0].btn.HasCSSClass("selected"), "o primeiro não abriu em destaque")
		t.ok(!d.asSticker.Visible(), "\"enviar como figurinha\" aparece com 3 arquivos")
		t.ok(!d.viewOnce.Visible(), "visualização única aparece com 3 arquivos")
		t.ok(d.caption.Visible(), "sem legenda com 3 fotos")
		t.ok(d.count.Text() == "3 arquivos", "contador: "+d.count.Text())
	})
	t.wait("miniaturas da fila não carregaram", 3000, func() bool {
		if d == nil {
			return false
		}
		for _, it := range d.items {
			if !it.shown {
				return false
			}
		}
		return true
	})
	t.do("vários arquivos: escolher, remover e enviar", func() {
		if d == nil {
			return
		}
		d.selectItem(2)
		t.ok(d.sel == 2 && d.pic != nil && d.items[2].btn.HasCSSClass("selected") && !d.items[0].btn.HasCSSClass("selected"),
			"escolher a terceira não a pôs em destaque")
		d.removeItem(1)
		t.ok(len(d.items) == 2 && d.sel == 1 && d.items[1].path == p[2] && d.strip.ObserveChildren().NItems() == 2,
			fmt.Sprintf("remover a do meio: %d itens, escolhida %d", len(d.items), d.sel))
		t.ok(d.count.Text() == "2 arquivos", "contador depois de remover: "+d.count.Text())
		d.caption.SetText("duas fotos")
		d.send()
	})
	t.wait("as 2 fotos não chegaram na ordem com a legenda só na primeira", 4000, func() bool {
		ms, _ := a.st.MessagesBefore(stCarla, nil, 2) // da mais antiga para a mais nova
		return len(ms) == 2 && ms[0].MediaPath == p[0] && ms[0].Text == "duas fotos" && ms[0].Type == model.TypeImage &&
			ms[1].MediaPath == p[2] && ms[1].Text == "" && ms[1].Type == model.TypeImage
	})
	t.noError("envio de vários arquivos")

	// limite de 30: os primeiros 30 entram, com aviso
	t.do("vários arquivos: limite de 30", func() {
		many := make([]string, 31)
		for i := range many {
			many[i] = p[i%3]
		}
		d = c.attachFiles(many, "")
		t.ok(d != nil && len(d.items) == maxAttach, "o limite de 30 arquivos não foi aplicado")
		t.ok(strings.Contains(a.toast.lbl.Text(), "30"), "sem aviso do limite: "+a.toast.lbl.Text())
		if d != nil {
			a.closeWindow(d.win)
		}
	})
	t.wait("fechar a prévia de 30 não a soltou", 2000, func() bool { return a.dlg.attach == nil })

	// tipos misturados: cada um com o seu tipo; sem visualização única nem figurinha
	doc := filepath.Join(t.tmp, "relatorio.pdf")
	t.do("vários arquivos: tipos misturados", func() {
		d = c.attachFiles([]string{p[0], doc, filepath.Join(t.tmp, "clipe.mp4")}, "")
		if d == nil {
			t.ok(false, "prévia mista não abriu")
			return
		}
		t.ok(d.items[1].kind == model.TypeDocument && d.items[2].kind == model.TypeVideo, "tipos misturados errados")
		d.selectItem(1)
		t.ok(d.pic == nil, "documento em destaque mostrou imagem")
		t.ok(!d.viewOnce.Visible() && !d.asSticker.Visible(), "opções de arquivo único com 3 tipos")
		// tirando até sobrar uma foto, a prévia volta a ser a de um arquivo
		d.removeItem(2)
		d.removeItem(1)
		d.removeItem(0) // o último não sai
		t.ok(len(d.items) == 1 && !d.stripWrap.Visible() && d.asSticker.Visible() && d.viewOnce.Visible(),
			"com uma foto restante a prévia não voltou ao normal")
		a.closeWindow(d.win)
	})

	// colados: remover apaga o temporário; cancelar apaga os outros; o arquivo do usuário fica
	var tmp1, tmp2 string
	t.do("vários arquivos: temporários colados", func() {
		tmp1 = a.saveTempTexture(pngTexture(p[0]))
		tmp2 = a.saveTempTexture(pngTexture(p[1]))
		d = c.attachFiles([]string{tmp1, tmp2, p[2]}, "")
		if d == nil {
			t.ok(false, "prévia com colados não abriu")
			return
		}
		t.ok(d.items[0].temp && d.items[1].temp && !d.items[2].temp, "temporários não marcados")
		d.removeItem(0)
		t.ok(!fileExists(tmp1) && !a.tempFiles[tmp1], "remover o colado não apagou o temporário")
		a.closeWindow(d.win)
	})
	t.wait("cancelar não apagou o colado restante (ou apagou o do usuário)", 2000, func() bool {
		return !fileExists(tmp2) && !a.tempFiles[tmp2] && fileExists(p[2])
	})

	// memória: 10 fotos grandes, abrir e fechar três vezes; a janela é liberada e o RSS não sobe
	big := filepath.Join(t.tmp, "grande.png")
	var rss []int
	var base int
	for round := 0; round < 3; round++ {
		t.do(fmt.Sprintf("memória: prévia com 10 fotos grandes (%d)", round+1), func() {
			if round == 0 {
				t.ok(writePNG(big, 4000, 3000, color.RGBA{30, 0, 0, 255}) == nil, "não gravou a foto grande")
			}
			list := make([]string, 10)
			for i := range list {
				list[i] = big
			}
			base = aliveCount()
			d = c.attachFiles(list, "")
			if d != nil {
				watchAlive(d.win)
			}
		})
		t.wait("memória: miniaturas grandes não carregaram", 20000, func() bool {
			if d == nil {
				return false
			}
			for _, it := range d.items {
				if !it.shown {
					return false
				}
			}
			return true
		})
		t.do("", func() {
			if d != nil {
				a.closeWindow(d.win)
			}
		})
		t.wait("memória: a prévia com 10 fotos não foi liberada ao fechar", 6000, func() bool { return aliveCount() <= base })
		t.add(2500, func() { rss = append(rss, rssKB()) }) // depois da faxina (scheduleFreeMemory)
	}
	t.do("memória: RSS depois de fechar", func() {
		fmt.Printf("[autoteste-ui] prévia com 10 fotos de 4000x3000: RSS depois de fechar %d / %d / %d MiB\n", rss[0]/1024, rss[1]/1024, rss[2]/1024)
		t.ok(rss[2]-rss[0] < 12*1024, fmt.Sprintf("memória presa depois de fechar a prévia: %+d KiB em duas aberturas", rss[2]-rss[0]))
	})

	// visualização única: só com uma imagem ou um vídeo
	t.do("visualização única: só com uma foto ou um vídeo", func() {
		for _, x := range []struct {
			path string
			want bool
		}{{doc, false}, {filepath.Join(t.tmp, "anim.gif"), false}, {filepath.Join(t.tmp, "clipe.mp4"), true}} {
			d = c.attachFile(x.path, "", false)
			if d == nil {
				continue
			}
			t.ok(d.viewOnce.Visible() == x.want, "visualização única com "+filepath.Base(x.path))
			a.closeWindow(d.win)
		}
		d = c.attachFile(p[0], "", false)
		if d == nil {
			t.ok(false, "prévia de uma foto não abriu")
			return
		}
		t.ok(d.viewOnce.Visible() && !d.stripWrap.Visible(), "uma foto: sem visualização única ou com fila")
		d.asSticker.SetActive(true)
		t.ok(!d.viewOnce.Visible(), "figurinha com visualização única")
		d.asSticker.SetActive(false)
		d.viewOnce.SetActive(true)
		d.caption.SetText("uma vez")
		d.send()
	})
	t.wait("mensagem de visualização única não ficou com ViewOnce e sem mídia", 4000, func() bool {
		m := t.last(stCarla)
		return m != nil && m.ViewOnce && m.Type == model.TypeImage && m.Text == "uma vez" &&
			m.MediaPath == "" && len(m.Thumb) == 0 && len(m.MediaMeta) == 0
	})
	t.do("", func() { t.ok(fileExists(p[0]), "o envio de visualização única apagou o arquivo do usuário") })
	t.noError("visualização única")
}
