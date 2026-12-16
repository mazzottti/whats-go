// Package media implementa model.MediaTools: cache de mídia em disco com limpeza LRU,
// conversões (ffmpeg/ffprobe), gravação e reprodução de áudio e transcrição (whisper.cpp).
// Tudo que é pesado roda em subprocesso; nada de biblioteca de mídia ligada ao binário.
package media

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

const (
	defaultMaxBytes       = 300 << 20 // teto do cache de mídia
	defaultAvatarMaxBytes = 30 << 20  // teto próprio das fotos de perfil
	defaultCleanEvery     = 30 * time.Minute
	defaultTmpMaxAge      = 24 * time.Hour
	defaultTimeout        = 10 * time.Minute // teto de qualquer conversão
)

var (
	// ErrNoModel: nenhum modelo ggml do whisper foi encontrado.
	ErrNoModel = errors.New("media: modelo do whisper não encontrado (rode scripts/fetch-whisper-model.sh)")
	// ErrNoWhisper: binário whisper-cli não encontrado.
	ErrNoWhisper = errors.New("media: whisper-cli não encontrado (rode scripts/build-whisper.sh)")
	// ErrNoFFmpeg: ffmpeg/ffprobe ausentes no PATH.
	ErrNoFFmpeg = errors.New("media: ffmpeg/ffprobe não encontrados")
)

type Config struct {
	CacheDir       string        // ex.: ~/.cache/whatsapp-linux (obrigatório)
	DataDir        string        // ex.: ~/.local/share/whatsapp-linux (procura DataDir/models/)
	MaxBytes       int64         // teto do cache de mídia; padrão 300 MB
	AvatarMaxBytes int64         // teto das fotos de perfil; padrão 30 MB
	CleanEvery     time.Duration // intervalo da limpeza; padrão 30 min
	TmpMaxAge      time.Duration // idade máxima dos arquivos convertidos/gravados em tmp/; padrão 24 h
	WhisperBin     string        // caminho explícito do whisper-cli (opcional)
	WhisperModel   string        // caminho explícito do modelo ggml (opcional)
	WhisperLang    string        // "auto" (padrão) ou código, ex. "pt"
	WhisperThreads int           // padrão: min(núcleos, 8)
	WhisperCPUOnly bool          // não tenta a placa de vídeo (whisper-cli-vulkan)
}

// Tools implementa model.MediaTools.
type Tools struct {
	cfg       Config
	mediaDir  string
	avatarDir string
	tmpDir    string

	cleanMu sync.Mutex // uma limpeza por vez

	whMu   sync.Mutex
	whBad  map[string]string // dispositivo -> motivo pelo qual foi descartado (vale até fechar o app)
	whLast string            // dispositivo da última transcrição bem-sucedida
}

var _ model.MediaTools = (*Tools)(nil)

// New prepara os diretórios do cache. Não exige ffmpeg nem whisper (os métodos
// que precisam deles devolvem erro na hora do uso).
func New(cfg Config) (*Tools, error) {
	if cfg.CacheDir == "" {
		return nil, errors.New(i18n.T("media: CacheDir vazio"))
	}
	if cfg.MaxBytes <= 0 {
		cfg.MaxBytes = defaultMaxBytes
	}
	if cfg.AvatarMaxBytes <= 0 {
		cfg.AvatarMaxBytes = defaultAvatarMaxBytes
	}
	if cfg.CleanEvery <= 0 {
		cfg.CleanEvery = defaultCleanEvery
	}
	if cfg.TmpMaxAge <= 0 {
		cfg.TmpMaxAge = defaultTmpMaxAge
	}
	if cfg.WhisperLang == "" {
		cfg.WhisperLang = "auto"
	}
	t := &Tools{
		cfg:       cfg,
		mediaDir:  filepath.Join(cfg.CacheDir, "media"),
		avatarDir: filepath.Join(cfg.CacheDir, "avatars"),
		tmpDir:    filepath.Join(cfg.CacheDir, "tmp"),
	}
	for _, d := range []string{t.mediaDir, t.avatarDir, t.tmpDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, fmt.Errorf("media: %w", err)
		}
	}
	return t, nil
}

// TmpDir é onde ficam conversões e gravações; limpo por idade (TmpMaxAge).
func (t *Tools) TmpDir() string { return t.tmpDir }

// tmpFile cria um nome único em tmp/ com a extensão dada (o arquivo é criado vazio).
func (t *Tools) tmpFile(prefix, ext string) (string, error) {
	f, err := os.CreateTemp(t.tmpDir, prefix+"-*"+ext)
	if err != nil {
		return "", err
	}
	name := f.Name()
	f.Close()
	return name, nil
}

// ---------------------------------------------------------------------------
// Subprocessos

// procAttr: grupo de processos próprio (para matar filhos também) e SIGKILL se o app morrer.
func procAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
}

// killGroup mata o grupo inteiro do processo.
func killGroup(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
}

// command monta um exec.Cmd sem stdin herdado, morto (com o grupo) quando ctx acaba.
func command(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = nil // /dev/null
	cmd.SysProcAttr = procAttr()
	cmd.Cancel = func() error { return killGroup(cmd) }
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

// run executa e devolve stdout; em erro inclui o fim do stderr.
func run(ctx context.Context, name string, args ...string) ([]byte, error) {
	out, _, err := runStderr(ctx, 4096, name, args...)
	return out, err
}

// runStderr é o run que também devolve os últimos errMax bytes do stderr (mesmo sem erro).
func runStderr(ctx context.Context, errMax int, name string, args ...string) ([]byte, string, error) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultTimeout)
		defer cancel()
	}
	cmd := command(ctx, name, args...)
	var out bytes.Buffer
	errBuf := &tailBuffer{max: errMax}
	cmd.Stdout = &out
	cmd.Stderr = errBuf
	if err := cmd.Run(); err != nil {
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
			if strings.Contains(filepath.Base(name), "whisper") {
				return nil, "", fmt.Errorf("%s: %w", name, ErrNoWhisper)
			}
			return nil, "", fmt.Errorf("%s: %w", name, ErrNoFFmpeg)
		}
		if ctx.Err() != nil {
			return nil, errBuf.String(), fmt.Errorf("%s: %w", name, ctx.Err())
		}
		tail := strings.TrimSpace(errBuf.String())
		if len(tail) > 4096 {
			tail = tail[len(tail)-4096:]
		}
		return nil, errBuf.String(), fmt.Errorf("%s: %v: %s", name, err, tail)
	}
	return out.Bytes(), errBuf.String(), nil
}

// tailBuffer guarda só os últimos max bytes (stderr de ffmpeg pode ser grande).
type tailBuffer struct {
	max int
	b   []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.b = append(t.b, p...)
	if len(t.b) > t.max {
		t.b = append(t.b[:0:0], t.b[len(t.b)-t.max:]...)
	}
	return len(p), nil
}

func (t *tailBuffer) String() string { return string(t.b) }
