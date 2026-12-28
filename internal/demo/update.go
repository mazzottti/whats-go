package demo

import (
	"context"
	"sync"
	"time"

	"whats-go/internal/model"
)

// Updater é o atualizador falso da demonstração: sem rede nem instalador. Sem ajustes, não há
// versão nova, o sistema permite instalar e o modelo de transcrição está instalado.
type Updater struct {
	mu      sync.Mutex
	next    *model.Update
	cannot  bool
	noModel bool
	hold    bool
	fail    map[string]error
	calls   map[string]int
}

// Updater devolve o atualizador falso (sempre o mesmo).
func (b *Backend) Updater() model.Updater {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.upd == nil {
		b.upd = &Updater{fail: map[string]error{}, calls: map[string]int{}}
	}
	return b.upd
}

// SetNext define a versão publicada (nil = a instalada já é a última).
func (u *Updater) SetNext(v *model.Update) { u.set(func() { u.next = v }) }

// SetCanInstall define se o sistema permite instalar pelo app.
func (u *Updater) SetCanInstall(on bool) { u.set(func() { u.cannot = !on }) }

// SetModel define se o modelo de transcrição está instalado.
func (u *Updater) SetModel(on bool) { u.set(func() { u.noModel = !on }) }

// Hold faz o download parar em 45% até ser solto.
func (u *Updater) Hold(on bool) { u.set(func() { u.hold = on }) }

// FailNext faz a próxima chamada de op ("check", "install" ou "model") devolver err.
func (u *Updater) FailNext(op string, err error) { u.set(func() { u.fail[op] = err }) }

// Calls devolve quantas vezes op foi chamada.
func (u *Updater) Calls(op string) (n int) {
	u.set(func() { n = u.calls[op] })
	return n
}

func (u *Updater) set(fn func()) {
	u.mu.Lock()
	defer u.mu.Unlock()
	fn()
}

func (u *Updater) enter(op string) (err error) {
	u.set(func() {
		u.calls[op]++
		err = u.fail[op]
		delete(u.fail, op)
	})
	return err
}

func (u *Updater) Check(ctx context.Context) (v *model.Update, err error) {
	if err := u.enter("check"); err != nil {
		return nil, err
	}
	if err := pause(ctx, 200*time.Millisecond); err != nil {
		return nil, err
	}
	u.set(func() { v = u.next })
	return v, nil
}

func (u *Updater) CanInstall() (ok bool) {
	u.set(func() { ok = !u.cannot })
	return ok
}

func (u *Updater) ModelInstalled() (ok bool) {
	u.set(func() { ok = !u.noModel })
	return ok
}

func (u *Updater) Install(ctx context.Context, v *model.Update, progress func(done, total int64)) error {
	return u.install(ctx, "install", v.Size, progress)
}

func (u *Updater) InstallModel(ctx context.Context, progress func(done, total int64)) error {
	err := u.install(ctx, "model", 539_000_000, progress)
	if err == nil {
		u.SetModel(true)
	}
	return err
}

// install simula o download em 20 passos e, no fim, a espera pela senha: é aí que o erro
// pedido em FailNext aparece.
func (u *Updater) install(ctx context.Context, op string, total int64, progress func(done, total int64)) error {
	fail := u.enter(op)
	for i := int64(0); i <= 20; i++ {
		if progress != nil {
			progress(total*i/20, total)
		}
		for held := true; held; {
			if err := pause(ctx, 40*time.Millisecond); err != nil {
				return err
			}
			u.set(func() { held = u.hold && i == 9 })
		}
	}
	if err := pause(ctx, 500*time.Millisecond); err != nil {
		return err
	}
	return fail
}

func pause(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}
