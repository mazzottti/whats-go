package ui

import (
	"bytes"
	"image"
	"image/draw"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"os"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gdkpixbuf/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"

	"whats-go/internal/anim"
)

const (
	maxThumbPixels = 1024 * 1024       // miniaturas embutidas são pequenas (~72 px)
	maxFilePixels  = 16384 * 16384 / 2 // ~134 Mpx: acima disso não abre
)

// thumbTexture decodifica a miniatura embutida (poucos KB). blur suaviza a imagem,
// que depois é esticada no tamanho do balão (como o WhatsApp faz antes de baixar).
func thumbTexture(data []byte, blur bool) *gdk.MemoryTexture {
	if len(data) == 0 {
		return nil
	}
	// confere as dimensões antes: um cabeçalho malicioso/corrompido pode declarar
	// dezenas de milhares de pixels em poucos bytes
	if cfg, _, err := image.DecodeConfig(bytes.NewReader(data)); err != nil || cfg.Width <= 0 ||
		cfg.Height <= 0 || cfg.Width*cfg.Height > maxThumbPixels {
		return nil
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	b := src.Bounds()
	rgba := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(rgba, rgba.Rect, src, b.Min, draw.Src)
	if blur {
		boxBlur(rgba, 2)
		boxBlur(rgba, 2)
	}
	gb := glib.NewBytes(rgba.Pix)
	return gdk.NewMemoryTexture(rgba.Rect.Dx(), rgba.Rect.Dy(), gdk.MemoryR8G8B8A8, gb, uint(rgba.Stride))
}

// boxBlur aplica um desfoque simples (horizontal + vertical) in-place.
func boxBlur(img *image.NRGBA, r int) {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	if w < 3 || h < 3 {
		return
	}
	tmp := make([]uint8, len(img.Pix))
	pass := func(src, dst []uint8, horiz bool) {
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				var s [4]int
				n := 0
				for k := -r; k <= r; k++ {
					xx, yy := x, y
					if horiz {
						xx = min(max(x+k, 0), w-1)
					} else {
						yy = min(max(y+k, 0), h-1)
					}
					o := yy*img.Stride + xx*4
					for c := 0; c < 4; c++ {
						s[c] += int(src[o+c])
					}
					n++
				}
				o := y*img.Stride + x*4
				for c := 0; c < 4; c++ {
					dst[o+c] = uint8(s[c] / n)
				}
			}
		}
	}
	pass(img.Pix, tmp, true)
	pass(tmp, img.Pix, false)
}

// fileTexture carrega uma imagem do disco já reduzida para caber em w×h
// (nunca mantém a mídia inteira em memória na lista).
func fileTexture(path string, w, h int) *gdk.Texture {
	if !fileExists(path) {
		return nil
	}
	if fileTooBig(path) {
		return nil
	}
	// WebP animado: o primeiro quadro pelo leitor próprio (com teto de tela e de tamanho),
	// e não pelo gdk-pixbuf, que monta a animação inteira para dar um quadro
	if anim.IsAnimatedWebP(path) {
		return firstFrameTexture(path, w, h)
	}
	pb, err := gdkpixbuf.NewPixbufFromFileAtScale(path, w, h, true)
	if err != nil || pb == nil {
		return nil
	}
	// foto de celular com a orientação no EXIF: gira como ela foi tirada
	if r := pb.ApplyEmbeddedOrientation(); r != nil {
		pb = r
	}
	return gdk.NewTextureForPixbuf(pb)
}

// fileTooBig confere as dimensões declaradas (formatos que o Go lê) antes de decodificar.
func fileTooBig(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	cfg, _, err := image.DecodeConfig(f)
	return err == nil && int64(cfg.Width)*int64(cfg.Height) > maxFilePixels
}

// fitSize calcula o tamanho de exibição da mídia mantendo a proporção.
func fitSize(w, h, maxW, maxH, minW int) (int, int) {
	if w <= 0 || h <= 0 {
		w, h = 4, 3
	}
	dw := maxW
	dh := dw * h / w
	if dh > maxH {
		dh = maxH
		dw = dh * w / h
	}
	if dw < minW {
		dw = minW
	}
	return dw, dh
}
