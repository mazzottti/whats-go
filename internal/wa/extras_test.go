package wa

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"

	"whats-go/internal/model"
)

func TestNormalizePhone(t *testing.T) {
	ok := map[string]string{
		"+55 (11) 98888-7777":          "5511988887777",
		"5511988887777":                "5511988887777",
		"(11) 98888-7777":              "5511988887777",
		"11988887777":                  "5511988887777",
		"1188887777":                   "551188887777",
		"011 98888 7777":               "5511988887777",
		"0 21 11 98888-7777":           "5511988887777", // código de operadora
		"0055 11 98888-7777":           "5511988887777",
		"+55 31 3333-4444":             "553133334444",
		"+1 415 555 1234":              "14155551234",
		"+44 7911 123456":              "447911123456",
		"5511988887777@s.whatsapp.net": "5511988887777",
		" 55.11.98888.7777 ":           "5511988887777",
	}
	for in, want := range ok {
		got, err := normalizePhone(in)
		if err != nil || got != want {
			t.Errorf("normalizePhone(%q) = %q, %v; quer %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "abc", "98888-7777", "988887777", "+55 00 98888-7777", "0 98", "1234", "+1234567890123456", "11 9888x7777"} {
		if got, err := normalizePhone(bad); err == nil {
			t.Errorf("normalizePhone(%q) = %q, deveria falhar", bad, got)
		}
	}
}

func TestBRVariants(t *testing.T) {
	cases := map[string][]string{
		"5511988887777": {"5511988887777", "551188887777"},
		"551188887777":  {"551188887777", "5511988887777"},
		"553133334444":  {"553133334444"}, // fixo
		"14155551234":   {"14155551234"},
	}
	for in, want := range cases {
		if got := brVariants(in); fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("brVariants(%s) = %v; quer %v", in, got, want)
		}
	}
}

func TestInviteCode(t *testing.T) {
	for in, want := range map[string]string{
		"https://chat.whatsapp.com/AbCdEfGhIjKlMn12":         "AbCdEfGhIjKlMn12",
		"chat.whatsapp.com/AbCdEfGhIjKlMn12":                 "AbCdEfGhIjKlMn12",
		"https://chat.whatsapp.com/invite/AbCdEfGhIjKlMn12/": "AbCdEfGhIjKlMn12",
		"AbCdEfGhIjKlMn12":                                   "AbCdEfGhIjKlMn12",
	} {
		if got, err := inviteCode(in); err != nil || got != want {
			t.Errorf("inviteCode(%q) = %q, %v", in, got, err)
		}
	}
	for _, bad := range []string{"https://evil.com/AbCdEfGhIjKlMn12", "abc", "AbCd EfGh IjKl", "https://chat.whatsapp.com/"} {
		if _, err := inviteCode(bad); err == nil {
			t.Errorf("inviteCode(%q) deveria falhar", bad)
		}
	}
}

func TestApplyExpiration(t *testing.T) {
	// texto simples vira ExtendedTextMessage com ContextInfo
	m := applyExpiration(&waE2E.Message{Conversation: proto.String("oi")}, 604800, 1700000000)
	x := m.GetExtendedTextMessage()
	if x.GetText() != "oi" || x.GetContextInfo().GetExpiration() != 604800 || x.GetContextInfo().GetEphemeralSettingTimestamp() != 1700000000 || m.Conversation != nil {
		t.Fatalf("texto: %v", m)
	}
	// ContextInfo existente (resposta) é preservado
	ci := &waE2E.ContextInfo{StanzaID: proto.String("Q1")}
	m = applyExpiration(&waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("r"), ContextInfo: ci}}, 86400, 0)
	if m.GetExtendedTextMessage().GetContextInfo().GetStanzaID() != "Q1" || m.GetExtendedTextMessage().GetContextInfo().GetExpiration() != 86400 ||
		m.GetExtendedTextMessage().GetContextInfo().EphemeralSettingTimestamp != nil {
		t.Fatalf("resposta: %v", m)
	}
	// mídia sem ContextInfo, localização, contato e enquete (com MessageContextInfo ao lado)
	for name, msg := range map[string]*waE2E.Message{
		"imagem":      {ImageMessage: &waE2E.ImageMessage{Mimetype: proto.String("image/jpeg")}},
		"localização": {LocationMessage: &waE2E.LocationMessage{DegreesLatitude: proto.Float64(1)}},
		"contato":     {ContactMessage: &waE2E.ContactMessage{DisplayName: proto.String("x")}},
		"enquete": {MessageContextInfo: &waE2E.MessageContextInfo{MessageSecret: []byte{1}},
			PollCreationMessageV3: &waE2E.PollCreationMessage{Name: proto.String("q")}},
	} {
		out := applyExpiration(msg, 7776000, 5)
		if got := contextOf(out).GetExpiration(); got != 7776000 {
			t.Errorf("%s: expiração %d", name, got)
		}
		if out.GetMessageContextInfo() != msg.GetMessageContextInfo() {
			t.Errorf("%s: MessageContextInfo perdido", name)
		}
	}
}

