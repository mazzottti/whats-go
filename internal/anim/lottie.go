package anim

// Figurinhas Lottie: conversão única para WebP animado em cache.
//
// O app não traz renderizador de Lottie: usa a rlottie do sistema (pacote librlottie0-1,
// LGPL-2.1+, ~200 KB), carregada com dlopen e só num processo filho de vida curta
// (o próprio binário com ChildArg). Assim:
//   - o processo principal nunca mapeia a rlottie nem guarda o modelo da animação;
//   - um arquivo malicioso que derrube a biblioteca derruba só o filho, que roda com teto
//     de memória (RLIMIT_DATA) e de CPU (RLIMIT_CPU);
//   - depois da conversão a figurinha toca pelo mesmo leitor de WebP animado (Decoder).
// Sem a rlottie instalada, ConvertLottie devolve ErrNoRenderer (uma vez por sessão; o
// filho não é chamado de novo) e a figurinha fica parada como antes.

// #cgo LDFLAGS: -ldl
// #include <dlfcn.h>
// #include <stdint.h>
// #include <stdlib.h>
//
// typedef void *(*rl_from_data)(const char *, const char *, const char *);
// typedef void (*rl_destroy)(void *);
// typedef void (*rl_size)(const void *, size_t *, size_t *);
// typedef size_t (*rl_total)(const void *);
// typedef double (*rl_rate)(const void *);
// typedef void (*rl_render)(void *, size_t, uint32_t *, size_t, size_t, size_t);
//
// static struct { void *h; rl_from_data from_data; rl_destroy destroy; rl_size size;
//                 rl_total total; rl_rate rate; rl_render render; } R;
//
// static int wm_rl_open(void) {
//   const char *names[] = { "librlottie.so.0-1", "librlottie.so.0", "librlottie.so", NULL };
//   for (int i = 0; names[i] && !R.h; i++) R.h = dlopen(names[i], RTLD_NOW | RTLD_LOCAL);
//   if (!R.h) return 0;
//   R.from_data = (rl_from_data)dlsym(R.h, "lottie_animation_from_data");
//   R.destroy = (rl_destroy)dlsym(R.h, "lottie_animation_destroy");
//   R.size = (rl_size)dlsym(R.h, "lottie_animation_get_size");
//   R.total = (rl_total)dlsym(R.h, "lottie_animation_get_totalframe");
//   R.rate = (rl_rate)dlsym(R.h, "lottie_animation_get_framerate");
//   R.render = (rl_render)dlsym(R.h, "lottie_animation_render");
//   return R.from_data && R.destroy && R.size && R.total && R.rate && R.render;
// }
// static void *wm_rl_load(const char *json, const char *key, const char *res) { return R.from_data(json, key, res); }
// static void wm_rl_free(void *a) { R.destroy(a); }
// static void wm_rl_info(void *a, size_t *w, size_t *h, size_t *n, double *fps) {
//   R.size(a, w, h); *n = R.total(a); *fps = R.rate(a);
// }
// static void wm_rl_render(void *a, size_t f, uint32_t *buf, size_t w, size_t h) { R.render(a, f, buf, w, h, w * 4); }
import "C"

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"whats-go/internal/i18n"
)

// ChildArg é o primeiro argumento do processo filho de conversão (ver ChildMain).
const ChildArg = "--wg-lottie-to-webp"

// Saída da conversão.
const (
	LottieSide      = 320 // lado máximo do WebP gerado (150 px no balão, ×2 em telas HiDPI)
	lottieMaxFPS    = 30
	lottieMaxFrames = 150 // acima disso a taxa cai para caber (duração inteira preservada)
	lottieQuality   = 80
	childTimeout    = 90 * time.Second
	childMemLimit   = 1 << 30 // RLIMIT_DATA do filho
	childCPULimit   = 60      // segundos de CPU do filho
)

// ErrNoRenderer: a rlottie não está instalada.
var ErrNoRenderer = errors.New("para animar figurinhas Lottie, instale o pacote librlottie0-1")

// Códigos de saída do filho.
const (
	exitOK         = 0
	exitNoRenderer = 3
	exitBadFile    = 4
)

var (
	noRenderer atomic.Bool
	convSem    = make(chan struct{}, 1) // uma conversão por vez
)

// WebPPath é onde fica o WebP animado convertido de src (ao lado, no mesmo cache).
func WebPPath(src string) string { return src + ".anim.webp" }

// RendererMissing diz se uma conversão já descobriu que falta a rlottie nesta sessão.
func RendererMissing() bool { return noRenderer.Load() }

