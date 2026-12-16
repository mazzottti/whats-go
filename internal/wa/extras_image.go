package wa

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif" // decodificadores registrados para image.Decode
	"image/jpeg"
	_ "image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"whats-go/internal/i18n"
)

const (
	avatarSide     = 640      // lado máximo da foto de perfil
	avatarMaxInput = 40 << 20 // arquivos maiores são recusados
)

// avatarJPEG converte a imagem para JPEG quadrado (corte central) de até 640 px. Usa ffmpeg
// (aceita webp, heic etc.); sem ffmpeg, decodifica JPEG/PNG/GIF em Go.
func (c *Client) avatarJPEG(ctx context.Context, path string) ([]byte, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf(i18n.T("imagem não encontrada: %w"), err)
	}
	if !st.Mode().IsRegular() || st.Size() == 0 {
		return nil, errors.New(i18n.T("arquivo de imagem inválido"))
	}
	if st.Size() > avatarMaxInput {
		return nil, errors.New(i18n.T("imagem grande demais (máximo 40 MB)"))
	}
	if _, err := exec.LookPath("ffmpeg"); err == nil {
		if b, err := ffmpegSquareJPEG(ctx, path, c.cfg.DataDir); err == nil {
			return b, nil
		} else {
			c.log.Debugf("ffmpeg na foto de perfil: %v", err)
		}
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, _, err := image.Decode(io.LimitReader(f, avatarMaxInput))
	if err != nil {
		return nil, errors.New(i18n.T("formato de imagem não suportado (use JPEG ou PNG)"))
	}
	return encodeJPEG(scaleImage(img, avatarSide, true), 85)
}

func ffmpegSquareJPEG(ctx context.Context, src, tmpDir string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	if err := os.MkdirAll(tmpDir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(tmpDir, "avatar-*.jpg")
	if err != nil {
		return nil, err
	}
	dst := f.Name()
	f.Close()
	defer os.Remove(dst)
	vf := fmt.Sprintf("crop='min(iw,ih)':'min(iw,ih)',scale='min(%d,iw)':'min(%d,ih)'", avatarSide, avatarSide)
	cmd := exec.CommandContext(ctx, "ffmpeg", "-nostdin", "-hide_banner", "-loglevel", "error", "-y",
		"-i", src, "-vf", vf, "-frames:v", "1", "-q:v", "3", "-f", "image2", "-c:v", "mjpeg", dst)
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("%v: %s", err, bytes.TrimSpace(out))
	}
	b, err := os.ReadFile(filepath.Clean(dst))
	if err != nil {
		return nil, err
	}
	if len(b) < 100 || b[0] != 0xFF || b[1] != 0xD8 {
		return nil, errors.New(i18n.T("ffmpeg não gerou um JPEG"))
	}
	return b, nil
}

// scaleImage reduz img para caber em max×max (média por área); square corta o centro antes.
func scaleImage(img image.Image, max int, square bool) image.Image {
	b := img.Bounds()
	if square {
		side := min(b.Dx(), b.Dy())
		x0 := b.Min.X + (b.Dx()-side)/2
		y0 := b.Min.Y + (b.Dy()-side)/2
		b = image.Rect(x0, y0, x0+side, y0+side)
	}
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return image.NewRGBA(image.Rect(0, 0, 1, 1))
	}
	nw, nh := w, h
	if w > max || h > max {
		if w >= h {
			nw, nh = max, max*h/w
		} else {
			nw, nh = max*w/h, max
		}
	}
	nw, nh = maxInt(nw, 1), maxInt(nh, 1)
	out := image.NewRGBA(image.Rect(0, 0, nw, nh))
	for y := 0; y < nh; y++ {
		sy0, sy1 := b.Min.Y+y*h/nh, b.Min.Y+(y+1)*h/nh
		if sy1 <= sy0 {
			sy1 = sy0 + 1
		}
		for x := 0; x < nw; x++ {
			sx0, sx1 := b.Min.X+x*w/nw, b.Min.X+(x+1)*w/nw
			if sx1 <= sx0 {
				sx1 = sx0 + 1
			}
			var r, g, bl, a, n uint64
			// amostra no máximo 4×4 pontos por pixel de saída (rápido e suficiente para miniaturas)
			stepY, stepX := maxInt((sy1-sy0)/4, 1), maxInt((sx1-sx0)/4, 1)
			for sy := sy0; sy < sy1; sy += stepY {
				for sx := sx0; sx < sx1; sx += stepX {
					cr, cg, cb, ca := img.At(sx, sy).RGBA()
					r, g, bl, a, n = r+uint64(cr), g+uint64(cg), bl+uint64(cb), a+uint64(ca), n+1
				}
			}
			// fundo branco onde houver transparência
			ra, ga, ba, aa := r/n, g/n, bl/n, a/n
			inv := 0xffff - aa
			out.SetRGBA(x, y, color.RGBA{
				R: uint8((ra + inv) >> 8), G: uint8((ga + inv) >> 8), B: uint8((ba + inv) >> 8), A: 0xff,
			})
		}
	}
	return out
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func encodeJPEG(img image.Image, quality int) ([]byte, error) {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// smallJPEG gera miniatura JPEG (lado ≤ side) com no máximo maxBytes, ou erro.
func smallJPEG(data []byte, side, maxBytes int) ([]byte, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if cfg.Width*cfg.Height > 40_000_000 { // evita estourar a memória com imagens gigantes
		return nil, errors.New(i18n.T("imagem grande demais"))
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	small := scaleImage(img, side, false)
	for q := 70; q >= 30; q -= 20 {
		b, err := encodeJPEG(small, q)
		if err != nil {
			return nil, err
		}
		if len(b) <= maxBytes {
			return b, nil
		}
	}
	return nil, errors.New(i18n.T("miniatura grande demais"))
}