func TestPublicIP(t *testing.T) {
	for _, s := range []string{"127.0.0.1", "10.1.2.3", "172.16.0.1", "192.168.1.1", "169.254.169.254", "100.64.0.1",
		"0.0.0.0", "::1", "fc00::1", "fe80::1", "224.0.0.1", "255.255.255.255", "198.18.0.1"} {
		if publicIP(net.ParseIP(s)) {
			t.Errorf("%s deveria ser bloqueado", s)
		}
	}
	for _, s := range []string{"8.8.8.8", "142.250.0.1", "2606:4700::1111"} {
		if !publicIP(net.ParseIP(s)) {
			t.Errorf("%s deveria ser permitido", s)
		}
	}
}

func testPNG(t *testing.T, w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{uint8(x), uint8(y), 200, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// loopbackOnly permite só 127.0.0.1 (o httptest.Server).
func loopbackOnly(ip net.IP) bool { return ip.Equal(net.IPv4(127, 0, 0, 1)) }

func TestLinkPreviewHTTP(t *testing.T) {
	pngData := testPNG(t, 800, 400)
	big := bytes.Repeat([]byte("x"), 2<<20)
	mux := http.NewServeMux()
	var ogHits atomic.Int32
	mux.HandleFunc("/og", func(w http.ResponseWriter, r *http.Request) {
		ogHits.Add(1)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><html><head><title>Título fallback</title>
<meta property="og:title" content="Notícia   importante">
<meta property="og:description" content="Descrição &amp; detalhes">
<meta property="og:image" content="/img.png">
</head><body><meta property="og:title" content="não vale"></body></html>`)
	})
	mux.HandleFunc("/img.png", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Write(pngData)
	})
	mux.HandleFunc("/latin1", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=iso-8859-1")
		w.Write([]byte("<html><head><title>Ma\xe7\xe3</title><meta name=\"description\" content=\"cora\xe7\xe3o\"></head></html>"))
	})
	mux.HandleFunc("/big", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte("<html><head><!--"))
		w.Write(big)
		w.Write([]byte(`--><meta property="og:title" content="tarde demais"></head></html>`))
	})
	mux.HandleFunc("/bigimg", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<html><head><meta property="og:title" content="Com imagem enorme"><meta property="og:image" content="/huge.png"></head></html>`)
	})
	mux.HandleFunc("/huge.png", func(w http.ResponseWriter, r *http.Request) { w.Write(big) })
	mux.HandleFunc("/pdf", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/pdf")
		w.Write([]byte("%PDF"))
	})
	mux.HandleFunc("/redir-private", func(w http.ResponseWriter, r *http.Request) {
		// 127.0.0.2 também é loopback: o discador deve recusar após o redirecionamento
		http.Redirect(w, r, "http://127.0.0.2:"+r.Host[strings.LastIndex(r.Host, ":")+1:]+"/og", http.StatusFound)
	})
	mux.HandleFunc("/404", http.NotFound)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c, _, _ := newTestClient(t)
	f := newLinkFetcher(loopbackOnly)
	ctx := context.Background()

	title, desc, thumb, err := c.linkPreviewWith(ctx, f, srv.URL+"/og")
	if err != nil {
		t.Fatal(err)
	}
	if title != "Notícia importante" || desc != "Descrição & detalhes" {
		t.Errorf("og: %q / %q", title, desc)
	}
	if len(thumb) == 0 || len(thumb) > linkThumbMax || thumb[0] != 0xFF || thumb[1] != 0xD8 {
		t.Fatalf("miniatura inválida (%d bytes)", len(thumb))
	}
	if cfg, _, err := image.DecodeConfig(bytes.NewReader(thumb)); err != nil || cfg.Width > linkThumbSide || cfg.Height > linkThumbSide {
		t.Errorf("miniatura %v %v", cfg, err)
	}
	// cache: segunda chamada não vai à rede
	if t2, _, _, err := c.linkPreviewWith(ctx, f, srv.URL+"/og"); err != nil || t2 != title || ogHits.Load() != 1 {
		t.Errorf("cache: %q %v (%d acessos)", t2, err, ogHits.Load())
	}

	if title, desc, _, err := c.linkPreviewWith(ctx, f, srv.URL+"/latin1"); err != nil || title != "Maçã" || desc != "coração" {
		t.Errorf("latin1: %q %q %v", title, desc, err)
	}
	// limite de 1 MB: a meta tag depois do limite não é lida
	if _, _, _, err := c.linkPreviewWith(ctx, f, srv.URL+"/big"); err == nil {
		t.Error("página acima de 1 MB: a meta tag depois do limite não deveria ser lida")
	}
	// imagem acima do limite: prévia sem miniatura
	if title, _, thumb, err := c.linkPreviewWith(ctx, f, srv.URL+"/bigimg"); err != nil || title != "Com imagem enorme" || thumb != nil {
		t.Errorf("imagem enorme: %q %d %v", title, len(thumb), err)
	}
	for _, p := range []string{"/pdf", "/404"} {
		if _, _, _, err := c.linkPreviewWith(ctx, f, srv.URL+p); err == nil {
			t.Errorf("%s deveria falhar", p)
		}
	}
	if _, _, _, err := c.linkPreviewWith(ctx, f, srv.URL+"/redir-private"); !errors.Is(err, errBlockedHost) {
		t.Errorf("redirecionamento para IP privado: %v", err)
	}
	// cliente padrão: loopback, rede local e esquemas estranhos bloqueados antes de qualquer conexão
	for _, u := range []string{srv.URL + "/og", "http://localhost:1/", "http://10.0.0.1/", "http://[::1]/", "http://169.254.169.254/latest",
		"file:///etc/passwd", "ftp://example.com/", "javascript:alert(1)", "http://user:pw@example.com/"} {
		start := time.Now()
		if _, _, _, err := c.LinkPreview(ctx, u); err == nil {
			t.Errorf("%s deveria ser bloqueado", u)
		}
		if time.Since(start) > 3*time.Second {
			t.Errorf("%s demorou demais para falhar", u)
		}
	}
}

