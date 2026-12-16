package store

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"whats-go/internal/model"
)

// (e) Banco já na v5 (publicada) com favoritas sobe para a v6 sem perder nada.
func TestMigrationV6Stickers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.db")
	db, err := sql.Open("sqlite3", path)
	must(t, err)
	for i := 0; i < 5; i++ {
		_, err := db.Exec(migrations[i])
		must(t, err)
	}
	_, err = db.Exec(`PRAGMA user_version = 5;
		INSERT INTO sticker_favs(key, ts, path, phone) VALUES ('k1', 7, '/cache/x.webp', 1);
		INSERT INTO messages(chat_jid, id, from_me, ts, type) VALUES ('c@s.whatsapp.net', 'm1', 1, 5, 'sticker')`)
	must(t, err)
	db.Close()

	s, err := Open(path)
	must(t, err)
	defer s.Close()
	var v int
	must(t, s.w.QueryRow(`PRAGMA user_version`).Scan(&v))
	if v != len(migrations) || v < 6 {
		t.Fatalf("versão %d", v)
	}
	f, err := s.FavoriteSticker("k1")
	if err != nil || f == nil || f.Path != "/cache/x.webp" || !f.Phone {
		t.Fatalf("favorita perdida: %+v %v", f, err)
	}
	must(t, s.PutPhoneStickers([]model.Sticker{{Key: "r1", TS: 3, Uses: 2.5, Meta: []byte(`{"p":"x"}`)}}))
	p, err := s.PhoneSticker("r1")
	if err != nil || p == nil || p.Uses != 2.5 || !p.Phone || string(p.Meta) != `{"p":"x"}` {
		t.Fatalf("recente do celular: %+v %v", p, err)
	}
	var plan string
	must(t, s.r.QueryRow(`EXPLAIN QUERY PLAN SELECT chat_jid, id, ts, media_meta, media_path FROM messages
		WHERE type = 'sticker' AND from_me = 1 ORDER BY ts DESC`).Scan(new(int), new(int), new(int), &plan))
	if plan != "SCAN messages USING INDEX messages_stickers_from" && plan != "SEARCH messages USING INDEX messages_stickers_from (from_me=?)" {
		t.Fatalf("plano: %s", plan)
	}
}

func TestStickerRefsAndPhone(t *testing.T) {
	s := newStore(t)
	for i := range 6 {
		m := msg(chatA, fmt.Sprintf("m%d", i), int64(100+i), "")
		m.Type, m.FromMe, m.Thumb, m.MediaMeta = model.TypeSticker, i%2 == 0, []byte("miniatura"), []byte(`{"s":"x"}`)
		_, err := s.PutMessage(m, true, false)
		must(t, err)
	}
	_, err := s.PutMessage(msg(chatA, "t", 200, "texto"), true, false)
	must(t, err)
	var mine, got []string
	must(t, s.StickerRefs(true, func(r model.StickerRef) bool { mine = append(mine, r.ID); return true }))
	must(t, s.StickerRefs(false, func(r model.StickerRef) bool { got = append(got, r.ID); return len(got) < 2 }))
	eq(t, mine, []string{"m4", "m2", "m0"})
	eq(t, got, []string{"m5", "m3"})

	must(t, s.PutPhoneStickers([]model.Sticker{{Key: "a", TS: 1}, {Key: "b", TS: 9}}))
	must(t, s.PutPhoneStickers([]model.Sticker{{Key: "a", TS: 10, Uses: 1}}))
	ps, err := s.PhoneStickers(0)
	must(t, err)
	if len(ps) != 2 || ps[0].Key != "a" || ps[0].Uses != 1 {
		t.Fatalf("%+v", ps)
	}
}

// Arquivos permanentes das favoritas: cópia, desfavoritar apaga, migração e limpeza total.
func TestKeepFavoriteStickerFile(t *testing.T) {
	s := newStore(t)
	dir := filepath.Join(s.dir, stickerDir)
	src := filepath.Join(t.TempDir(), "a.webp")
	must(t, os.WriteFile(src, []byte("RIFF\x00\x00\x00\x00WEBPVP8 x"), 0o644))
	if _, err := s.KeepFavoriteStickerFile("k1", src); err != errNotFavorite {
		t.Fatalf("sem favorita: %v", err)
	}
	must(t, s.PutFavoriteSticker(&model.Sticker{Key: "k1", Path: src}))
	p, err := s.KeepFavoriteStickerFile("k1", src)
	must(t, err)
	if filepath.Dir(p) != dir || filepath.Ext(p) != ".webp" {
		t.Fatal(p)
	}
	if st, _ := os.Stat(dir); st.Mode().Perm() != 0o700 {
		t.Fatalf("pasta %v", st.Mode())
	}
	if st, _ := os.Stat(p); st.Mode().Perm() != 0o600 {
		t.Fatalf("arquivo %v", st.Mode())
	}
	f, _ := s.FavoriteSticker("k1")
	if f.Path != p {
		t.Fatal(f.Path)
	}
	// de novo, já na pasta: nada muda
	if p2, err := s.KeepFavoriteStickerFile("k1", p); err != nil || p2 != p {
		t.Fatal(p2, err)
	}
	// o que não é figurinha é recusado
	bad := filepath.Join(t.TempDir(), "b.png")
	must(t, os.WriteFile(bad, []byte("\x89PNG\r\n\x1a\nxxxxxxxx"), 0o644))
	must(t, s.PutFavoriteSticker(&model.Sticker{Key: "k2"}))
	if _, err := s.KeepFavoriteStickerFile("k2", bad); err != errNotSticker {
		t.Fatal(err)
	}
	// Lottie (.was) vale
	was := filepath.Join(t.TempDir(), "l.was")
	must(t, os.WriteFile(was, []byte("PK\x03\x04zip"), 0o644))
	must(t, s.PutFavoriteSticker(&model.Sticker{Key: "k3", Path: was}))
	must(t, s.PutFavoriteSticker(&model.Sticker{Key: "k4", Path: "/não/existe.webp"}))
	n, err := s.MigrateFavoriteStickerFiles()
	must(t, err)
	if n != 1 {
		t.Fatalf("migradas %d", n)
	}
	if f, _ := s.FavoriteSticker("k3"); filepath.Dir(f.Path) != dir || filepath.Ext(f.Path) != ".was" {
		t.Fatal(f.Path)
	}
	// desfavoritar apaga só o arquivo da pasta permanente
	must(t, s.DeleteFavoriteSticker("k1"))
	if _, err := os.Stat(p); !os.IsNotExist(err) || !fileOK(src) {
		t.Fatal("apagou errado")
	}
	must(t, s.PutPhoneStickers([]model.Sticker{{Key: "r"}}))
	must(t, s.ClearStickers())
	if fs, _ := s.FavoriteStickers(0); len(fs) != 0 {
		t.Fatal("favoritas ficaram")
	}
	if ps, _ := s.PhoneStickers(0); len(ps) != 0 {
		t.Fatal("recentes ficaram")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("pasta ficou")
	}
	// banco na memória: sem pasta
	m, err := Open(":memory:")
	must(t, err)
	defer m.Close()
	must(t, m.PutFavoriteSticker(&model.Sticker{Key: "k"}))
	if _, err := m.KeepFavoriteStickerFile("k", src); err != errNoStickerDir {
		t.Fatal(err)
	}
}

func fileOK(p string) bool { _, err := os.Stat(p); return err == nil }
