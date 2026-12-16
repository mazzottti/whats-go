package demo

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"whats-go/internal/model"
	"whats-go/internal/store"
)

func TestDemoStickers(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	start := time.Now()
	b := NewWithOptions(st, Options{Quiet: true, MediaDir: filepath.Join(dir, "media")})
	defer b.Stop()
	t.Logf("demo populado em %v", time.Since(start))
	_ = st.SetSetting(setDemoStickers, "")
	start = time.Now()
	b.seedStickers()
	t.Logf("figurinhas do demo semeadas em %v", time.Since(start))
	var mu sync.Mutex
	var evs []model.EvStickerFiles
	b.Subscribe(func(e model.Event) {
		if f, ok := e.(model.EvStickerFiles); ok {
			mu.Lock()
			evs = append(evs, f)
			mu.Unlock()
		}
	})

	favs, err := b.FavoriteStickers(0)
	if err != nil || len(favs) != demoFavs {
		t.Fatalf("favoritas: %d %v", len(favs), err)
	}
	seen := map[string]bool{}
	for _, f := range favs {
		if seen[f.Key] || len(f.Thumb) == 0 {
			t.Fatalf("favorita repetida ou sem miniatura: %s", f.Key)
		}
		seen[f.Key] = true
	}
	for name, fn := range map[string]func(int) ([]model.Sticker, error){
		"recentes": b.RecentStickers, "recebidas": b.ReceivedStickers, "mais usadas": b.FrequentStickers,
	} {
		l, err := fn(0)
		if err != nil || len(l) == 0 {
			t.Fatalf("%s: %d %v", name, len(l), err)
		}
		keys := map[string]bool{}
		for i, s := range l {
			if keys[s.Key] {
				t.Fatalf("%s: repetida %s", name, s.Key)
			}
			keys[s.Key] = true
			if name == "mais usadas" && i > 0 && s.Uses > l[i-1].Uses {
				t.Fatalf("mais usadas fora de ordem: %v", l)
			}
			if name != "mais usadas" && i > 0 && s.TS > l[i-1].TS {
				t.Fatalf("%s fora de ordem", name)
			}
		}
	}

	ctx := context.Background()
	byKey := func(k string) model.Sticker {
		for _, f := range favs {
			if f.Key == k {
				return f
			}
		}
		t.Fatal(k)
		return model.Sticker{}
	}
	ok, bad := byKey(fmt.Sprintf("demo-fav-%d", demoRenewing)), byKey(fmt.Sprintf("demo-fav-%d", demoFailing))
	for _, s := range []model.Sticker{ok, bad} {
		if _, err := b.StickerFile(ctx, s); !errors.Is(err, model.ErrStickerRenewing) {
			t.Fatalf("%s: %v", s.Key, err)
		}
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		mu.Lock()
		n := len(evs)
		mu.Unlock()
		if n == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("EvStickerFiles não chegou")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if p, err := b.StickerFile(ctx, ok); err != nil || p == "" {
		t.Fatalf("renovada: %q %v", p, err)
	}
	if _, err := b.StickerFile(ctx, bad); !errors.Is(err, model.ErrStickerExpired) {
		t.Fatalf("falha: %v", err)
	}
	b.RetryStickers([]string{bad.Key})
	if _, err := b.StickerFile(ctx, bad); !errors.Is(err, model.ErrStickerRenewing) {
		t.Fatalf("tentar de novo: %v", err)
	}
}