func TestParseMetaAndURL(t *testing.T) {
	m := parseMeta(strings.NewReader(`<html><head><meta name="twitter:title" content="TW"><meta name="Description" content=" d "><title>
  T  </title></head></html>`))
	if m["twitter:title"] != "TW" || m["description"] != "d" || m["title"] != "T" {
		t.Errorf("parseMeta: %v", m)
	}
	for in, want := range map[string]string{
		"veja https://exemplo.com/a?b=1.": "https://exemplo.com/a?b=1",
		"(http://x.com/y)":                "http://x.com/y",
		"sem link":                        "",
		"HTTPS://Exemplo.com, e mais":     "HTTPS://Exemplo.com",
	} {
		if got := firstURL(in); got != want {
			t.Errorf("firstURL(%q) = %q; quer %q", in, got, want)
		}
	}
	if got := clip(strings.Repeat("á", 10), 5); got != "áááá…" {
		t.Errorf("clip: %q", got)
	}
}

func TestStatusDocLimits(t *testing.T) {
	now := time.Now()
	d := &statusDoc{Feeds: map[string][]statusRec{}}
	if addStatusRec(d, "a", statusRec{ID: "old", TS: now.Add(-25 * time.Hour).Unix()}, now) {
		t.Error("status de mais de 24 h aceito")
	}
	for i := 0; i < statusMaxPerSender+10; i++ {
		addStatusRec(d, "a", statusRec{ID: fmt.Sprint("i", i), TS: now.Unix() - int64(1000-i)}, now)
	}
	if addStatusRec(d, "a", statusRec{ID: "i3", TS: now.Unix()}, now) {
		t.Error("repetido aceito")
	}
	d.prune(now)
	if n := len(d.Feeds["a"]); n != statusMaxPerSender {
		t.Errorf("por remetente: %d", n)
	}
	if d.Feeds["a"][0].ID != "i10" {
		t.Errorf("deveria manter os mais novos: %s", d.Feeds["a"][0].ID)
	}
	// expiração depois de gravado
	d.Feeds["a"][0].TS = now.Add(-25 * time.Hour).Unix()
	if !d.prune(now) || len(d.Feeds["a"]) != statusMaxPerSender-1 {
		t.Error("item vencido não removido")
	}
	// teto de remetentes: sai quem tem a atualização mais antiga
	d = &statusDoc{Feeds: map[string][]statusRec{}}
	for i := 0; i < statusMaxSenders+5; i++ {
		addStatusRec(d, fmt.Sprint("s", i), statusRec{ID: "x", TS: now.Unix() - int64(statusMaxSenders+5-i)}, now)
	}
	d.prune(now)
	if len(d.Feeds) != statusMaxSenders {
		t.Errorf("remetentes: %d", len(d.Feeds))
	}
	if _, ok := d.Feeds["s0"]; ok {
		t.Error("o remetente mais antigo deveria ter saído")
	}
}

