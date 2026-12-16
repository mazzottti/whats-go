package store

import (
	"database/sql"
	"time"

	"whats-go/internal/model"
)

var _ model.PinStore = (*Store)(nil)

// Mensagens fixadas e temporárias guardadas, em tabelas próprias. As linhas somem junto
// com a mensagem (apagar para mim, limpar ou apagar a conversa); apagar para todos tira a
// fixação. Uma mensagem temporária só ganha linha em msg_keep: nada muda em messages.
const pinsMigration = `
CREATE TABLE msg_pins (
	chat_jid TEXT NOT NULL,
	msg_id   TEXT NOT NULL,
	by_jid   TEXT NOT NULL DEFAULT '',
	ts       INTEGER NOT NULL DEFAULT 0,
	until    INTEGER NOT NULL DEFAULT 0,
	pinned   INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (chat_jid, msg_id)
) WITHOUT ROWID;
CREATE TABLE msg_keep (
	chat_jid TEXT NOT NULL,
	msg_id   TEXT NOT NULL,
	by_jid   TEXT NOT NULL DEFAULT '',
	ts       INTEGER NOT NULL DEFAULT 0,
	kept     INTEGER NOT NULL DEFAULT 0,
	locked   INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (chat_jid, msg_id)
) WITHOUT ROWID;
CREATE TRIGGER msg_extra_del AFTER DELETE ON messages BEGIN
	DELETE FROM msg_pins WHERE chat_jid = old.chat_jid AND msg_id = old.id;
	DELETE FROM msg_keep WHERE chat_jid = old.chat_jid AND msg_id = old.id;
END;
CREATE TRIGGER msg_pins_revoked AFTER UPDATE OF type ON messages WHEN new.type = 'revoked' BEGIN
	DELETE FROM msg_pins WHERE chat_jid = new.chat_jid AND msg_id = new.id;
END;
`

const pinCols = `chat_jid, msg_id, by_jid, ts, until, pinned`

