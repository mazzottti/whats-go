package wa

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/types"

	"whats-go/internal/model"
)

// genMedia gera arquivos reais com ffmpeg (sem rede).
func genMedia(t *testing.T) map[string]string {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg ausente")
	}
	dir := t.TempDir()
	files := map[string]string{
		"image":   filepath.Join(dir, "foto.png"),
		"sticker": filepath.Join(dir, "transparente.png"),
		"mkv":     filepath.Join(dir, "clipe.mkv"),
		"mp4":     filepath.Join(dir, "clipe.mp4"),
		"gif":     filepath.Join(dir, "anim.gif"),
		"wav":     filepath.Join(dir, "gravacao.wav"),
		"pdf":     filepath.Join(dir, "relatório final.pdf"),
	}
	ff := func(args ...string) {
		cmd := exec.Command("ffmpeg", append([]string{"-nostdin", "-hide_banner", "-loglevel", "error", "-y"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("ffmpeg %v: %v\n%s", args, err, out)
		}
	}
	ff("-f", "lavfi", "-i", "testsrc=size=640x480:rate=1", "-frames:v", "1", files["image"])
	ff("-f", "lavfi", "-i", "color=c=red@0.5:size=300x200,format=rgba", "-frames:v", "1", files["sticker"])
	ff("-f", "lavfi", "-i", "testsrc=size=320x240:rate=25", "-f", "lavfi", "-i", "sine=frequency=440",
		"-t", "2", "-c:v", "mpeg4", "-c:a", "mp2", files["mkv"])
	ff("-f", "lavfi", "-i", "testsrc=size=320x240:rate=25", "-t", "2", "-c:v", "libx264", "-pix_fmt", "yuv420p", files["mp4"])
	ff("-f", "lavfi", "-i", "testsrc=size=160x120:rate=10", "-t", "1", files["gif"])
	ff("-f", "lavfi", "-i", "sine=frequency=300:duration=3", files["wav"])
	pdf := "%PDF-1.4\n1 0 obj<<>>endobj\ntrailer<<>>\n%%EOF\n" + strings.Repeat("x", 5000)
	must(t, os.WriteFile(files["pdf"], []byte(pdf), 0o600))
	return files
}

func listFilesIn(dir string, match func(string) bool) []string {
	var out []string
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && match(p) {
			out = append(out, p)
		}
		return nil
	})
	return out
}

// msgEvents devolve a sequência de eventos referentes a (chat, id), mais EvChat da conversa.
func msgEvents(l *evLog, chat, id string) []string {
	var out []string
	for _, e := range l.snapshot() {
		switch v := e.(type) {
		case model.EvMessageNew:
			if v.ChatJID == chat && v.ID == id {
				s := "new"
				if v.Notify {
					s = "new+notify"
				}
				out = append(out, s)
			}
		case model.EvMessageChanged:
			if v.ChatJID == chat && v.ID == id {
				out = append(out, "changed")
			}
		case model.EvChat:
			if v.JID == chat && len(out) > 0 {
				out = append(out, "chat")
			}
		}
	}
	return out
}

