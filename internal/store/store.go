// Package store implementa model.Store sobre SQLite (github.com/mattn/go-sqlite3).
//
// Busca de mensagens: usa FTS5 quando o binário é compilado com `-tags sqlite_fts5`
// (recomendado); sem a tag cai para LIKE (sem ignorar acentos e mais lento).
package store

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	_ "github.com/mattn/go-sqlite3"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

var _ model.Store = (*Store)(nil)

// Store guarda conversas, mensagens e configurações.
// Uma conexão de escrita (serializa escritas) e um pool pequeno de leitura.
type Store struct {
	w   *sql.DB // única conexão de escrita
	r   *sql.DB // leitura; igual a w para ":memory:"
	fts bool    // FTS5 disponível e índice ativo
	dir string  // pasta do banco (arquivos das anotações); "" em ":memory:"
}

// querier é o que *sql.DB e *sql.Tx têm em comum.
type querier interface {
	Exec(query string, args ...any) (sql.Result, error)
	Query(query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *sql.Row
}

// Open abre (ou cria) o banco em path. ":memory:" serve para testes.
func Open(path string) (*Store, error) {
	// cache_size negativo = KiB por conexão; sem mmap (padrão do mattn é 0).
	common := "_busy_timeout=5000&_foreign_keys=1&_synchronous=NORMAL&_cache_size=-2000"
	mem := path == ":memory:" || strings.Contains(path, "mode=memory")

	w, err := sql.Open("sqlite3", path+"?"+common+"&_journal_mode=WAL&_txlock=immediate")
	if err != nil {
		return nil, err
	}
	w.SetMaxOpenConns(1)
	w.SetMaxIdleConns(1)
	w.SetConnMaxLifetime(0)
	w.SetConnMaxIdleTime(0) // ":memory:" some se a conexão fechar

	s := &Store{w: w, r: w}
	if !mem {
		s.dir = filepath.Dir(path)
		r, err := sql.Open("sqlite3", path+"?"+common+"&_query_only=1")
		if err != nil {
			w.Close()
			return nil, err
		}
		r.SetMaxOpenConns(3)
		r.SetMaxIdleConns(1)
		r.SetConnMaxIdleTime(time.Minute)
		s.r = r
	}
	if err := s.migrate(); err != nil {
		s.Close()
		return nil, fmt.Errorf(i18n.T("store: migração: %w"), err)
	}
	if err := s.setupFTS(); err != nil {
		s.Close()
		return nil, fmt.Errorf("store: fts: %w", err)
	}
	return s, nil
}

// Close fecha as conexões.
func (s *Store) Close() error {
	var err error
	if s.r != s.w {
		err = s.r.Close()
	}
	if e := s.w.Close(); e != nil {
		err = e
	}
	return err
}

// HasFTS informa se a busca de mensagens está usando FTS5.
func (s *Store) HasFTS() bool { return s.fts }

// tx roda fn numa transação na conexão de escrita.
func (s *Store) tx(fn func(tx *sql.Tx) error) error {
	tx, err := s.w.Begin()
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

// --- migrações (PRAGMA user_version) ---

var migrations = []string{
	// v1
	/* i18n: não traduz */ `
CREATE TABLE chats (
	jid          TEXT PRIMARY KEY,
	name         TEXT NOT NULL DEFAULT '',
	name_norm    TEXT NOT NULL DEFAULT '',
	is_group     INTEGER NOT NULL DEFAULT 0,
	last_ts      INTEGER NOT NULL DEFAULT 0,
	last_id      TEXT NOT NULL DEFAULT '',
	last_preview TEXT NOT NULL DEFAULT '',
	last_from_me INTEGER NOT NULL DEFAULT 0,
	last_status  INTEGER NOT NULL DEFAULT 0,
	unread       INTEGER NOT NULL DEFAULT 0,
	pinned       INTEGER NOT NULL DEFAULT 0,
	muted_until  INTEGER NOT NULL DEFAULT 0,
	archived     INTEGER NOT NULL DEFAULT 0,
	avatar_path  TEXT NOT NULL DEFAULT ''
);
CREATE INDEX chats_order ON chats(archived, pinned DESC, last_ts DESC);

-- seq é alias do rowid (estável mesmo após VACUUM).
CREATE TABLE messages (
	seq            INTEGER PRIMARY KEY,
	chat_jid       TEXT NOT NULL,
	id             TEXT NOT NULL,
	sender_jid     TEXT NOT NULL DEFAULT '',
	sender_name    TEXT NOT NULL DEFAULT '',
	from_me        INTEGER NOT NULL DEFAULT 0,
	ts             INTEGER NOT NULL DEFAULT 0,
	type           TEXT NOT NULL DEFAULT 'text',
	text           TEXT NOT NULL DEFAULT '',
	quoted_id      TEXT NOT NULL DEFAULT '',
	quoted_sender  TEXT NOT NULL DEFAULT '',
	quoted_preview TEXT NOT NULL DEFAULT '',
	status         INTEGER NOT NULL DEFAULT 0,
	thumb          BLOB,
	media_meta     BLOB,
	media_path     TEXT NOT NULL DEFAULT '',
	mime           TEXT NOT NULL DEFAULT '',
	file_name      TEXT NOT NULL DEFAULT '',
	file_size      INTEGER NOT NULL DEFAULT 0,
	duration       INTEGER NOT NULL DEFAULT 0,
	width          INTEGER NOT NULL DEFAULT 0,
	height         INTEGER NOT NULL DEFAULT 0,
	waveform       BLOB,
	starred        INTEGER NOT NULL DEFAULT 0,
	edited         INTEGER NOT NULL DEFAULT 0,
	forwarded      INTEGER NOT NULL DEFAULT 0,
	view_once      INTEGER NOT NULL DEFAULT 0,
	mentions       TEXT NOT NULL DEFAULT '', -- JSON []string
	reactions      TEXT NOT NULL DEFAULT '', -- JSON []model.Reaction
	transcript     TEXT NOT NULL DEFAULT '',
	extra          TEXT NOT NULL DEFAULT '',
	UNIQUE (chat_jid, id)
);
CREATE INDEX messages_page ON messages(chat_jid, ts, seq);
CREATE INDEX messages_starred ON messages(ts) WHERE starred = 1;
CREATE INDEX messages_media ON messages(media_path) WHERE media_path <> '';

CREATE TABLE settings (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
) WITHOUT ROWID;
`,
	// v2: figurinhas favoritas e índice das mensagens de figurinha (seletor do compositor)
	`
CREATE TABLE sticker_favs (
	key        TEXT PRIMARY KEY,
	ts         INTEGER NOT NULL DEFAULT 0,
	chat_jid   TEXT NOT NULL DEFAULT '',
	msg_id     TEXT NOT NULL DEFAULT '',
	path       TEXT NOT NULL DEFAULT '',
	thumb      BLOB,
	mime       TEXT NOT NULL DEFAULT '',
	width      INTEGER NOT NULL DEFAULT 0,
	height     INTEGER NOT NULL DEFAULT 0,
	animated   INTEGER NOT NULL DEFAULT 0,
	lottie     INTEGER NOT NULL DEFAULT 0,
	media_meta BLOB,
	phone      INTEGER NOT NULL DEFAULT 0
) WITHOUT ROWID;
CREATE INDEX sticker_favs_ts ON sticker_favs(ts DESC);
CREATE INDEX messages_stickers ON messages(ts DESC) WHERE type = 'sticker';
`,
	// v3: tarefas (tasks.go)
	`
CREATE TABLE tasks (
	id        INTEGER PRIMARY KEY,
	chat_jid  TEXT NOT NULL DEFAULT '',
	msg_id    TEXT NOT NULL DEFAULT '',
	msg_type  TEXT NOT NULL DEFAULT '',
	preview   TEXT NOT NULL DEFAULT '',
	sender    TEXT NOT NULL DEFAULT '',
	chat_name TEXT NOT NULL DEFAULT '',
	msg_ts    INTEGER NOT NULL DEFAULT 0,
	thumb     BLOB,
	comment   TEXT NOT NULL DEFAULT '',
	created   INTEGER NOT NULL DEFAULT 0,
	due       INTEGER NOT NULL DEFAULT 0,
	done      INTEGER NOT NULL DEFAULT 0
);
`,
	// v4: anotações das tarefas (tasks.go)
	`
CREATE TABLE task_notes (
	id      INTEGER PRIMARY KEY,
	task_id INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
	text    TEXT NOT NULL DEFAULT '',
	ts      INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX task_notes_task ON task_notes(task_id, ts);
`,
	// v5: imagem das anotações (só o nome do arquivo, na pasta noteImageDir; tasks.go)
	`
ALTER TABLE task_notes ADD COLUMN image TEXT NOT NULL DEFAULT '';
`,
	// v6: figurinhas recentes informadas pelo celular e índice das minhas/recebidas (stickers.go)
	`
CREATE TABLE sticker_phone (
	key        TEXT PRIMARY KEY,
	ts         INTEGER NOT NULL DEFAULT 0,
	weight     REAL NOT NULL DEFAULT 0,
	mime       TEXT NOT NULL DEFAULT '',
	width      INTEGER NOT NULL DEFAULT 0,
	height     INTEGER NOT NULL DEFAULT 0,
	animated   INTEGER NOT NULL DEFAULT 0,
	lottie     INTEGER NOT NULL DEFAULT 0,
	media_meta BLOB
) WITHOUT ROWID;
CREATE INDEX sticker_phone_ts ON sticker_phone(ts DESC);
CREATE INDEX messages_stickers_from ON messages(from_me, ts DESC) WHERE type = 'sticker';
`,
	// nota sobre o contato (contactnote.go)
	`
CREATE TABLE contact_notes (
	chat_jid TEXT PRIMARY KEY,
	text     TEXT NOT NULL DEFAULT '',
	updated  INTEGER NOT NULL DEFAULT 0,
	hidden   INTEGER NOT NULL DEFAULT 0,
	remote   INTEGER NOT NULL DEFAULT 0
) WITHOUT ROWID;
`,
	pinsMigration, // mensagens fixadas e temporárias guardadas (pins.go)
	// etiquetas e marcações das conversas (labels.go); sem chave estrangeira: a marcação pode
	// chegar do celular antes da etiqueta ou da conversa
	`
CREATE TABLE labels (
	id     TEXT PRIMARY KEY,
	name   TEXT NOT NULL DEFAULT '',
	color  INTEGER NOT NULL DEFAULT 0,
	kind   INTEGER NOT NULL DEFAULT 0,
	ord    INTEGER NOT NULL DEFAULT 0,
	hidden INTEGER NOT NULL DEFAULT 0
) WITHOUT ROWID;
CREATE TABLE chat_labels (
	chat_jid TEXT NOT NULL,
	label_id TEXT NOT NULL,
	PRIMARY KEY (chat_jid, label_id)
) WITHOUT ROWID;
CREATE INDEX chat_labels_label ON chat_labels(label_id);
CREATE TRIGGER chats_ad_labels AFTER DELETE ON chats BEGIN
	DELETE FROM chat_labels WHERE chat_jid = old.jid;
END;
`,
}

func (s *Store) migrate() error {
	var v int
	if err := s.w.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		return err
	}
	for i := v; i < len(migrations); i++ {
		err := s.tx(func(tx *sql.Tx) error {
			if _, err := tx.Exec(migrations[i]); err != nil {
				return err
			}
			_, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, i+1))
			return err
		})
		if err != nil {
			return fmt.Errorf("v%d: %w", i+1, err)
		}
	}
	return nil
}

