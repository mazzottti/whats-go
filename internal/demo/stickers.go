package demo

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"whats-go/internal/model"
)

// Figurinhas do seletor no modo demo: favoritas "do celular" de mentira (algumas com o link
// "vencido", que chegam ~1 s depois por EvStickerFiles, e três que nunca chegam), recentes do
// celular com peso de uso e as listas a partir das mensagens de figurinha do banco.

var _ model.Stickers = (*Backend)(nil)

const setDemoStickers = "demo_stickers_seeded"

const (
	demoFavs       = 130 // favoritas do demo
	demoVariants   = 12  // imagens diferentes (miniaturas e arquivos reaproveitados)
	demoRenewing   = 20  // demo-fav-20 … 25: link vencido, chegam depois do "reenvio"
	demoFailing    = 26  // demo-fav-26 … 28: o "celular" nunca reenvia
	demoRenewDelay = time.Second
)

// estado do reenvio simulado (b.renew): 1 = pedido, 2 = falhou, 3 = chegou
const (
	demoRenewAsked = iota + 1
	demoRenewFailed
	demoRenewReady
)

// seedStickers cria as figurinhas de demonstração uma vez por banco. As 8 primeiras como
// antes (metade já "baixada"); as demais reaproveitam demoVariants miniaturas e o arquivo
// só é gerado quando o seletor pede (StickerFile), um por variante.
func (b *Backend) seedStickers() {
	if v, _ := b.st.Setting(setDemoStickers); v == "2" {
		return
	}
	dir := filepath.Join(b.mediaDir, "stickers")
	_ = os.MkdirAll(dir, 0o755)
	now := time.Now().Unix()
	thumbs := make([][]byte, demoVariants)
	for v := range thumbs {
		thumbs[v] = encPNG(demoSticker(96, int64(9000+v*37), v))
	}
	for i := 0; i < demoFavs; i++ {
		key := fmt.Sprintf("demo-fav-%d", i)
		// 1: WebP animado já baixado; 3: Lottie (.was) baixado só quando o seletor pedir
		s := model.Sticker{Key: key, Mime: "image/png", Width: 512, Height: 512, TS: now - int64(i)*3600,
			Phone: i%3 != 2 || i >= demoRenewing, Animated: i == 1 || i == 3, Lottie: i == 3,
			Thumb: thumbs[i%demoVariants]}
		if i < 8 && (i%2 == 0 || i == 1) {
			seed := int64(9000 + i*37)
			data, ext := favData(s, seed, i)
			p := filepath.Join(dir, key+ext)
			if os.WriteFile(p, data, 0o644) == nil {
				s.Path = p
			}
		}
		_ = b.st.PutFavoriteSticker(&s)
	}
	// recentes do celular: algumas favoritas e outras só recentes, com peso de uso
	var rec []model.Sticker
	for i := 0; i < 12; i++ {
		key := fmt.Sprintf("demo-fav-%d", 40+i*3)
		if i%3 == 2 {
			key = fmt.Sprintf("demo-rec-%d", i)
		}
		rec = append(rec, model.Sticker{Key: key, Mime: "image/png", Width: 512, Height: 512,
			TS: now - int64(i)*900, Uses: float64(12 - i)})
	}
	_ = b.st.PutPhoneStickers(rec)
	_ = b.st.SetSetting(setDemoStickers, "2")
}

// demoSticker alterna rosto, coração e estrela para o seletor não ficar repetitivo.
func demoSticker(side int, seed int64, kind int) *image.NRGBA {
	switch kind % 3 {
	case 1:
		return shapeSticker(side, seed, heartShape)
	case 2:
		return shapeSticker(side, seed, starShape)
	}
	return stickerImage(side, seed)
}

func heartShape(x, y float64) bool { // coordenadas em [-1, 1]
	y = -y + 0.15
	a := x*x + y*y - 0.55
	return a*a*a-x*x*y*y*y < 0
}

func starShape(x, y float64) bool {
	r := math.Hypot(x, y)
	t := math.Atan2(y, x) + math.Pi/2
	lim := 0.42 + 0.42*math.Pow(math.Abs(math.Cos(2.5*t)), 2.2)
	return r < lim
}

