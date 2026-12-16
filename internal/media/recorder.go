package media

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

// Gravação máxima (proteção contra processo esquecido).
const maxRecord = 15 * time.Minute

// Recorder grava do microfone padrão (PulseAudio/PipeWire) direto em ogg/opus mono 16 kHz,
// usando ffmpeg em subprocesso. Uso: Start → Stop (ou Cancel). Um Recorder por gravação.
type Recorder struct {
	t      *Tools
	Device string // fonte do Pulse; "" = default

	mu      sync.Mutex
	cmd     *recProc
	path    string
	started time.Time
	level   float64 // 0..1, atualizado ~10x por segundo
	stopped bool
}

// recProc é o ffmpeg de uma gravação.
type recProc struct {
	cancel context.CancelFunc
	pid    int
	stdin  io.WriteCloser
	done   chan struct{}
	err    error
	stderr *tailBuffer
}

func (t *Tools) NewRecorder() *Recorder { return &Recorder{t: t} }

// Start abre o microfone e começa a gravar em tmp/.
func (r *Recorder) Start() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cmd != nil {
		return errors.New(i18n.T("media: gravação já iniciada"))
	}
	path, err := r.t.tmpFile("rec", ".ogg")
	if err != nil {
		return err
	}
	dev := r.Device
	if dev == "" {
		dev = "default"
	}
	ctx, cancel := context.WithTimeout(context.Background(), maxRecord+30*time.Second)
	// Nível: astats a cada 100 ms impresso no stdout (lavfi.astats.Overall.RMS_level=-23.4).
	fc := "[0:a]aformat=channel_layouts=mono,aresample=16000,asplit=2[o][m];" +
		"[m]asetnsamples=n=1600,astats=metadata=1:reset=1," +
		`ametadata=mode=print:key=lavfi.astats.Overall.RMS_level:file=pipe\\:1[mm];[mm]anullsink`
	cmd := command(ctx, "ffmpeg", "-hide_banner", "-loglevel", "error",
		"-f", "pulse", "-name", model.AppName, "-fragment_size", "3200", "-i", dev,
		"-t", strconv.Itoa(int(maxRecord.Seconds())),
		"-filter_complex", fc, "-map", "[o]",
		"-c:a", "libopus", "-b:a", "24k", "-application", "voip",
		"-map_metadata", "-1", "-f", "ogg", "-y", path)
	stdin, err := cmd.StdinPipe() // pipe próprio (para mandar "q"), não herda o stdin do app
	if err != nil {
		cancel()
		os.Remove(path)
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		os.Remove(path)
		return err
	}
	e := &recProc{cancel: cancel, stdin: stdin, done: make(chan struct{}), stderr: &tailBuffer{max: 2048}}
	cmd.Stderr = e.stderr
	if err := cmd.Start(); err != nil {
		cancel()
		os.Remove(path)
		return err
	}
	e.pid = cmd.Process.Pid
	r.cmd, r.path, r.started = e, path, time.Now()
	go r.readLevel(stdout)
	go func() {
		e.err = cmd.Wait()
		cancel()
		close(e.done)
	}()
	return nil
}

func (r *Recorder) readLevel(rd io.Reader) {
	sc := bufio.NewScanner(rd)
	for sc.Scan() {
		ln := sc.Text()
		i := strings.IndexByte(ln, '=')
		if i < 0 || !strings.HasPrefix(ln, "lavfi.astats") {
			continue
		}
		db, err := strconv.ParseFloat(ln[i+1:], 64)
		lv := 0.0
		if err == nil && !math.IsInf(db, -1) {
			lv = math.Max(0, math.Min(1, (db+60)/60)) // -60 dBFS → 0, 0 dBFS → 1
		}
		r.mu.Lock()
		r.level = lv
		r.mu.Unlock()
	}
}

// Level: nível atual do microfone 0..1 (para animação).
func (r *Recorder) Level() float64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.level
}

// Elapsed: tempo desde o Start.
func (r *Recorder) Elapsed() time.Duration {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cmd == nil {
		return 0
	}
	return time.Since(r.started)
}

// finish encerra o ffmpeg: "q" no stdin (fecha o ogg corretamente), depois SIGINT, depois SIGKILL.
func (r *Recorder) finish(graceful bool) (*recProc, string, error) {
	r.mu.Lock()
	e, path := r.cmd, r.path
	already := r.stopped
	r.stopped = true
	r.mu.Unlock()
	if e == nil {
		return nil, "", errors.New(i18n.T("media: gravação não iniciada"))
	}
	if already {
		<-e.done
		return e, path, errors.New(i18n.T("media: gravação já encerrada"))
	}
	if graceful {
		_, _ = io.WriteString(e.stdin, "q")
		select {
		case <-e.done:
		case <-time.After(3 * time.Second):
			_ = syscall.Kill(e.pid, syscall.SIGINT)
			select {
			case <-e.done:
			case <-time.After(2 * time.Second):
			}
		}
	}
	e.cancel() // mata o grupo se ainda estiver vivo
	<-e.done
	e.stdin.Close()
	return e, path, nil
}

// Stop encerra e devolve o arquivo ogg/opus gravado.
func (r *Recorder) Stop() (string, error) {
	e, path, err := r.finish(true)
	if err != nil {
		return "", err
	}
	st, serr := os.Stat(path)
	if serr != nil || st.Size() == 0 {
		os.Remove(path)
		msg := strings.TrimSpace(e.stderr.String())
		if msg == "" && e.err != nil {
			msg = e.err.Error()
		}
		return "", fmt.Errorf(i18n.T("media: gravação falhou: %s"), msg)
	}
	return path, nil
}

// Cancel encerra e apaga o arquivo.
func (r *Recorder) Cancel() {
	_, path, err := r.finish(false)
	if err == nil && path != "" {
		os.Remove(path)
	}
}
