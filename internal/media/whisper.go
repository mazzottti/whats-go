package media

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"whats-go/internal/i18n"
)

// Modelos aceitos, em ordem de preferência. O medium q5_0 (539 MB) é o padrão; o small q5_1
// continua aceito para quem já o tem (ou instalou o pacote antigo).
var modelNames = []string{"ggml-medium-q5_0.bin", "ggml-small-q5_1.bin", "ggml-small.bin"}

// Diretórios do pacote instalado (variáveis só para os testes poderem trocar).
var (
	sysWhisperDir = "/usr/lib/whats-go"
	// modelo do pacote completo; modelo baixado pelo app (internal/update)
	sysModelDirs = []string{"/usr/share/whats-go/models", "/var/lib/whats-go/models"}
)

const (
	whisperCPUName = "whisper-cli"          // só CPU, estático, sem dependências
	whisperGPUName = "whisper-cli-vulkan"   // Vulkan (placa de vídeo) + CPU; precisa de libvulkan.so.1
	whisperNPUName = "whisper-cli-openvino" // OpenVINO (encoder na NPU); fica em <dir>/npu/ com lib/ e models/
	npuDirName     = "npu"                  // pacote opcional whats-go-npu: /usr/lib/whats-go/npu
)

// Dispositivos de transcrição, na ordem em que são tentados: placa de vídeo (Vulkan) → NPU
// (OpenVINO, componente opcional) → CPU.
//
// Medido no Core Ultra 7 165H com o medium q5_0: GPU 2,3–3,1 s num áudio de 3 s e ~8,5 s no de
// 60 s; NPU 3,0–3,9 s e ~8,2–9 s (primeira execução ~30 s compilando o modelo, pico de ~3 GB);
// CPU ~7 s e ~17 s.
const (
	DeviceGPU = "gpu"
	DeviceNPU = "npu"
	DeviceCPU = "cpu"
)

// Onde procurar a NPU e o driver dela (variáveis para os testes).
var (
	npuAccelGlob   = "/dev/accel/accel*"
	npuDriverGlobs = []string{
		"/usr/lib/x86_64-linux-gnu/libze_intel_npu.so*",
		"/usr/lib64/libze_intel_npu.so*",
		"/usr/local/lib/libze_intel_npu.so*",
	}
)

// devWhisperDirs: build/whisper subindo a partir do executável e do diretório atual (dev).
// Variável para os testes poderem desligar.
var devWhisperDirs = func() []string { return DevDirs("build", "whisper") }

// DevDirs devolve a pasta rel (ex.: "build", "spell") em cada nível acima do executável e
// do diretório atual: onde ficam os arquivos gerados quando o app roda da árvore do código.
func DevDirs(rel ...string) []string {
	var starts []string
	if exe, err := os.Executable(); err == nil {
		if r, err := filepath.EvalSymlinks(exe); err == nil {
			exe = r
		}
		starts = append(starts, filepath.Dir(exe))
	}
	if wd, err := os.Getwd(); err == nil {
		starts = append(starts, wd)
	}
	var dirs []string
	for _, s := range starts {
		for i := 0; i < 5; i++ {
			dirs = append(dirs, filepath.Join(append([]string{s}, rel...)...))
			p := filepath.Dir(s)
			if p == s {
				break
			}
			s = p
		}
	}
	return dirs
}

func isExec(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular() && st.Mode()&0o111 != 0
}

func isFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular() && st.Size() > 0
}

// findWhisper procura um binário pelo nome: /usr/lib/whats-go → DataDir → build/whisper (dev).
func (t *Tools) findWhisper(name string) string {
	cands := []string{filepath.Join(sysWhisperDir, name)}
	if t.cfg.DataDir != "" {
		cands = append(cands, filepath.Join(t.cfg.DataDir, name))
	}
	for _, d := range devWhisperDirs() {
		cands = append(cands, filepath.Join(d, name))
	}
	for _, c := range cands {
		if isExec(c) {
			return c
		}
	}
	return ""
}

