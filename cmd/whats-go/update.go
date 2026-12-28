package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
	"whats-go/internal/update"
)

func newUpdater() *update.Updater { return update.New(version, xdgDir("XDG_CACHE_HOME", ".cache")) }

// runUpdate atende --check-update e --self-update, sem abrir janela nem o banco. Devolve o
// código de saída: 0 certo (com ou sem versão nova), 1 erro, 3 senha negada.
func runUpdate(u model.Updater, install bool) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	fail := func(err error) int {
		fmt.Fprintln(os.Stderr, i18n.T("erro:"), i18n.T(err.Error()))
		if errors.Is(err, model.ErrUpdateCanceled) {
			return 3
		}
		return 1
	}
	up, err := u.Check(ctx)
	if err != nil {
		return fail(err)
	}
	if up == nil {
		fmt.Printf(i18n.T("O Whats-Go %s já é a última versão.")+"\n", version)
		return 0
	}
	fmt.Printf(i18n.T("Versão nova: %s (instalada: %s)")+"\n%s\n", up.Version, version, up.Page)
	if up.Size > 0 {
		fmt.Printf(i18n.T("Tamanho do download: %d MB")+"\n", (up.Size+999_999)/1_000_000)
	}
	if !install {
		if !u.CanInstall() {
			fmt.Println(i18n.T("Este sistema não permite instalar pelo app; baixe pela página acima."))
		}
		return 0
	}
	last := int64(-1)
	err = u.Install(ctx, up, func(done, total int64) {
		if total <= 0 {
			return
		}
		if p := done * 100 / total; p/10 != last/10 || last < 0 {
			last = p
			fmt.Printf("%d%%\n", p)
		}
	})
	if err != nil {
		return fail(err)
	}
	fmt.Printf(i18n.T("Versão %s instalada.")+"\n", up.Version)
	return 0
}