func TestITSendMediaOffline(t *testing.T) {
	files := genMedia(t)
	e := newIT(t)
	// mensagem recebida para citar
	e.inject(live(tAna, tAna, "Q1", time.Now().Add(-time.Minute), txt("manda as fotos")))
	beforeTmp := listFilesIn(os.TempDir(), func(p string) bool { return strings.Contains(filepath.Base(p), "whatsmeow-upload") })

	type tc struct {
		name, file string
		kind       model.MsgType
		caption    string
		converted  bool
		mime       string
		w, h, dur  int
		thumb      bool
		fileName   string
	}
	cases := []tc{
		{"imagem", files["image"], model.TypeImage, "olha", false, "image/png", 640, 480, 0, true, "foto.png"},
		{"vídeo mkv", files["mkv"], model.TypeVideo, "vídeo", true, "video/mp4", 320, 240, 2, true, "clipe.mkv"},
		{"vídeo mp4", files["mp4"], model.TypeVideo, "", false, "video/mp4", 320, 240, 2, true, "clipe.mp4"},
		{"gif", files["gif"], model.TypeGIF, "", true, "video/mp4", 160, 120, 1, true, "anim.gif"},
		{"voz", files["wav"], model.TypeVoice, "ignorada", true, "audio/ogg; codecs=opus", 0, 0, 3, false, ""},
		{"áudio", files["wav"], model.TypeAudio, "", false, "audio/", 0, 0, 3, false, "gravacao.wav"},
		{"documento", files["pdf"], model.TypeDocument, "segue", false, "application/pdf", 0, 0, 0, false, "relatório final.pdf"},
		{"figurinha", files["sticker"], model.TypeSticker, "ignorada", true, "image/webp", 512, 512, 0, true, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e.t = t
			before := map[string]bool{}
			for _, m := range walkBack(t, e.st, tAna.String(), 100) {
				before[m.ID] = true
			}
			e.log.reset()
			start := time.Now()
			err := e.c.SendMedia(tAna.String(), c.file, c.kind, c.caption, model.SendOpts{QuotedID: "Q1"})
			if !errors.Is(err, errNotConnected) {
				t.Fatalf("SendMedia desconectado: %v", err)
			}
			if d := time.Since(start); d > 30*time.Second {
				t.Errorf("falha demorou %v", d)
			}
			var m *model.Message
			for _, x := range walkBack(t, e.st, tAna.String(), 100) {
				if !before[x.ID] {
					if m != nil {
						t.Fatal("mais de uma mensagem nova")
					}
					x := x
					m = &x
				}
			}
			if m == nil {
				t.Fatal("mensagem não ficou no store")
			}
			if m.Status != model.StatusError || !m.FromMe || m.Type != c.kind || m.SenderJID != tMe.String() {
				t.Errorf("status/tipo: %+v", m.Status)
			}
			wantText := c.caption
			if c.kind == model.TypeVoice || c.kind == model.TypeSticker {
				wantText = ""
			}
			if m.Text != wantText {
				t.Errorf("texto %q, esperado %q", m.Text, wantText)
			}
			if !strings.HasPrefix(m.Mime, c.mime) {
				t.Errorf("mime %q, esperado %q", m.Mime, c.mime)
			}
			if m.Width != c.w || m.Height != c.h || m.Duration != c.dur {
				t.Errorf("dimensões/duração %dx%d %ds, esperado %dx%d %ds", m.Width, m.Height, m.Duration, c.w, c.h, c.dur)
			}
			if c.thumb != (len(m.Thumb) > 0) || (c.thumb && (!bytes.HasPrefix(m.Thumb, []byte{0xFF, 0xD8}) || len(m.Thumb) > 10<<10)) {
				t.Errorf("miniatura: %d bytes", len(m.Thumb))
			}
			if c.kind == model.TypeVoice {
				nz := 0
				for _, v := range m.Waveform {
					if v > 0 {
						nz++
					}
				}
				if len(m.Waveform) != 64 || nz < 32 {
					t.Errorf("waveform: %v", m.Waveform)
				}
			}
			if c.fileName != "" && m.FileName != c.fileName {
				t.Errorf("FileName %q, esperado %q", m.FileName, c.fileName)
			}
			if m.QuotedID != "Q1" || m.QuotedPreview != "manda as fotos" || m.QuotedSender != tAna.String() {
				t.Errorf("citação: %q %q %q", m.QuotedID, m.QuotedPreview, m.QuotedSender)
			}
			if len(m.MediaMeta) != 0 {
				t.Error("MediaMeta gravado sem upload")
			}
			st, err := os.Stat(m.MediaPath)
			if err != nil {
				t.Fatalf("MediaPath %q: %v", m.MediaPath, err)
			}
			if m.FileSize != st.Size() {
				t.Errorf("FileSize %d, arquivo %d", m.FileSize, st.Size())
			}
			inCache := strings.HasPrefix(m.MediaPath, filepath.Join(e.cache, "media")+string(os.PathSeparator))
			if c.converted != inCache || (!c.converted && m.MediaPath != c.file) {
				t.Errorf("MediaPath %q (convertido=%v)", m.MediaPath, c.converted)
			}
			ch := e.chat(tAna)
			if ch.LastStatus != model.StatusError || !ch.LastFromMe || ch.Unread != 1 {
				t.Errorf("conversa: %+v", ch)
			}
			checkChatSummary(t, e.st, *ch)
			seq := strings.Join(msgEvents(e.log, tAna.String(), m.ID), ",")
			if seq != "new,chat,changed,changed,chat" {
				t.Errorf("eventos: %s", seq)
			}
		})
	}
	e.t = t
	// nada de temporário órfão: tmp/ do cache vazio, nada em /tmp, nada de upload-*.enc
	if left := listFilesIn(e.tools.TmpDir(), func(string) bool { return true }); len(left) != 0 {
		t.Errorf("tmp/ do cache com sobras: %v", left)
	}
	afterTmp := listFilesIn(os.TempDir(), func(p string) bool { return strings.Contains(filepath.Base(p), "whatsmeow-upload") })
	if len(afterTmp) > len(beforeTmp) {
		t.Errorf("arquivo de upload deixado em /tmp: %v", afterTmp)
	}
	if enc := listFilesIn(e.cache, func(p string) bool { return strings.HasSuffix(p, ".enc") }); len(enc) != 0 {
		t.Errorf("upload cifrado órfão: %v", enc)
	}
	conv := listFilesIn(filepath.Join(e.cache, "media"), func(string) bool { return true })
	if len(conv) != 4 {
		t.Errorf("esperava 4 convertidos no cache (mkv, gif, voz, figurinha): %v", conv)
	}
}

