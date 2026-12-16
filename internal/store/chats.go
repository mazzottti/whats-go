package store

import (
	"database/sql"
	"strings"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

const chatCols = `jid, name, is_group, last_ts, last_preview, last_from_me, last_status,
	unread, pinned, muted_until, archived, avatar_path,
	COALESCE((SELECT type || char(10) || CASE WHEN chats.is_group AND NOT from_me
		THEN sender_jid || char(10) || sender_name ELSE '' END FROM messages
		WHERE chat_jid = chats.jid AND id = chats.last_id), '')`

const chatOrder = ` ORDER BY pinned DESC, last_ts DESC, jid`

func scanChat(sc interface{ Scan(...any) error }) (model.Chat, error) {
	var c model.Chat
	var st int
	var last string // "tipo\njid\nnome" da última mensagem; jid e nome só se recebida em grupo
	err := sc.Scan(&c.JID, &c.Name, &c.IsGroup, &c.LastTS, &c.LastPreview, &c.LastFromMe, &st,
		&c.Unread, &c.Pinned, &c.MutedUntil, &c.Archived, &c.AvatarPath, &last)
	c.LastStatus = model.Status(st)
	if c.Name == "Você" { // a conversa com o próprio número é gravada com este nome
		c.Name = i18n.T(c.Name)
	}
	typ, sender, _ := strings.Cut(last, "\n")
	c.LastSender, c.LastSenderName, _ = strings.Cut(sender, "\n")
	// a prévia é gravada em português; texto escrito pela pessoa não passa pela tradução
	switch model.MsgType(typ) {
	case "", model.TypeText:
	case model.TypeSystem, model.TypeUnsupported:
		c.LastPreview = i18n.Stored(c.LastPreview)
	default:
		c.LastPreview = i18n.StoredLabel(c.LastPreview)
	}
	return c, err
}

func queryChats(q querier, query string, args ...any) ([]model.Chat, error) {
	rows, err := q.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Chat
	for rows.Next() {
		c, err := scanChat(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// Chats devolve as conversas: fixadas primeiro, depois last_ts desc.
func (s *Store) Chats(archived bool) ([]model.Chat, error) {
	return queryChats(s.r, `SELECT `+chatCols+` FROM chats WHERE archived = ?`+chatOrder, b2i(archived))
}

func (s *Store) Chat(jid string) (*model.Chat, error) {
	c, err := scanChat(s.r.QueryRow(`SELECT `+chatCols+` FROM chats WHERE jid = ?`, jid))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

func isGroupJID(jid string) bool { return strings.HasSuffix(jid, "@g.us") }

// ensureChat cria a conversa se não existir (sem nome).
func ensureChat(q querier, jid string, isGroup bool) error {
	_, err := q.Exec(`INSERT INTO chats(jid, is_group) VALUES (?, ?) ON CONFLICT(jid) DO NOTHING`, jid, b2i(isGroup))
	return err
}

func (s *Store) EnsureChat(jid, name string, isGroup bool) error {
	return s.tx(func(tx *sql.Tx) error {
		if err := ensureChat(tx, jid, isGroup); err != nil {
			return err
		}
		if name == "" {
			return nil
		}
		_, err := tx.Exec(`UPDATE chats SET name = ?, name_norm = ? WHERE jid = ?`, name, normalize(name), jid)
		return err
	})
}

// SetChatName não cria a conversa se ela não existir.
func (s *Store) SetChatName(jid, name string) error {
	_, err := s.w.Exec(`UPDATE chats SET name = ?, name_norm = ? WHERE jid = ?`, name, normalize(name), jid)
	return err
}

func (s *Store) SetChatFlags(jid string, pinned *bool, mutedUntil *int64, archived *bool) error {
	var sets []string
	var args []any
	if pinned != nil {
		sets = append(sets, "pinned = ?")
		args = append(args, b2i(*pinned))
	}
	if mutedUntil != nil {
		sets = append(sets, "muted_until = ?")
		args = append(args, *mutedUntil)
	}
	if archived != nil {
		sets = append(sets, "archived = ?")
		args = append(args, b2i(*archived))
	}
	if len(sets) == 0 {
		return nil
	}
	args = append(args, jid)
	_, err := s.w.Exec(`UPDATE chats SET `+strings.Join(sets, ", ")+` WHERE jid = ?`, args...)
	return err
}

func (s *Store) SetChatAvatar(jid, path string) error {
	_, err := s.w.Exec(`UPDATE chats SET avatar_path = ? WHERE jid = ?`, path, jid)
	return err
}

func (s *Store) SetUnread(jid string, n int) error {
	_, err := s.w.Exec(`UPDATE chats SET unread = ? WHERE jid = ?`, n, jid)
	return err
}

func (s *Store) DeleteChat(jid string) error {
	return s.tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM messages WHERE chat_jid = ?`, jid); err != nil {
			return err
		}
		_, err := tx.Exec(`DELETE FROM chats WHERE jid = ?`, jid)
		return err
	})
}

// ClearChat apaga as mensagens, zera não lidas e a prévia; a conversa fica na lista
// na mesma posição (last_ts mantido).
func (s *Store) ClearChat(jid string) error {
	return s.tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM messages WHERE chat_jid = ?`, jid); err != nil {
			return err
		}
		_, err := tx.Exec(`UPDATE chats SET unread = 0, last_id = '', last_preview = '',
			last_from_me = 0, last_status = 0 WHERE jid = ?`, jid)
		return err
	})
}

// SearchChats busca no nome (sem caixa/acentos) e no JID (número), incluindo arquivadas.
func (s *Store) SearchChats(q string) ([]model.Chat, error) {
	q = strings.TrimSpace(q)
	if q == "" {
		return nil, nil
	}
	pat := "%" + escapeLike(normalize(q)) + "%"
	return queryChats(s.r, `SELECT `+chatCols+` FROM chats
		WHERE name_norm LIKE ? ESCAPE '\' OR jid LIKE ? ESCAPE '\'`+chatOrder, pat, pat)
}

// setLast grava last_* da conversa a partir de m.
func setLast(q querier, m *model.Message) error {
	_, err := q.Exec(`UPDATE chats SET last_ts = ?, last_id = ?, last_preview = ?, last_from_me = ?,
		last_status = ? WHERE jid = ?`, m.TS, m.ID, Preview(m), b2i(m.FromMe), int(m.Status), m.ChatJID)
	return err
}

// recalcChat recalcula last_* pela mensagem mais recente. Sem mensagens, limpa a
// prévia e mantém last_ts (a conversa não pula de posição).
func recalcChat(q querier, jid string) error {
	m, err := scanMessage(q.QueryRow(`SELECT `+msgCols+` FROM messages WHERE chat_jid = ?
		ORDER BY ts DESC, seq DESC LIMIT 1`, jid))
	if err == sql.ErrNoRows {
		_, err = q.Exec(`UPDATE chats SET last_id = '', last_preview = '', last_from_me = 0,
			last_status = 0 WHERE jid = ?`, jid)
		return err
	}
	if err != nil {
		return err
	}
	return setLast(q, &m)
}

func (s *Store) RecalcChat(jid string) error {
	return s.tx(func(tx *sql.Tx) error { return recalcChat(tx, jid) })
}
