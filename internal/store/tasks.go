package store

import (
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"

	"whats-go/internal/model"
)

const taskCols = `chat_jid, msg_id, msg_type, preview, sender, chat_name, msg_ts, thumb, comment, created, due, done`

// Tasks devolve as tarefas na ordem do painel (ver model.Store).
func (s *Store) Tasks() ([]model.Task, error) {
	// contagem e última anotação na mesma consulta (índice task_notes_task)
	rows, err := s.r.Query(`SELECT id, ` + taskCols + `,
		(SELECT COUNT(*) FROM task_notes n WHERE n.task_id = tasks.id),
		COALESCE((SELECT text FROM task_notes n WHERE n.task_id = tasks.id ORDER BY ts DESC, id DESC LIMIT 1), ''),
		COALESCE((SELECT image <> '' FROM task_notes n WHERE n.task_id = tasks.id ORDER BY ts DESC, id DESC LIMIT 1), 0)
		FROM tasks ORDER BY
		done > 0,
		CASE WHEN done = 0 AND due > 0 THEN due END IS NULL,
		CASE WHEN done = 0 AND due > 0 THEN due END,
		CASE WHEN done > 0 THEN done ELSE created END DESC,
		id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Task
	for rows.Next() {
		var t model.Task
		if err := rows.Scan(&t.ID, &t.ChatJID, &t.MsgID, (*string)(&t.MsgType), &t.Preview, &t.Sender, &t.ChatName,
			&t.MsgTS, &t.Thumb, &t.Comment, &t.Created, &t.Due, &t.Done, &t.Notes, &t.LastNote, &t.LastImage); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// PutTask insere (t.ID == 0, preenche t.ID) ou regrava a tarefa.
func (s *Store) PutTask(t *model.Task) error {
	args := []any{t.ChatJID, t.MsgID, string(t.MsgType), t.Preview, t.Sender, t.ChatName, t.MsgTS, blob(t.Thumb),
		t.Comment, t.Created, t.Due, t.Done}
	if t.ID != 0 {
		_, err := s.w.Exec(`UPDATE tasks SET (`+taskCols+`) = (?,?,?,?,?,?,?,?,?,?,?,?) WHERE id = ?`, append(args, t.ID)...)
		return err
	}
	res, err := s.w.Exec(`INSERT INTO tasks(`+taskCols+`) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`, args...)
	if err != nil {
		return err
	}
	t.ID, err = res.LastInsertId()
	return err
}

// DeleteTask apaga a tarefa; as anotações vão junto (ON DELETE CASCADE) e, depois, os
// arquivos das imagens delas.
func (s *Store) DeleteTask(id int64) error {
	return s.deleteWithImages(`SELECT image FROM task_notes WHERE task_id = ? AND image <> ''`,
		`DELETE FROM tasks WHERE id = ?`, id)
}

func (s *Store) TaskNotes(taskID int64) ([]model.TaskNote, error) {
	rows, err := s.r.Query(`SELECT id, text, ts, image FROM task_notes WHERE task_id = ? ORDER BY ts, id`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.TaskNote
	for rows.Next() {
		n := model.TaskNote{TaskID: taskID}
		if err := rows.Scan(&n.ID, &n.Text, &n.TS, &n.Image); err != nil {
			return nil, err
		}
		n.Image = s.noteImagePath(n.Image)
		out = append(out, n)
	}
	return out, rows.Err()
}

// AddTaskNote grava a anotação. Com imagem, copia o arquivo antes; se o INSERT falhar, a
// cópia é apagada (nenhum arquivo fica sem anotação).
func (s *Store) AddTaskNote(n *model.TaskNote) error {
	var name string
	if n.Image != "" {
		var err error
		if name, err = s.copyNoteImage(n.Image); err != nil {
			return err
		}
	}
	res, err := s.w.Exec(`INSERT INTO task_notes(task_id, text, ts, image) VALUES (?,?,?,?)`, n.TaskID, n.Text, n.TS, name)
	if err == nil {
		n.ID, err = res.LastInsertId()
	}
	if err != nil {
		s.removeNoteImages([]string{name})
		return err
	}
	n.Image = s.noteImagePath(name)
	return nil
}

func (s *Store) SetTaskNoteText(id int64, text string) error {
	_, err := s.w.Exec(`UPDATE task_notes SET text = ? WHERE id = ?`, text, id)
	return err
}

func (s *Store) DeleteTaskNote(id int64) error {
	return s.deleteWithImages(`SELECT image FROM task_notes WHERE id = ? AND image <> ''`,
		`DELETE FROM task_notes WHERE id = ?`, id)
}

// --- imagens das anotações ------------------------------------------------------------

// noteImageDir é a subpasta (da pasta do banco) com as imagens das anotações.
const noteImageDir = "anotacoes"

var (
	errNoImageDir  = errors.New("este banco não guarda imagens (está só na memória)")
	errNotImage    = errors.New("o arquivo não é uma imagem")
	errImageTooBig = fmt.Errorf("a imagem passa de %d MB", model.MaxNoteImage>>20)
)

// extensão da cópia pelo tipo detectado no conteúdo (não pelo nome do arquivo)
var imageExts = map[string]string{
	"image/png": ".png", "image/jpeg": ".jpg", "image/gif": ".gif", "image/webp": ".webp", "image/bmp": ".bmp",
}

// noteImagePath devolve o caminho completo de um arquivo de imagem ("" para "").
func (s *Store) noteImagePath(name string) string {
	if name == "" || s.dir == "" {
		return ""
	}
	return filepath.Join(s.dir, noteImageDir, filepath.Base(name))
}

// copyNoteImage copia src (por streaming, sem carregar na memória) para a pasta das
// imagens com nome gerado e devolve o nome. Recusa o que não começa como imagem e o que
// passa de model.MaxNoteImage (conferido também durante a cópia).
func (s *Store) copyNoteImage(src string) (string, error) {
	if s.dir == "" {
		return "", errNoImageDir
	}
	in, err := os.Open(src)
	if err != nil {
		return "", err
	}
	defer in.Close()
	st, err := in.Stat()
	switch {
	case err != nil:
		return "", err
	case !st.Mode().IsRegular():
		return "", errNotImage
	case st.Size() > model.MaxNoteImage:
		return "", errImageTooBig
	}
	head := make([]byte, 512)
	n, err := io.ReadFull(in, head)
	if err != nil && err != io.ErrUnexpectedEOF {
		if err == io.EOF {
			err = errNotImage
		}
		return "", err
	}
	head = head[:n]
	ext := imageExts[http.DetectContentType(head)]
	if ext == "" {
		return "", errNotImage
	}
	dir := filepath.Join(s.dir, noteImageDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	out, err := os.CreateTemp(dir, "nota-*"+ext) // permissão 0600
	if err != nil {
		return "", err
	}
	ok := false
	defer func() {
		if !ok {
			out.Close()
			os.Remove(out.Name())
		}
	}()
	if _, err := out.Write(head); err != nil {
		return "", err
	}
	copied, err := io.Copy(out, io.LimitReader(in, model.MaxNoteImage-int64(n)+1))
	if err != nil {
		return "", err
	}
	if int64(n)+copied > model.MaxNoteImage {
		return "", errImageTooBig // o arquivo cresceu depois do Stat
	}
	if err := out.Close(); err != nil {
		return "", err
	}
	ok = true
	return filepath.Base(out.Name()), nil
}

// removeNoteImages apaga os arquivos (nomes vazios são ignorados).
func (s *Store) removeNoteImages(names []string) {
	for _, n := range names {
		if p := s.noteImagePath(n); p != "" {
			_ = os.Remove(p)
		}
	}
}

// deleteWithImages lê os nomes das imagens (sel) e apaga as linhas (del) na mesma
// transação; os arquivos só são apagados depois que a exclusão foi gravada.
func (s *Store) deleteWithImages(sel, del string, id int64) error {
	var names []string
	err := s.tx(func(tx *sql.Tx) error {
		rows, err := tx.Query(sel, id)
		if err != nil {
			return err
		}
		for rows.Next() {
			var n string
			if err := rows.Scan(&n); err != nil {
				rows.Close()
				return err
			}
			names = append(names, n)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		_, err = tx.Exec(del, id)
		return err
	})
	if err == nil {
		s.removeNoteImages(names)
	}
	return err
}