func TestITSendOffline(t *testing.T) {
	e := newIT(t)
	e.inject(live(tAna, tAna, "Q1", time.Now().Add(-time.Minute), txt("pergunta")))
	type send struct {
		name string
		fn   func() error
		typ  model.MsgType
	}
	sends := []send{
		{"texto", func() error {
			return e.c.SendText(tAna.String(), "resposta", model.SendOpts{QuotedID: "Q1", Mentions: []string{itCarlaL.String()}})
		}, model.TypeText},
		{"localização", func() error { return e.c.SendLocation(tAna.String(), -23.5, -46.6, "Aqui", model.SendOpts{}) }, model.TypeLocation},
		{"contato", func() error {
			return e.c.SendContact(tAna.String(), model.Contact{Name: "Beto", Phone: "+55 21 97777-6666"}, model.SendOpts{})
		}, model.TypeContact},
		{"enquete", func() error { return e.c.SendPoll(tAna.String(), "Hoje?", []string{"Sim", "Não"}, 1) }, model.TypePoll},
		{"reencaminhar", func() error { return e.c.ForwardMessage(tAna.String(), "Q1", tBeto.String()) }, model.TypeText},
	}
	for _, s := range sends {
		e.log.reset()
		err := s.fn()
		if !errors.Is(err, errNotConnected) {
			t.Errorf("%s: erro %v", s.name, err)
		}
		var newID, chat string
		for _, ev := range e.log.snapshot() {
			if n, ok := ev.(model.EvMessageNew); ok {
				newID, chat = n.ID, n.ChatJID
				if n.Notify {
					t.Errorf("%s: mensagem própria notificou", s.name)
				}
			}
		}
		if newID == "" {
			t.Errorf("%s: sem EvMessageNew", s.name)
			continue
		}
		m, _ := e.st.Message(chat, newID)
		if m == nil || m.Status != model.StatusError || m.Type != s.typ || !m.FromMe {
			t.Errorf("%s: %+v", s.name, m)
			continue
		}
		if seq := strings.Join(msgEvents(e.log, chat, newID), ","); seq != "new,chat,changed,chat" {
			t.Errorf("%s: eventos %s", s.name, seq)
		}
		ch, _ := e.st.Chat(chat)
		if ch.LastStatus != model.StatusError {
			t.Errorf("%s: status na lista %d", s.name, ch.LastStatus)
		}
		switch s.name {
		case "texto":
			if m.QuotedPreview != "pergunta" || len(m.Mentions) != 1 || m.Mentions[0] != itCarla.String() {
				t.Errorf("texto: citação/menção %+v", m)
			}
		case "reencaminhar":
			if !m.Forwarded || chat != tBeto.String() || m.Text != "pergunta" {
				t.Errorf("reencaminhada: %+v", m)
			}
		case "enquete":
			if !strings.Contains(m.Extra, `"Sim"`) {
				t.Errorf("enquete: %s", m.Extra)
			}
		}
	}
	// ações sobre mensagens existentes: erro, sem mexer no store
	before := e.allChats()
	q1 := e.msg(tAna, "Q1")
	for name, fn := range map[string]func() error{
		"reação":      func() error { return e.c.SendReaction(tAna.String(), "Q1", "👍") },
		"editar":      func() error { return e.c.EditMessage(tAna.String(), "Q1", "x") },
		"apagar":      func() error { return e.c.RevokeMessage(tAna.String(), "Q1") },
		"votar":       func() error { return e.c.VotePoll(tAna.String(), "Q1", []string{"Sim"}) },
		"estrela":     func() error { return e.c.StarMessage(tAna.String(), "Q1", true) },
		"para mim":    func() error { return e.c.DeleteForMe(tAna.String(), "Q1") },
		"fixar":       func() error { return e.c.PinChat(tAna.String(), true) },
		"silenciar":   func() error { return e.c.MuteChat(tAna.String(), -1) },
		"arquivar":    func() error { return e.c.ArchiveChat(tAna.String(), true) },
		"apagar cv":   func() error { return e.c.DeleteChat(tAna.String()) },
		"não lida":    func() error { return e.c.MarkUnread(tAna.String()) },
		"grupo":       func() error { _, err := e.c.GroupInfo(t.Context(), tGroup.String()); return err },
		"baixar":      func() error { _, err := e.c.DownloadMedia(t.Context(), tAna.String(), "Q1"); return err },
		"avatar":      func() error { _, err := e.c.Avatar(t.Context(), tAna.String()); return err },
		"texto vazio": func() error { return e.c.SendText(tAna.String(), "  ", model.SendOpts{}) },
	} {
		if err := fn(); err == nil {
			t.Errorf("%s: deveria falhar sem conexão", name)
		}
	}
	e.c.SetTyping(tAna.String(), true, false) // não bloqueia nem quebra
	e.c.SubscribePresence(tAna.String())
	after := e.allChats()
	for jid, ch := range before {
		if after[jid] != ch {
			t.Errorf("ação offline mudou %s: %+v → %+v", jid, ch, after[jid])
		}
	}
	if q := e.msg(tAna, "Q1"); q.Starred != q1.Starred || len(q.Reactions) != 0 || q.Text != q1.Text {
		t.Errorf("ação offline mudou Q1: %+v", q)
	}
	// MarkRead sem conexão: zera localmente e avisa que não enviou os recibos
	if err := e.c.MarkRead(tAna.String()); !errors.Is(err, errNotConnected) {
		t.Errorf("MarkRead: %v", err)
	}
	if ch := e.chat(tAna); ch.Unread != 0 {
		t.Errorf("MarkRead não zerou localmente: %d", ch.Unread)
	}
	_ = types.EmptyJID
}

func TestITSendUnpaired(t *testing.T) {
	c, fs, l := newTestClient(t)
	if err := c.SendText(tAna.String(), "x", model.SendOpts{}); !errors.Is(err, errNotConnected) {
		t.Fatalf("erro: %v", err)
	}
	if err := c.SendMedia(tAna.String(), "/nao/existe.png", model.TypeImage, "", model.SendOpts{}); !errors.Is(err, errNotConnected) {
		t.Fatalf("erro: %v", err)
	}
	if len(fs.chats) != 0 || len(l.snapshot()) != 0 {
		t.Errorf("sem pareamento nada deve ser gravado: %v %v", fs.chats, l.snapshot())
	}
}