// WhisperBin localiza o whisper-cli de CPU: Config → /usr/lib/whats-go → build/whisper (dev) → PATH.
func (t *Tools) WhisperBin() (string, error) {
	if t.cfg.WhisperBin != "" {
		if isExec(t.cfg.WhisperBin) {
			return t.cfg.WhisperBin, nil
		}
		return "", ErrNoWhisper
	}
	if p := t.findWhisper(whisperCPUName); p != "" {
		return p, nil
	}
	if p, err := exec.LookPath(whisperCPUName); err == nil {
		return p, nil
	}
	return "", ErrNoWhisper
}

// whisperBackend é um dispositivo candidato e o binário que o usa.
type whisperBackend struct {
	device string
	bin    string
	npuDir string // só NPU: pasta do componente (bin, lib/, models/)
}

func (t *Tools) isBad(device string) bool {
	t.whMu.Lock()
	defer t.whMu.Unlock()
	_, bad := t.whBad[device]
	return bad
}

// npuComponent acha o componente NPU utilizável para o modelo dado: binário, bibliotecas do
// OpenVINO, encoder convertido com o mesmo nome do modelo, /dev/accel acessível e driver
// (libze_intel_npu) instalado. Só verifica arquivos: barato.
func (t *Tools) npuComponent(modelPath string) (dir string, ok bool) {
	dirs := []string{filepath.Join(sysWhisperDir, npuDirName)}
	if t.cfg.DataDir != "" {
		dirs = append(dirs, filepath.Join(t.cfg.DataDir, npuDirName))
	}
	for _, d := range devWhisperDirs() {
		dirs = append(dirs, filepath.Join(d, npuDirName))
	}
	base := strings.TrimSuffix(filepath.Base(modelPath), filepath.Ext(modelPath))
	for _, d := range dirs {
		if !isExec(filepath.Join(d, whisperNPUName)) {
			continue
		}
		if m, _ := filepath.Glob(filepath.Join(d, "lib", "libopenvino.so*")); len(m) == 0 {
			continue
		}
		enc := filepath.Join(d, "models", base+"-encoder-openvino")
		if !isFile(enc+".xml") || !isFile(enc+".bin") {
			continue
		}
		dir = d
		break
	}
	if dir == "" {
		return "", false
	}
	accel, _ := filepath.Glob(npuAccelGlob)
	usable := false
	for _, a := range accel {
		if syscall.Access(a, 0x6 /* R_OK|W_OK */) == nil {
			usable = true
			break
		}
	}
	if !usable {
		return "", false
	}
	for _, g := range npuDriverGlobs {
		if m, _ := filepath.Glob(g); len(m) > 0 {
			return dir, true
		}
	}
	return "", false
}

// whisperBackends lista os dispositivos utilizáveis, do mais rápido ao mais garantido, sem os
// que já falharam nesta execução do app. A CPU fica sempre por último e nunca é descartada.
func (t *Tools) whisperBackends(modelPath string) ([]whisperBackend, error) {
	var bs []whisperBackend
	vulkan := ""
	// Binário explícito (testes/config) ou WhisperCPUOnly desligam a detecção.
	if t.cfg.WhisperBin == "" {
		vulkan = t.findWhisper(whisperGPUName)
		if !t.cfg.WhisperCPUOnly {
			if vulkan != "" && !t.isBad(DeviceGPU) {
				bs = append(bs, whisperBackend{device: DeviceGPU, bin: vulkan})
			}
			if modelPath != "" && !t.isBad(DeviceNPU) {
				if d, ok := t.npuComponent(modelPath); ok {
					bs = append(bs, whisperBackend{device: DeviceNPU, bin: filepath.Join(d, whisperNPUName), npuDir: d})
				}
			}
		}
	}
	cpu, err := t.WhisperBin()
	if err != nil {
		if vulkan == "" {
			return nil, err
		}
		cpu = vulkan // só há o binário Vulkan: com -ng ele roda só na CPU
	}
	return append(bs, whisperBackend{device: DeviceCPU, bin: cpu}), nil
}