// ConvertLottie converte o .was em src para WebP animado (uma vez; depois devolve o cache).
func ConvertLottie(ctx context.Context, src string) (string, error) {
	dst := WebPPath(src)
	if st, err := os.Stat(dst); err == nil && st.Size() > 0 {
		return dst, nil
	}
	if noRenderer.Load() {
		return "", ErrNoRenderer
	}
	if _, err := os.Stat(src); err != nil {
		return "", err
	}
	select {
	case convSem <- struct{}{}:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	defer func() { <-convSem }()
	if st, err := os.Stat(dst); err == nil && st.Size() > 0 {
		return dst, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, childTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, ChildArg, src, dst)
	cmd.Dir = os.TempDir()
	cmd.Env = append(os.Environ(), "GOMAXPROCS=2")
	var errb bytes.Buffer
	cmd.Stderr = &errb
	err = cmd.Run()
	if err == nil {
		return dst, nil
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		switch ee.ExitCode() {
		case exitNoRenderer:
			noRenderer.Store(true)
			return "", ErrNoRenderer
		case exitBadFile:
			return "", fmt.Errorf("%w (%s)", ErrBadLottie, lastLine(errb.Bytes()))
		}
	}
	return "", fmt.Errorf(i18n.T("conversão da figurinha Lottie falhou: %v %s"), err, lastLine(errb.Bytes()))
}

func lastLine(b []byte) string {
	b = bytes.TrimSpace(b)
	if i := bytes.LastIndexByte(b, '\n'); i >= 0 {
		b = b[i+1:]
	}
	if len(b) > 200 {
		b = b[:200]
	}
	return string(b)
}

// ChildMain é o processo filho: lê e valida o .was, desenha com a rlottie e grava o WebP.
// Devolve o código de saída.
func ChildMain(src, dst string) int {
	// RLIMIT_DATA e não RLIMIT_AS: o Go reserva muito espaço de endereços sem usar (PROT_NONE),
	// e com teto de AS o próprio dlopen falharia; DATA conta só o que é de fato gravável.
	_ = syscall.Setrlimit(syscall.RLIMIT_DATA, &syscall.Rlimit{Cur: childMemLimit, Max: childMemLimit})
	_ = syscall.Setrlimit(syscall.RLIMIT_CPU, &syscall.Rlimit{Cur: childCPULimit, Max: childCPULimit})
	debug.SetMemoryLimit(256 << 20)
	data, info, err := ReadWAS(src)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return exitBadFile
	}
	if C.wm_rl_open() == 0 {
		fmt.Fprintln(os.Stderr, ErrNoRenderer)
		return exitNoRenderer
	}
	out, err := renderLottie(data, info, filepath.Base(src))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return exitBadFile
	}
	tmp := dst + ".part"
	if err := os.WriteFile(tmp, out, 0o600); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return exitOK
}

// renderLottie desenha os quadros (no máximo LottieSide de lado, até 30/s) e codifica.
func renderLottie(data []byte, info LottieInfo, key string) ([]byte, error) {
	cj := C.CString(string(data))
	defer C.free(unsafe.Pointer(cj))
	ck := C.CString(key)
	defer C.free(unsafe.Pointer(ck))
	// pasta vazia: nenhuma imagem externa é lida (CheckLottie já recusa, isto é a segunda trava)
	res, err := os.MkdirTemp("", "wg-lottie-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(res)
	cr := C.CString(res + "/")
	defer C.free(unsafe.Pointer(cr))
	a := C.wm_rl_load(cj, ck, cr)
	if a == nil {
		return nil, fmt.Errorf(i18n.T("%w: a rlottie não leu a animação"), ErrBadLottie)
	}
	defer C.wm_rl_free(a)
	var cw, ch, cn C.size_t
	var cfps C.double
	C.wm_rl_info(a, &cw, &ch, &cn, &cfps)
	total, fps := int(cn), float64(cfps)
	if cw == 0 || ch == 0 || total < 1 || fps <= 0 || fps > MaxLottieFPS || float64(total)/fps > MaxLottieSecs {
		return nil, fmt.Errorf(i18n.T("%w: %dx%d, %d quadros a %g/s"), ErrBadLottie, cw, ch, total, fps)
	}
	if int(cw) != info.W || int(ch) != info.H {
		return nil, fmt.Errorf(i18n.T("%w: tamanho lido %dx%d difere do cabeçalho"), ErrBadLottie, cw, ch)
	}
	w, h := fitInside(info.W, info.H, LottieSide, LottieSide)
	// passo entre quadros desenhados: até 30/s e até lottieMaxFrames quadros
	outFPS := math.Min(fps, lottieMaxFPS)
	secs := float64(total) / fps
	if secs*outFPS > lottieMaxFrames {
		outFPS = lottieMaxFrames / secs
	}
	n := max(1, int(math.Round(secs*outFPS)))
	enc, err := NewEncoder(w, h, lottieQuality, false)
	if err != nil {
		return nil, err
	}
	defer enc.Close()
	buf := make([]byte, w*h*4)
	cbuf := (*C.uint32_t)(C.malloc(C.size_t(w * h * 4)))
	if cbuf == nil {
		return nil, errors.New(i18n.T("sem memória"))
	}
	defer C.free(unsafe.Pointer(cbuf))
	pix := unsafe.Slice((*byte)(unsafe.Pointer(cbuf)), w*h*4)
	prev := 0
	for i := 0; i < n; i++ {
		f := min(total-1, int(float64(i)*float64(total)/float64(n)))
		C.wm_rl_render(a, C.size_t(f), cbuf, C.size_t(w), C.size_t(h))
		argbToRGBA(pix, buf)
		end := int(math.Round(float64(i+1) * 1000 / outFPS))
		if err := enc.Add(buf, end-prev); err != nil {
			return nil, err
		}
		prev = end
	}
	return enc.Finish()
}

// argbToRGBA converte ARGB32 pré-multiplicado (ordem nativa: B,G,R,A em little-endian) para
// RGBA sem pré-multiplicação.
func argbToRGBA(src, dst []byte) {
	for i := 0; i+3 < len(src); i += 4 {
		b, g, r, a := src[i], src[i+1], src[i+2], src[i+3]
		if a != 0 && a != 255 {
			r = uint8(min(255, (int(r)*255+int(a)/2)/int(a)))
			g = uint8(min(255, (int(g)*255+int(a)/2)/int(a)))
			b = uint8(min(255, (int(b)*255+int(a)/2)/int(a)))
		}
		dst[i], dst[i+1], dst[i+2], dst[i+3] = r, g, b, a
	}
}
