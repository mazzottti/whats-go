package ui

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"sync"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"whats-go/internal/i18n"
)

// friendlyErr descreve erros comuns (rede, tempo, arquivo) de forma legível.
// O texto original só aparece quando não há tradução melhor.
func friendlyErr(err error) string {
	if err == nil {
		return ""
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return i18n.T("o tempo de espera esgotou")
	case errors.Is(err, context.Canceled):
		return i18n.T("a operação foi cancelada")
	case errors.Is(err, fs.ErrNotExist):
		return i18n.T("o arquivo não existe mais")
	case errors.Is(err, fs.ErrPermission):
		return i18n.T("sem permissão para acessar o arquivo")
	}
	s := err.Error()
	l := strings.ToLower(s)
	switch {
	case strings.Contains(l, "not connected") || strings.Contains(l, "websocket") || strings.Contains(l, "não conectado") || // i18n: não traduz
		strings.Contains(l, "sem conexão") || strings.Contains(l, "no connection"): // i18n: não traduz
		return i18n.T("sem conexão com o WhatsApp no momento")
	case strings.Contains(l, "timed out") || strings.Contains(l, "timeout"):
		return i18n.T("o tempo de espera esgotou")
	case strings.Contains(l, "no such host") || strings.Contains(l, "network is unreachable") ||
		strings.Contains(l, "connection refused") || strings.Contains(l, "connection reset"):
		return i18n.T("falha de rede")
	case strings.Contains(l, "404") || strings.Contains(l, "410") || strings.Contains(l, "media not found") ||
		strings.Contains(l, "gone"):
		return i18n.T("a mídia não está mais disponível no servidor")
	case strings.Contains(l, "not logged in") || strings.Contains(l, "logged out"):
		return i18n.T("este aparelho foi desconectado")
	}
	return i18n.T(s)
}

// showError mostra "Não foi possível <ação>: <motivo>" no aviso flutuante.
func (a *App) showError(action string, err error) {
	if err == nil {
		return
	}
	msg := fmt.Sprintf(i18n.T("Não foi possível %s: %s"), i18n.T(action), friendlyErr(err))
	a.lastError = msg
	a.toast.show(msg)
}

// run executa fn fora da thread principal; um erro vira aviso em pt-BR.
func (a *App) run(action string, fn func() error) {
	a.bg.Add(1)
	go func() {
		defer a.bg.Done()
		if err := fn(); err != nil {
			coreglib.IdleAdd(func() { a.showError(action, err) })
		}
	}()
}

// runQuiet executa uma ação automática (não pedida pelo usuário: marcar como lida ao
// abrir/ganhar foco, digitando, presença, fotos) fora da thread principal. Erros não
// viram aviso: sem conexão, isso falharia o tempo todo e cobriria o compositor.
func (a *App) runQuiet(fn func() error) {
	a.bg.Add(1)
	go func() {
		defer a.bg.Done()
		if err := fn(); err != nil {
			coreglib.IdleAdd(func() { a.quietErrors++ })
		}
	}()
}

// isActive diz se a janela está em foco (substituível no autoteste).
func (a *App) isActive() bool {
	if a.activeOverride != nil {
		return *a.activeOverride
	}
	return a.win != nil && a.win.IsActive()
}

// tempDir é o diretório temporário próprio do app (imagens coladas etc.), apagado ao sair.
func (a *App) tempDir() string {
	a.tmpOnce.Do(func() {
		if d, err := os.MkdirTemp("", "whatsmazz-tmp-*"); err == nil {
			a.tmp = d
		}
	})
	return a.tmp
}

// isTempFile diz se path está no diretório temporário do app.
func (a *App) isTempFile(path string) bool {
	return a.tmp != "" && strings.HasPrefix(path, a.tmp+string(os.PathSeparator))
}

func (a *App) removeTempDir() {
	for p := range a.tempFiles {
		_ = os.Remove(p)
	}
	clear(a.tempFiles)
	if a.tmp != "" {
		_ = os.RemoveAll(a.tmp)
	}
}

var _ sync.Once

// setAccessibleLabel dá nome acessível a um widget (botões só de ícone).
func setAccessibleLabel(w gtk.Widgetter, text string) {
	acc := gtk.BaseWidget(w)
	acc.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel}, []coreglib.Value{*coreglib.NewValue(text)})
}
