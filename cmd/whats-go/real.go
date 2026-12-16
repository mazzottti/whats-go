package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"whats-go/internal/i18n"
	"whats-go/internal/media"
	"whats-go/internal/model"
	"whats-go/internal/store"
	"whats-go/internal/wa"
)

// realBackend junta store, mídia e conexão real, e adapta o áudio para a interface.
type realBackend struct {
	st     *store.Store
	tools  *media.Tools
	wa     *wa.Client
	cancel context.CancelFunc

	mu     sync.Mutex
	player *media.Player
}

func xdgDir(env, fallback string) string {
	if d := os.Getenv(env); d != "" {
		return filepath.Join(d, model.DataDir)
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, fallback, model.DataDir)
}

// newRealBackend abre o banco em $XDG_DATA_HOME/whatsapp-linux, o cache de mídia em
// $XDG_CACHE_HOME/whatsapp-linux e cria a conexão com o WhatsApp.
func newRealBackend() (*realBackend, error) {
	dataDir := xdgDir("XDG_DATA_HOME", ".local/share")
	cacheDir := xdgDir("XDG_CACHE_HOME", ".cache")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, err
	}
	st, err := store.Open(filepath.Join(dataDir, "app.db"))
	if err != nil {
		return nil, fmt.Errorf(i18n.T("abrir o banco: %w"), err)
	}
	// configurações gravadas pela tela de Configurações (valem a partir da próxima abertura)
	mcfg := media.Config{CacheDir: cacheDir, DataDir: dataDir}
	if v, _ := st.Setting(model.SetCacheMaxMB); v != "" {
		if mb, err := strconv.ParseInt(v, 10, 64); err == nil && mb >= 50 {
			mcfg.MaxBytes = mb << 20
		}
	}
	if v, _ := st.Setting(model.SetWhisperLang); v != "" {
		mcfg.WhisperLang = v
	}
	tools, err := media.New(mcfg)
	if err != nil {
		st.Close()
		return nil, fmt.Errorf(i18n.T("preparar o cache de mídia: %w"), err)
	}
	cli, err := wa.New(wa.Config{DataDir: dataDir, Store: st, Media: tools})
	if err != nil {
		st.Close()
		return nil, fmt.Errorf(i18n.T("abrir a sessão: %w"), err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	// limpeza periódica do cache; mensagens cujo arquivo saiu voltam a "não baixada"
	tools.StartCleaner(ctx, func(paths []string) { _ = st.ClearMediaPaths(paths) })
	return &realBackend{st: st, tools: tools, wa: cli, cancel: cancel, player: media.NewPlayer()}, nil
}

func (r *realBackend) close() {
	r.cancel()
	r.player.Stop()
	done := make(chan struct{})
	go func() { _ = r.wa.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second): // não segura o encerramento se a rede travar
	}
	_ = r.st.Close()
}

// Play implementa ui.Media.
func (r *realBackend) Play(path string, offset, speed float64, done func()) (func(), error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.player.Stop()
	if speed > 0 {
		_ = r.player.SetSpeed(speed)
	}
	r.player.SetOnEnd(func(string, error) {
		if done != nil {
			done()
		}
	})
	r.tools.Touch(path)
	if err := r.player.Play(path, time.Duration(offset*float64(time.Second))); err != nil {
		return nil, err
	}
	return func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.player.Path() == path {
			r.player.Stop()
		}
	}, nil
}

// StartRecording implementa ui.Media.
func (r *realBackend) StartRecording() (func(cancel bool) (string, error), error) {
	rec := r.tools.NewRecorder()
	if err := rec.Start(); err != nil {
		return nil, err
	}
	return func(cancel bool) (string, error) {
		if cancel {
			rec.Cancel()
			return "", nil
		}
		return rec.Stop()
	}, nil
}
