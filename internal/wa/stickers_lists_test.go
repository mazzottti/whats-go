package wa

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"

	"whats-go/internal/media"
	"whats-go/internal/model"
	"whats-go/internal/store"
)

func myStickerEvt(id string, sha []byte, ts time.Time) *events.Message {
	e := stickerEvt(id, sha)
	e.Info.IsFromMe, e.Info.Sender, e.Info.Timestamp = true, tMe, ts
	return e
}

func histSticker(name string, weight float32, tsMillis int64) *waHistorySync.StickerMetadata {
	return &waHistorySync.StickerMetadata{DirectPath: proto.String("/v/hist/" + name), MediaKey: []byte("k-" + name),
		FileSHA256: shaOf(name), FileEncSHA256: []byte("e-" + name), Mimetype: proto.String("image/webp"),
		Weight: proto.Float32(weight), LastStickerSentTS: proto.Int64(tsMillis)}
}

func keysOf(ss []model.Sticker) []string {
	out := make([]string, len(ss))
	for i, s := range ss {
		out[i] = nameOf[s.Key]
		if out[i] == "" {
			out[i] = s.Key
		}
	}
	return out
}

func sameList(t *testing.T, what string, got []model.Sticker, want ...string) {
	t.Helper()
	g := keysOf(got)
	if fmt.Sprint(g) != fmt.Sprint(want) {
		t.Fatalf("%s: %v (esperado %v)", what, g, want)
	}
}

// (f) listas: ordem, sem repetição e contagem (envios meus + peso do celular).
func TestStickerLists(t *testing.T) {
	c, _, l := newTestClient(t)
	base := tTS
	at := func(s int) time.Time { return base.Add(time.Duration(s) * time.Second) }
	// meus envios: a, a, b
	c.handleEvent(myStickerEvt("M1", shaOf("a"), at(10)))
	c.handleEvent(myStickerEvt("M2", shaOf("a"), at(20)))
	c.handleEvent(myStickerEvt("M3", shaOf("b"), at(30)))
	// recebidas: c, a
	r1 := stickerEvt("R1", shaOf("c"))
	r1.Info.Timestamp = at(40)
	c.handleEvent(r1)
	r2 := stickerEvt("R2", shaOf("a"))
	r2.Info.Timestamp = at(50)
	c.handleEvent(r2)
	// recentes do celular num bloco só de figurinhas: f0 (peso 5, a mais nova) e a (peso 0,5, antiga)
	c.handleEvent(&events.HistorySync{Data: &waHistorySync.HistorySync{
		SyncType:       waHistorySync.HistorySync_NON_BLOCKING_DATA.Enum(),
		RecentStickers: []*waHistorySync.StickerMetadata{histSticker("f0", 5, at(60).UnixMilli()), histSticker("a", 0.5, at(1).UnixMilli())},
	}})
	if c.syncing.Load() {
		t.Fatal("bloco só de figurinhas marcou sincronização")
	}
	if l.count(func(e model.Event) bool { _, ok := e.(model.EvChatsReset); return ok }) != 0 ||
		l.count(func(e model.Event) bool { _, ok := e.(model.EvStickers); return ok }) != 1 {
		t.Fatal("eventos do bloco de figurinhas")
	}

	rec, err := c.RecentStickers(0)
	if err != nil {
		t.Fatal(err)
	}
	sameList(t, "recentes", rec, "f0", "b", "a")
	if rec[2].MsgID != "M2" || rec[0].MsgID != "" || !rec[0].Phone {
		t.Fatalf("recentes: origem errada %+v", rec)
	}
	if r, _ := c.RecentStickers(2); len(r) != 2 {
		t.Fatalf("limite: %d", len(r))
	}
	got, _ := c.ReceivedStickers(0)
	sameList(t, "recebidas", got, "a", "c")
	freq, _ := c.FrequentStickers(0)
	sameList(t, "mais usadas", freq, "f0", "a", "b")
	if freq[0].Uses != 5 || freq[1].Uses != 2.5 || freq[2].Uses != 1 {
		t.Fatalf("contagem: %v %v %v", freq[0].Uses, freq[1].Uses, freq[2].Uses)
	}
	if f, _ := c.FrequentStickers(1); len(f) != 1 {
		t.Fatal("limite das mais usadas")
	}
}

