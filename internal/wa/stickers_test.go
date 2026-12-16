package wa

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"

	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waServerSync"
	"go.mau.fi/whatsmeow/proto/waSyncAction"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
	"google.golang.org/protobuf/proto"

	"whats-go/internal/model"
)

func stickerEvt(id string, sha []byte) *events.Message {
	e := dm(&waE2E.Message{StickerMessage: &waE2E.StickerMessage{
		DirectPath: proto.String("/v/t62/" + id), MediaKey: []byte("chave"), FileSHA256: sha,
		FileEncSHA256: []byte("enc-" + id), Mimetype: proto.String("image/webp"), IsAnimated: proto.Bool(true),
	}})
	e.Info.ID = id
	return e
}

func TestRecentAndLocalFavoriteStickers(t *testing.T) {
	c, fs, l := newTestClient(t)
	a := sha256.Sum256([]byte("a"))
	b := sha256.Sum256([]byte("b"))
	// mesma figurinha recebida duas vezes + outra
	c.handleEvent(stickerEvt("S1", a[:]))
	c.handleEvent(stickerEvt("S2", b[:]))
	e := stickerEvt("S3", a[:])
	e.Info.Timestamp = e.Info.Timestamp.Add(60e9)
	c.handleEvent(e)
	if rs, _ := c.RecentStickers(60); len(rs) != 0 {
		t.Fatalf("recentes são só as minhas: %+v", rs)
	}
	rs, err := c.ReceivedStickers(60)
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 2 || rs[0].MsgID != "S3" || rs[1].MsgID != "S2" || !rs[0].Animated {
		t.Fatalf("recebidas: %+v", rs)
	}
	chat := tAna.String()
	if c.IsFavoriteSticker(chat, "S1") {
		t.Fatal("não deveria ser favorita")
	}
	if err := c.SetFavoriteSticker(chat, "S1", true); err != nil {
		t.Fatal(err)
	}
	// mesma figurinha (hash igual) em outra mensagem também conta como favorita
	if !c.IsFavoriteSticker(chat, "S3") {
		t.Fatal("S3 tem o mesmo arquivo de S1")
	}
	fav, _ := c.FavoriteStickers(10)
	if len(fav) != 1 || fav[0].Key != base64.StdEncoding.EncodeToString(a[:]) || fav[0].Phone {
		t.Fatalf("favoritas: %+v", fav)
	}
	if l.count(func(e model.Event) bool { _, ok := e.(model.EvStickers); return ok }) != 1 {
		t.Fatal("EvStickers esperado")
	}
	if err := c.SetFavoriteSticker(chat, "S3", false); err != nil {
		t.Fatal(err)
	}
	if fav, _ := fs.FavoriteStickers(10); len(fav) != 0 {
		t.Fatalf("não removeu: %+v", fav)
	}
	if err := c.SetFavoriteSticker(chat, "nada", true); err == nil {
		t.Fatal("mensagem inexistente deveria falhar")
	}
}

func TestPhoneFavoriteFromAppState(t *testing.T) {
	c, fs, l := newTestClient(t)
	h := sha256.Sum256([]byte("arquivo"))
	key := base64.StdEncoding.EncodeToString(h[:])
	act := &waSyncAction.StickerAction{
		URL: proto.String("https://mmg.example/x"), DirectPath: proto.String("/v/t62/x"), MediaKey: []byte("k"),
		FileEncSHA256: []byte("enc"), Mimetype: proto.String("image/webp"), Width: proto.Uint32(512),
		Height: proto.Uint32(512), FileLength: proto.Uint64(1234), IsFavorite: proto.Bool(true),
	}
	c.handleEvent(&events.AppState{Index: []string{appstate.IndexFavoriteSticker, key},
		SyncActionValue: &waSyncAction.SyncActionValue{Timestamp: proto.Int64(1_700_000_000_000), StickerAction: act}})
	f, _ := fs.FavoriteSticker(key)
	if f == nil || !f.Phone || f.TS != 1_700_000_000 || f.Width != 512 {
		t.Fatalf("favorita do celular: %+v", f)
	}
	meta, err := decodeMeta(f.Meta)
	if err != nil || meta.DirectPath != "/v/t62/x" || string(meta.FileSHA256) != string(h[:]) {
		t.Fatalf("meta: %+v %v", meta, err)
	}
	// outro índice do app state é ignorado
	c.handleEvent(&events.AppState{Index: []string{appstate.IndexStar, "x"},
		SyncActionValue: &waSyncAction.SyncActionValue{StickerAction: act}})
	// desfavoritada no celular (SET com isFavorite=false)
	act2 := proto.Clone(act).(*waSyncAction.StickerAction)
	act2.IsFavorite = proto.Bool(false)
	c.handleEvent(&events.AppState{Index: []string{appstate.IndexFavoriteSticker, key},
		SyncActionValue: &waSyncAction.SyncActionValue{StickerAction: act2}})
	if f, _ := fs.FavoriteSticker(key); f != nil {
		t.Fatal("deveria ter saído das favoritas")
	}
	if n := l.count(func(e model.Event) bool { _, ok := e.(model.EvStickers); return ok }); n != 2 {
		t.Fatalf("EvStickers: %d", n)
	}
}

