package ui

import (
	"context"
	"fmt"
	"os"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"whats-go/internal/model"
)

// Autoteste da visualização única (viewonce.go), na conversa do Thiago (demo/viewonce.go). Só
// fotos são abertas: o vídeo carregaria o GStreamer e mudaria a memória medida no fim.

const stThiago = "5511987650012@s.whatsapp.net"

// hasPicture diz se há uma gtk.Picture com imagem na subárvore de w.
func hasPicture(w gtk.Widgetter) bool {
	if p, ok := w.(*gtk.Picture); ok && p.Paintable() != nil {
		return true
	}
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if hasPicture(c) {
			return true
		}
	}
	return false
}

func (t *uiTest) unica() {
	a := t.a
	h := t.h
	// mensagens de visualização única da conversa, por papel
	var img, img2, vid, aud, mine, seen, opened string // img2: a que é revista com a chave
	t.do("visualização única: semeadura", func() {
		ms, _ := a.st.MessagesBefore(stThiago, nil, 50)
		for i := range ms {
			m := &ms[i]
			if !m.ViewOnce {
				continue
			}
			switch {
			case m.FromMe && m.Status >= model.StatusPlayed:
				seen = m.ID
			case m.FromMe:
				mine = m.ID
			case m.ViewOnceOpened():
				opened = m.ID
			case m.Type == model.TypeImage && m.Text == "":
				img2 = m.ID
			case m.Type == model.TypeImage:
				img = m.ID
			case m.Type == model.TypeVideo:
				vid = m.ID
			case m.Type == model.TypeVoice:
				aud = m.ID
			}
		}
		t.ok(img != "" && img2 != "" && vid != "" && aud != "" && mine != "" && seen != "" && opened != "",
			fmt.Sprintf("semeadura incompleta: %q %q %q %q %q %q %q", img, img2, vid, aud, mine, seen, opened))
		c := t.chat(stThiago)
		t.ok(c != nil && c.LastPreview == "Foto de visualização única", "prévia da lista: "+fmt.Sprint(c))
		if m := t.msg(stThiago, img); m != nil {
			t.ok(previewText(m) == "Foto de visualização única", "prévia (citação/notificação): "+previewText(m))
		}
		_ = a.st.SetSetting(model.SetViewOnceKeep, "")
		delete(a.settings, model.SetViewOnceKeep)
	})
	t.open(stThiago, nil)
	// os IDs só existem quando os passos rodam: sem a semeadura, os passos não fazem nada
	ready := func() bool {
		return img != "" && img2 != "" && vid != "" && aud != "" && mine != "" && seen != "" && opened != ""
	}
	row := func(id string) *msgRow { return a.chat.byID[id] }
	openVO := func(id string) {
		if r := row(id); r != nil {
			a.chat.openViewOnce(r)
		} else {
			t.ok(false, "linha não carregada: "+id)
		}
	}
	card := func(id string) gtk.Widgetter {
		if r := row(id); r != nil && r.bubble != nil {
			return findClass(r.bubble, "vo-card")
		}
		return nil
	}
	t.do("visualização única: cartões sem miniatura", func() {
		if !ready() {
			return
		}
		for _, c := range []struct{ id, text string }{
			{img, "Foto de visualização única"}, {img2, "Foto de visualização única"}, {vid, "Vídeo de visualização única"}, {aud, "Ouça no celular"},
			{mine, "Foto de visualização única"}, {seen, "Aberta"}, {opened, "Aberta"},
		} {
			w := card(c.id)
			t.ok(w != nil, "sem cartão: "+c.text)
			if w == nil {
				continue
			}
			t.ok(labelHas(w, c.text), "cartão sem o texto "+c.text)
			t.ok(!hasPicture(row(c.id).bubble), "cartão com miniatura: "+c.text)
		}
		t.ok(!labelHas(row(vid).bubble, "legenda que só aparece"), "a legenda aparece fora do visualizador")
	})
	t.do("visualização única: menu sem encaminhar, favoritar, salvar nem tarefa", func() {
		if !ready() {
			return
		}
		m := t.msg(stThiago, img)
		items := a.chat.messageActions(m, "")
		for _, l := range []string{"Encaminhar", "Favoritar", "Salvar como…", "Adicionar tarefa", "Copiar"} {
			t.ok(action(items, l) == nil, "menu da visualização única tem "+l)
		}
		t.ok(action(items, "Responder") != nil, "menu sem responder")
	})
	t.do("visualização única: a minha e a aberta não abrem", func() {
		if !ready() {
			return
		}
		for _, id := range []string{mine, seen, opened, aud} {
			openVO(id)
		}
		t.ok(a.dlg.viewer == nil, "abriu o visualizador para mensagem que não abre")
	})

	// --- padrão: abre uma vez ---
	var path string
	var n0 int
	t.do("visualização única: abre a foto (padrão)", func() {
		if !ready() {
			return
		}
		if h != nil {
			n0, _ = h.Calls("viewonce")
		}
		openVO(img)
	})
	t.wait("a foto de visualização única não apareceu", 5000, func() bool {
		v := a.dlg.viewer
		return v != nil && v.voPath != "" && v.tex != nil
	})
	t.do("visualização única: visualizador sem salvar nem navegar; marcada como aberta", func() {
		if !ready() {
			return
		}
		v := a.dlg.viewer
		if v == nil {
			return
		}
		path = v.voPath
		t.ok(!v.saveB.Visible() && !v.openB.Visible(), "visualizador oferece salvar/abrir em outro programa")
		t.ok(!v.prevB.Sensitive() && !v.nextB.Sensitive(), "visualizador navega a partir da visualização única")
	})
	t.wait("a mensagem não foi marcada como aberta", 3000, func() bool {
		m := t.msg(stThiago, img)
		return m != nil && m.ViewOnceOpened() && len(m.MediaMeta) == 0 && m.MediaPath == "" && m.Thumb == nil
	})
	if h != nil {
		t.do("visualização única: uma marcação", func() {
			if !ready() {
				return
			}
			n, _ := h.Calls("viewonce")
			t.ok(n == n0+1, fmt.Sprintf("marcações: %d", n-n0))
		})
	}
	t.do("visualização única: fecha", func() {
		if !ready() {
			return
		}
		if v := a.dlg.viewer; v != nil {
			v.close()
		}
	})
	t.wait("o arquivo não foi apagado ao fechar", 3000, func() bool {
		_, err := os.Stat(path)
		return path != "" && os.IsNotExist(err) && a.dlg.viewer == nil
	})
	t.wait("o cartão não passou a dizer Aberta", 3000, func() bool {
		w := card(img)
		return w != nil && labelHas(w, "Aberta")
	})
	t.do("visualização única: não reabre", func() {
		if !ready() {
			return
		}
		openVO(img)
		t.ok(a.dlg.viewer == nil, "reabriu a foto já aberta")
		_, err := a.be.DownloadMedia(context.Background(), stThiago, img)
		t.ok(err != nil, "baixou de novo a foto já aberta")
	})

	// --- chave de rever ---
	t.do("visualização única: chave em Privacidade, desligada, grava", func() {
		if !ready() {
			return
		}
		a.showSettings("privacy")
		s := a.dlg.settings
		t.ok(s != nil && s.voKeep != nil && !s.voKeep.Active(), "chave de rever ausente ou ligada por padrão")
		if s != nil && s.voKeep != nil {
			s.voKeep.SetActive(true)
		}
		v, _ := a.st.Setting(model.SetViewOnceKeep)
		t.ok(v == "1", "a chave de rever não gravou")
		a.closePanels()
	})
	for i := 1; i <= 2; i++ {
		t.do(fmt.Sprintf("visualização única: rever a foto (%dª vez)", i), func() {
			if ready() {
				openVO(img2)
			}
		})
		t.wait("a foto de visualização única não abriu com a chave", 5000, func() bool {
			v := a.dlg.viewer
			return v != nil && v.path != "" && v.m.ID == img2 && v.tex != nil
		})
		t.do("visualização única: fecha a foto revista", func() {
			if !ready() {
				return
			}
			v := a.dlg.viewer
			if v == nil {
				return
			}
			t.ok(v.voPath == "" && !v.saveB.Visible(), "com a chave, a foto seria apagada ou pode ser salva")
			path = v.path
			v.close()
		})
		t.wait("o visualizador não fechou", 3000, func() bool { return a.dlg.viewer == nil })
		t.do("visualização única: continua fechada para reabrir", func() {
			if !ready() {
				return
			}
			m := t.msg(stThiago, img2)
			t.ok(m != nil && !m.ViewOnceOpened() && fileExists(path), "com a chave, a foto foi marcada ou apagada")
		})
	}
	t.do("visualização única: desliga a chave", func() {
		if !ready() {
			return
		}
		a.showSettings("privacy")
		if s := a.dlg.settings; s != nil && s.voKeep != nil {
			t.ok(s.voKeep.Active(), "a chave de rever não persistiu")
			s.voKeep.SetActive(false)
		}
		v, _ := a.st.Setting(model.SetViewOnceKeep)
		t.ok(v == "0", "desligar a chave não gravou")
		a.closePanels()
	})
	t.noError("visualização única")
}