// markBad descarta um dispositivo até o app fechar (não re-testa a cada áudio).
func (t *Tools) markBad(device, why string) {
	t.whMu.Lock()
	defer t.whMu.Unlock()
	if t.whBad == nil {
		t.whBad = map[string]string{}
	}
	if _, ok := t.whBad[device]; !ok {
		log.Printf("media: transcrição: %s descartada: %s", device, why)
	}
	t.whBad[device] = why
}

// WhisperDevice diz qual dispositivo fez a última transcrição ("gpu", "npu", "cpu" ou "").
func (t *Tools) WhisperDevice() string {
	t.whMu.Lock()
	defer t.whMu.Unlock()
	return t.whLast
}

// WhisperModel localiza o modelo: Config → /usr/share/whats-go/models →
// /var/lib/whats-go/models → DataDir/models → build/whisper/models (dev).
func (t *Tools) WhisperModel() (string, error) {
	if t.cfg.WhisperModel != "" {
		if isFile(t.cfg.WhisperModel) {
			return t.cfg.WhisperModel, nil
		}
		return "", ErrNoModel
	}
	dirs := slices.Clone(sysModelDirs)
	if t.cfg.DataDir != "" {
		dirs = append(dirs, filepath.Join(t.cfg.DataDir, "models"))
	}
	for _, d := range devWhisperDirs() {
		dirs = append(dirs, filepath.Join(d, "models"))
	}
	for _, d := range dirs {
		for _, n := range modelNames {
			if p := filepath.Join(d, n); isFile(p) {
				return p, nil
			}
		}
	}
	// Qualquer outro ggml-*.bin serve como último recurso.
	for _, d := range dirs {
		if m, _ := filepath.Glob(filepath.Join(d, "ggml-*.bin")); len(m) > 0 && isFile(m[0]) {
			return m[0], nil
		}
	}
	return "", ErrNoModel
}

// CanTranscribe diz se há binário e modelo (para a UI habilitar o botão).
func (t *Tools) CanTranscribe() error {
	if _, err := t.whisperBackends(""); err != nil {
		return err
	}
	_, err := t.WhisperModel()
	return err
}

// Transcribe converte para wav 16 kHz mono e roda o whisper-cli como subprocesso.
// O modelo só fica na memória do subprocesso, durante a transcrição.
//
// Escolha do dispositivo, sem configuração: placa de vídeo (whisper-cli-vulkan) → NPU (componente
// opcional whats-go-npu, só se instalado e com /dev/accel e driver) → CPU. Se o binário de
// um degrau não existir, não abrir, não achar o dispositivo, falhar ou travar, o degrau é
// descartado até o app fechar e o MESMO áudio é refeito no seguinte. Cancelamento não descarta.
// A CPU nunca é descartada.
func (t *Tools) Transcribe(ctx context.Context, path string) (string, error) {
	modelPath, err := t.WhisperModel()
	if err != nil {
		return "", err
	}
	backends, err := t.whisperBackends(modelPath)
	if err != nil {
		return "", err
	}
	wav, err := t.tmpFile("whisper", ".wav")
	if err != nil {
		return "", err
	}
	defer os.Remove(wav)
	if _, err := run(ctx, "ffmpeg", "-nostdin", "-hide_banner", "-loglevel", "error", "-y",
		"-i", path, "-map", "0:a:0", "-vn", "-ac", "1", "-ar", "16000", "-c:a", "pcm_s16le",
		"-f", "wav", wav); err != nil {
		return "", err
	}
	threads := t.cfg.WhisperThreads
	if threads <= 0 {
		threads = min(runtime.NumCPU(), 8)
	}
	// Busca gulosa (-bs 1 -bo 1): mesma qualidade nos testes em pt-BR, ~30% mais rápida e
	// ~130 MB a menos que o beam search padrão.
	args := []string{"-m", modelPath, "-f", wav, "-l", t.cfg.WhisperLang,
		"-t", strconv.Itoa(threads), "-bs", "1", "-bo", "1", "-nt"}

	var lastErr error
	for i, b := range backends {
		last := i == len(backends)-1
		out, used, err := t.runWhisper(ctx, b, args, wav, last)
		if err == nil {
			t.whMu.Lock()
			t.whLast = used
			t.whMu.Unlock()
			return cleanTranscript(string(out)), nil
		}
		if ctx.Err() != nil { // cancelado por quem chamou: não é culpa do dispositivo
			return "", err
		}
		lastErr = err
		if !last {
			t.markBad(b.device, err.Error())
		}
	}
	return "", lastErr
}

