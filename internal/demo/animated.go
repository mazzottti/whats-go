package demo

// Figurinhas animadas do modo demo, geradas aqui (sintéticas, sem arquivos de terceiros):
// WebP animado (rosto que pula) e Lottie .was (bola que quica), com e sem som, mais os
// arquivos quebrados da conversa de robustez (WebP corrompido, tela enorme, .was inválido).
// O "baixar" do demo (DownloadMedia) escolhe o gerador pelo Extra da mensagem.

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"whats-go/internal/anim"
	"whats-go/internal/model"
)

// Extras das figurinhas de demonstração ("demo" é ignorado pela interface).
const (
	exAnimated      = `{"animated":true}`
	exAnimatedSound = `{"animated":true,"sound":true}`
	exLottie        = `{"animated":true,"lottie":true}`
	exLottieSound   = `{"animated":true,"lottie":true,"sound":true}`
	exCorruptWebP   = `{"animated":true,"demo":"corrupt"}`
	exHugeWebP      = `{"animated":true,"demo":"huge"}`
	exCorruptLottie = `{"animated":true,"lottie":true,"demo":"corrupt"}`
)

// stickerData gera o arquivo da figurinha da mensagem m (ext com ponto).
func stickerData(m *model.Message, seed int64) ([]byte, string) {
	switch {
	case strings.Contains(m.Extra, `"demo":"corrupt"`) && strings.Contains(m.Extra, `"lottie":true`):
		return []byte("PK\x03\x04 isto não é um zip de verdade"), ".was"
	case strings.Contains(m.Extra, `"demo":"corrupt"`):
		b := bouncingWebP(128, seed, 6)
		b = append([]byte(nil), b[:len(b)/2]...) // truncado e com lixo no meio
		for i := 60; i < len(b); i += 11 {
			b[i] ^= 0xa5
		}
		return b, ".webp"
	case strings.Contains(m.Extra, `"demo":"huge"`):
		return hugeCanvasWebP(), ".webp"
	case strings.Contains(m.Extra, `"lottie":true`):
		return sampleWAS(seed), ".was"
	case strings.Contains(m.Extra, `"animated":true`):
		if b := bouncingWebP(256, seed, 12); b != nil {
			return b, ".webp"
		}
	}
	return encPNG(stickerImage(256, seed)), ".png"
}

// bouncingWebP: o rosto da figurinha pula e gira de leve (frames quadros, 90 ms cada).
func bouncingWebP(side int, seed int64, frames int) []byte {
	face := stickerImage(side*3/4, seed)
	enc, err := anim.NewEncoder(side, side, 75, false)
	if err != nil {
		return nil
	}
	defer enc.Close()
	for i := 0; i < frames; i++ {
		ph := float64(i) / float64(frames) * 2 * math.Pi
		img := image.NewNRGBA(image.Rect(0, 0, side, side))
		dx := int(math.Sin(ph) * float64(side) / 10)
		dy := int(-math.Abs(math.Sin(ph)) * float64(side) / 8)
		off := image.Pt((side-face.Rect.Dx())/2+dx, (side-face.Rect.Dy())*3/4+dy)
		draw.Draw(img, face.Rect.Add(off), face, image.Point{}, draw.Over)
		// faísca que gira em volta (muda de posição a cada quadro: dá para ver o quadro)
		cx := float64(side)/2 + math.Cos(ph)*float64(side)*0.42
		cy := float64(side)/2 + math.Sin(ph)*float64(side)*0.42
		for y := int(cy) - 6; y <= int(cy)+6; y++ {
			for x := int(cx) - 6; x <= int(cx)+6; x++ {
				if (x-int(cx))*(x-int(cx))+(y-int(cy))*(y-int(cy)) <= 36 && image.Pt(x, y).In(img.Rect) {
					img.SetNRGBA(x, y, color.NRGBA{255, 200, 0, 255})
				}
			}
		}
		if enc.Add(img.Pix, 90) != nil {
			return nil
		}
	}
	b, err := enc.Finish()
	if err != nil {
		return nil
	}
	return b
}

// hugeCanvasWebP declara uma tela de 16000×16000 em poucos bytes (tem de ser recusada).
func hugeCanvasWebP() []byte {
	var h bytes.Buffer
	h.WriteString("RIFF")
	_ = binary.Write(&h, binary.LittleEndian, uint32(4+18+14))
	h.WriteString("WEBPVP8X")
	_ = binary.Write(&h, binary.LittleEndian, uint32(10))
	h.Write([]byte{0x02, 0, 0, 0})
	w := 16000 - 1
	h.Write([]byte{byte(w), byte(w >> 8), byte(w >> 16), byte(w), byte(w >> 8), byte(w >> 16)})
	h.WriteString("ANIM")
	_ = binary.Write(&h, binary.LittleEndian, uint32(6))
	h.Write(make([]byte, 6))
	return h.Bytes()
}

