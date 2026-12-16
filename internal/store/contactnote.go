package store

import (
	"database/sql"
	"errors"

	"whats-go/internal/model"
)

// Notas sobre o contato (model.ContactNoteStore). Uma linha por conversa; text "" com remote
// diferente de 0 guarda só a marca da última nota recebida do celular (apagada aqui), para a
// mesma versão não voltar numa reconexão.

func (s *Store) ContactNote(chatJID string) (*model.ContactNote, error) {
	n := model.ContactNote{ChatJID: chatJID}
	err := s.r.QueryRow(`SELECT text, updated, hidden FROM contact_notes WHERE chat_jid = ? AND text <> ''`, chatJID).
		Scan(&n.Text, &n.Updated, &n.Hidden)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &n, nil
}

func (s *Store) SetContactNote(chatJID, text string, ts int64) (changed bool, err error) {
	text = model.CleanContactNote(text)
	err = s.tx(func(tx *sql.Tx) (e error) {
		changed, e = putNote(tx, chatJID, text, ts, nil)
		return e
	})
	return changed, err
}

func (s *Store) HideContactNoteBar(chatJID string) error {
	_, err := s.w.Exec(`UPDATE contact_notes SET hidden = 1 WHERE chat_jid = ?`, chatJID)
	return err
}

func (s *Store) PutRemoteContactNote(chatJID, text string, deleted bool, ts, mark int64) (changed bool, err error) {
	if deleted {
		text = ""
	}
	text = model.CleanContactNote(text)
	err = s.tx(func(tx *sql.Tx) error {
		var old int64
		e := tx.QueryRow(`SELECT remote FROM contact_notes WHERE chat_jid = ?`, chatJID).Scan(&old)
		if e != nil && !errors.Is(e, sql.ErrNoRows) {
			return e
		}
		if e == nil && old == mark {
			return nil // a mesma versão de novo: mantém o que foi editado aqui
		}
		changed, e = putNote(tx, chatJID, text, ts, &mark)
		return e
	})
	return changed, err
}

// putNote grava o texto ("" apaga) e, com mark, a marca da versão do celular.
func putNote(tx *sql.Tx, chatJID, text string, ts int64, mark *int64) (bool, error) {
	var cur string
	var remote int64
	err := tx.QueryRow(`SELECT text, remote FROM contact_notes WHERE chat_jid = ?`, chatJID).Scan(&cur, &remote)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	if mark != nil {
		remote = *mark
	}
	changed := cur != text
	switch {
	case text == "" && remote == 0:
		_, err = tx.Exec(`DELETE FROM contact_notes WHERE chat_jid = ?`, chatJID)
	case !changed:
		_, err = tx.Exec(`UPDATE contact_notes SET remote = ? WHERE chat_jid = ?`, remote, chatJID)
	default:
		// texto novo: a linha na conversa volta a aparecer
		_, err = tx.Exec(`INSERT INTO contact_notes(chat_jid, text, updated, hidden, remote) VALUES (?, ?, ?, 0, ?)
			ON CONFLICT(chat_jid) DO UPDATE SET text = excluded.text, updated = excluded.updated, hidden = 0,
			remote = excluded.remote`, chatJID, text, ts, remote)
	}
	return changed, err
}

func (s *Store) ClearContactNotes() error {
	_, err := s.w.Exec(`DELETE FROM contact_notes`)
	return err
}