// errNoGPU: o binário Vulkan abriu mas não achou placa de vídeo (ele mesmo cairia para a CPU;
// a transcrição sai certa, mas a partir daí usamos o próximo degrau direto).
var errNoGPU = errors.New("nenhuma placa de vídeo Vulkan encontrada")

// errNoNPU: o OpenVINO não carregou o encoder na NPU (o binário seguiu na CPU).
var errNoNPU = errors.New("OpenVINO não carregou o encoder na NPU")

// audioSeconds estima a duração do wav 16 kHz mono 16 bits pelo tamanho.
func audioSeconds(wav string) time.Duration {
	if st, err := os.Stat(wav); err == nil {
		return time.Duration(st.Size()/32000) * time.Second
	}
	return 0
}

// OVCacheDir é onde fica o modelo compilado para a NPU (~600 MB). Fora do LRU de mídia;
// ClearWhisperCache apaga (a próxima transcrição na NPU recompila, ~30 s).
func (t *Tools) OVCacheDir() string { return filepath.Join(t.cfg.CacheDir, "ov-cache") }

// ClearWhisperCache apaga o modelo compilado da NPU.
func (t *Tools) ClearWhisperCache() error { return os.RemoveAll(t.OVCacheDir()) }

// npuModelPath monta em OVCacheDir uma pasta com links para o modelo ggml e o encoder
// OpenVINO lado a lado (o whisper.cpp acha o encoder e grava o cache compilado ao lado do
// modelo; /usr/share não é gravável). Devolve o caminho do modelo e se o cache está vazio.
func (t *Tools) npuModelPath(modelPath, npuDir string) (string, bool, error) {
	base := strings.TrimSuffix(filepath.Base(modelPath), filepath.Ext(modelPath))
	dir := filepath.Join(t.OVCacheDir(), base)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", false, err
	}
	links := map[string]string{
		filepath.Base(modelPath):       modelPath,
		base + "-encoder-openvino.xml": filepath.Join(npuDir, "models", base+"-encoder-openvino.xml"),
		base + "-encoder-openvino.bin": filepath.Join(npuDir, "models", base+"-encoder-openvino.bin"),
	}
	for name, target := range links {
		l := filepath.Join(dir, name)
		if cur, err := os.Readlink(l); err == nil && cur == target {
			continue
		}
		os.Remove(l)
		if err := os.Symlink(target, l); err != nil {
			return "", false, err
		}
	}
	cache := filepath.Join(dir, base+"-encoder-openvino-cache")
	ents, _ := os.ReadDir(cache)
	return filepath.Join(dir, filepath.Base(modelPath)), len(ents) == 0, nil
}