// Favoritas do histórico: chave pelo hash, sem duplicar a que já veio do app state.
func TestHistoryFavoriteStickers(t *testing.T) {
	c, fs, _ := newTestClient(t)
	// já veio do app state com outra chave, mesmo arquivo cifrado
	_ = fs.PutFavoriteSticker(&model.Sticker{Key: "idx-a", Phone: true, Meta: encodeMeta(&mediaMeta{Kind: "sticker",
		DirectPath: "/v/velho", FileEncSHA256: []byte("e-a"), FileSHA256: make([]byte, 32)})})
	c.handleEvent(&events.HistorySync{Data: &waHistorySync.HistorySync{
		SyncType:         waHistorySync.HistorySync_NON_BLOCKING_DATA.Enum(),
		FavoriteStickers: []*waHistorySync.StickerMetadata{histSticker("a", 0, 0), histSticker("b", 0, 0)},
	}})
	all, _ := fs.FavoriteStickers(0)
	if len(all) != 2 {
		t.Fatalf("favoritas: %+v", all)
	}
	a, _ := fs.FavoriteSticker("idx-a")
	m, _ := decodeMeta(a.Meta)
	if m.DirectPath != "/v/hist/a" {
		t.Fatalf("link não renovado pelo histórico: %+v", m)
	}
	if b, _ := fs.FavoriteSticker(keyOf("b")); b == nil || !b.Phone {
		t.Fatal("favorita nova do histórico")
	}
}

// Pedido único das recentes do celular e resposta com StickerMessage.
func TestRecentStickerBootstrap(t *testing.T) {
	e := newRecoverEnv(t)
	c := e.c
	ctx := context.Background()
	c.requestRecentBootstrap(ctx, "1:x")
	if e.phone.boot != 1 {
		t.Fatal("pedido não enviado")
	}
	if v, _ := e.fs.Setting(setStickerBoot); v != "1:x" {
		t.Fatal("marca por conta")
	}
	id := c.favs.bootID
	resp := peerResp(id, tMe, true, renewedSticker("f1"), renewedSticker("f2"))
	resp.Message.ProtocolMessage.PeerDataOperationRequestResponseMessage.PeerDataOperationRequestType =
		waE2E.PeerDataOperationRequestType_SEND_RECENT_STICKER_BOOTSTRAP.Enum()
	c.handleEvent(resp)
	ps, _ := e.fs.PhoneStickers(0)
	if len(ps) != 2 || nameOf[ps[0].Key] != "f1" {
		t.Fatalf("recentes: %+v", ps)
	}
	// repetida: ignorada
	_ = e.fs.PutPhoneStickers(nil)
	c.handleEvent(resp)
	if ps, _ := e.fs.PhoneStickers(0); len(ps) != 2 {
		t.Fatal("resposta repetida")
	}
}

