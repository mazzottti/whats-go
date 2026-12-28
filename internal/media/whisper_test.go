package media

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeWhisper grava um script que imita o whisper-cli: registra a chamada em log e
// executa body (sh).
func fakeWhisper(t *testing.T, dir, name, body string) {
	t.Helper()
	script := "#!/bin/sh\necho \"" + name + " $*\" >> " + filepath.Join(dir, "calls.log") + "\n" + body + "\n"
	if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

func cascadeTools(t *testing.T) (*Tools, string) {
	t.Helper()
	needFF(t)
	// Não pega o whisper do pacote instalado nem o de build/whisper; NPU e driver falsos.
	oldSys, oldDev, oldAccel, oldDrv := sysWhisperDir, devWhisperDirs, npuAccelGlob, npuDriverGlobs
	t.Cleanup(func() {
		sysWhisperDir, devWhisperDirs, npuAccelGlob, npuDriverGlobs = oldSys, oldDev, oldAccel, oldDrv
	})
	sysWhisperDir = t.TempDir()
	devWhisperDirs = func() []string { return nil }
	hw := t.TempDir()
	for _, f := range []string{"accel0", "libze_intel_npu.so.1"} {
		if err := os.WriteFile(filepath.Join(hw, f), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	npuAccelGlob = filepath.Join(hw, "accel*")
	npuDriverGlobs = []string{filepath.Join(hw, "libze_intel_npu.so*")}
	data := t.TempDir()
	model := filepath.Join(data, "ggml-fake.bin")
	if err := os.WriteFile(model, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	tl, err := New(Config{CacheDir: t.TempDir(), DataDir: data, WhisperModel: model, WhisperLang: "pt"})
	if err != nil {
		t.Fatal(err)
	}
	fakeWhisper(t, data, whisperCPUName, `echo " texto da cpu"`)
	return tl, data
}

// fakeNPU instala o componente NPU falso em dir/npu (binário, lib/, encoder do ggml-fake).
func fakeNPU(t *testing.T, dir, body string) {
	t.Helper()
	npu := filepath.Join(dir, npuDirName)
	for _, f := range []string{"lib/libopenvino.so.2631", "models/ggml-fake-encoder-openvino.xml", "models/ggml-fake-encoder-openvino.bin"} {
		p := filepath.Join(npu, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// O binário registra no log da pasta principal.
	script := "#!/bin/sh\necho \"" + whisperNPUName + " $*\" >> " + filepath.Join(dir, "calls.log") + "\n" + body + "\n"
	if err := os.WriteFile(filepath.Join(npu, whisperNPUName), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

const (
	gpuOK   = `echo "whisper_backend_init_gpu: using Vulkan0 backend" >&2; echo " texto da gpu"`
	gpuFail = `echo "ggml_vulkan: erro de dispositivo" >&2; exit 134`
	npuOK   = `echo "whisper_ctx_init_openvino_encoder_with_state: OpenVINO model loaded" >&2; echo " texto da npu"`
	npuFail = `echo "in openvino encoder compile routine: exception" >&2; exit 1`
)

func calls(t *testing.T, dir string) []string {
	b, _ := os.ReadFile(filepath.Join(dir, "calls.log"))
	return strings.Fields(strings.Join(strings.Split(strings.TrimSpace(string(b)), "\n"), " "))
}

func countPrefix(ss []string, p string) (n int) {
	for _, s := range ss {
		if s == p {
			n++
		}
	}
	return
}

func transcribeOnce(t *testing.T, tl *Tools) string {
	t.Helper()
	src := gen(t, "tom.ogg", "-f", "lavfi", "-i", "sine=f=300:d=1", "-c:a", "libopus")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	txt, err := tl.Transcribe(ctx, src)
	if err != nil {
		t.Fatal(err)
	}
	return txt
}

// GPU funcionando: usa a GPU e não toca na CPU; -np não é passado (precisa do stderr).
func TestCascadeGPU(t *testing.T) {
	tl, dir := cascadeTools(t)
	fakeWhisper(t, dir, whisperGPUName, gpuOK)
	fakeNPU(t, dir, npuOK) // existe, mas a GPU vem antes
	for i := 0; i < 2; i++ {
		if txt := transcribeOnce(t, tl); txt != "texto da gpu" || tl.WhisperDevice() != DeviceGPU {
			t.Fatalf("%q via %q", txt, tl.WhisperDevice())
		}
	}
	c := calls(t, dir)
	if countPrefix(c, whisperGPUName) != 2 || countPrefix(c, whisperCPUName) != 0 || countPrefix(c, "-np") != 0 {
		t.Fatalf("chamadas: %v", c)
	}
}

// GPU falhando: refaz na CPU e não tenta a GPU de novo no áudio seguinte.
func TestCascadeGPUFails(t *testing.T) {
	tl, dir := cascadeTools(t)
	fakeWhisper(t, dir, whisperGPUName, gpuFail)
	for i := 0; i < 2; i++ {
		if txt := transcribeOnce(t, tl); txt != "texto da cpu" || tl.WhisperDevice() != DeviceCPU {
			t.Fatalf("%q via %q", txt, tl.WhisperDevice())
		}
	}
	c := calls(t, dir)
	if countPrefix(c, whisperGPUName) != 1 || countPrefix(c, whisperCPUName) != 2 || countPrefix(c, "-np") != 2 {
		t.Fatalf("chamadas: %v", c)
	}
}

// Binário Vulkan sem placa: o aviso no stderr interrompe já e o áudio vai para a CPU; o
// áudio seguinte nem tenta a GPU.
func TestCascadeNoGPUDevice(t *testing.T) {
	tl, dir := cascadeTools(t)
	fakeWhisper(t, dir, whisperGPUName, `echo "whisper_backend_init_gpu: no GPU found" >&2; sleep 30; echo " texto sem gpu"`)
	start := time.Now()
	for i := 0; i < 2; i++ {
		if txt := transcribeOnce(t, tl); txt != "texto da cpu" || tl.WhisperDevice() != DeviceCPU {
			t.Fatalf("%q via %q", txt, tl.WhisperDevice())
		}
	}
	if time.Since(start) > 10*time.Second {
		t.Fatal("não interrompeu o binário Vulkan sem placa")
	}
	if c := calls(t, dir); countPrefix(c, whisperGPUName) != 1 || countPrefix(c, whisperCPUName) != 2 {
		t.Fatalf("chamadas: %v", c)
	}
}

// WhisperCPUOnly ignora o binário Vulkan.
func TestCascadeCPUOnly(t *testing.T) {
	tl, dir := cascadeTools(t)
	tl.cfg.WhisperCPUOnly = true
	fakeWhisper(t, dir, whisperGPUName, `echo " texto da gpu"`)
	if txt := transcribeOnce(t, tl); txt != "texto da cpu" {
		t.Fatalf("%q", txt)
	}
}

// GPU falha → NPU funciona; a NPU recebe -oved NPU e um modelo dentro do ov-cache, e o áudio
// seguinte já vai direto para a NPU.
func TestCascadeGPUFailsNPU(t *testing.T) {
	tl, dir := cascadeTools(t)
	fakeWhisper(t, dir, whisperGPUName, gpuFail)
	fakeNPU(t, dir, npuOK)
	for i := 0; i < 2; i++ {
		if txt := transcribeOnce(t, tl); txt != "texto da npu" || tl.WhisperDevice() != DeviceNPU {
			t.Fatalf("%q via %q", txt, tl.WhisperDevice())
		}
	}
	c := calls(t, dir)
	if countPrefix(c, whisperGPUName) != 1 || countPrefix(c, whisperNPUName) != 2 ||
		countPrefix(c, whisperCPUName) != 0 || countPrefix(c, "NPU") != 2 {
		t.Fatalf("chamadas: %v", c)
	}
	m := filepath.Join(tl.OVCacheDir(), "ggml-fake", "ggml-fake.bin")
	if !strings.Contains(strings.Join(c, " "), m) {
		t.Fatalf("modelo fora do ov-cache: %v", c)
	}
	for _, f := range []string{"ggml-fake.bin", "ggml-fake-encoder-openvino.xml", "ggml-fake-encoder-openvino.bin"} {
		if _, err := os.Stat(filepath.Join(tl.OVCacheDir(), "ggml-fake", f)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tl.ClearWhisperCache(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(tl.OVCacheDir()); !os.IsNotExist(err) {
		t.Fatal("ClearWhisperCache não apagou")
	}
}

// GPU falha → NPU falha → CPU, tudo no mesmo áudio; depois só CPU.
func TestCascadeGPUNPUFail(t *testing.T) {
	tl, dir := cascadeTools(t)
	fakeWhisper(t, dir, whisperGPUName, gpuFail)
	fakeNPU(t, dir, npuFail)
	for i := 0; i < 2; i++ {
		if txt := transcribeOnce(t, tl); txt != "texto da cpu" || tl.WhisperDevice() != DeviceCPU {
			t.Fatalf("%q via %q", txt, tl.WhisperDevice())
		}
	}
	c := calls(t, dir)
	if countPrefix(c, whisperGPUName) != 1 || countPrefix(c, whisperNPUName) != 1 || countPrefix(c, whisperCPUName) != 2 {
		t.Fatalf("chamadas: %v", c)
	}
}

// OpenVINO sem NPU de fato: o aviso interrompe já; o áudio vai para a CPU e a NPU é descartada.
func TestCascadeNPUNotLoaded(t *testing.T) {
	tl, dir := cascadeTools(t)
	fakeNPU(t, dir, `echo "whisper_ctx_init_openvino_encoder_with_state: failed to init OpenVINO encoder from 'x'" >&2; sleep 30; echo " texto sem npu"`)
	for i := 0; i < 2; i++ {
		if txt := transcribeOnce(t, tl); txt != "texto da cpu" || tl.WhisperDevice() != DeviceCPU {
			t.Fatalf("%q via %q", txt, tl.WhisperDevice())
		}
	}
	if c := calls(t, dir); countPrefix(c, whisperNPUName) != 1 || countPrefix(c, whisperCPUName) != 2 {
		t.Fatalf("chamadas: %v", c)
	}
}

// Sem componente NPU (ou sem /dev/accel, ou sem driver): GPU ausente → direto para a CPU.
func TestCascadeNoNPUComponent(t *testing.T) {
	for _, tc := range []string{"sem componente", "sem accel", "sem driver"} {
		t.Run(tc, func(t *testing.T) {
			tl, dir := cascadeTools(t)
			switch tc {
			case "sem accel":
				fakeNPU(t, dir, npuOK)
				npuAccelGlob = filepath.Join(t.TempDir(), "accel*")
			case "sem driver":
				fakeNPU(t, dir, npuOK)
				npuDriverGlobs = []string{filepath.Join(t.TempDir(), "x*")}
			}
			if txt := transcribeOnce(t, tl); txt != "texto da cpu" || tl.WhisperDevice() != DeviceCPU {
				t.Fatalf("%q via %q", txt, tl.WhisperDevice())
			}
			if c := calls(t, dir); countPrefix(c, whisperNPUName) != 0 {
				t.Fatalf("chamadas: %v", c)
			}
		})
	}
}

// TestModeloDoSistema: o do pacote completo vem antes do baixado pelo app, e os dois antes do posto à
// mão na pasta de dados.
func TestModeloDoSistema(t *testing.T) {
	antes, dev := sysModelDirs, devWhisperDirs
	defer func() { sysModelDirs, devWhisperDirs = antes, dev }()
	devWhisperDirs = func() []string { return nil }
	data := t.TempDir()
	sysModelDirs = []string{t.TempDir(), t.TempDir()}
	tl := &Tools{cfg: Config{DataDir: data}}
	if m, err := tl.WhisperModel(); err != ErrNoModel {
		t.Errorf("sem modelo: %q %v", m, err)
	}
	for _, d := range []string{filepath.Join(data, "models"), sysModelDirs[1], sysModelDirs[0]} {
		quer := filepath.Join(d, modelNames[0])
		os.MkdirAll(d, 0o755)
		os.WriteFile(quer, []byte("x"), 0o644)
		if m, err := tl.WhisperModel(); m != quer || err != nil {
			t.Errorf("%q %v, esperado %q", m, err, quer)
		}
	}
}
