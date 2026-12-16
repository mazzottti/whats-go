package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"

	"whats-go/internal/model"
)

const favCols = `key, ts, chat_jid, msg_id, path, thumb, mime, width, height, animated, lottie, media_meta, phone`

func scanFav(sc interface{ Scan(...any) error }) (model.Sticker, error) {
	var s model.Sticker
	err := sc.Scan(&s.Key, &s.TS, &s.ChatJID, &s.MsgID, &s.Path, &s.Thumb, &s.Mime, &s.Width, &s.Height,
		&s.Animated, &s.Lottie, &s.Meta, &s.Phone)
	return s, err
}

// StickerMessages devolve as mensagens de figurinha mais recentes de todas as conversas.
func (s *Store) StickerMessages(limit int) ([]model.Message, error) {
	if limit <= 0 {
		limit = 100
	}
	return queryMessages(s.r, `SELECT `+msgCols+` FROM messages
		WHERE type = 'sticker' ORDER BY ts DESC LIMIT ?`, limit)
}

// StickerRefs percorre as figurinhas minhas ou recebidas, mais recentes primeiro, só com as
// colunas de model.StickerRef (índice messages_stickers_from).
func (s *Store) StickerRefs(fromMe bool, fn func(model.StickerRef) bool) error {
	rows, err := s.r.Query(`SELECT chat_jid, id, ts, media_meta, media_path FROM messages
		WHERE type = 'sticker' AND from_me = ? ORDER BY ts DESC`, b2i(fromMe))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var r model.StickerRef
		if err := rows.Scan(&r.ChatJID, &r.ID, &r.TS, &r.Meta, &r.Path); err != nil {
			return err
		}
		if !fn(r) {
			return nil
		}
	}
	return rows.Err()
}

// FavoriteStickers devolve as favoritas, mais recentes primeiro.
func (s *Store) FavoriteStickers(limit int) ([]model.Sticker, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.r.Query(`SELECT `+favCols+` FROM sticker_favs ORDER BY ts DESC, key LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Sticker
	for rows.Next() {
		f, err := scanFav(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// FavoriteSticker devolve (nil, nil) se a chave não está nas favoritas.
func (s *Store) FavoriteSticker(key string) (*model.Sticker, error) {
	f, err := scanFav(s.r.QueryRow(`SELECT `+favCols+` FROM sticker_favs WHERE key = ?`, key))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &f, nil
}

// PutFavoriteSticker insere ou substitui a favorita.
func (s *Store) PutFavoriteSticker(f *model.Sticker) error {
	_, err := s.w.Exec(`INSERT OR REPLACE INTO sticker_favs(`+favCols+`) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		f.Key, f.TS, f.ChatJID, f.MsgID, f.Path, blob(f.Thumb), f.Mime, f.Width, f.Height,
		b2i(f.Animated), b2i(f.Lottie), blob(f.Meta), b2i(f.Phone))
	return err
}

// DeleteFavoriteSticker apaga a favorita e, depois de gravado, o arquivo permanente dela.
func (s *Store) DeleteFavoriteSticker(key string) error {
	var path string
	err := s.tx(func(tx *sql.Tx) error {
		if err := tx.QueryRow(`SELECT path FROM sticker_favs WHERE key = ?`, key).Scan(&path); err != nil && err != sql.ErrNoRows {
			return err
		}
		_, err := tx.Exec(`DELETE FROM sticker_favs WHERE key = ?`, key)
		return err
	})
	if err == nil && s.isKeptSticker(path) {
		_ = os.Remove(path)
	}
	return err
}

func (s *Store) SetFavoriteStickerPath(key, path string) error {
	_, err := s.w.Exec(`UPDATE sticker_favs SET path = ? WHERE key = ?`, path, key)
	return err
}

// --- arquivos permanentes das favoritas -------------------------------------------------

// stickerDir é a subpasta (da pasta do banco) com os arquivos das favoritas: fora do cache
// de mídia, para a limpeza não apagar o que talvez não dê para baixar de novo.
const stickerDir = "figurinhas"

// maxStickerFile: figurinha maior que isto não é copiada (as do WhatsApp têm até ~1 MB).
const maxStickerFile = 8 << 20

var (
	errNoStickerDir = errors.New("este banco não guarda arquivos (está só na memória)")
	errNotSticker   = errors.New("o arquivo não é uma figurinha (WebP ou Lottie)")
	errNotFavorite  = errors.New("a figurinha não está nas favoritas")
)

func (s *Store) stickerFolder() string {
	if s.dir == "" {
		return ""
	}
	return filepath.Join(s.dir, stickerDir)
}

// isKeptSticker: o caminho está na pasta permanente.
func (s *Store) isKeptSticker(path string) bool {
	dir := s.stickerFolder()
	return dir != "" && path != "" && filepath.Dir(path) == dir
}

// stickerExt confere o cabeçalho: RIFF/WEBP ou ZIP (Lottie .was).
func stickerExt(head []byte) string {
	switch {
	case len(head) >= 12 && string(head[:4]) == "RIFF" && string(head[8:12]) == "WEBP":
		return ".webp"
	case len(head) >= 4 && string(head[:4]) == "PK\x03\x04":
		return ".was"
	}
	return ""
}