// shapeSticker pinta uma forma com contorno branco (como uma figurinha recortada).
func shapeSticker(side int, seed int64, in func(x, y float64) bool) *image.NRGBA {
	r := rand.New(rand.NewSource(seed))
	img := image.NewNRGBA(image.Rect(0, 0, side, side))
	body := hsv(r.Float64()*360, 0.65, 0.95)
	s := float64(side)
	for y := 0; y < side; y++ {
		for x := 0; x < side; x++ {
			fx, fy := (float64(x)-s/2)/(s*0.42), (float64(y)-s/2)/(s*0.42)
			switch {
			case in(fx, fy):
				shade := 1 - 0.25*(fy+1)/2
				img.Set(x, y, color.NRGBA{uint8(float64(body.R) * shade), uint8(float64(body.G) * shade), uint8(float64(body.B) * shade), 255})
			case in(fx*0.9, fy*0.9):
				img.Set(x, y, color.NRGBA{255, 255, 255, 255})
			case in(fx*0.86, fy*0.86):
				img.Set(x, y, color.NRGBA{0, 0, 0, 40})
			}
		}
	}
	return img
}

func (b *Backend) FavoriteStickers(limit int) ([]model.Sticker, error) {
	fs, err := b.st.FavoriteStickers(demoLimit(limit))
	if err != nil {
		return nil, err
	}
	for i := range fs {
		if fs[i].Path != "" {
			if _, err := os.Stat(fs[i].Path); err != nil {
				fs[i].Path = ""
			}
		}
	}
	return fs, nil
}

func demoLimit(n int) int {
	if n <= 0 {
		return 500
	}
	return n
}

// demoMsgStickers: figurinhas das mensagens minhas ou recebidas, sem repetir, mais recentes
// primeiro, com a contagem em Uses. O demo tem poucas mensagens de figurinha.
func (b *Backend) demoMsgStickers(fromMe bool) ([]model.Sticker, error) {
	ms, err := b.st.StickerMessages(2000)
	if err != nil {
		return nil, err
	}
	at := map[string]int{}
	var out []model.Sticker
	for i := range ms {
		m := &ms[i]
		if m.FromMe != fromMe {
			continue
		}
		k := demoStickerKey(m)
		if j, ok := at[k]; ok {
			out[j].Uses++
			continue
		}
		s := model.Sticker{Key: k, ChatJID: m.ChatJID, MsgID: m.ID, Thumb: m.Thumb, Mime: m.Mime,
			Width: m.Width, Height: m.Height, TS: m.TS, Animated: strings.Contains(m.Extra, `"animated":true`),
			Lottie: strings.Contains(m.Extra, `"lottie":true`), Uses: 1}
		if m.MediaPath != "" {
			if _, err := os.Stat(m.MediaPath); err == nil {
				s.Path = m.MediaPath
			}
		}
		at[k] = len(out)
		out = append(out, s)
	}
	return out, nil
}

// demoPhone completa as recentes do celular com a miniatura da favorita de mesma variante.
func (b *Backend) demoPhone() ([]model.Sticker, error) {
	ps, err := b.st.PhoneStickers(0)
	if err != nil {
		return nil, err
	}
	for i := range ps {
		if f, _ := b.st.FavoriteSticker(fmt.Sprintf("demo-fav-%d", demoIndex(ps[i].Key)%demoVariants)); f != nil {
			ps[i].Thumb = f.Thumb
		}
		if p := b.demoVariantPath(ps[i]); fileOK(p) {
			ps[i].Path = p
		}
	}
	return ps, nil
}

// merge junta listas sem repetir a chave (a primeira ocorrência fica; Uses soma).
func mergeStickers(lists ...[]model.Sticker) []model.Sticker {
	at := map[string]int{}
	var out []model.Sticker
	for _, l := range lists {
		for _, s := range l {
			if j, ok := at[s.Key]; ok {
				out[j].Uses += s.Uses
				out[j].TS = max(out[j].TS, s.TS)
				continue
			}
			at[s.Key] = len(out)
			out = append(out, s)
		}
	}
	return out
}

