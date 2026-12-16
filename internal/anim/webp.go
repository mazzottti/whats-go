// Pacote anim: figurinhas animadas sem guardar quadros.
//
// WebP animado é lido com a libwebpdemux do sistema (a mesma que o carregador de WebP do
// gdk-pixbuf já usa): o WebPAnimDecoder mantém só a tela de composição (largura×altura×4) e
// decodifica um quadro por vez; ao fim, volta ao início. Figurinhas Lottie (.was) são
// convertidas uma única vez para WebP animado em cache (lottie.go), num processo filho, e
// depois tocam pelo mesmo caminho.
//
// Arquivos recebidos não são confiáveis: tamanho do arquivo, dimensões e número de quadros
// têm teto antes de qualquer decodificação, e o intervalo entre quadros tem piso.
package anim

// #cgo pkg-config: libwebpdemux libwebpmux libwebp
// #include <stdlib.h>
// #include <string.h>
// #include <stdint.h>
// #include <webp/demux.h>
// #include <webp/encode.h>
// #include <webp/mux.h>
//
// static WebPAnimDecoder *wm_dec_new(const uint8_t *data, size_t size) {
//   WebPAnimDecoderOptions o;
//   if (!WebPAnimDecoderOptionsInit(&o)) return NULL;
//   o.color_mode = MODE_rgbA;   // pré-multiplicado: a redução por média fica correta
//   o.use_threads = 0;
//   WebPData d = { data, size };
//   return WebPAnimDecoderNew(&d, &o);
// }
//
// static int wm_dec_info(WebPAnimDecoder *dec, uint32_t *w, uint32_t *h, uint32_t *frames) {
//   WebPAnimInfo i;
//   if (!WebPAnimDecoderGetInfo(dec, &i)) return 0;
//   *w = i.canvas_width; *h = i.canvas_height; *frames = i.frame_count;
//   return 1;
// }
//
// // Próximo quadro (volta ao início no fim). ts recebe o fim do quadro em ms.
// static uint8_t *wm_dec_next(WebPAnimDecoder *dec, int *ts, int *restarted) {
//   *restarted = 0;
//   if (!WebPAnimDecoderHasMoreFrames(dec)) { WebPAnimDecoderReset(dec); *restarted = 1; }
//   uint8_t *buf = NULL;
//   if (!WebPAnimDecoderGetNext(dec, &buf, ts)) return NULL;
//   return buf;
// }
//
// // Redução por média de área (sw×sh → dw×dh, RGBA pré-multiplicado, linhas contíguas).
// static void wm_scale(const uint8_t *src, int sw, int sh, uint8_t *dst, int dw, int dh) {
//   for (int dy = 0; dy < dh; dy++) {
//     int y0 = (int)((int64_t)dy * sh / dh), y1 = (int)((int64_t)(dy + 1) * sh / dh);
//     if (y1 <= y0) y1 = y0 + 1;
//     for (int dx = 0; dx < dw; dx++) {
//       int x0 = (int)((int64_t)dx * sw / dw), x1 = (int)((int64_t)(dx + 1) * sw / dw);
//       if (x1 <= x0) x1 = x0 + 1;
//       uint32_t s[4] = {0, 0, 0, 0}, n = 0;
//       for (int y = y0; y < y1; y++) {
//         const uint8_t *p = src + ((size_t)y * sw + x0) * 4;
//         for (int x = x0; x < x1; x++, p += 4) { s[0] += p[0]; s[1] += p[1]; s[2] += p[2]; s[3] += p[3]; n++; }
//       }
//       uint8_t *q = dst + ((size_t)dy * dw + dx) * 4;
//       for (int c = 0; c < 4; c++) q[c] = (uint8_t)((s[c] + n / 2) / n);
//     }
//   }
// }
//
// // --- codificador (conversão de Lottie e amostras do demo) ---
// typedef struct { WebPAnimEncoder *enc; WebPConfig cfg; int w, h; } wm_enc;
//
// static wm_enc *wm_enc_new(int w, int h, float quality, int lossless) {
//   wm_enc *e = calloc(1, sizeof(wm_enc));
//   if (!e) return NULL;
//   WebPAnimEncoderOptions o;
//   if (!WebPAnimEncoderOptionsInit(&o) || !WebPConfigInit(&e->cfg)) { free(e); return NULL; }
//   o.anim_params.loop_count = 0;
//   o.allow_mixed = 0;
//   e->cfg.quality = quality;
//   e->cfg.lossless = lossless;
//   e->cfg.method = 4;
//   e->w = w; e->h = h;
//   e->enc = WebPAnimEncoderNew(w, h, &o);
//   if (!e->enc) { free(e); return NULL; }
//   return e;
// }
//
// // rgba: RGBA sem pré-multiplicação, w*4 bytes por linha.
// static int wm_enc_add(wm_enc *e, const uint8_t *rgba, int ts) {
//   WebPPicture p;
//   if (!WebPPictureInit(&p)) return 0;
//   p.width = e->w; p.height = e->h; p.use_argb = 1;
//   if (!WebPPictureImportRGBA(&p, rgba, e->w * 4)) { WebPPictureFree(&p); return 0; }
//   int ok = WebPAnimEncoderAdd(e->enc, &p, ts, &e->cfg);
//   WebPPictureFree(&p);
//   return ok;
// }
//
// static int wm_enc_finish(wm_enc *e, int ts, uint8_t **out, size_t *size) {
//   WebPData d;
//   WebPDataInit(&d);
//   int ok = WebPAnimEncoderAdd(e->enc, NULL, ts, NULL) && WebPAnimEncoderAssemble(e->enc, &d);
//   *out = (uint8_t *)d.bytes; *size = d.size;
//   return ok;
// }
//
// static void wm_enc_free(wm_enc *e) { if (e) { WebPAnimEncoderDelete(e->enc); free(e); } }
// static void wm_webp_free(void *p) { WebPFree(p); }
import "C"

