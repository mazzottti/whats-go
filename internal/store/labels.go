package store

import (
	"database/sql"
	"strconv"

	"whats-go/internal/model"
)

// Etiquetas das conversas (model.LabelStore). Apagar a conversa apaga as marcações dela
// (gatilho chats_ad_labels).

var _ model.LabelStore = (*Store)(nil)

// setLabelLast guarda o maior id já reservado: um id apagado não volta a ser usado.
const setLabelLast = "labels_last_id"

const labelOrder = ` ORDER BY l.ord, CAST(l.id AS INTEGER), l.id`

func (s *Store) Labels() ([]model.Label, error) {
	rows, err := s.r.Query(`SELECT l.id, l.name, l.color, l.kind, l.ord,
		(SELECT count(*) FROM chat_labels cl JOIN chats c ON c.jid = cl.chat_jid WHERE cl.label_id = l.id)
		FROM labels l WHERE NOT l.hidden` + labelOrder)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Label
	for rows.Next() {
		var l model.Label
		if err := rows.Scan(&l.ID, &l.Name, &l.Color, &l.Kind, &l.Order, &l.Count); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func (s *Store) ChatLabels() (map[string][]string, error) {
	rows, err := s.r.Query(`SELECT cl.chat_jid, cl.label_id FROM chat_labels cl
		JOIN labels l ON l.id = cl.label_id AND NOT l.hidden` + labelOrder)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var jid, id string
		if err := rows.Scan(&jid, &id); err != nil {
			return nil, err
		}
		out[jid] = append(out[jid], id)
	}
	return out, rows.Err()
}

func (s *Store) PutLabel(l model.Label, hidden bool) error {
	_, err := s.w.Exec(`INSERT INTO labels(id, name, color, kind, ord, hidden) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET name = excluded.name, color = excluded.color, kind = excluded.kind,
		ord = excluded.ord, hidden = excluded.hidden`, l.ID, l.Name, l.Color, l.Kind, l.Order, b2i(hidden))
	return err
}

func (s *Store) NewLabelID() (string, error) {
	var id string
	err := s.tx(func(tx *sql.Tx) error {
		var max int64
		if err := tx.QueryRow(`SELECT COALESCE(MAX(CAST(id AS INTEGER)), 0) FROM labels`).Scan(&max); err != nil {
			return err
		}
		var last string
		if err := tx.QueryRow(`SELECT value FROM settings WHERE key = ?`, setLabelLast).Scan(&last); err != nil && err != sql.ErrNoRows {
			return err
		}
		if n, _ := strconv.ParseInt(last, 10, 64); n > max {
			max = n
		}
		id = strconv.FormatInt(max+1, 10)
		_, err := tx.Exec(`INSERT INTO settings(key, value) VALUES (?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value`, setLabelLast, id)
		return err
	})
	return id, err
}

func (s *Store) DeleteLabel(id string) error {
	return s.tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM chat_labels WHERE label_id = ?`, id); err != nil {
			return err
		}
		_, err := tx.Exec(`DELETE FROM labels WHERE id = ?`, id)
		return err
	})
}

func (s *Store) SetChatLabel(chatJID, labelID string, on bool) error {
	q := `DELETE FROM chat_labels WHERE chat_jid = ? AND label_id = ?`
	if on {
		q = `INSERT INTO chat_labels(chat_jid, label_id) VALUES (?, ?) ON CONFLICT DO NOTHING`
	}
	_, err := s.w.Exec(q, chatJID, labelID)
	return err
}

func (s *Store) ClearLabels() error {
	return s.tx(func(tx *sql.Tx) error {
		_, err := tx.Exec(`DELETE FROM chat_labels; DELETE FROM labels; DELETE FROM settings WHERE key = '` + setLabelLast + `'`)
		return err
	})
}
