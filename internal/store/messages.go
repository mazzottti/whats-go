package store

import (
	"database/sql"
	"encoding/json"
	"strings"

	"whats-go/internal/model"
)

const msgCols = `seq, chat_jid, id, sender_jid, sender_name, from_me, ts, type, text,
	quoted_id, quoted_sender, quoted_preview, status, thumb, media_meta, media_path, mime,
	file_name, file_size, duration, width, height, waveform, starred, edited, forwarded,
	view_once, mentions, reactions, transcript, extra`

const msgInsert = `INSERT INTO messages(chat_jid, id, sender_jid, sender_name, from_me, ts, type, text,
	quoted_id, quoted_sender, quoted_preview, status, thumb, media_meta, media_path, mime,
	file_name, file_size, duration, width, height, waveform, starred, edited, forwarded,
	view_once, mentions, reactions, transcript, extra)
	VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
	ON CONFLICT(chat_jid, id) DO NOTHING`

func scanMessage(sc interface{ Scan(...any) error }) (model.Message, error) {
	var m model.Message
	var typ, mentions, reactions string
	var st int
	err := sc.Scan(&m.Seq, &m.ChatJID, &m.ID, &m.SenderJID, &m.SenderName, &m.FromMe, &m.TS, &typ, &m.Text,
		&m.QuotedID, &m.QuotedSender, &m.QuotedPreview, &st, &m.Thumb, &m.MediaMeta, &m.MediaPath, &m.Mime,
		&m.FileName, &m.FileSize, &m.Duration, &m.Width, &m.Height, &m.Waveform, &m.Starred, &m.Edited,
		&m.Forwarded, &m.ViewOnce, &mentions, &reactions, &m.Transcript, &m.Extra)
	if err != nil {
		return m, err
	}
	m.Type = model.MsgType(typ)
	m.Status = model.Status(st)
	if m.ViewOnce {
		m.Thumb = nil // versões antigas gravavam a miniatura da visualização única: nenhuma tela a mostra
	}
	if mentions != "" {
		_ = json.Unmarshal([]byte(mentions), &m.Mentions)
	}
	if reactions != "" {
		_ = json.Unmarshal([]byte(reactions), &m.Reactions)
	}
	return m, nil
}

