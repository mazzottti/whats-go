package demo

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/color/palette"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"image/png"
	"math"
	"math/rand"
)

// Imagens sintéticas geradas em código: nada de arquivos binários no repositório.

func hsv(h, s, v float64) color.RGBA {
	h = math.Mod(h, 360)
	if h < 0 {
		h += 360
	}
	c := v * s
	x := c * (1 - math.Abs(math.Mod(h/60, 2)-1))
	m := v - c
	var r, g, b float64
	switch {
	case h < 60:
		r, g, b = c, x, 0
	case h < 120:
		r, g, b = x, c, 0
	case h < 180:
		r, g, b = 0, c, x
	case h < 240:
		r, g, b = 0, x, c
	case h < 300:
		r, g, b = x, 0, c
	default:
		r, g, b = c, 0, x
	}
	return color.RGBA{uint8((r + m) * 255), uint8((g + m) * 255), uint8((b + m) * 255), 255}
}

func mix(a, b color.RGBA, t float64) color.RGBA {
	if t < 0 {
		t = 0
	}
	if t > 1 {
		t = 1
	}
	f := func(x, y uint8) uint8 { return uint8(float64(x)*(1-t) + float64(y)*t) }
	return color.RGBA{f(a.R, b.R), f(a.G, b.G), f(a.B, b.B), 255}
}

