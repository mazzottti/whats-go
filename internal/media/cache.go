package media

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Arquivos modificados há menos que isso não são apagados (podem estar sendo gravados).
const busyGrace = time.Minute

// A limpeza desce até esta fração do teto, para não rodar de novo logo em seguida.
const cleanTarget = 0.9

func hashName(parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		h.Write([]byte(p))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:32]
}

// safeExt aceita só ".xxx" com letras/dígitos minúsculos, até 10 caracteres.
func safeExt(ext string) string {
	ext = strings.ToLower(strings.TrimPrefix(ext, "."))
	var b strings.Builder
	for _, r := range ext {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	s := b.String()
	if s == "" {
		return ".bin"
	}
	if len(s) > 10 {
		s = s[:10]
	}
	return "." + s
}

// CachePath: media/<2 hex>/<hash>.<ext>. Cria o subdiretório.
func (t *Tools) CachePath(chatJID, msgID, ext string) string {
	name := hashName(chatJID, msgID)
	dir := filepath.Join(t.mediaDir, name[:2])
	_ = os.MkdirAll(dir, 0o700)
	return filepath.Join(dir, name+safeExt(ext))
}

// AvatarPath: avatars/<hash>.jpg (fora do teto do cache de mídia; teto próprio).
func (t *Tools) AvatarPath(jid string) string {
	_ = os.MkdirAll(t.avatarDir, 0o700)
	return filepath.Join(t.avatarDir, hashName(jid)+".jpg")
}

// Touch atualiza o mtime (a limpeza LRU usa mtime como "último uso").
func (t *Tools) Touch(path string) {
	if path == "" {
		return
	}
	now := time.Now()
	_ = os.Chtimes(path, now, now)
}

type cacheFile struct {
	path  string
	size  int64
	mtime time.Time
}

func listFiles(dir string) ([]cacheFile, int64) {
	var files []cacheFile
	var total int64
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		files = append(files, cacheFile{p, info.Size(), info.ModTime()})
		total += info.Size()
		return nil
	})
	return files, total
}

// trimLRU apaga os arquivos menos usados até o total ficar <= max*cleanTarget.
func trimLRU(dir string, max int64, now time.Time) []string {
	files, total := listFiles(dir)
	if total <= max {
		return nil
	}
	sort.Slice(files, func(i, j int) bool { return files[i].mtime.Before(files[j].mtime) })
	target := int64(float64(max) * cleanTarget)
	var removed []string
	for _, f := range files {
		if total <= target {
			break
		}
		if now.Sub(f.mtime) < busyGrace {
			continue
		}
		if os.Remove(f.path) == nil {
			total -= f.size
			removed = append(removed, f.path)
		}
	}
	return removed
}

// trimAge apaga arquivos mais velhos que maxAge.
func trimAge(dir string, maxAge time.Duration, now time.Time) []string {
	files, _ := listFiles(dir)
	var removed []string
	for _, f := range files {
		if now.Sub(f.mtime) > maxAge && os.Remove(f.path) == nil {
			removed = append(removed, f.path)
		}
	}
	return removed
}

// Clean roda uma limpeza agora e devolve os caminhos apagados do cache de mídia e de tmp/
// (os que podem estar em media_path no banco). Avatares apagados não entram na lista.
func (t *Tools) Clean() []string {
	t.cleanMu.Lock()
	defer t.cleanMu.Unlock()
	now := time.Now()
	removed := trimAge(t.tmpDir, t.cfg.TmpMaxAge, now)
	removed = append(removed, trimLRU(t.mediaDir, t.cfg.MaxBytes, now)...)
	trimLRU(t.avatarDir, t.cfg.AvatarMaxBytes, now)
	return removed
}

// CacheSize devolve o total em bytes do cache de mídia (sem avatares nem tmp).
func (t *Tools) CacheSize() int64 {
	_, total := listFiles(t.mediaDir)
	return total
}

// StartCleaner limpa já e depois a cada CleanEvery, até ctx acabar. onRemoved (pode ser nil)
// recebe os caminhos apagados, para o chamador zerar media_path (Store.ClearMediaPaths).
// Roda em goroutine própria; onRemoved é chamado nessa goroutine.
func (t *Tools) StartCleaner(ctx context.Context, onRemoved func(paths []string)) {
	go func() {
		tick := time.NewTicker(t.cfg.CleanEvery)
		defer tick.Stop()
		for {
			if removed := t.Clean(); len(removed) > 0 && onRemoved != nil {
				onRemoved(removed)
			}
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	}()
}