// --- FTS5 (opcional, depende da build tag sqlite_fts5) ---

const ftsSchema = `
CREATE VIRTUAL TABLE IF NOT EXISTS messages_fts USING fts5(
	text, transcript,
	content='messages', content_rowid='seq',
	tokenize='unicode61 remove_diacritics 2'
);
CREATE TRIGGER messages_fts_ai AFTER INSERT ON messages BEGIN
	INSERT INTO messages_fts(rowid, text, transcript) VALUES (new.seq, new.text, new.transcript);
END;
CREATE TRIGGER messages_fts_ad AFTER DELETE ON messages BEGIN
	INSERT INTO messages_fts(messages_fts, rowid, text, transcript) VALUES ('delete', old.seq, old.text, old.transcript);
END;
CREATE TRIGGER messages_fts_au AFTER UPDATE OF text, transcript ON messages BEGIN
	INSERT INTO messages_fts(messages_fts, rowid, text, transcript) VALUES ('delete', old.seq, old.text, old.transcript);
	INSERT INTO messages_fts(rowid, text, transcript) VALUES (new.seq, new.text, new.transcript);
END;
INSERT INTO messages_fts(messages_fts) VALUES ('rebuild');
`

// setupFTS liga o índice FTS5 se o SQLite embutido suportar. Sem suporte, remove os
// gatilhos (senão as escritas falhariam); ao voltar o suporte, o índice é reconstruído.
func (s *Store) setupFTS() error {
	var avail bool
	if err := s.w.QueryRow(`SELECT sqlite_compileoption_used('ENABLE_FTS5')`).Scan(&avail); err != nil {
		return err
	}
	var trig int
	if err := s.w.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='trigger' AND name LIKE 'messages_fts_%'`).Scan(&trig); err != nil {
		return err
	}
	if !avail {
		if trig > 0 {
			_, err := s.w.Exec(`DROP TRIGGER IF EXISTS messages_fts_ai; DROP TRIGGER IF EXISTS messages_fts_ad; DROP TRIGGER IF EXISTS messages_fts_au;`)
			return err
		}
		return nil
	}
	if trig < 3 {
		err := s.tx(func(tx *sql.Tx) error {
			_, err := tx.Exec(`DROP TRIGGER IF EXISTS messages_fts_ai; DROP TRIGGER IF EXISTS messages_fts_ad; DROP TRIGGER IF EXISTS messages_fts_au;` + ftsSchema)
			return err
		})
		if err != nil {
			return err
		}
	}
	s.fts = true
	return nil
}

// --- configurações ---

// Setting devolve "" quando a chave não existe.
func (s *Store) Setting(key string) (string, error) {
	var v string
	err := s.r.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return v, err
}

func (s *Store) SetSetting(key, value string) error {
	_, err := s.w.Exec(`INSERT INTO settings(key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}