// scene desenha uma paisagem simples (céu, sol, montanhas, água) determinística pela semente.
func scene(w, h int, seed int64, shift float64) *image.RGBA {
	r := rand.New(rand.NewSource(seed))
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	hue := r.Float64() * 360
	skyTop := hsv(hue, 0.55, 0.95)
	skyBot := hsv(hue+40, 0.35, 1)
	m1 := hsv(hue+150, 0.45, 0.55)
	m2 := hsv(hue+170, 0.55, 0.35)
	water := hsv(hue+190, 0.5, 0.6)
	sunX := (0.2 + r.Float64()*0.6 + shift*0.3) * float64(w)
	sunY := (0.2 + r.Float64()*0.2) * float64(h)
	sunR := float64(h) * (0.08 + r.Float64()*0.06)
	ph1, ph2 := r.Float64()*6, r.Float64()*6
	f1, f2 := 2+r.Float64()*3, 4+r.Float64()*4
	hasWater := r.Intn(2) == 0
	for y := 0; y < h; y++ {
		fy := float64(y) / float64(h)
		for x := 0; x < w; x++ {
			fx := float64(x) / float64(w)
			c := mix(skyTop, skyBot, fy*1.4)
			dx, dy := float64(x)-sunX, float64(y)-sunY
			if d := math.Hypot(dx, dy); d < sunR {
				c = color.RGBA{255, 240, 200, 255}
			} else if d < sunR*2.2 {
				c = mix(color.RGBA{255, 230, 180, 255}, c, (d-sunR)/(sunR*1.2))
			}
			y1 := 0.55 + 0.12*math.Sin(fx*f1+ph1+shift) + 0.05*math.Sin(fx*13+ph2)
			y2 := 0.68 + 0.08*math.Sin(fx*f2+ph2-shift) + 0.03*math.Sin(fx*21+ph1)
			if fy > y1 {
				c = mix(m1, m2, (fy-y1)*2)
			}
			if fy > y2 {
				c = mix(m2, color.RGBA{20, 30, 30, 255}, (fy-y2)*1.5)
			}
			if hasWater && fy > 0.8 {
				c = mix(water, skyBot, 0.25+0.15*math.Sin(fy*120+fx*8))
			}
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

func encJPEG(img image.Image, q int) []byte {
	var b bytes.Buffer
	_ = jpeg.Encode(&b, img, &jpeg.Options{Quality: q})
	return b.Bytes()
}

func encPNG(img image.Image) []byte {
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}

// thumbDims devolve o tamanho da miniatura (lado maior ~72px, como o WhatsApp manda).
func thumbDims(w, h int) (int, int) {
	const side = 72
	if w >= h {
		return side, max(1, side*h/w)
	}
	return max(1, side*w/h), side
}

func sceneThumb(w, h int, seed int64) []byte {
	tw, th := thumbDims(w, h)
	return encJPEG(scene(tw, th, seed, 0), 55)
}

// mapImage desenha um "mapa" estilizado com ruas, quadra verde e alfinete.
func mapImage(w, h int, seed int64) *image.RGBA {
	r := rand.New(rand.NewSource(seed))
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	bg := color.RGBA{236, 232, 222, 255}
	draw.Draw(img, img.Bounds(), &image.Uniform{bg}, image.Point{}, draw.Src)
	park := image.Rect(w/8+r.Intn(w/4), h/6, w/2, h/2)
	draw.Draw(img, park, &image.Uniform{color.RGBA{196, 226, 180, 255}}, image.Point{}, draw.Src)
	water := image.Rect(w*2/3, h*2/3, w, h)
	draw.Draw(img, water, &image.Uniform{color.RGBA{170, 210, 236, 255}}, image.Point{}, draw.Src)
	street := &image.Uniform{color.RGBA{255, 255, 255, 255}}
	main := &image.Uniform{color.RGBA{250, 214, 120, 255}}
	for i := 0; i < 7; i++ {
		x := r.Intn(w)
		draw.Draw(img, image.Rect(x, 0, x+max(2, w/90), h), street, image.Point{}, draw.Src)
		y := r.Intn(h)
		draw.Draw(img, image.Rect(0, y, w, y+max(2, h/90)), street, image.Point{}, draw.Src)
	}
	draw.Draw(img, image.Rect(0, h/2-h/40, w, h/2+h/40), main, image.Point{}, draw.Src)
	// diagonal
	for x := 0; x < w; x++ {
		y := x * h / w
		for t := -h / 60; t <= h/60; t++ {
			if y+t >= 0 && y+t < h {
				img.SetRGBA(x, y+t, color.RGBA{255, 255, 255, 255})
			}
		}
	}
	// alfinete
	cx, cy, pr := float64(w)/2, float64(h)/2-float64(h)/10, float64(h)/12
	red := color.RGBA{220, 60, 50, 255}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			dx, dy := float64(x)-cx, float64(y)-cy
			d := math.Hypot(dx, dy)
			if d < pr*0.4 {
				img.SetRGBA(x, y, color.RGBA{120, 20, 20, 255})
			} else if d < pr {
				img.SetRGBA(x, y, red)
			} else if dy > 0 && dy < pr*1.8 && math.Abs(dx) < pr*(1-dy/(pr*1.8)) {
				img.SetRGBA(x, y, red)
			}
		}
	}
	return img
}

// avatarImage desenha um retrato estilizado (fundo, cabeça e ombros).
func avatarImage(side int, seed int64) []byte {
	r := rand.New(rand.NewSource(seed))
	img := image.NewRGBA(image.Rect(0, 0, side, side))
	hue := r.Float64() * 360
	bgA, bgB := hsv(hue, 0.35, 0.9), hsv(hue+50, 0.5, 0.7)
	skin := []color.RGBA{{241, 194, 160, 255}, {198, 134, 66, 255}, {141, 85, 36, 255}, {255, 219, 172, 255}}[r.Intn(4)]
	hair := []color.RGBA{{40, 30, 20, 255}, {120, 70, 30, 255}, {210, 170, 90, 255}, {30, 30, 30, 255}}[r.Intn(4)]
	shirt := hsv(hue+180, 0.6, 0.6)
	s := float64(side)
	for y := 0; y < side; y++ {
		for x := 0; x < side; x++ {
			fx, fy := float64(x), float64(y)
			c := mix(bgA, bgB, (fx+fy)/(2*s))
			if math.Hypot((fx-s/2)/1.0, (fy-s*1.05)/0.75) < s*0.42 {
				c = shirt
			}
			if math.Hypot(fx-s/2, fy-s*0.42) < s*0.24 {
				c = hair
			}
			if math.Hypot((fx-s/2)/0.85, fy-s*0.46) < s*0.19 {
				c = skin
			}
			img.SetRGBA(x, y, c)
		}
	}
	return encJPEG(img, 80)
}

// stickerImage desenha uma "figurinha" redonda com rosto, com transparência.
func stickerImage(side int, seed int64) *image.NRGBA {
	r := rand.New(rand.NewSource(seed))
	img := image.NewNRGBA(image.Rect(0, 0, side, side))
	body := hsv(r.Float64()*360, 0.6, 0.95)
	s := float64(side)
	for y := 0; y < side; y++ {
		for x := 0; x < side; x++ {
			fx, fy := float64(x), float64(y)
			d := math.Hypot(fx-s/2, fy-s/2)
			switch {
			case d < s*0.42:
				c := body
				// olhos
				if math.Hypot(fx-s*0.36, fy-s*0.42) < s*0.05 || math.Hypot(fx-s*0.64, fy-s*0.42) < s*0.05 {
					c = color.RGBA{40, 30, 30, 255}
				}
				// sorriso
				dm := math.Hypot(fx-s/2, fy-s*0.52)
				if dm > s*0.16 && dm < s*0.2 && fy > s*0.56 {
					c = color.RGBA{40, 30, 30, 255}
				}
				img.Set(x, y, color.NRGBA{c.R, c.G, c.B, 255})
			case d < s*0.46:
				img.Set(x, y, color.NRGBA{255, 255, 255, 255}) // contorno branco
			case d < s*0.48:
				img.Set(x, y, color.NRGBA{0, 0, 0, 40})
			}
		}
	}
	return img
}

// animatedGIF gera uma animação curta da paisagem (usada como "vídeo" no modo demo).
func animatedGIF(w, h int, seed int64, frames int) []byte {
	g := &gif.GIF{}
	for i := 0; i < frames; i++ {
		src := scene(w, h, seed, float64(i)/float64(frames)*2)
		p := image.NewPaletted(src.Bounds(), palette.Plan9)
		draw.FloydSteinberg.Draw(p, src.Bounds(), src, image.Point{})
		g.Image = append(g.Image, p)
		g.Delay = append(g.Delay, 8)
	}
	var b bytes.Buffer
	_ = gif.EncodeAll(&b, g)
	return b.Bytes()
}

// minimalPDF monta um PDF válido de uma página com um título.
func minimalPDF(title string) []byte {
	var b bytes.Buffer
	offs := []int{}
	obj := func(s string) {
		offs = append(offs, b.Len())
		b.WriteString(s)
	}
	b.WriteString("%PDF-1.4\n")
	stream := fmt.Sprintf("BT /F1 24 Tf 72 720 Td (%s) Tj ET\nBT /F1 12 Tf 72 690 Td (Documento gerado pelo modo demonstracao do Whats-Go.) Tj ET", pdfEscape(title))
	obj("1 0 obj << /Type /Catalog /Pages 2 0 R >> endobj\n")
	obj("2 0 obj << /Type /Pages /Kids [3 0 R] /Count 1 >> endobj\n")
	obj("3 0 obj << /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >> endobj\n")
	obj(fmt.Sprintf("4 0 obj << /Length %d >> stream\n%s\nendstream endobj\n", len(stream), stream))
	obj("5 0 obj << /Type /Font /Subtype /Type1 /BaseFont /Helvetica >> endobj\n")
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offs)+1)
	for _, o := range offs {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer << /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offs)+1, xref)
	return b.Bytes()
}