import (
	"errors"
	"fmt"
	"io"
	"os"
	"sync/atomic"
	"unsafe"

	"whats-go/internal/i18n"
)

// Tetos para arquivos recebidos (figurinhas do WhatsApp: 512×512, até ~1 MB).
const (
	MaxFileBytes = 4 << 20 // arquivo WebP lido para a memória
	MaxSide      = 1024    // lado máximo da tela de composição
	MaxFrames    = 1000    // quadros declarados
	MinDelayMS   = 20      // piso entre quadros (teto de 50 quadros/s)
	defDelayMS   = 100     // quadros de 0–10 ms tocam a 100 ms, como nos navegadores
)

var (
	ErrNotAnimated = errors.New("anim: o WebP não é animado")
	ErrTooBig      = errors.New("anim: arquivo grande demais")
	ErrBadWebP     = errors.New("anim: WebP inválido ou corrompido")
)

// live conta decodificadores abertos (autoteste: tudo liberado ao sair).
var live atomic.Int64

// Live devolve quantos decodificadores estão abertos no processo.
func Live() int { return int(live.Load()) }

// IsAnimatedWebP confere o cabeçalho RIFF/WEBP/VP8X e o bit de animação, sem decodificar.
func IsAnimatedWebP(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var h [21]byte
	if _, err := io.ReadFull(f, h[:]); err != nil {
		return false
	}
	return string(h[:4]) == "RIFF" && string(h[8:12]) == "WEBP" && string(h[12:16]) == "VP8X" && h[20]&0x02 != 0
}

// Decoder toca um WebP animado quadro a quadro, já reduzido para o tamanho de exibição.
// Memória: o arquivo (cópia em C), a tela de composição da libwebp e o quadro reduzido.
// Não é seguro para uso concorrente (a interface usa só na thread principal).
type Decoder struct {
	dec            *C.WebPAnimDecoder
	data           unsafe.Pointer
	size           int
	W, H, Frames   int // tela de composição e quadros declarados
	dw, dh         int // tamanho de saída
	out            unsafe.Pointer
	prevTS, played int
}

