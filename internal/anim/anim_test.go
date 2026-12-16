package anim

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unsafe"
)

// TestMain: o binário de teste também faz o papel do processo filho de conversão.
func TestMain(m *testing.M) {
	if len(os.Args) == 4 && os.Args[1] == ChildArg {
		os.Exit(ChildMain(os.Args[2], os.Args[3]))
	}
	os.Exit(m.Run())
}

// quadros de cor sólida, um por cor
func solidFrames(w, h int, colors [][4]byte) [][]byte {
	var out [][]byte
	for _, c := range colors {
		f := make([]byte, w*h*4)
		for i := 0; i < len(f); i += 4 {
			copy(f[i:], c[:])
		}
		out = append(out, f)
	}
	return out
}

func encode(t *testing.T, w, h int, frames [][]byte, delay int) []byte {
	t.Helper()
	e, err := NewEncoder(w, h, 90, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range frames {
		if err := e.Add(f, delay); err != nil {
			t.Fatal(err)
		}
	}
	b, err := e.Finish()
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func write(t *testing.T, name string, b []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func px(p unsafe.Pointer, i int) [4]byte {
	s := unsafe.Slice((*byte)(p), (i+1)*4)
	return [4]byte(s[i*4:])
}

func TestDecoderPlaysLoopsAndScales(t *testing.T) {
	colors := [][4]byte{{255, 0, 0, 255}, {0, 255, 0, 255}, {0, 0, 255, 255}}
	p := write(t, "a.webp", encode(t, 64, 32, solidFrames(64, 32, colors), 80))
	if !IsAnimatedWebP(p) {
		t.Fatal("deveria ser animado")
	}
	d, err := Open(p, 16, 16)
	if err != nil {
		t.Fatal(err)
	}
	if Live() != 1 {
		t.Fatalf("decodificadores vivos: %d", Live())
	}
	if w, h := d.Size(); w != 16 || h != 8 {
		t.Fatalf("saída %dx%d (proporção 2:1 em 16x16 deveria dar 16x8)", w, h)
	}
	var seen [][4]byte
	for i := 0; i < 7; i++ {
		pix, delay, err := d.Next()
		if err != nil {
			t.Fatal(err)
		}
		if delay != 80 {
			t.Fatalf("quadro %d: atraso %d ms", i, delay)
		}
		seen = append(seen, px(pix, 5))
	}
	for i, c := range seen {
		want := colors[i%3]
		for k := 0; k < 4; k++ {
			if d := int(c[k]) - int(want[k]); d < -2 || d > 2 {
				t.Fatalf("quadro %d: cor %v, esperada %v", i, c, want)
			}
		}
	}
	if d.Played() != 7 {
		t.Fatal("contagem de quadros")
	}
	d.Close()
	d.Close()
	if Live() != 0 {
		t.Fatalf("vazou decodificador: %d", Live())
	}
}

func TestDecoderMinDelay(t *testing.T) {
	colors := [][4]byte{{1, 2, 3, 255}, {4, 5, 6, 255}}
	e, _ := NewEncoder(8, 8, 90, true)
	for _, f := range solidFrames(8, 8, colors) {
		_ = e.Add(f, 0) // Add aplica o piso; o leitor também (arquivos de fora)
	}
	b, err := e.Finish()
	if err != nil {
		t.Fatal(err)
	}
	d, err := Open(write(t, "r.webp", b), 8, 8)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	_, delay, _ := d.Next()
	if delay < MinDelayMS {
		t.Fatalf("atraso %d abaixo do piso", delay)
	}
}

func TestDecoderRejectsBadFiles(t *testing.T) {
	// estático (um quadro só)
	static := encode(t, 8, 8, solidFrames(8, 8, [][4]byte{{9, 9, 9, 255}}), 100)
	if _, err := Open(write(t, "s.webp", static), 8, 8); !errors.Is(err, ErrNotAnimated) {
		t.Fatalf("estático: %v", err)
	}
	// corrompido: animado truncado e com bytes trocados no meio
	good := encode(t, 32, 32, solidFrames(32, 32, [][4]byte{{255, 0, 0, 255}, {0, 255, 0, 255}}), 100)
	cut := append([]byte(nil), good[:len(good)*2/3]...)
	for i := 40; i < len(cut); i += 7 {
		cut[i] ^= 0x5a
	}
	if d, err := Open(write(t, "c.webp", cut), 16, 16); err == nil {
		for i := 0; i < 5; i++ {
			if _, _, err := d.Next(); err != nil {
				break
			}
		}
		d.Close()
	}
	// tela enorme declarada no VP8X (16000x16000) com poucos bytes
	var h bytes.Buffer
	h.WriteString("RIFF")
	_ = binary.Write(&h, binary.LittleEndian, uint32(4+8+10+8+6))
	h.WriteString("WEBPVP8X")
	_ = binary.Write(&h, binary.LittleEndian, uint32(10))
	h.Write([]byte{0x02, 0, 0, 0})
	w := 16000 - 1
	h.Write([]byte{byte(w), byte(w >> 8), byte(w >> 16), byte(w), byte(w >> 8), byte(w >> 16)})
	h.WriteString("ANIM")
	_ = binary.Write(&h, binary.LittleEndian, uint32(6))
	h.Write(make([]byte, 6))
	if _, err := Open(write(t, "h.webp", h.Bytes()), 150, 150); err == nil {
		t.Fatal("tela de 16000x16000 deveria ser recusada")
	}
	// arquivo grande demais
	big := make([]byte, MaxFileBytes+10)
	copy(big, good)
	if _, err := Open(write(t, "b.webp", big), 8, 8); !errors.Is(err, ErrTooBig) {
		t.Fatalf("grande: %v", err)
	}
	if Live() != 0 {
		t.Fatalf("vazou decodificador: %d", Live())
	}
}

// lottieJSON é uma animação mínima: círculo que desce e sobe (30 quadros a 30/s).
const lottieJSON = `{"v":"5.7.4","fr":30,"ip":0,"op":30,"w":512,"h":512,"assets":[],"layers":[{"ddd":0,"ind":1,"ty":4,"nm":"c","sr":1,
"ks":{"o":{"a":0,"k":100},"r":{"a":0,"k":0},"p":{"a":1,"k":[{"t":0,"s":[256,150,0],"i":{"x":[0.5],"y":[1]},"o":{"x":[0.5],"y":[0]}},
{"t":15,"s":[256,362,0],"i":{"x":[0.5],"y":[1]},"o":{"x":[0.5],"y":[0]}},{"t":30,"s":[256,150,0]}]},"a":{"a":0,"k":[0,0,0]},"s":{"a":0,"k":[100,100,100]}},
"ao":0,"shapes":[{"ty":"gr","it":[{"ty":"el","p":{"a":0,"k":[0,0]},"s":{"a":0,"k":[200,200]}},{"ty":"fl","c":{"a":0,"k":[1,0.3,0.2,1]},"o":{"a":0,"k":100}},
{"ty":"tr","p":{"a":0,"k":[0,0]},"a":{"a":0,"k":[0,0]},"s":{"a":0,"k":[100,100]},"r":{"a":0,"k":0},"o":{"a":0,"k":100}}]}],"ip":0,"op":30,"st":0,"bm":0}]}`

func zipOf(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	for n, c := range files {
		w, err := zw.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(c))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestReadWAS(t *testing.T) {
	p := write(t, "ok.was", zipOf(t, map[string]string{
		"animation/animation.json.overridden_metadata": "{}",
		"animation/animation.json":                     lottieJSON,
	}))
	if !IsWAS(p) {
		t.Fatal("IsWAS")
	}
	data, info, err := ReadWAS(p)
	if err != nil {
		t.Fatal(err)
	}
	if info.W != 512 || info.H != 512 || info.FPS != 30 || info.Frames != 30 || len(data) != len(lottieJSON) {
		t.Fatalf("info %+v", info)
	}
	// JSON puro também serve
	if _, _, err := ReadWAS(write(t, "raw.json", []byte(lottieJSON))); err != nil {
		t.Fatal(err)
	}
	bad := map[string][]byte{
		"sem json":     zipOf(t, map[string]string{"a.txt": "x"}),
		"bomba":        zipOf(t, map[string]string{"animation/animation.json": `{"w":1,` + strings.Repeat(" ", MaxJSONBytes) + `}`}),
		"aninhado":     zipOf(t, map[string]string{"animation/animation.json": strings.Repeat("[", 500) + strings.Repeat("]", 500)}),
		"img externa":  []byte(strings.Replace(lottieJSON, `"assets":[]`, `"assets":[{"id":"i","u":"/etc/","p":"passwd","w":1,"h":1}]`, 1)),
		"fps":          []byte(strings.Replace(lottieJSON, `"fr":30`, `"fr":1000`, 1)),
		"longa":        []byte(strings.Replace(lottieJSON, `"op":30,"w"`, `"op":99999,"w"`, 1)),
		"enorme":       []byte(strings.Replace(lottieJSON, `"w":512`, `"w":100000`, 1)),
		"sem camadas":  []byte(`{"fr":30,"ip":0,"op":30,"w":512,"h":512,"layers":[]}`),
		"lixo":         []byte("PK\x03\x04 não é zip"),
		"muitas entr.": zipOf(t, manyEntries(maxZipEntries+1)),
	}
	for name, b := range bad {
		if _, _, err := ReadWAS(write(t, "bad.was", b)); !errors.Is(err, ErrBadLottie) {
			t.Errorf("%s: esperado ErrBadLottie, veio %v", name, err)
		}
	}
	if len(bad["bomba"]) > 64<<10 {
		t.Fatalf("a bomba deveria ser pequena compactada (%d bytes)", len(bad["bomba"]))
	}
}

func manyEntries(n int) map[string]string {
	m := map[string]string{}
	for i := 0; i < n; i++ {
		m[strings.Repeat("x", i+1)+".txt"] = "x"
	}
	return m
}

// TestConvertLottie usa a rlottie se estiver instalada (ou em LD_LIBRARY_PATH); sem ela,
// confere que a falta é detectada e lembrada.
func TestConvertLottie(t *testing.T) {
	src := write(t, "s.was", zipOf(t, map[string]string{"animation/animation.json": lottieJSON}))
	dst, err := ConvertLottie(context.Background(), src)
	if errors.Is(err, ErrNoRenderer) {
		if !RendererMissing() {
			t.Fatal("falta da rlottie não foi lembrada")
		}
		t.Skip("rlottie não instalada: conversão não testada")
	}
	if err != nil {
		t.Fatal(err)
	}
	if dst != WebPPath(src) || !IsAnimatedWebP(dst) {
		t.Fatalf("saída %s não é WebP animado", dst)
	}
	d, err := Open(dst, 150, 150)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if d.W != LottieSide || d.H != LottieSide || d.Frames != 30 {
		t.Fatalf("convertido %dx%d com %d quadros", d.W, d.H, d.Frames)
	}
	// o círculo desce: no quadro 0 cobre (75,44) da saída 150x150; no 15, (75,106)
	p0, _, _ := d.Next()
	top0, bot0 := px(p0, 44*150+75)[3], px(p0, 106*150+75)[3]
	for i := 0; i < 14; i++ {
		_, _, _ = d.Next()
	}
	p1, _, _ := d.Next()
	top1, bot1 := px(p1, 44*150+75)[3], px(p1, 106*150+75)[3]
	if top0 < 200 || bot0 > 50 || top1 > 50 || bot1 < 200 {
		t.Fatalf("animação não desenhada como esperado: alfa %d/%d no quadro 0, %d/%d no 15", top0, bot0, top1, bot1)
	}
	// arquivo inválido: o filho sai com o código de arquivo ruim, sem derrubar o teste
	bad := write(t, "b.was", []byte(strings.Replace(lottieJSON, `"fr":30`, `"fr":0`, 1)))
	if _, err := ConvertLottie(context.Background(), bad); !errors.Is(err, ErrBadLottie) {
		t.Fatalf("inválido: %v", err)
	}
	// segunda chamada usa o cache
	if d2, err := ConvertLottie(context.Background(), src); err != nil || d2 != dst {
		t.Fatal("cache da conversão")
	}
}