func pdfEscape(s string) string {
	var out []rune
	for _, r := range s {
		if r > 126 {
			r = '?'
		}
		if r == '(' || r == ')' || r == '\\' {
			out = append(out, '\\')
		}
		out = append(out, r)
	}
	return string(out)
}

// wavTone gera um WAV mono 16 kHz com um tom que varia (usado como "áudio" baixado no demo).
func wavTone(seconds int, seed int64) []byte {
	const rate = 16000
	n := seconds * rate
	r := rand.New(rand.NewSource(seed))
	base := 220 + r.Float64()*220
	data := make([]byte, n*2)
	for i := 0; i < n; i++ {
		t := float64(i) / rate
		env := 0.5 + 0.5*math.Sin(t*3)
		v := 0.25 * env * math.Sin(2*math.Pi*base*t*(1+0.1*math.Sin(t)))
		binary.LittleEndian.PutUint16(data[i*2:], uint16(int16(v*32767)))
	}
	var b bytes.Buffer
	b.WriteString("RIFF")
	_ = binary.Write(&b, binary.LittleEndian, uint32(36+len(data)))
	b.WriteString("WAVEfmt ")
	for _, v := range []any{uint32(16), uint16(1), uint16(1), uint32(rate), uint32(rate * 2), uint16(2), uint16(16)} {
		_ = binary.Write(&b, binary.LittleEndian, v)
	}
	b.WriteString("data")
	_ = binary.Write(&b, binary.LittleEndian, uint32(len(data)))
	b.Write(data)
	return b.Bytes()
}

// waveform gera 64 amostras 0..100 com cara de fala (sílabas e pausas).
func waveform(seed int64) []byte {
	r := rand.New(rand.NewSource(seed))
	w := make([]byte, 64)
	ph := r.Float64() * 6
	for i := range w {
		env := math.Abs(math.Sin(float64(i)*0.45+ph)) * (0.6 + 0.4*math.Sin(float64(i)*0.11+ph*2))
		v := 15 + 85*env*(0.55+0.45*r.Float64())
		if r.Intn(9) == 0 {
			v = 8 + r.Float64()*10 // pausa
		}
		w[i] = byte(min(100, max(5, v)))
	}
	return w
}

// thumbFromImage reduz uma imagem decodificada para miniatura JPEG.
func thumbFromImage(src image.Image) ([]byte, int, int) {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	tw, th := thumbDims(w, h)
	dst := image.NewRGBA(image.Rect(0, 0, tw, th))
	for y := 0; y < th; y++ {
		for x := 0; x < tw; x++ {
			dst.Set(x, y, src.At(b.Min.X+x*w/tw, b.Min.Y+y*h/th))
		}
	}
	return encJPEG(dst, 60), w, h
}