// (d) e item 4: favoritas na pasta permanente; desfavoritar apaga; migração do cache;
// troca de conta apaga tudo. Com store e media reais: a limpeza do cache não toca nelas.
func TestFavoriteFilesPermanent(t *testing.T) {
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "data"), 0o700)
	st, err := store.Open(filepath.Join(dir, "data", "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	c, err := New(Config{DataDir: filepath.Join(dir, "data"), Store: st})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	keep := filepath.Join(dir, "data", "figurinhas")
	cache := filepath.Join(dir, "cache", "media")
	_ = os.MkdirAll(cache, 0o700)
	webp := []byte("RIFF\x00\x00\x00\x00WEBPVP8 dados")

	// favoritada aqui a partir de uma mensagem já baixada: copiada
	c.handleEvent(stickerEvt("S1", shaOf("a")))
	src := filepath.Join(cache, "s1.webp")
	_ = os.WriteFile(src, webp, 0o600)
	_ = st.SetMediaPath(tAna.String(), "S1", src)
	if err := c.SetFavoriteSticker(tAna.String(), "S1", true); err != nil {
		t.Fatal(err)
	}
	f, _ := st.FavoriteSticker(keyOf("a"))
	if f == nil || filepath.Dir(f.Path) != keep || !fileExists(src) {
		t.Fatalf("cópia permanente: %+v", f)
	}
	if fi, _ := os.Stat(f.Path); fi.Mode().Perm() != 0o600 {
		t.Fatalf("permissão %v", fi.Mode())
	}
	// limpeza do cache (tudo velho, teto mínimo) não apaga a favorita
	old := time.Now().Add(-time.Hour)
	_ = os.Chtimes(src, old, old)
	_ = os.Chtimes(f.Path, old, old)
	tools, err := media.New(media.Config{CacheDir: filepath.Dir(cache), MaxBytes: 1})
	if err != nil {
		t.Fatal(err)
	}
	clean := tools.Clean()
	if fileExists(src) || !fileExists(f.Path) {
		t.Fatalf("limpeza: cache %v, favorita %v (%v)", fileExists(src), fileExists(f.Path), clean)
	}
	// desfavoritar apaga o arquivo
	kept := f.Path
	if err := c.SetFavoriteSticker(tAna.String(), "S1", false); err != nil {
		t.Fatal(err)
	}
	if fileExists(kept) {
		t.Fatal("desfavoritar não apagou o arquivo")
	}

	// favorita antiga apontando para o cache: migra sozinha na primeira leitura
	oldFav := filepath.Join(cache, "velha.webp")
	_ = os.WriteFile(oldFav, webp, 0o600)
	_ = st.PutFavoriteSticker(&model.Sticker{Key: "velha", Path: oldFav, Phone: true})
	if _, err := c.FavoriteStickers(0); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { f, _ := st.FavoriteSticker("velha"); return f != nil && filepath.Dir(f.Path) == keep }, "migração")

	// troca de conta: favoritas, recentes do celular e arquivos somem
	_ = st.PutPhoneStickers([]model.Sticker{{Key: "r1", Meta: []byte(`{}`)}})
	_ = st.SetSetting(settingAccount, "5511000000000@s.whatsapp.net")
	c.checkAccount(types.NewJID("5511999999999", types.DefaultUserServer), false)
	if fs, _ := st.FavoriteStickers(0); len(fs) != 0 {
		t.Fatalf("favoritas da outra conta: %+v", fs)
	}
	if ps, _ := st.PhoneStickers(0); len(ps) != 0 {
		t.Fatal("recentes da outra conta")
	}
	if _, err := os.Stat(keep); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("pasta das favoritas ficou")
	}
}

// Desempenho das listas com 20 mil mensagens de figurinha no banco real (alvo < 100 ms sem
// -race; com -race o teto é folgado e os números vão para o log).
func TestStickerListsPerformance(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	c, err := New(Config{DataDir: dir, Store: st})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	const total = 20000
	thumb := make([]byte, 3000) // miniatura típica: não pode pesar na varredura
	ms := make([]*model.Message, 0, 1000)
	for i := range total {
		name := fmt.Sprintf("s%d", i%700)
		meta := encodeMeta(&mediaMeta{Kind: "sticker", DirectPath: "/v/t62.15575-24/" + name + ".enc?ccb=11-4&oh=01_x&oe=7FFFFFFF&_nc_sid=5e03e0",
			MediaKey: shaOf("k" + name), FileSHA256: shaOf(name), FileEncSHA256: shaOf("e" + name), FileLength: 30000, Mime: "image/webp"})
		ms = append(ms, &model.Message{ChatJID: fmt.Sprintf("55119%08d@s.whatsapp.net", i%50), ID: fmt.Sprintf("M%d", i),
			FromMe: i%4 == 0, TS: int64(1_700_000_000 + i), Type: model.TypeSticker, Thumb: thumb, MediaMeta: meta,
			Mime: "image/webp", Width: 512, Height: 512})
		if len(ms) == cap(ms) {
			must(t, st.PutMessages(ms))
			ms = ms[:0]
		}
	}
	for name, fn := range map[string]func(int) ([]model.Sticker, error){
		"recentes": c.RecentStickers, "recebidas": c.ReceivedStickers, "mais usadas": c.FrequentStickers,
	} {
		start := time.Now()
		out, err := fn(0)
		d := time.Since(start)
		if err != nil || len(out) == 0 {
			t.Fatalf("%s: %d %v", name, len(out), err)
		}
		t.Logf("%s: %d figurinhas em %v (20 mil mensagens)", name, len(out), d)
		if d > time.Second {
			t.Errorf("%s lenta: %v", name, d)
		}
	}
}