// runWhisper roda um dispositivo e devolve o texto e o dispositivo que de fato trabalhou.
func (t *Tools) runWhisper(ctx context.Context, b whisperBackend, args []string, wav string, last bool) ([]byte, string, error) {
	if b.device == DeviceCPU {
		args = append(args[:len(args):len(args)], "-np")
		if filepath.Base(b.bin) == whisperGPUName {
			args = append(args, "-ng") // só existe o binário Vulkan: força CPU
		}
		out, err := run(ctx, b.bin, args...)
		return out, DeviceCPU, err
	}
	// GPU e NPU: sem -np (o stderr diz o que o whisper de fato usou) e com teto de tempo
	// próprio, porque driver travado não pode segurar a transcrição; quem cair aqui é refeito
	// no degrau seguinte. Generoso: 60 s + 4× a duração do áudio.
	limit := 60*time.Second + 4*audioSeconds(wav)
	marker, abortOn, errNo := "using Vulkan", "no GPU found", errNoGPU
	var cacheDir string
	if b.device == DeviceNPU {
		mp, cold, err := t.npuModelPath(args[1], b.npuDir) // args começa com -m <modelo>
		if err != nil {
			return nil, "", err
		}
		args = append([]string{"-m", mp}, args[2:]...)
		args = append(args, "-oved", "NPU")
		marker, abortOn, errNo = "OpenVINO model loaded", "failed to init OpenVINO encoder", errNoNPU
		cacheDir = strings.TrimSuffix(mp, filepath.Ext(mp)) + "-encoder-openvino-cache"
		if cold {
			// Primeira vez: o OpenVINO compila o encoder para a NPU (~30 s medidos, pode ser
			// bem mais em máquina carregada); não descartar a NPU por isso.
			limit += 15 * time.Minute
		}
	}
	gctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	out, stderr, aborted, err := runWatch(gctx, cancel, abortOn, b.bin, args...)
	if err != nil || aborted {
		if cacheDir != "" && ctx.Err() == nil {
			os.RemoveAll(cacheDir) // cache possivelmente corrompido: recompila na próxima vez
		}
		if ctx.Err() != nil {
			return nil, "", ctx.Err()
		}
		if aborted {
			// O whisper avisou cedo que o dispositivo não serve (seguiria na CPU): interrompe
			// já, em vez de gastar a transcrição inteira, e o degrau seguinte refaz o áudio.
			return nil, "", errNo
		}
		if gctx.Err() != nil {
			return nil, "", fmt.Errorf(i18n.T("%s: sem resposta em %v"), b.bin, limit)
		}
		return nil, "", err
	}
	if !strings.Contains(stderr, marker) {
		// O texto saiu (da CPU, pelo próprio binário): aproveita e descarta o dispositivo.
		if !last {
			t.markBad(b.device, errNo.Error())
		}
		return out, DeviceCPU, nil
	}
	return out, b.device, nil
}

// watchWriter guarda o fim do stderr e chama cancel ao ver pat (o whisper avisa cedo, na
// inicialização, quando o dispositivo pedido não existe).
type watchWriter struct {
	tail    tailBuffer
	pat     string
	win     []byte
	hit     bool
	onMatch func()
}

func (w *watchWriter) Write(p []byte) (int, error) {
	w.tail.Write(p)
	if w.pat != "" && !w.hit {
		w.win = append(w.win, p...)
		if strings.Contains(string(w.win), w.pat) {
			w.hit = true
			w.onMatch()
		}
		if keep := len(w.pat); len(w.win) > keep {
			w.win = append(w.win[:0], w.win[len(w.win)-keep:]...)
		}
	}
	return len(p), nil
}

// runWatch roda o comando como run, mas mata o processo se pat aparecer no stderr
// (aborted=true). Devolve stdout e o fim do stderr.
func runWatch(ctx context.Context, cancel func(), pat, name string, args ...string) (out []byte, stderr string, aborted bool, err error) {
	cmd := command(ctx, name, args...)
	var o strings.Builder
	w := &watchWriter{tail: tailBuffer{max: 64 << 10}, pat: pat, onMatch: cancel}
	cmd.Stdout = &o
	cmd.Stderr = w
	err = cmd.Run()
	if w.hit {
		return nil, w.tail.String(), true, nil
	}
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
			return nil, "", false, fmt.Errorf("%s: %w", name, ErrNoWhisper)
		}
		tail := strings.TrimSpace(w.tail.String())
		if len(tail) > 4096 {
			tail = tail[len(tail)-4096:]
		}
		return nil, w.tail.String(), false, fmt.Errorf("%s: %v: %s", name, err, tail)
	}
	return []byte(o.String()), w.tail.String(), false, nil
}

// Marcadores que o whisper emite em trechos sem fala: [BLANK_AUDIO], [Música], (risos)...
var reMarker = regexp.MustCompile(`^\s*[\[(][^\])]*[\])]\s*$|\[BLANK_AUDIO\]`)

func cleanTranscript(s string) string {
	var parts []string
	for _, ln := range strings.Split(s, "\n") {
		ln = strings.TrimSpace(reMarker.ReplaceAllString(ln, ""))
		if ln != "" {
			parts = append(parts, ln)
		}
	}
	return strings.Join(strings.Fields(strings.Join(parts, " ")), " ")
}