// KeepFavoriteStickerFile copia src para a pasta permanente (nome tirado da chave) e aponta a
// favorita para a cópia. A cópia é gravada num temporário e renomeada.
func (s *Store) KeepFavoriteStickerFile(key, src string) (string, error) {
	dir := s.stickerFolder()
	if dir == "" {
		return "", errNoStickerDir
	}
	if f, err := s.FavoriteSticker(key); err != nil {
		return "", err
	} else if f == nil {
		return "", errNotFavorite
	}
	if s.isKeptSticker(src) {
		return src, s.SetFavoriteStickerPath(key, src)
	}
	in, err := os.Open(src)
	if err != nil {
		return "", err
	}
	defer in.Close()
	if st, err := in.Stat(); err != nil {
		return "", err
	} else if !st.Mode().IsRegular() || st.Size() > maxStickerFile {
		return "", errNotSticker
	}
	head := make([]byte, 12)
	n, _ := io.ReadFull(in, head)
	ext := stickerExt(head[:n])
	if ext == "" {
		return "", errNotSticker
	}
	if _, err := in.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	h := sha256.Sum256([]byte(key))
	dst := filepath.Join(dir, hex.EncodeToString(h[:16])+ext)
	out, err := os.CreateTemp(dir, ".copia-*") // permissão 0600
	if err != nil {
		return "", err
	}
	tmp := out.Name()
	_, err = io.Copy(out, io.LimitReader(in, maxStickerFile))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, dst)
	}
	if err != nil {
		os.Remove(tmp)
		return "", err
	}
	if res, err := s.w.Exec(`UPDATE sticker_favs SET path = ? WHERE key = ?`, dst, key); err != nil {
		return "", err
	} else if n, _ := res.RowsAffected(); n == 0 { // desfavoritada durante a cópia
		os.Remove(dst)
		return "", errNotFavorite
	}
	return dst, nil
}

// MigrateFavoriteStickerFiles copia para a pasta permanente as favoritas cujo arquivo ainda
// está fora dela (ex.: no cache, de versões anteriores).
func (s *Store) MigrateFavoriteStickerFiles() (int, error) {
	if s.stickerFolder() == "" {
		return 0, nil
	}
	rows, err := s.r.Query(`SELECT key, path FROM sticker_favs WHERE path <> ''`)
	if err != nil {
		return 0, err
	}
	type kp struct{ key, path string }
	var todo []kp
	for rows.Next() {
		var x kp
		if err := rows.Scan(&x.key, &x.path); err != nil {
			rows.Close()
			return 0, err
		}
		if !s.isKeptSticker(x.path) {
			todo = append(todo, x)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	n := 0
	for _, x := range todo {
		if _, err := os.Stat(x.path); err != nil {
			continue // o arquivo já sumiu: será baixado de novo quando pedido
		}
		if _, err := s.KeepFavoriteStickerFile(x.key, x.path); err == nil {
			n++
		}
	}
	return n, nil
}

// --- recentes informadas pelo celular -----------------------------------------------------

const phoneCols = `key, ts, weight, mime, width, height, animated, lottie, media_meta`

func scanPhone(sc interface{ Scan(...any) error }) (model.Sticker, error) {
	var s model.Sticker
	err := sc.Scan(&s.Key, &s.TS, &s.Uses, &s.Mime, &s.Width, &s.Height, &s.Animated, &s.Lottie, &s.Meta)
	s.Phone = true
	return s, err
}

func (s *Store) PutPhoneStickers(ss []model.Sticker) error {
	if len(ss) == 0 {
		return nil
	}
	return s.tx(func(tx *sql.Tx) error {
		st, err := tx.Prepare(`INSERT OR REPLACE INTO sticker_phone(` + phoneCols + `) VALUES (?,?,?,?,?,?,?,?,?)`)
		if err != nil {
			return err
		}
		defer st.Close()
		for _, x := range ss {
			if _, err := st.Exec(x.Key, x.TS, x.Uses, x.Mime, x.Width, x.Height, b2i(x.Animated), b2i(x.Lottie), blob(x.Meta)); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) PhoneStickers(limit int) ([]model.Sticker, error) {
	if limit <= 0 {
		limit = 500
	}
	rows, err := s.r.Query(`SELECT `+phoneCols+` FROM sticker_phone ORDER BY ts DESC, key LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Sticker
	for rows.Next() {
		x, err := scanPhone(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// PhoneSticker devolve (nil, nil) se a chave não está entre as recentes do celular.
func (s *Store) PhoneSticker(key string) (*model.Sticker, error) {
	x, err := scanPhone(s.r.QueryRow(`SELECT `+phoneCols+` FROM sticker_phone WHERE key = ?`, key))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &x, nil
}

// ClearStickers apaga favoritas, recentes do celular e a pasta permanente (troca de conta).
func (s *Store) ClearStickers() error {
	err := s.tx(func(tx *sql.Tx) error {
		_, err := tx.Exec(`DELETE FROM sticker_favs; DELETE FROM sticker_phone;`)
		return err
	})
	if err == nil {
		if dir := s.stickerFolder(); dir != "" {
			err = os.RemoveAll(dir)
		}
	}
	return err
}