// sampleWAS monta um .was: ZIP com animation/animation.json (bola que quica, 2 s a 30/s).
func sampleWAS(seed int64) []byte {
	hue := float64(seed%360) / 360
	r, g, b := hsl(hue)
	js := fmt.Sprintf(`{"v":"5.7.4","fr":30,"ip":0,"op":60,"w":512,"h":512,"nm":"demo","assets":[],"layers":[`+
		`{"ddd":0,"ind":1,"ty":4,"nm":"sombra","sr":1,"ks":{"o":{"a":0,"k":35},"r":{"a":0,"k":0},"p":{"a":0,"k":[256,470,0]},"a":{"a":0,"k":[0,0,0]},`+
		`"s":{"a":1,"k":[{"t":0,"s":[60,60,100],"i":{"x":[0.5],"y":[1]},"o":{"x":[0.5],"y":[0]}},{"t":30,"s":[120,120,100],"i":{"x":[0.5],"y":[1]},"o":{"x":[0.5],"y":[0]}},{"t":60,"s":[60,60,100]}]}},`+
		`"ao":0,"shapes":[{"ty":"gr","it":[{"ty":"el","p":{"a":0,"k":[0,0]},"s":{"a":0,"k":[220,40]}},{"ty":"fl","c":{"a":0,"k":[0,0,0,1]},"o":{"a":0,"k":100}},`+
		`{"ty":"tr","p":{"a":0,"k":[0,0]},"a":{"a":0,"k":[0,0]},"s":{"a":0,"k":[100,100]},"r":{"a":0,"k":0},"o":{"a":0,"k":100}}]}],"ip":0,"op":60,"st":0,"bm":0},`+
		`{"ddd":0,"ind":2,"ty":4,"nm":"bola","sr":1,"ks":{"o":{"a":0,"k":100},"r":{"a":1,"k":[{"t":0,"s":[0],"i":{"x":[1],"y":[1]},"o":{"x":[0],"y":[0]}},{"t":60,"s":[360]}]},`+
		`"p":{"a":1,"k":[{"t":0,"s":[256,110,0],"i":{"x":[0.6],"y":[1]},"o":{"x":[0.4],"y":[0]}},{"t":30,"s":[256,380,0],"i":{"x":[0.6],"y":[1]},"o":{"x":[0.4],"y":[0]}},{"t":60,"s":[256,110,0]}]},`+
		`"a":{"a":0,"k":[0,0,0]},"s":{"a":0,"k":[100,100,100]}},"ao":0,"shapes":[{"ty":"gr","it":[`+
		`{"ty":"el","p":{"a":0,"k":[0,0]},"s":{"a":0,"k":[180,180]}},{"ty":"st","c":{"a":0,"k":[1,1,1,1]},"o":{"a":0,"k":100},"w":{"a":0,"k":14}},`+
		`{"ty":"fl","c":{"a":0,"k":[%.3f,%.3f,%.3f,1]},"o":{"a":0,"k":100}},`+
		`{"ty":"tr","p":{"a":0,"k":[0,0]},"a":{"a":0,"k":[0,0]},"s":{"a":0,"k":[100,100]},"r":{"a":0,"k":0},"o":{"a":0,"k":100}}]},`+
		`{"ty":"gr","it":[{"ty":"rc","p":{"a":0,"k":[0,0]},"s":{"a":0,"k":[150,26]},"r":{"a":0,"k":13}},{"ty":"fl","c":{"a":0,"k":[1,1,1,1]},"o":{"a":0,"k":100}},`+
		`{"ty":"tr","p":{"a":0,"k":[0,0]},"a":{"a":0,"k":[0,0]},"s":{"a":0,"k":[100,100]},"r":{"a":0,"k":0},"o":{"a":0,"k":100}}]}],"ip":0,"op":60,"st":0,"bm":0}]}`,
		r, g, b)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range []struct{ name, data string }{
		{"animation/animation.json", js},
		{"animation/animation.json.overridden_metadata", `{"demo":true}`},
	} {
		w, err := zw.Create(f.name)
		if err != nil {
			return nil
		}
		_, _ = w.Write([]byte(f.data))
	}
	if zw.Close() != nil {
		return nil
	}
	return buf.Bytes()
}

func hsl(h float64) (float64, float64, float64) {
	c := hsv(h*360, 0.65, 0.95)
	return float64(c.R) / 255, float64(c.G) / 255, float64(c.B) / 255
}

// StickerSound "baixa" o som da figurinha (um tom curto em WAV, tocado pelo player do demo).
func (b *Backend) StickerSound(ctx context.Context, chatJID, msgID string) (string, error) {
	m, err := b.st.Message(chatJID, msgID)
	if err != nil || m == nil {
		return "", errors.New("mensagem não encontrada")
	}
	if !strings.Contains(m.Extra, `"sound":true`) {
		return "", errors.New("esta figurinha não tem som")
	}
	dir := filepath.Join(b.mediaDir, "media")
	_ = os.MkdirAll(dir, 0o755)
	p := filepath.Join(dir, sanitizeName(msgID)+"-som.wav")
	if _, err := os.Stat(p); err == nil {
		return p, nil
	}
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-time.After(200 * time.Millisecond):
	}
	if err := os.WriteFile(p, wavTone(2, int64(len(msgID))), 0o644); err != nil {
		return "", err
	}
	return p, nil
}
