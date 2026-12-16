package demo

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Media simula reprodução e gravação de áudio sem som (implementa ui.Media).
type Media struct {
	Dir string
}

// NewMedia cria o simulador gravando arquivos em dir.
func NewMedia(dir string) *Media { return &Media{Dir: dir} }

// Play "toca" o arquivo: só agenda done para quando o áudio terminaria.
func (m *Media) Play(path string, offset, speed float64, done func()) (func(), error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	dur := float64(fi.Size()-44) / 32000 // WAV 16 kHz mono 16 bits
	if dur < 1 {
		dur = 1
	}
	if speed <= 0 {
		speed = 1
	}
	rest := (dur - offset) / speed
	if rest < 0 {
		rest = 0
	}
	var once sync.Once
	t := time.AfterFunc(time.Duration(rest*float64(time.Second)), func() { once.Do(done) })
	return func() {
		if t.Stop() {
			once.Do(func() {})
		}
	}, nil
}

// StartRecording simula a gravação. A função devolvida encerra: cancel=true descarta;
// senão grava um WAV com a duração decorrida e devolve o caminho.
func (m *Media) StartRecording() (func(cancel bool) (string, error), error) {
	if m.Dir == "" {
		return nil, errors.New("sem diretório de gravação")
	}
	start := time.Now()
	return func(cancel bool) (string, error) {
		if cancel {
			return "", nil
		}
		secs := int(time.Since(start).Seconds() + 0.5)
		if secs < 1 {
			secs = 1
		}
		_ = os.MkdirAll(m.Dir, 0o755)
		p := filepath.Join(m.Dir, fmt.Sprintf("gravacao-%d.wav", time.Now().UnixNano()))
		return p, os.WriteFile(p, wavTone(min(secs, 60), time.Now().UnixNano()), 0o644)
	}, nil
}
