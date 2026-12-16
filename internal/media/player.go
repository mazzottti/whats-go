package media

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

type PlayerState int

const (
	PlayerStopped PlayerState = iota
	PlayerPlaying
	PlayerPaused
)

// Player toca um arquivo de áudio por subprocesso (ffmpeg → saída Pulse/PipeWire), sem ligar
// GStreamer ao app. Pausa, busca e troca de velocidade reiniciam o subprocesso na posição
// atual (-ss). A posição é estimada pelo relógio (aproximada, erro de ~0,1 s).
// Seguro para uso concorrente; o callback de fim roda em goroutine própria.
type Player struct {
	mu       sync.Mutex
	path     string
	dur      time.Duration
	speed    float64
	base     time.Duration // posição no início do trecho atual
	segStart time.Time
	state    PlayerState
	cancel   context.CancelFunc
	gen      int
	onEnd    func(path string, err error)
}

func NewPlayer() *Player { return &Player{speed: 1} }

// SetOnEnd define o callback chamado quando o áudio termina sozinho (err != nil se o
// ffmpeg falhou). Não é chamado em Stop/Pause/troca de arquivo.
func (p *Player) SetOnEnd(fn func(path string, err error)) {
	p.mu.Lock()
	p.onEnd = fn
	p.mu.Unlock()
}

// Play começa a tocar path a partir de startAt (para o áudio anterior, se houver).
func (p *Player) Play(path string, startAt time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	pr, err := probeRaw(ctx, path)
	if err != nil {
		return err
	}
	dur := time.Duration(parseDur(pr.Format.Duration) * float64(time.Second))
	p.mu.Lock()
	defer p.mu.Unlock()
	p.killLocked()
	p.path, p.dur = path, dur
	return p.spawnLocked(max(0, startAt))
}

// spawnLocked inicia o ffmpeg em pos. Exige p.mu.
func (p *Player) spawnLocked(pos time.Duration) error {
	if p.dur > 0 && pos >= p.dur {
		pos = 0
	}
	args := []string{"-nostdin", "-hide_banner", "-loglevel", "error",
		"-ss", strconv.FormatFloat(pos.Seconds(), 'f', 3, 64), "-i", p.path, "-map", "0:a:0", "-vn"}
	if p.speed != 1 {
		args = append(args, "-af", "atempo="+strconv.FormatFloat(p.speed, 'f', 2, 64))
	}
	args = append(args, "-f", "pulse", "-name", model.AppName, "-buffer_duration", "150", "audio")
	// Teto de tempo: duração restante com folga (nunca fica órfão nem preso).
	limit := 10 * time.Minute
	if p.dur > 0 {
		limit = time.Duration(float64(p.dur-pos)/p.speed) + time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	cmd := command(ctx, "ffmpeg", args...)
	errBuf := &tailBuffer{max: 1024}
	cmd.Stderr = errBuf
	if err := cmd.Start(); err != nil {
		cancel()
		p.state, p.cancel = PlayerStopped, nil
		return err
	}
	p.gen++
	gen := p.gen
	p.cancel = cancel
	p.base, p.segStart, p.state = pos, time.Now(), PlayerPlaying
	go func() {
		werr := cmd.Wait()
		cancel()
		p.mu.Lock()
		if gen != p.gen || p.state != PlayerPlaying { // parado/trocado por nós
			p.mu.Unlock()
			return
		}
		p.state, p.base, p.cancel = PlayerStopped, p.dur, nil
		fn, path := p.onEnd, p.path
		p.mu.Unlock()
		if werr != nil {
			werr = fmt.Errorf("ffmpeg: %v: %s", werr, strings.TrimSpace(errBuf.String()))
		}
		if fn != nil {
			fn(path, werr)
		}
	}()
	return nil
}

func (p *Player) killLocked() {
	if p.cancel != nil {
		p.gen++ // invalida o callback do processo antigo
		p.cancel()
		p.cancel = nil
	}
}

func (p *Player) posLocked() time.Duration {
	pos := p.base
	if p.state == PlayerPlaying {
		pos += time.Duration(float64(time.Since(p.segStart)) * p.speed)
	}
	if p.dur > 0 && pos > p.dur {
		pos = p.dur
	}
	return pos
}

// Position: posição aproximada no arquivo.
func (p *Player) Position() time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.posLocked()
}

// Duration do arquivo atual (do ffprobe).
func (p *Player) Duration() time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.dur
}

func (p *Player) State() PlayerState {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.state
}

func (p *Player) Path() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.path
}

// Pause encerra o subprocesso e guarda a posição.
func (p *Player) Pause() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.state != PlayerPlaying {
		return
	}
	p.base = p.posLocked()
	p.killLocked()
	p.state = PlayerPaused
}

// Resume continua de onde parou.
func (p *Player) Resume() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.state != PlayerPaused {
		return nil
	}
	return p.spawnLocked(p.base)
}

// Seek muda a posição (tocando ou pausado).
func (p *Player) Seek(pos time.Duration) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.path == "" {
		return errors.New(i18n.T("media: nada carregado"))
	}
	pos = max(0, pos)
	if p.state != PlayerPlaying {
		p.base = pos
		if p.state == PlayerStopped {
			p.state = PlayerPaused
		}
		return nil
	}
	p.killLocked()
	return p.spawnLocked(pos)
}

// SetSpeed: 0.5 a 2 (ex.: 1, 1.5, 2). Se estiver tocando, reinicia na posição atual.
func (p *Player) SetSpeed(s float64) error {
	if s < 0.5 || s > 2 {
		return errors.New(i18n.T("media: velocidade fora de 0.5..2"))
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if s == p.speed {
		return nil
	}
	if p.state != PlayerPlaying {
		p.speed = s
		return nil
	}
	pos := p.posLocked()
	p.killLocked()
	p.speed = s
	return p.spawnLocked(pos)
}

func (p *Player) Speed() float64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.speed
}

// Stop para e volta ao início.
func (p *Player) Stop() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.killLocked()
	p.state, p.base = PlayerStopped, 0
}