func TestStatusFileCap(t *testing.T) {
	c, _, _ := newTestClient(t)
	now := time.Now()
	thumb := bytes.Repeat([]byte{0xAB}, statusThumbMax)
	err := c.updateStatus(func(d *statusDoc) bool {
		for s := 0; s < 250; s++ {
			for i := 0; i < 10; i++ {
				addStatusRec(d, fmt.Sprint("55119", s), statusRec{ID: fmt.Sprint(i), TS: now.Unix() - int64(s*10+i), Thumb: thumb}, now)
			}
		}
		return true
	})
	if err != nil {
		t.Fatal(err)
	}
	d := c.loadStatus()
	b, _ := jsonSize(d)
	if b > statusFileMax {
		t.Errorf("arquivo com %d bytes > %d", b, statusFileMax)
	}
	if len(d.Feeds) == 0 {
		t.Fatal("tudo apagado")
	}
	// os mais novos ficam
	if _, ok := d.Feeds["551190"]; !ok {
		t.Error("remetente mais recente foi apagado")
	}
}

func TestAutoDownloadLimit(t *testing.T) {
	if _, ok := autoDownloadLimit("none", model.TypeImage); ok {
		t.Error("none")
	}
	if _, ok := autoDownloadLimit("", model.TypeImage); ok {
		t.Error("padrão")
	}
	if l, ok := autoDownloadLimit("images", model.TypeImage); !ok || l != autoDLMaxImage {
		t.Error("images/imagem")
	}
	if _, ok := autoDownloadLimit("images", model.TypeVideo); ok {
		t.Error("images/vídeo")
	}
	for _, ty := range []model.MsgType{model.TypeVideo, model.TypeVoice, model.TypeDocument, model.TypeAudio, model.TypeGIF} {
		if _, ok := autoDownloadLimit("all", ty); !ok {
			t.Errorf("all/%s", ty)
		}
	}
	if _, ok := autoDownloadLimit("all", model.TypeSticker); ok {
		t.Error("figurinhas já têm baixador próprio")
	}
}

func TestPtErr(t *testing.T) {
	cases := map[error]string{
		whatsmeow.ErrIQNotAuthorized:             "sem permissão",
		whatsmeow.ErrInviteLinkRevoked:           "revogado",
		context.DeadlineExceeded:                 "não respondeu a tempo",
		whatsmeow.ErrGroupInviteLinkUnauthorized: "só administradores",
		errors.New("outra coisa"):                "outra coisa",
	}
	for e, want := range cases {
		got := ptErr("op", e)
		if !strings.Contains(got.Error(), want) || !errors.Is(got, e) {
			t.Errorf("ptErr(%v) = %v", e, got)
		}
	}
	if ptErr("op", nil) != nil {
		t.Error("nil")
	}
	if ptErr("op", whatsmeow.ErrNotConnected) != errNotConnected {
		t.Error("não conectado")
	}
}

func TestScaleAndAvatarJPEG(t *testing.T) {
	c, _, _ := newTestClient(t)
	dir := t.TempDir()
	p := dir + "/foto.png"
	if err := writeFile(p, testPNG(t, 1200, 700)); err != nil {
		t.Fatal(err)
	}
	b, err := c.avatarJPEG(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil || format != "jpeg" || cfg.Width != cfg.Height || cfg.Width > avatarSide {
		t.Fatalf("avatar: %v %s %v", cfg, format, err)
	}
	// sem ffmpeg: caminho em Go
	img, _, _ := image.Decode(bytes.NewReader(testPNG(t, 300, 900)))
	sq := scaleImage(img, 640, true)
	if sq.Bounds().Dx() != 300 || sq.Bounds().Dy() != 300 {
		t.Errorf("corte quadrado: %v", sq.Bounds())
	}
	if err := writeFile(dir+"/lixo.png", []byte("não é imagem")); err != nil {
		t.Fatal(err)
	}
	if _, err := c.avatarJPEG(context.Background(), dir+"/lixo.png"); err == nil {
		t.Error("arquivo inválido aceito")
	}
	if _, err := c.avatarJPEG(context.Background(), dir+"/naoexiste.png"); err == nil {
		t.Error("arquivo ausente aceito")
	}
}