func scanPins(rows *sql.Rows, err error) ([]model.Pin, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Pin
	for rows.Next() {
		var p model.Pin
		if err := rows.Scan(&p.ChatJID, &p.MsgID, &p.By, &p.TS, &p.Until, &p.Pinned); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func putPin(q querier, p *model.Pin) error {
	until := p.Until
	if !p.Pinned {
		until = 0
	}
	_, err := q.Exec(`INSERT INTO msg_pins(`+pinCols+`) VALUES (?,?,?,?,?,?)
		ON CONFLICT(chat_jid, msg_id) DO UPDATE SET by_jid = excluded.by_jid, ts = excluded.ts,
		until = excluded.until, pinned = excluded.pinned`,
		p.ChatJID, p.MsgID, p.By, p.TS, until, b2i(p.Pinned))
	return err
}

// ApplyPin: ver model.PinStore.
func (s *Store) ApplyPin(p model.Pin) (changed bool, err error) {
	err = s.tx(func(tx *sql.Tx) error {
		var old model.Pin
		e := tx.QueryRow(`SELECT by_jid, ts, until, pinned FROM msg_pins WHERE chat_jid = ? AND msg_id = ?`,
			p.ChatJID, p.MsgID).Scan(&old.By, &old.TS, &old.Until, &old.Pinned)
		switch {
		case e == sql.ErrNoRows:
		case e != nil:
			return e
		case p.TS < old.TS:
			return nil // ação mais velha que a gravada
		case old.Pinned == p.Pinned && (!p.Pinned || old.Until == p.Until):
			return nil
		}
		if err := putPin(tx, &p); err != nil {
			return err
		}
		changed = true
		if !p.Pinned {
			return nil
		}
		// a partir da quarta, a mais antiga deixa de estar fixada
		_, err := tx.Exec(`UPDATE msg_pins SET pinned = 0, until = 0 WHERE chat_jid = ? AND pinned = 1 AND msg_id NOT IN
			(SELECT msg_id FROM msg_pins WHERE chat_jid = ? AND pinned = 1 AND until > ? ORDER BY ts DESC LIMIT ?)`,
			p.ChatJID, p.ChatJID, time.Now().Unix(), model.MaxPins)
		return err
	})
	return changed, err
}

// PinRows: ver model.PinStore.
func (s *Store) PinRows(chatJID string) ([]model.Pin, error) {
	return scanPins(s.r.Query(`SELECT `+pinCols+` FROM msg_pins WHERE chat_jid = ?`, chatJID))
}

// RestorePins troca as linhas da conversa por rows (as de PinRows antes da ação).
func (s *Store) RestorePins(chatJID string, rows []model.Pin) error {
	return s.tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM msg_pins WHERE chat_jid = ?`, chatJID); err != nil {
			return err
		}
		for i := range rows {
			if rows[i].ChatJID != chatJID {
				continue
			}
			if err := putPin(tx, &rows[i]); err != nil {
				return err
			}
		}
		return nil
	})
}

// Pins: ver model.PinStore.
func (s *Store) Pins(chatJID string, now int64) ([]model.Pin, error) {
	return scanPins(s.r.Query(`SELECT p.chat_jid, p.msg_id, p.by_jid, p.ts, p.until, p.pinned
		FROM msg_pins p JOIN messages m ON m.chat_jid = p.chat_jid AND m.id = p.msg_id
		WHERE p.chat_jid = ? AND p.pinned = 1 AND p.until > ? AND m.type <> 'revoked'
		ORDER BY p.ts DESC LIMIT ?`, chatJID, now, model.MaxPins))
}

// MarkEphemeral: ver model.PinStore.
func (s *Store) MarkEphemeral(chatJID, msgID string) error {
	_, err := s.w.Exec(`INSERT INTO msg_keep(chat_jid, msg_id) VALUES (?, ?) ON CONFLICT DO NOTHING`, chatJID, msgID)
	return err
}

// KeepOf: ver model.PinStore.
func (s *Store) KeepOf(chatJID, msgID string) (*model.Keep, error) {
	k := model.Keep{ChatJID: chatJID, MsgID: msgID}
	err := s.r.QueryRow(`SELECT by_jid, ts, kept, locked FROM msg_keep WHERE chat_jid = ? AND msg_id = ?`,
		chatJID, msgID).Scan(&k.By, &k.TS, &k.Kept, &k.Locked)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &k, nil
}

// ApplyKeep: ver model.PinStore.
func (s *Store) ApplyKeep(k model.Keep, force bool) (changed bool, err error) {
	err = s.tx(func(tx *sql.Tx) error {
		var old model.Keep
		e := tx.QueryRow(`SELECT by_jid, ts, kept, locked FROM msg_keep WHERE chat_jid = ? AND msg_id = ?`,
			k.ChatJID, k.MsgID).Scan(&old.By, &old.TS, &old.Kept, &old.Locked)
		switch {
		case e == sql.ErrNoRows:
		case e != nil:
			return e
		case force:
		case k.TS < old.TS:
			return nil
		case old.By == k.By && old.TS == k.TS && old.Kept == k.Kept && old.Locked == k.Locked:
			return nil
		}
		_, err := tx.Exec(`INSERT INTO msg_keep(chat_jid, msg_id, by_jid, ts, kept, locked) VALUES (?,?,?,?,?,?)
			ON CONFLICT(chat_jid, msg_id) DO UPDATE SET by_jid = excluded.by_jid, ts = excluded.ts,
			kept = excluded.kept, locked = excluded.locked`,
			k.ChatJID, k.MsgID, k.By, k.TS, b2i(k.Kept), b2i(k.Locked))
		changed = err == nil
		return err
	})
	return changed, err
}

// KeptIDs: ver model.PinStore.
func (s *Store) KeptIDs(chatJID string) ([]string, error) {
	rows, err := s.r.Query(`SELECT msg_id FROM msg_keep WHERE chat_jid = ? AND kept = 1`, chatJID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
