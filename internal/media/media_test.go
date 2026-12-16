package media

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func needFF(t *testing.T) {
	t.Helper()
	for _, b := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(b); err != nil {
			t.Skip(b + " ausente")
		}
	}
}

func newTools(t *testing.T) *Tools {
	t.Helper()
	tl, err := New(Config{CacheDir: t.TempDir(), DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	return tl
}

// gen cria um arquivo sintético com ffmpeg (args após -y, terminando no arquivo).
func gen(t *testing.T, name string, args ...string) string {
	t.Helper()
	out := filepath.Join(t.TempDir(), name)
	full := append([]string{"-nostdin", "-hide_banner", "-loglevel", "error", "-y"}, args...)
	full = append(full, out)
	if b, err := exec.Command("ffmpeg", full...).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg %v: %v\n%s", args, err, b)
	}
	return out
}

type streamInfo struct {
	CodecType string `json:"codec_type"`
	CodecName string `json:"codec_name"`
	PixFmt    string `json:"pix_fmt"`
	Width     int    `json:"width"`
	Height    int    `json:"height"`
	Channels  int    `json:"channels"`
}

func streams(t *testing.T, path string) []streamInfo {
	t.Helper()
	b, err := exec.Command("ffprobe", "-v", "error", "-of", "json", "-show_streams", path).Output()
	if err != nil {
		t.Fatalf("ffprobe %s: %v", path, err)
	}
	var v struct{ Streams []streamInfo }
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	return v.Streams
}

func animWebP(t *testing.T) string {
	return gen(t, "anim.webp", "-f", "lavfi", "-i",
		"testsrc=s=320x240:d=1:r=10,format=rgba,geq=r='r(X,Y)':g='g(X,Y)':b='b(X,Y)':a='if(lt(X,160),255,0)'",
		"-c:v", "libwebp_anim", "-loop", "0")
}

func TestCachePath(t *testing.T) {
	tl := newTools(t)
	a := tl.CachePath("123@s.whatsapp.net", "ABC/../../x", ".JPG")
	b := tl.CachePath("123@s.whatsapp.net", "ABC/../../x", "jpg")
	if a != b {
		t.Fatalf("não determinístico: %s %s", a, b)
	}
	if !strings.HasPrefix(a, tl.mediaDir+string(filepath.Separator)) || !strings.HasSuffix(a, ".jpg") {
		t.Fatalf("caminho inesperado: %s", a)
	}
	if st, err := os.Stat(filepath.Dir(a)); err != nil || !st.IsDir() {
		t.Fatal("diretório não criado")
	}
	if e := safeExt("../../etc/passwd"); e != ".etcpasswd" {
		t.Fatalf("safeExt: %q", e)
	}
	if p := tl.AvatarPath("1@s.whatsapp.net"); !strings.HasPrefix(p, tl.avatarDir) {
		t.Fatalf("avatar: %s", p)
	}
}

func TestProbe(t *testing.T) {
	needFF(t)
	tl := newTools(t)
	mp4 := gen(t, "v.mp4", "-f", "lavfi", "-i", "testsrc=s=320x240:d=2:r=15",
		"-f", "lavfi", "-i", "sine=f=440:d=2", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", "-shortest")
	info, err := tl.Probe(mp4)
	if err != nil {
		t.Fatal(err)
	}
	if info.Width != 320 || info.Height != 240 || info.Duration != 2 || info.Mime != "video/mp4" || info.Size == 0 {
		t.Fatalf("mp4: %+v", info)
	}

	png := gen(t, "i.png", "-f", "lavfi", "-i", "testsrc=s=200x100:d=1", "-frames:v", "1")
	info, err = tl.Probe(png)
	if err != nil || info.Width != 200 || info.Height != 100 || info.Duration != 0 || info.Mime != "image/png" {
		t.Fatalf("png: %+v %v", info, err)
	}

	ogg := gen(t, "a.ogg", "-f", "lavfi", "-i", "sine=d=3", "-c:a", "libopus")
	info, err = tl.Probe(ogg)
	if err != nil || info.Duration != 3 || info.Mime != "audio/ogg; codecs=opus" {
		t.Fatalf("ogg: %+v %v", info, err)
	}

	// Arquivo sem extensão e que não é mídia: mime pelo conteúdo, sem erro.
	doc := filepath.Join(t.TempDir(), "doc")
	os.WriteFile(doc, []byte("%PDF-1.4\n%...."), 0o600)
	info, err = tl.Probe(doc)
	if err != nil || info.Mime != "application/pdf" {
		t.Fatalf("pdf: %+v %v", info, err)
	}
}

func checkThumb(t *testing.T, name string, b []byte) {
	t.Helper()
	if len(b) == 0 || len(b) >= 10<<10 {
		t.Fatalf("%s: tamanho %d", name, len(b))
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		t.Fatalf("%s: não é JPEG: %v", name, err)
	}
	if max(cfg.Width, cfg.Height) > 100 || max(cfg.Width, cfg.Height) < 90 {
		t.Fatalf("%s: dimensões %dx%d", name, cfg.Width, cfg.Height)
	}
	t.Logf("%s: %dx%d %d bytes", name, cfg.Width, cfg.Height, len(b))
}

func TestThumbnail(t *testing.T) {
	needFF(t)
	tl := newTools(t)
	cases := map[string]string{
		"jpg":  gen(t, "i.jpg", "-f", "lavfi", "-i", "mandelbrot=s=1280x720", "-frames:v", "1"),
		"png":  gen(t, "a.png", "-f", "lavfi", "-i", "testsrc=s=300x600,format=rgba,geq=r='r(X,Y)':g='g(X,Y)':b='b(X,Y)':a='if(lt(X,150),255,0)'", "-frames:v", "1"),
		"mp4":  gen(t, "v.mp4", "-f", "lavfi", "-i", "testsrc=s=640x360:d=1", "-c:v", "libx264", "-pix_fmt", "yuv420p"),
		"gif":  gen(t, "g.gif", "-f", "lavfi", "-i", "testsrc=s=240x180:d=1:r=5"),
		"webp": gen(t, "s.webp", "-f", "lavfi", "-i", "testsrc=s=512x512", "-frames:v", "1", "-c:v", "libwebp"),
		"anim": animWebP(t),
	}
	for name, p := range cases {
		b, err := tl.Thumbnail(p)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		checkThumb(t, name, b)
	}
	if _, ok, _ := webpFirstFrame(cases["webp"]); ok {
		t.Fatal("webp estático detectado como animado")
	}
	// Não deixa sobras em tmp/.
	if ents, _ := os.ReadDir(tl.tmpDir); len(ents) != 0 {
		t.Fatalf("sobras em tmp: %d", len(ents))
	}
}

func TestVoiceNote(t *testing.T) {
	needFF(t)
	tl := newTools(t)
	// 1 s alto e 2 s baixo, estéreo 44,1 kHz em mp3.
	src := gen(t, "in.mp3", "-f", "lavfi", "-i",
		"aevalsrc=sin(440*2*PI*t)*if(lt(t\\,1)\\,0.8\\,0.08)|sin(440*2*PI*t)*if(lt(t\\,1)\\,0.8\\,0.08):s=44100:d=3")
	dst, wf, dur, err := tl.ToVoiceNote(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	if dur != 3 || len(wf) != 64 {
		t.Fatalf("dur=%d len(wf)=%d", dur, len(wf))
	}
	var peak byte
	for _, v := range wf {
		peak = max(peak, v)
	}
	if peak != 100 || wf[5] < 80 || wf[50] > 25 {
		t.Fatalf("waveform inesperada: %v", wf)
	}
	s := streams(t, dst)
	if len(s) != 1 || s[0].CodecName != "opus" || s[0].Channels != 1 {
		t.Fatalf("saída: %+v", s)
	}
	info, _ := tl.Probe(dst)
	if info.Mime != "audio/ogg; codecs=opus" || info.Duration != 3 {
		t.Fatalf("probe: %+v", info)
	}
	t.Logf("waveform: %v", wf)
}

// Sem a libx264 no ffmpeg (caso do Fedora), usa o próximo codificador da lista.
func TestToMP4SemX264(t *testing.T) {
	needFF(t)
	old := h264Encoders
	defer func() { h264Encoders = old }()
	gif := gen(t, "a.gif", "-f", "lavfi", "-i", "testsrc=s=100x74:d=1:r=10")
	h264Encoders = [][]string{{"-c:v", "naoexiste"}, old[0]}
	dst, err := newTools(t).ToMP4(context.Background(), gif)
	if err != nil {
		t.Fatal(err)
	}
	if s := streams(t, dst); len(s) != 1 || s[0].CodecName != "h264" {
		t.Fatalf("saída: %+v", s)
	}
	h264Encoders = [][]string{{"-c:v", "naoexiste"}}
	if _, err := newTools(t).ToMP4(context.Background(), gif); err == nil {
		t.Fatal("sem codificador nenhum deveria falhar")
	}
}

func TestToMP4FromGIF(t *testing.T) {
	needFF(t)
	tl := newTools(t)
	gif := gen(t, "a.gif", "-f", "lavfi", "-i", "testsrc=s=101x75:d=2:r=10")
	dst, err := tl.ToMP4(context.Background(), gif)
	if err != nil {
		t.Fatal(err)
	}
	s := streams(t, dst)
	if len(s) != 1 || s[0].CodecName != "h264" || s[0].PixFmt != "yuv420p" || s[0].Width%2 != 0 || s[0].Height%2 != 0 {
		t.Fatalf("saída: %+v", s)
	}
	b, _ := os.ReadFile(dst)
	if m, d := bytes.Index(b, []byte("moov")), bytes.Index(b, []byte("mdat")); m < 0 || m > d {
		t.Fatalf("sem faststart: moov=%d mdat=%d", m, d)
	}

	// Vídeo com áudio mantém o áudio.
	v := gen(t, "v.mkv", "-f", "lavfi", "-i", "testsrc=s=320x240:d=1", "-f", "lavfi", "-i", "sine=d=1", "-c:v", "mpeg4", "-c:a", "pcm_s16le", "-shortest")
	dst, err = tl.ToMP4(context.Background(), v)
	if err != nil {
		t.Fatal(err)
	}
	if s := streams(t, dst); len(s) != 2 {
		t.Fatalf("esperava vídeo+áudio: %+v", s)
	}
}

func TestSticker(t *testing.T) {
	needFF(t)
	tl := newTools(t)
	png := gen(t, "a.png", "-f", "lavfi", "-i",
		"mandelbrot=s=800x400,format=rgba,geq=r='r(X,Y)':g='g(X,Y)':b='b(X,Y)':a='if(lt(X,400),255,0)'", "-frames:v", "1")
	for name, src := range map[string]string{"png": png, "anim": animWebP(t)} {
		dst, err := tl.ToSticker(context.Background(), src)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		st, _ := os.Stat(dst)
		s := streams(t, dst)
		if len(s) != 1 || s[0].CodecName != "webp" || s[0].Width != 512 || s[0].Height != 512 || st.Size() >= 100<<10 {
			t.Fatalf("%s: %+v %d bytes", name, s, st.Size())
		}
		// Transparência preservada: o canto (padding) tem alfa 0.
		if a := alphaAt(t, dst, 0, 0); a != 0 {
			t.Fatalf("%s: alfa do canto = %d", name, a)
		}
		if a := alphaAt(t, dst, 200, 256); a != 255 {
			t.Fatalf("%s: alfa da parte opaca = %d", name, a)
		}
		t.Logf("%s: %d bytes", name, st.Size())
	}
}

// alphaAt devolve o alfa do pixel (x,y) de uma imagem.
func alphaAt(t *testing.T, path string, x, y int) byte {
	t.Helper()
	vf := fmt.Sprintf("format=rgba,crop=1:1:%d:%d", x, y)
	out, err := exec.Command("ffmpeg", "-v", "error", "-i", path, "-vf", vf, "-f", "rawvideo", "-").Output()
	if err != nil || len(out) != 4 {
		t.Fatalf("alphaAt: %v %v", out, err)
	}
	return out[3]
}

func writeAged(t *testing.T, path string, size int, age time.Duration) {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0o700)
	if err := os.WriteFile(path, make([]byte, size), 0o600); err != nil {
		t.Fatal(err)
	}
	mt := time.Now().Add(-age)
	os.Chtimes(path, mt, mt)
}

func TestCleanLRU(t *testing.T) {
	tl, err := New(Config{CacheDir: t.TempDir(), MaxBytes: 1000, AvatarMaxBytes: 500, TmpMaxAge: time.Hour, CleanEvery: 50 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	// 6 x 300 B = 1800 B; mais velho primeiro (m0 tem 6 h, m5 tem 1 h).
	var paths []string
	for i := 0; i < 6; i++ {
		p := tl.CachePath("chat", string(rune('a'+i)), ".bin")
		writeAged(t, p, 300, time.Duration(6-i)*time.Hour)
		paths = append(paths, p)
	}
	tl.Touch(paths[0]) // m0 passa a ser o mais recente: não pode ser apagado
	// Arquivo novo (dentro da carência) não é apagado mesmo sendo grande.
	busy := tl.CachePath("chat", "busy", ".part")
	writeAged(t, busy, 100, 0)
	oldTmp := filepath.Join(tl.tmpDir, "voice-old.ogg")
	newTmp := filepath.Join(tl.tmpDir, "voice-new.ogg")
	writeAged(t, oldTmp, 10, 2*time.Hour)
	writeAged(t, newTmp, 10, time.Minute)
	for i := 0; i < 3; i++ {
		writeAged(t, filepath.Join(tl.avatarDir, string(rune('a'+i))+".jpg"), 300, time.Duration(3-i)*time.Hour)
	}

	got := make(chan []string, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	tl.StartCleaner(ctx, func(p []string) { got <- p })
	var removed []string
	select {
	case removed = <-got:
	case <-time.After(5 * time.Second):
		t.Fatal("limpeza não rodou")
	}
	cancel()

	if size := tl.CacheSize(); size > 900 {
		t.Fatalf("cache ainda com %d bytes", size)
	}
	exists := func(p string) bool { _, err := os.Stat(p); return err == nil }
	// 1900 B > 1000: saem m1..m4 (mais velhos) até 700 <= 900 (90% do teto).
	for _, p := range paths[1:5] {
		if exists(p) {
			t.Fatalf("deveria ter sido apagado: %s", p)
		}
	}
	if !exists(paths[0]) || !exists(paths[5]) || !exists(busy) {
		t.Fatal("apagou arquivo recente/tocado/ocupado")
	}
	if exists(oldTmp) || !exists(newTmp) {
		t.Fatal("limpeza de tmp/ por idade errada")
	}
	if ents, _ := os.ReadDir(tl.avatarDir); len(ents) != 1 {
		t.Fatalf("avatares restantes: %d (esperado 1)", len(ents))
	}
	if len(removed) != 5 { // 4 de mídia + 1 de tmp; avatares não entram
		t.Fatalf("removidos: %v", removed)
	}
}

func TestTranscribe(t *testing.T) {
	needFF(t)
	tl := newTools(t)
	// Opcionais: MEDIA_TEST_MODEL força um modelo; MEDIA_TEST_CACHEDIR mantém o cache (ex.: o
	// modelo compilado da NPU) entre execuções; MEDIA_TEST_REPEAT=n transcreve n vezes.
	tl.cfg.WhisperModel = os.Getenv("MEDIA_TEST_MODEL")
	if d := os.Getenv("MEDIA_TEST_CACHEDIR"); d != "" {
		tl.cfg.CacheDir = d
	}
	if err := tl.CanTranscribe(); err != nil {
		t.Skip(err)
	}
	// Áudio de fala real opcional: MEDIA_TEST_SPEECH=arquivo MEDIA_TEST_EXPECT="palavra1,palavra2".
	src := os.Getenv("MEDIA_TEST_SPEECH")
	if src == "" {
		src = gen(t, "tom.ogg", "-f", "lavfi", "-i", "sine=f=300:d=2", "-c:a", "libopus")
	}
	n, _ := strconv.Atoi(os.Getenv("MEDIA_TEST_REPEAT"))
	for i := 0; i < max(n, 1); i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
		start := time.Now()
		txt, err := tl.Transcribe(ctx, src)
		cancel()
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%.1fs via %s: %q", time.Since(start).Seconds(), tl.WhisperDevice(), txt)
		for _, w := range strings.Split(os.Getenv("MEDIA_TEST_EXPECT"), ",") {
			if w != "" && !strings.Contains(strings.ToLower(txt), strings.ToLower(w)) {
				t.Fatalf("faltou %q na transcrição", w)
			}
		}
		if strings.Contains(txt, "[BLANK_AUDIO]") {
			t.Fatal("marcador não removido")
		}
	}
}

func TestCleanTranscript(t *testing.T) {
	in := "\n [BLANK_AUDIO]\n Bom dia, Maria.\n [Música]\n   Tudo bem?  \n"
	if got := cleanTranscript(in); got != "Bom dia, Maria. Tudo bem?" {
		t.Fatalf("%q", got)
	}
}

func TestWaveformReduce(t *testing.T) {
	if wf := reduceWaveform(nil); len(wf) != 64 {
		t.Fatal("tamanho")
	}
	if wf := reduceWaveform([]float64{0.5, 0.25}); wf[0] != 100 || wf[63] != 50 {
		t.Fatalf("%v", wf)
	}
}

// pulseOK: há servidor de áudio (PulseAudio ou PipeWire-Pulse)?
func pulseOK(t *testing.T) {
	t.Helper()
	if os.Getenv("MEDIA_TEST_NO_AUDIO") != "" {
		t.Skip("MEDIA_TEST_NO_AUDIO definido")
	}
	if err := exec.Command("pactl", "info").Run(); err != nil {
		t.Skip("sem servidor de áudio")
	}
}

func TestRecorder(t *testing.T) {
	needFF(t)
	pulseOK(t)
	tl := newTools(t)
	r := tl.NewRecorder()
	if err := r.Start(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1500 * time.Millisecond)
	if r.Elapsed() < time.Second {
		t.Fatal("Elapsed")
	}
	path, err := r.Stop()
	if err != nil {
		t.Fatal(err)
	}
	s := streams(t, path)
	info, _ := tl.Probe(path)
	if len(s) != 1 || s[0].CodecName != "opus" || s[0].Channels != 1 || info.Duration < 1 {
		t.Fatalf("gravação: %+v %+v", s, info)
	}
	if _, err := r.Stop(); err == nil {
		t.Fatal("Stop duplo deveria falhar")
	}

	// Cancel apaga o arquivo.
	r2 := tl.NewRecorder()
	if err := r2.Start(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	p2 := r2.path
	r2.Cancel()
	if _, err := os.Stat(p2); err == nil {
		t.Fatal("Cancel não apagou")
	}
}

func TestPlayer(t *testing.T) {
	needFF(t)
	pulseOK(t)
	// Silêncio: testa o caminho inteiro sem fazer barulho.
	src := gen(t, "s.ogg", "-f", "lavfi", "-i", "anullsrc=r=16000:cl=mono", "-t", "3", "-c:a", "libopus")
	p := NewPlayer()
	ended := make(chan error, 1)
	p.SetOnEnd(func(_ string, err error) { ended <- err })
	if err := p.Play(src, 500*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	time.Sleep(400 * time.Millisecond)
	if p.State() != PlayerPlaying || p.Position() < 800*time.Millisecond {
		t.Fatalf("estado %v pos %v", p.State(), p.Position())
	}
	p.Pause()
	pos := p.Position()
	time.Sleep(300 * time.Millisecond)
	if p.State() != PlayerPaused || p.Position() != pos {
		t.Fatal("pausa não segurou a posição")
	}
	if err := p.Resume(); err != nil {
		t.Fatal(err)
	}
	if err := p.SetSpeed(2); err != nil {
		t.Fatal(err)
	}
	// Restam ~2 s a 2x => ~1 s.
	start := time.Now()
	select {
	case err := <-ended:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("callback de fim não veio")
	}
	el := time.Since(start)
	if el > 2500*time.Millisecond {
		t.Fatalf("2x demorou %v", el)
	}
	if p.State() != PlayerStopped {
		t.Fatal("estado final")
	}
	t.Logf("fim após %v a 2x", el)

	// Stop não dispara o callback.
	if err := p.Play(src, 0); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	p.Stop()
	select {
	case <-ended:
		t.Fatal("callback após Stop")
	case <-time.After(500 * time.Millisecond):
	}
}

// Cancelar o contexto mata o subprocesso (sem órfãos).
func TestCancelKills(t *testing.T) {
	needFF(t)
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := run(ctx, "ffmpeg", "-nostdin", "-f", "lavfi", "-i", "sine", "-f", "null", "-")
	if err == nil || time.Since(start) > 3*time.Second {
		t.Fatalf("err=%v após %v", err, time.Since(start))
	}
	out, _ := exec.Command("pgrep", "-P", fmt.Sprint(os.Getpid()), "ffmpeg").Output()
	if len(bytes.TrimSpace(out)) > 0 {
		t.Fatalf("ffmpeg órfão: %s", out)
	}
}