func (b *Backend) RecentStickers(limit int) ([]model.Sticker, error) {
	mine, err := b.demoMsgStickers(true)
	if err != nil {
		return nil, err
	}
	phone, err := b.demoPhone()
	if err != nil {
		return nil, err
	}
	out := mergeStickers(mine, phone)
	sort.SliceStable(out, func(i, j int) bool { return out[i].TS > out[j].TS })
	return out[:min(len(out), demoLimit(limit))], nil
}

func (b *Backend) ReceivedStickers(limit int) ([]model.Sticker, error) {
	out, err := b.demoMsgStickers(false)
	return out[:min(len(out), demoLimit(limit))], err
}

func (b *Backend) FrequentStickers(limit int) ([]model.Sticker, error) {
	mine, err := b.demoMsgStickers(true)
	if err != nil {
		return nil, err
	}
	phone, err := b.demoPhone()
	if err != nil {
		return nil, err
	}
	out := mergeStickers(mine, phone)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Uses != out[j].Uses {
			return out[i].Uses > out[j].Uses
		}
		return out[i].TS > out[j].TS
	})
	return out[:min(len(out), demoLimit(limit))], nil
}

// demoStickerKey: hash do arquivo, senão da miniatura, senão a própria mensagem.
func demoStickerKey(m *model.Message) string {
	if m.MediaPath != "" {
		if data, err := os.ReadFile(m.MediaPath); err == nil && len(data) < 4<<20 {
			h := sha256.Sum256(data)
			return base64.StdEncoding.EncodeToString(h[:])
		}
	}
	if len(m.Thumb) > 0 {
		h := sha256.Sum256(m.Thumb)
		return "t:" + base64.StdEncoding.EncodeToString(h[:])
	}
	return "msg:" + m.ChatJID + "|" + m.ID
}

func (b *Backend) IsFavoriteSticker(chatJID, msgID string) bool {
	m, err := b.st.Message(chatJID, msgID)
	if err != nil || m == nil || m.Type != model.TypeSticker {
		return false
	}
	f, _ := b.st.FavoriteSticker(demoStickerKey(m))
	return f != nil
}

func (b *Backend) SetFavoriteSticker(chatJID, msgID string, fav bool) error {
	if err := b.check("stickerfav"); err != nil {
		return err
	}
	m, err := b.st.Message(chatJID, msgID)
	if err != nil {
		return err
	}
	if m == nil || m.Type != model.TypeSticker {
		return errors.New("a mensagem não é uma figurinha")
	}
	k := demoStickerKey(m)
	if fav {
		s := model.Sticker{Key: k, ChatJID: chatJID, MsgID: msgID, Thumb: m.Thumb, Mime: m.Mime,
			Width: m.Width, Height: m.Height, TS: time.Now().Unix(), Path: m.MediaPath,
			Animated: strings.Contains(m.Extra, `"animated":true`), Lottie: strings.Contains(m.Extra, `"lottie":true`)}
		err = b.st.PutFavoriteSticker(&s)
	} else {
		err = b.st.DeleteFavoriteSticker(k)
	}
	if err == nil {
		b.emit(model.EvStickers{})
	}
	return err
}

func (b *Backend) RemoveFavoriteSticker(key string) error {
	if err := b.check("stickerfav"); err != nil {
		return err
	}
	if err := b.st.DeleteFavoriteSticker(key); err != nil {
		return err
	}
	b.emit(model.EvStickers{})
	return nil
}

// StickerFile "baixa" a figurinha: da mensagem de origem ou gerando a imagem (uma por
// variante). demo-fav-20…25 simulam o link vencido: a primeira chamada devolve
// ErrStickerRenewing e o arquivo chega ~1 s depois por EvStickerFiles; 26…28 falham sempre.
func (b *Backend) StickerFile(ctx context.Context, s model.Sticker) (string, error) {
	if fileOK(s.Path) {
		return s.Path, nil
	}
	if f, _ := b.st.FavoriteSticker(s.Key); f != nil && fileOK(f.Path) {
		return f.Path, nil
	}
	if s.ChatJID != "" && s.MsgID != "" {
		return b.DownloadMedia(ctx, s.ChatJID, s.MsgID)
	}
	if i := demoIndex(s.Key); i >= demoRenewing && i < demoFailing+3 && strings.HasPrefix(s.Key, "demo-fav-") {
		return "", b.demoRenew(s, false)
	}
	if err := b.enter("stickerfile"); err != nil {
		b.leave("stickerfile")
		return "", err
	}
	defer b.leave("stickerfile")
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-time.After(300 * time.Millisecond):
	}
	return b.demoFavFile(s)
}