// Open abre o WebP animado em path para tocar em dw×dh (proporção da tela mantida, sem
// ampliar). Recusa arquivos estáticos, grandes ou corrompidos.
func Open(path string, dw, dh int) (*Decoder, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if st.Size() > MaxFileBytes || st.Size() < 32 {
		return nil, ErrTooBig
	}
	if !IsAnimatedWebP(path) {
		return nil, ErrNotAnimated
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(b) > MaxFileBytes {
		return nil, ErrTooBig
	}
	d := &Decoder{size: len(b)}
	d.data = C.CBytes(b)
	d.dec = C.wm_dec_new((*C.uint8_t)(d.data), C.size_t(len(b)))
	if d.dec == nil {
		C.free(d.data)
		return nil, ErrBadWebP
	}
	live.Add(1)
	var w, h, n C.uint32_t
	if C.wm_dec_info(d.dec, &w, &h, &n) == 0 {
		d.Close()
		return nil, ErrBadWebP
	}
	d.W, d.H, d.Frames = int(w), int(h), int(n)
	if d.W <= 0 || d.H <= 0 || d.W > MaxSide || d.H > MaxSide || d.Frames < 1 || d.Frames > MaxFrames {
		d.Close()
		return nil, fmt.Errorf(i18n.T("%w: %dx%d, %d quadros"), ErrTooBig, d.W, d.H, d.Frames)
	}
	d.dw, d.dh = fitInside(d.W, d.H, dw, dh)
	d.out = C.malloc(C.size_t(d.dw * d.dh * 4))
	if d.out == nil {
		d.Close()
		return nil, ErrTooBig
	}
	return d, nil
}

// fitInside reduz w×h para caber em mw×mh mantendo a proporção (nunca amplia).
func fitInside(w, h, mw, mh int) (int, int) {
	if mw <= 0 || mh <= 0 || (w <= mw && h <= mh) {
		return w, h
	}
	if w*mh > h*mw {
		return mw, max(1, h*mw/w)
	}
	return max(1, w*mh/h), mh
}

// Bytes estima a memória do decodificador aberto (arquivo + tela + quadro de saída).
func (d *Decoder) Bytes() int { return d.size + 2*d.W*d.H*4 + d.dw*d.dh*4 }

// Size devolve o tamanho dos quadros entregues por Next.
func (d *Decoder) Size() (int, int) { return d.dw, d.dh }

// Next decodifica o próximo quadro (no fim, recomeça) e devolve os pixels RGBA
// pré-multiplicados em dw×dh (linhas contíguas; válidos até a próxima chamada ou Close) e
// quanto tempo o quadro fica na tela.
func (d *Decoder) Next() (pix unsafe.Pointer, delayMS int, err error) {
	if d.dec == nil {
		return nil, 0, ErrBadWebP
	}
	var ts, restarted C.int
	buf := C.wm_dec_next(d.dec, &ts, &restarted)
	if buf == nil {
		return nil, 0, ErrBadWebP
	}
	if restarted != 0 {
		d.prevTS = 0
	}
	delay := int(ts) - d.prevTS
	d.prevTS = int(ts)
	if delay <= 10 {
		delay = defDelayMS
	}
	delay = max(delay, MinDelayMS)
	if d.dw == d.W && d.dh == d.H {
		C.memcpy(d.out, unsafe.Pointer(buf), C.size_t(d.W*d.H*4))
	} else {
		C.wm_scale(buf, C.int(d.W), C.int(d.H), (*C.uint8_t)(d.out), C.int(d.dw), C.int(d.dh))
	}
	d.played++
	return d.out, delay, nil
}

// Played conta quadros entregues desde Open.
func (d *Decoder) Played() int { return d.played }

// Close libera tudo (pode ser chamado mais de uma vez).
func (d *Decoder) Close() {
	if d == nil || d.dec == nil {
		return
	}
	C.WebPAnimDecoderDelete(d.dec)
	d.dec = nil
	C.free(d.data)
	d.data = nil
	if d.out != nil {
		C.free(d.out)
		d.out = nil
	}
	live.Add(-1)
}

// Encoder monta um WebP animado (conversão de Lottie e amostras do demo).
type Encoder struct {
	e    *C.wm_enc
	w, h int
	ts   int
}

// NewEncoder cria o codificador para quadros w×h. quality 0–100 (com perdas) ou lossless.
func NewEncoder(w, h int, quality float32, lossless bool) (*Encoder, error) {
	if w <= 0 || h <= 0 || w > MaxSide || h > MaxSide {
		return nil, ErrTooBig
	}
	ll := C.int(0)
	if lossless {
		ll = 1
	}
	e := C.wm_enc_new(C.int(w), C.int(h), C.float(quality), ll)
	if e == nil {
		return nil, errors.New(i18n.T("anim: codificador WebP indisponível"))
	}
	return &Encoder{e: e, w: w, h: h}, nil
}

// Add acrescenta um quadro RGBA (sem pré-multiplicação, w*4 bytes por linha) que fica
// durMS na tela.
func (e *Encoder) Add(rgba []byte, durMS int) error {
	if e.e == nil || len(rgba) < e.w*e.h*4 {
		return errors.New(i18n.T("anim: quadro inválido"))
	}
	p := C.CBytes(rgba[:e.w*e.h*4])
	defer C.free(p)
	if C.wm_enc_add(e.e, (*C.uint8_t)(p), C.int(e.ts)) == 0 {
		return errors.New(i18n.T("anim: falha ao codificar o quadro"))
	}
	e.ts += max(durMS, MinDelayMS)
	return nil
}

// Finish devolve o arquivo WebP e libera o codificador.
func (e *Encoder) Finish() ([]byte, error) {
	if e.e == nil {
		return nil, errors.New(i18n.T("anim: codificador já fechado"))
	}
	defer e.Close()
	var out *C.uint8_t
	var size C.size_t
	ok := C.wm_enc_finish(e.e, C.int(e.ts), &out, &size)
	if out != nil {
		defer C.wm_webp_free(unsafe.Pointer(out))
	}
	if ok == 0 || out == nil || size == 0 {
		return nil, errors.New(i18n.T("anim: falha ao montar o WebP animado"))
	}
	return C.GoBytes(unsafe.Pointer(out), C.int(size)), nil
}

// Close descarta o codificador.
func (e *Encoder) Close() {
	if e.e != nil {
		C.wm_enc_free(e.e)
		e.e = nil
	}
}