func TestWebPDetection(t *testing.T) {
	dir := t.TempDir()
	static := filepath.Join(dir, "s.webp")
	anim := filepath.Join(dir, "a.webp")
	other := filepath.Join(dir, "o.png")
	hdr := func(chunk string, flags byte) []byte {
		b := []byte("RIFF\x00\x00\x00\x00WEBP" + chunk + "\x0a\x00\x00\x00")
		return append(b, flags, 0, 0, 0)
	}
	_ = os.WriteFile(static, hdr("VP8 ", 0), 0o600)
	_ = os.WriteFile(anim, hdr("VP8X", 0x12), 0o600)
	_ = os.WriteFile(other, []byte("\x89PNG\r\n\x1a\n0000000000000000"), 0o600)
	was := filepath.Join(dir, "l.was")
	_ = os.WriteFile(was, []byte("PK\x03\x040000000000000000"), 0o600)
	if !isStickerFile(static) || !isStickerFile(anim) || isStickerFile(other) || !isStickerFile(was) {
		t.Fatal("isStickerFile")
	}
	if webpAnimated(static) || !webpAnimated(anim) || webpAnimated(other) {
		t.Fatal("webpAnimated")
	}
}

// fakeKeys é um AppStateSyncKeyStore em memória com uma chave.
type fakeKeys struct{ id, data []byte }

func (k fakeKeys) PutAppStateSyncKey(context.Context, []byte, store.AppStateSyncKey) error {
	return nil
}
func (k fakeKeys) GetAppStateSyncKey(_ context.Context, id []byte) (*store.AppStateSyncKey, error) {
	if string(id) != string(k.id) {
		return nil, nil
	}
	return &store.AppStateSyncKey{Data: k.data, Fingerprint: []byte{1}, Timestamp: 1}, nil
}
func (k fakeKeys) GetLatestAppStateSyncKeyID(context.Context) ([]byte, error) { return k.id, nil }
func (k fakeKeys) GetAllAppStateSyncKeys(context.Context) ([]*store.AppStateSyncKey, error) {
	return nil, nil
}

// A leitura das favoritas decodifica patches com o Processor próprio, sem gravar estado.
func TestCollectFavoritesFromPatch(t *testing.T) {
	ctx := context.Background()
	keys := fakeKeys{id: []byte("chave-1"), data: bytes.Repeat([]byte{7}, 32)}
	dev := &store.Device{AppStateKeys: keys, AppState: noAppStateStore{}}
	proc := appstate.NewProcessor(dev, waLog.Noop)
	fav := func(key string, on bool) appstate.MutationInfo {
		return appstate.MutationInfo{Index: []string{appstate.IndexFavoriteSticker, key}, Version: 2,
			Value: &waSyncAction.SyncActionValue{StickerAction: &waSyncAction.StickerAction{
				DirectPath: proto.String("/v/" + key), MediaKey: []byte("k"), IsFavorite: proto.Bool(on)}}}
	}
	raw, err := proc.EncodePatch(ctx, keys.id, appstate.HashState{}, appstate.PatchInfo{
		Type: appstate.WAPatchRegularLow,
		Mutations: []appstate.MutationInfo{fav("A", true), fav("B", true),
			{Index: []string{appstate.IndexPin, "x@s.whatsapp.net"}, Version: 5,
				Value: &waSyncAction.SyncActionValue{PinAction: &waSyncAction.PinAction{Pinned: proto.Bool(true)}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var patch waServerSync.SyncdPatch
	if err := proto.Unmarshal(raw, &patch); err != nil {
		t.Fatal(err)
	}
	patch.Version = &waServerSync.SyncdVersion{Version: proto.Uint64(1)}
	found := map[string]phoneFav{}
	list := &appstate.PatchList{Name: appstate.WAPatchRegularLow, Patches: []*waServerSync.SyncdPatch{&patch}}
	if _, err := collectFavorites(ctx, proc, list, appstate.HashState{}, found); err != nil {
		t.Fatal(err)
	}
	if len(found) != 2 || found["A"].v.GetStickerAction().GetDirectPath() != "/v/A" {
		t.Fatalf("favoritas lidas: %+v", found)
	}
	// aplicar no store
	c, fs, _ := newTestClient(t)
	for _, f := range found {
		c.applyPhoneFavorite(f.index, f.v)
	}
	if a, _ := fs.FavoriteSticker("A"); a == nil || !a.Phone {
		t.Fatalf("A não gravada: %+v", a)
	}
}