// demoRenew simula o pedido de reenvio ao celular.
func (b *Backend) demoRenew(s model.Sticker, manual bool) error {
	b.mu.Lock()
	if b.renew == nil {
		b.renew = map[string]int{}
	}
	st := b.renew[s.Key]
	if st == demoRenewAsked || st == demoRenewFailed && !manual {
		b.mu.Unlock()
		if st == demoRenewFailed {
			return model.ErrStickerExpired
		}
		return model.ErrStickerRenewing
	}
	b.renew[s.Key] = demoRenewAsked
	b.mu.Unlock()
	time.AfterFunc(demoRenewDelay, func() {
		ev := model.EvStickerFiles{}
		st := demoRenewFailed
		if demoIndex(s.Key) < demoFailing {
			if p, err := b.demoFavFile(s); err == nil {
				ev.Ready, st = map[string]string{s.Key: p}, demoRenewReady
			}
		}
		if st == demoRenewFailed {
			ev.Failed = []string{s.Key}
		}
		b.mu.Lock()
		b.renew[s.Key] = st
		b.mu.Unlock()
		b.emit(ev)
	})
	return model.ErrStickerRenewing
}

// RetryStickers: "tentar de novo" (as três que falham sempre voltam a falhar).
func (b *Backend) RetryStickers(keys []string) {
	for _, k := range keys {
		b.mu.Lock()
		failed := b.renew[k] == demoRenewFailed
		b.mu.Unlock()
		if failed {
			_ = b.demoRenew(model.Sticker{Key: k}, true)
		}
	}
}

func demoIndex(key string) int {
	var i int
	if _, err := fmt.Sscanf(key, "demo-fav-%d", &i); err == nil {
		return i
	}
	if _, err := fmt.Sscanf(key, "demo-rec-%d", &i); err == nil {
		return i
	}
	return len(key)
}

// demoVariantPath: o arquivo é compartilhado pelas figurinhas da mesma variante.
func (b *Backend) demoVariantPath(s model.Sticker) string {
	i := demoIndex(s.Key)
	ext := ".png"
	switch {
	case s.Lottie:
		ext = ".was"
	case s.Animated:
		ext = ".webp"
	}
	if i < 8 && strings.HasPrefix(s.Key, "demo-fav-") {
		return filepath.Join(b.mediaDir, "stickers", sanitizeName(s.Key)+ext)
	}
	return filepath.Join(b.mediaDir, "stickers", fmt.Sprintf("var-%d%s", i%demoVariants, ext))
}

// demoFavFile gera (uma vez por variante) o arquivo e aponta a favorita para ele.
func (b *Backend) demoFavFile(s model.Sticker) (string, error) {
	p := b.demoVariantPath(s)
	if !fileOK(p) {
		i := demoIndex(s.Key)
		v := i
		if i >= 8 {
			v = i % demoVariants
		}
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		data, _ := favData(s, int64(9000+v*37), v)
		f, err := os.CreateTemp(filepath.Dir(p), filepath.Base(p)+".*.part")
		if err != nil {
			return "", err
		}
		_, err = f.Write(data)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err == nil {
			err = os.Rename(f.Name(), p)
		}
		if err != nil {
			os.Remove(f.Name())
			return "", err
		}
	}
	_ = b.st.SetFavoriteStickerPath(s.Key, p)
	return p, nil
}

func fileOK(p string) bool {
	if p == "" {
		return false
	}
	_, err := os.Stat(p)
	return err == nil
}

// favData gera o arquivo de uma favorita do demo (Lottie, WebP animado ou PNG).
func favData(s model.Sticker, seed int64, i int) ([]byte, string) {
	switch {
	case s.Lottie:
		return sampleWAS(seed), ".was"
	case s.Animated:
		if b := bouncingWebP(256, seed, 12); b != nil {
			return b, ".webp"
		}
	}
	return encPNG(demoSticker(256, seed, i)), ".png"
}

func sanitizeName(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, s)
}