func queryMessages(q querier, query string, args ...any) ([]model.Message, error) {
	rows, err := q.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Message
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// jsonList serializa listas; vazio vira "".
func jsonList[T any](v []T) string {
	if len(v) == 0 {
		return ""
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func blob(b []byte) any {
	if len(b) == 0 {
		return nil
	}
	return b
}

func msgType(t model.MsgType) string {
	if t == "" {
		return string(model.TypeText)
	}
	return string(t)
}

// insertMessage insere m e preenche m.Seq (também quando já existia).
// ins executa msgInsert (tx.Exec ou stmt preparado).
func insertMessage(q querier, ins func(args ...any) (sql.Result, error), m *model.Message) (bool, error) {
	res, err := ins(m.ChatJID, m.ID, m.SenderJID, m.SenderName, b2i(m.FromMe), m.TS, msgType(m.Type),
		m.Text, m.QuotedID, m.QuotedSender, m.QuotedPreview, int(m.Status), blob(m.Thumb), blob(m.MediaMeta),
		m.MediaPath, m.Mime, m.FileName, m.FileSize, m.Duration, m.Width, m.Height, blob(m.Waveform),
		b2i(m.Starred), b2i(m.Edited), b2i(m.Forwarded), b2i(m.ViewOnce), jsonList(m.Mentions),
		jsonList(m.Reactions), m.Transcript, m.Extra)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n == 1 {
		m.Seq, err = res.LastInsertId()
		return true, err
	}
	err = q.QueryRow(`SELECT seq FROM messages WHERE chat_jid = ? AND id = ?`, m.ChatJID, m.ID).Scan(&m.Seq)
	return false, err
}

// PutMessage insere a mensagem. Se já existia, nada muda (nem a conversa).
// incUnread é ignorado para mensagens próprias (FromMe).
func (s *Store) PutMessage(m *model.Message, bumpChat, incUnread bool) (inserted bool, err error) {
	err = s.tx(func(tx *sql.Tx) error {
		inserted, err = insertMessage(tx, func(a ...any) (sql.Result, error) { return tx.Exec(msgInsert, a...) }, m)
		if err != nil || !inserted {
			return err
		}
		incUnread = incUnread && !m.FromMe
		if !bumpChat && !incUnread {
			return nil
		}
		if err := ensureChat(tx, m.ChatJID, isGroupJID(m.ChatJID)); err != nil {
			return err
		}
		if bumpChat {
			_, err := tx.Exec(`UPDATE chats SET last_ts = ?, last_id = ?, last_preview = ?, last_from_me = ?,
				last_status = ? WHERE jid = ? AND ? >= last_ts`,
				m.TS, m.ID, Preview(m), b2i(m.FromMe), int(m.Status), m.ChatJID, m.TS)
			if err != nil {
				return err
			}
		}
		if incUnread {
			// -1 (marcada manualmente) vira 1.
			_, err := tx.Exec(`UPDATE chats SET unread = CASE WHEN unread < 0 THEN 1 ELSE unread + 1 END
				WHERE jid = ?`, m.ChatJID)
			return err
		}
		return nil
	})
	return inserted, err
}

// PutMessages insere em lote numa transação, ignorando duplicadas. Preenche Seq.
func (s *Store) PutMessages(ms []*model.Message) error {
	if len(ms) == 0 {
		return nil
	}
	return s.tx(func(tx *sql.Tx) error {
		st, err := tx.Prepare(msgInsert)
		if err != nil {
			return err
		}
		defer st.Close()
		for _, m := range ms {
			if _, err := insertMessage(tx, st.Exec, m); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) Message(chatJID, id string) (*model.Message, error) {
	m, err := scanMessage(s.r.QueryRow(`SELECT `+msgCols+` FROM messages WHERE chat_jid = ? AND id = ?`, chatJID, id))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &m, nil
}

// MessagesBefore: até limit mensagens anteriores ao cursor (nil = as últimas), em ordem crescente.
func (s *Store) MessagesBefore(chatJID string, before *model.Cursor, limit int) ([]model.Message, error) {
	var ms []model.Message
	var err error
	if before == nil {
		ms, err = queryMessages(s.r, `SELECT `+msgCols+` FROM messages WHERE chat_jid = ?
			ORDER BY ts DESC, seq DESC LIMIT ?`, chatJID, limit)
	} else {
		ms, err = queryMessages(s.r, `SELECT `+msgCols+` FROM messages WHERE chat_jid = ?
			AND (ts < ? OR (ts = ? AND seq < ?)) ORDER BY ts DESC, seq DESC LIMIT ?`,
			chatJID, before.TS, before.TS, before.Seq, limit)
	}
	if err != nil {
		return nil, err
	}
	for i, j := 0, len(ms)-1; i < j; i, j = i+1, j-1 {
		ms[i], ms[j] = ms[j], ms[i]
	}
	return ms, nil
}

// FirstUnread devolve a primeira não lida de uma conversa com unread não lidas: a
// unread-ésima mensagem, contando do fim, entre as que contam no contador (de outros, sem
// sistema nem apagadas; o mesmo critério de wa.countsAsUnread). Com o contador maior que
// o histórico local, devolve a mais antiga que conta. nil se nenhuma conta (ou unread <= 0).
// Uma consulta pelo índice (chat_jid, ts, seq), sem trazer as mensagens para a memória.
func (s *Store) FirstUnread(chatJID string, unread int) (*model.Message, error) {
	if unread <= 0 {
		return nil, nil
	}
	const counts = `chat_jid = ? AND from_me = 0 AND type NOT IN (?, ?)`
	sys, rev := string(model.TypeSystem), string(model.TypeRevoked)
	ms, err := queryMessages(s.r, `SELECT `+msgCols+` FROM messages WHERE `+counts+`
		ORDER BY ts DESC, seq DESC LIMIT 1 OFFSET ?`, chatJID, sys, rev, unread-1)
	if err == nil && len(ms) == 0 {
		ms, err = queryMessages(s.r, `SELECT `+msgCols+` FROM messages WHERE `+counts+`
			ORDER BY ts, seq LIMIT 1`, chatJID, sys, rev)
	}
	if err != nil || len(ms) == 0 {
		return nil, err
	}
	return &ms[0], nil
}

// MessagesAfter: até limit mensagens posteriores ao cursor, em ordem crescente.
func (s *Store) MessagesAfter(chatJID string, after model.Cursor, limit int) ([]model.Message, error) {
	return queryMessages(s.r, `SELECT `+msgCols+` FROM messages WHERE chat_jid = ?
		AND (ts > ? OR (ts = ? AND seq > ?)) ORDER BY ts, seq LIMIT ?`,
		chatJID, after.TS, after.TS, after.Seq, limit)
}

// UpdateMessage regrava os campos mutáveis. Não muda chave, seq, ts, from_me nem remetente.
// Se for a última mensagem da conversa, atualiza a prévia.
func (s *Store) UpdateMessage(m *model.Message) error {
	return s.tx(func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE messages SET sender_name = ?, type = ?, text = ?, quoted_id = ?,
			quoted_sender = ?, quoted_preview = ?, status = ?, thumb = ?, media_meta = ?, media_path = ?,
			mime = ?, file_name = ?, file_size = ?, duration = ?, width = ?, height = ?, waveform = ?,
			starred = ?, edited = ?, forwarded = ?, view_once = ?, mentions = ?, reactions = ?,
			transcript = ?, extra = ? WHERE chat_jid = ? AND id = ?`,
			m.SenderName, msgType(m.Type), m.Text, m.QuotedID, m.QuotedSender, m.QuotedPreview, int(m.Status),
			blob(m.Thumb), blob(m.MediaMeta), m.MediaPath, m.Mime, m.FileName, m.FileSize, m.Duration,
			m.Width, m.Height, blob(m.Waveform), b2i(m.Starred), b2i(m.Edited), b2i(m.Forwarded),
			b2i(m.ViewOnce), jsonList(m.Mentions), jsonList(m.Reactions), m.Transcript, m.Extra,
			m.ChatJID, m.ID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil
		}
		_, err = tx.Exec(`UPDATE chats SET last_preview = ?, last_status = ? WHERE jid = ? AND last_id = ?`,
			Preview(m), int(m.Status), m.ChatJID, m.ID)
		return err
	})
}

// SetStatus só sobe o status; StatusError sempre vale (se já não for erro).
func (s *Store) SetStatus(chatJID, id string, st model.Status) (changed bool, err error) {
	err = s.tx(func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE messages SET status = ?1 WHERE chat_jid = ?2 AND id = ?3
			AND (status < ?1 OR (?1 = -1 AND status <> -1))`, int(st), chatJID, id)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		if changed = n > 0; !changed {
			return nil
		}
		_, err = tx.Exec(`UPDATE chats SET last_status = ? WHERE jid = ? AND last_id = ?`, int(st), chatJID, id)
		return err
	})
	return changed, err
}

func (s *Store) SetMediaPath(chatJID, id, path string) error {
	_, err := s.w.Exec(`UPDATE messages SET media_path = ? WHERE chat_jid = ? AND id = ?`, path, chatJID, id)
	return err
}

func (s *Store) SetTranscript(chatJID, id, text string) error {
	_, err := s.w.Exec(`UPDATE messages SET transcript = ? WHERE chat_jid = ? AND id = ?`, text, chatJID, id)
	return err
}

func (s *Store) SetStarred(chatJID, id string, starred bool) error {
	_, err := s.w.Exec(`UPDATE messages SET starred = ? WHERE chat_jid = ? AND id = ?`, b2i(starred), chatJID, id)
	return err
}

// SetReaction define (ou troca) a reação de sender; emoji "" remove.
func (s *Store) SetReaction(chatJID, id, senderJID, emoji string) error {
	return s.tx(func(tx *sql.Tx) error {
		var raw string
		err := tx.QueryRow(`SELECT reactions FROM messages WHERE chat_jid = ? AND id = ?`, chatJID, id).Scan(&raw)
		if err == sql.ErrNoRows {
			return nil
		}
		if err != nil {
			return err
		}
		var rs []model.Reaction
		if raw != "" {
			_ = json.Unmarshal([]byte(raw), &rs)
		}
		out := rs[:0]
		found := false
		for _, r := range rs {
			if r.SenderJID != senderJID {
				out = append(out, r)
				continue
			}
			if emoji != "" && !found {
				r.Emoji = emoji
				out = append(out, r)
				found = true
			}
		}
		if emoji != "" && !found {
			out = append(out, model.Reaction{SenderJID: senderJID, Emoji: emoji})
		}
		_, err = tx.Exec(`UPDATE messages SET reactions = ? WHERE chat_jid = ? AND id = ?`, jsonList(out), chatJID, id)
		return err
	})
}

// DeleteMessage apaga a mensagem; se era a última da conversa, recalcula a prévia.
func (s *Store) DeleteMessage(chatJID, id string) error {
	return s.tx(func(tx *sql.Tx) error {
		res, err := tx.Exec(`DELETE FROM messages WHERE chat_jid = ? AND id = ?`, chatJID, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil
		}
		var last int
		err = tx.QueryRow(`SELECT count(*) FROM chats WHERE jid = ? AND last_id = ?`, chatJID, id).Scan(&last)
		if err != nil || last == 0 {
			return err
		}
		return recalcChat(tx, chatJID)
	})
}

// Starred devolve as mensagens favoritas, mais recentes primeiro. chatJID "" = todas as conversas.
func (s *Store) Starred(chatJID string, limit int) ([]model.Message, error) {
	if chatJID != "" {
		return queryMessages(s.r, `SELECT `+msgCols+` FROM messages WHERE starred = 1 AND chat_jid = ?
			ORDER BY ts DESC, seq DESC LIMIT ?`, chatJID, limit)
	}
	return queryMessages(s.r, `SELECT `+msgCols+` FROM messages WHERE starred = 1
		ORDER BY ts DESC, seq DESC LIMIT ?`, limit)
}

// SearchMessages busca no texto e na transcrição. Mais recentes primeiro.
func (s *Store) SearchMessages(q, chatJID string, limit int) ([]model.Message, error) {
	q = strings.TrimSpace(q)
	if q == "" {
		return nil, nil
	}
	if s.fts {
		mq := ftsQuery(q)
		if mq == "" {
			return nil, nil
		}
		query := `SELECT ` + prefixCols("m.") + ` FROM messages_fts f JOIN messages m ON m.seq = f.rowid
			WHERE messages_fts MATCH ?`
		args := []any{mq}
		if chatJID != "" {
			query += ` AND m.chat_jid = ?`
			args = append(args, chatJID)
		}
		query += ` ORDER BY m.ts DESC, m.seq DESC LIMIT ?`
		return queryMessages(s.r, query, append(args, limit)...)
	}
	// Sem FTS5: LIKE (caixa ignorada só em ASCII; acentos não).
	pat := "%" + escapeLike(q) + "%"
	query := `SELECT ` + msgCols + ` FROM messages WHERE (text LIKE ? ESCAPE '\' OR transcript LIKE ? ESCAPE '\')`
	args := []any{pat, pat}
	if chatJID != "" {
		query += ` AND chat_jid = ?`
		args = append(args, chatJID)
	}
	query += ` ORDER BY ts DESC, seq DESC LIMIT ?`
	return queryMessages(s.r, query, append(args, limit)...)
}

// ftsQuery transforma o texto do usuário em termos por prefixo, todos obrigatórios.
func ftsQuery(q string) string {
	var parts []string
	for _, w := range strings.Fields(q) {
		w = strings.ReplaceAll(w, `"`, `""`)
		parts = append(parts, `"`+w+`"*`)
	}
	return strings.Join(parts, " ")
}

func prefixCols(p string) string {
	cols := strings.Split(msgCols, ",")
	for i, c := range cols {
		cols[i] = p + strings.TrimSpace(c)
	}
	return strings.Join(cols, ", ")
}

// ClearMediaPaths zera media_path das mensagens (e o caminho das figurinhas favoritas)
// que apontam para os arquivos dados.
func (s *Store) ClearMediaPaths(paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	return s.tx(func(tx *sql.Tx) error {
		st, err := tx.Prepare(`UPDATE messages SET media_path = '' WHERE media_path = ?`)
		if err != nil {
			return err
		}
		defer st.Close()
		fav, err := tx.Prepare(`UPDATE sticker_favs SET path = '' WHERE path = ?`)
		if err != nil {
			return err
		}
		defer fav.Close()
		for _, p := range paths {
			if p == "" {
				continue
			}
			if _, err := st.Exec(p); err != nil {
				return err
			}
			if _, err := fav.Exec(p); err != nil {
				return err
			}
		}
		return nil
	})
}
