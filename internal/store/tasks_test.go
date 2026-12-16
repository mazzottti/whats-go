package store

import (
	"bytes"
	"database/sql"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"whats-go/internal/model"
)

func TestTasks(t *testing.T) {
	s := newStore(t)
	put := func(tk model.Task) int64 {
		t.Helper()
		must(t, s.PutTask(&tk))
		if tk.ID == 0 {
			t.Fatal("PutTask não preencheu o ID")
		}
		return tk.ID
	}
	thumb := []byte{0xff, 0xd8, 1, 2, 3}
	semPrazoVelha := put(model.Task{Comment: "avulsa antiga", Created: 100})
	semPrazoNova := put(model.Task{ChatJID: chatA, MsgID: "m1", MsgType: model.TypeImage, Preview: "📷 Foto",
		Sender: "Ana", ChatName: "Ana", MsgTS: 50, Thumb: thumb, Created: 200})
	prazoLonge := put(model.Task{Comment: "longe", Created: 300, Due: 9000})
	prazoPerto := put(model.Task{Comment: "perto", Created: 10, Due: 5000})
	feitaAntes := put(model.Task{Comment: "feita 1", Created: 1, Due: 10, Done: 400})
	feitaDepois := put(model.Task{Comment: "feita 2", Created: 2, Done: 500})

	order := func() []int64 {
		t.Helper()
		ts, err := s.Tasks()
		must(t, err)
		out := make([]int64, len(ts))
		for i, tk := range ts {
			out[i] = tk.ID
		}
		return out
	}
	want := []int64{prazoPerto, prazoLonge, semPrazoNova, semPrazoVelha, feitaDepois, feitaAntes}
	if got := order(); !slices.Equal(got, want) {
		t.Fatalf("ordem %v, esperada %v", got, want)
	}

	// retrato da mensagem preservado
	ts, _ := s.Tasks()
	got := ts[2]
	if got.ChatJID != chatA || got.MsgID != "m1" || got.MsgType != model.TypeImage || got.Preview != "📷 Foto" ||
		got.Sender != "Ana" || got.ChatName != "Ana" || got.MsgTS != 50 || !bytes.Equal(got.Thumb, thumb) {
		t.Fatalf("retrato errado: %+v", got)
	}
	if ts[0].Thumb != nil {
		t.Fatal("tarefa sem miniatura devolveu miniatura")
	}

	// regravar: comentário, prazo e conclusão
	got.Comment, got.Due = "conferir", 1000
	must(t, s.PutTask(&got))
	want = []int64{semPrazoNova, prazoPerto, prazoLonge, semPrazoVelha, feitaDepois, feitaAntes}
	if o := order(); !slices.Equal(o, want) {
		t.Fatalf("depois do prazo: %v, esperada %v", o, want)
	}
	got.Due, got.Done = 0, 600
	must(t, s.PutTask(&got))
	want = []int64{prazoPerto, prazoLonge, semPrazoVelha, semPrazoNova, feitaDepois, feitaAntes}
	if o := order(); !slices.Equal(o, want) {
		t.Fatalf("depois de concluir: %v, esperada %v", o, want)
	}
	ts, _ = s.Tasks()
	if ts[3].Comment != "conferir" || ts[3].Done != 600 || ts[3].Due != 0 {
		t.Fatalf("regravação perdida: %+v", ts[3])
	}

	must(t, s.DeleteTask(prazoLonge))
	if o := order(); len(o) != 5 || o[1] == prazoLonge {
		t.Fatalf("exclusão: %v", o)
	}
}

func TestTaskNotes(t *testing.T) {
	s := newStore(t)
	a := model.Task{Comment: "a", Created: 1}
	b := model.Task{Comment: "b", Created: 2}
	must(t, s.PutTask(&a))
	must(t, s.PutTask(&b))
	note := func(task int64, text string, ts int64) int64 {
		t.Helper()
		n := model.TaskNote{TaskID: task, Text: text, TS: ts}
		must(t, s.AddTaskNote(&n))
		if n.ID == 0 {
			t.Fatal("AddTaskNote não preencheu o ID")
		}
		return n.ID
	}
	note(a.ID, "segunda", 20)
	n1 := note(a.ID, "primeira", 10)
	note(a.ID, "terceira", 30)
	nb := note(b.ID, "* de b", 5)
	must(t, s.SetTaskNoteText(nb, "de b"))

	texts := func(id int64) []string {
		t.Helper()
		ns, err := s.TaskNotes(id)
		must(t, err)
		out := make([]string, len(ns))
		for i, n := range ns {
			if n.TaskID != id {
				t.Fatalf("anotação %d com TaskID %d", n.ID, n.TaskID)
			}
			out[i] = n.Text
		}
		return out
	}
	if got := texts(a.ID); !slices.Equal(got, []string{"primeira", "segunda", "terceira"}) {
		t.Fatalf("ordem das anotações: %v", got)
	}
	summary := func() map[int64]model.Task {
		t.Helper()
		ts, err := s.Tasks()
		must(t, err)
		m := map[int64]model.Task{}
		for _, tk := range ts {
			m[tk.ID] = tk
		}
		return m
	}
	if m := summary(); m[a.ID].Notes != 3 || m[a.ID].LastNote != "terceira" || m[b.ID].Notes != 1 || m[b.ID].LastNote != "de b" {
		t.Fatalf("resumo das anotações: a=%d %q, b=%d %q", m[a.ID].Notes, m[a.ID].LastNote, m[b.ID].Notes, m[b.ID].LastNote)
	}

	// PutTask não mexe nas anotações
	a.Comment = "a2"
	must(t, s.PutTask(&a))
	must(t, s.DeleteTaskNote(n1))
	if got := texts(a.ID); !slices.Equal(got, []string{"segunda", "terceira"}) {
		t.Fatalf("depois de excluir uma: %v", got)
	}

	// excluir a tarefa leva as anotações dela (e só as dela)
	must(t, s.DeleteTask(a.ID))
	if got := texts(a.ID); len(got) != 0 {
		t.Fatalf("anotações sobraram depois de excluir a tarefa: %v", got)
	}
	var n int
	must(t, s.r.QueryRow(`SELECT COUNT(*) FROM task_notes`).Scan(&n))
	if n != 1 {
		t.Fatalf("%d anotações no banco, esperada 1 (a de b)", n)
	}
	if m := summary(); m[b.ID].Notes != 1 {
		t.Fatalf("tarefa b perdeu a anotação: %+v", m[b.ID])
	}
}

// writePNG grava um PNG pequeno de verdade em path.
func writePNG(t *testing.T, path string) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 8, 6))
	img.Set(1, 1, color.NRGBA{200, 30, 30, 255})
	var b bytes.Buffer
	must(t, png.Encode(&b, img))
	must(t, os.WriteFile(path, b.Bytes(), 0o644))
	return b.Bytes()
}

// imageFiles lista os arquivos da pasta de imagens das anotações.
func imageFiles(t *testing.T, s *Store) []string {
	t.Helper()
	es, err := os.ReadDir(filepath.Join(s.dir, noteImageDir))
	if os.IsNotExist(err) {
		return nil
	}
	must(t, err)
	var out []string
	for _, e := range es {
		out = append(out, e.Name())
	}
	return out
}

func TestTaskNoteImages(t *testing.T) {
	s := newStore(t)
	src := t.TempDir()
	a := model.Task{Comment: "a", Created: 1}
	b := model.Task{Comment: "b", Created: 2}
	must(t, s.PutTask(&a))
	must(t, s.PutTask(&b))

	// com texto e imagem: cópia na pasta do banco, com nome gerado e permissões fechadas
	orig := filepath.Join(src, "foto.jpeg") // a extensão vem do conteúdo (PNG), não do nome
	data := writePNG(t, orig)
	n1 := model.TaskNote{TaskID: a.ID, Text: "com foto", TS: 10, Image: orig}
	must(t, s.AddTaskNote(&n1))
	dir := filepath.Join(s.dir, noteImageDir)
	if filepath.Dir(n1.Image) != dir || filepath.Ext(n1.Image) != ".png" || filepath.Base(n1.Image) == "foto.jpeg" {
		t.Fatalf("caminho da cópia: %q", n1.Image)
	}
	if got, err := os.ReadFile(n1.Image); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("cópia diferente da origem: %v", err)
	}
	if fi, _ := os.Stat(n1.Image); fi == nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("permissão do arquivo: %v", fi.Mode())
	}
	if fi, _ := os.Stat(dir); fi == nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("permissão da pasta: %v", fi.Mode())
	}
	if _, err := os.Stat(orig); err != nil {
		t.Fatal("a origem foi movida ou apagada")
	}
	// só imagem
	n2 := model.TaskNote{TaskID: a.ID, TS: 20, Image: orig}
	must(t, s.AddTaskNote(&n2))
	if n2.Image == n1.Image {
		t.Fatal("duas anotações com o mesmo arquivo")
	}
	ns, err := s.TaskNotes(a.ID)
	must(t, err)
	if len(ns) != 2 || ns[0].Image != n1.Image || ns[1].Image != n2.Image || ns[1].Text != "" {
		t.Fatalf("TaskNotes: %+v", ns)
	}
	ts, _ := s.Tasks()
	for _, tk := range ts {
		if tk.ID == a.ID && (!tk.LastImage || tk.LastNote != "" || tk.Notes != 2) {
			t.Fatalf("resumo com imagem: %+v", tk)
		}
	}
	// a de b (para conferir que a exclusão da tarefa a não leva a dela)
	nb := model.TaskNote{TaskID: b.ID, Text: "de b", TS: 5, Image: orig}
	must(t, s.AddTaskNote(&nb))
	nt := model.TaskNote{TaskID: b.ID, Text: "só texto", TS: 6}
	must(t, s.AddTaskNote(&nt))
	if nt.Image != "" {
		t.Fatalf("anotação sem imagem devolveu %q", nt.Image)
	}
	if ts, _ = s.Tasks(); ts[0].ID == b.ID && ts[0].LastImage {
		t.Fatal("LastImage na tarefa cuja última anotação não tem imagem")
	}
	if len(imageFiles(t, s)) != 3 {
		t.Fatalf("arquivos: %v", imageFiles(t, s))
	}

	// recusas: não imagem, grande demais, origem inexistente; nada fica na pasta
	txt := filepath.Join(src, "nota.png")
	must(t, os.WriteFile(txt, []byte("isto não é uma imagem, só texto com nome de png"), 0o644))
	if err := s.AddTaskNote(&model.TaskNote{TaskID: a.ID, TS: 30, Image: txt}); err != errNotImage {
		t.Fatalf("texto aceito como imagem: %v", err)
	}
	empty := filepath.Join(src, "vazio.png")
	must(t, os.WriteFile(empty, nil, 0o644))
	if err := s.AddTaskNote(&model.TaskNote{TaskID: a.ID, TS: 30, Image: empty}); err != errNotImage {
		t.Fatalf("arquivo vazio aceito: %v", err)
	}
	big := filepath.Join(src, "grande.png")
	f, err := os.Create(big)
	must(t, err)
	_, err = f.Write(data) // cabeçalho de PNG válido...
	must(t, err)
	must(t, f.Truncate(model.MaxNoteImage+1)) // ...e 20 MB + 1 byte (esparso)
	f.Close()
	if err := s.AddTaskNote(&model.TaskNote{TaskID: a.ID, TS: 30, Image: big}); err != errImageTooBig {
		t.Fatalf("imagem grande aceita: %v", err)
	}
	if err := s.AddTaskNote(&model.TaskNote{TaskID: a.ID, TS: 30, Image: filepath.Join(src, "nao-existe.png")}); err == nil {
		t.Fatal("origem inexistente aceita")
	}
	// INSERT que falha (tarefa inexistente) não deixa arquivo órfão
	if err := s.AddTaskNote(&model.TaskNote{TaskID: 99999, TS: 30, Image: orig}); err == nil {
		t.Fatal("anotação de tarefa inexistente aceita")
	}
	if fs := imageFiles(t, s); len(fs) != 3 {
		t.Fatalf("recusas deixaram arquivos: %v", fs)
	}
	if ns, _ := s.TaskNotes(a.ID); len(ns) != 2 {
		t.Fatalf("recusas gravaram anotações: %d", len(ns))
	}

	// excluir a anotação apaga o arquivo; excluir a tarefa apaga os das anotações dela
	must(t, s.DeleteTaskNote(n1.ID))
	if _, err := os.Stat(n1.Image); !os.IsNotExist(err) {
		t.Fatal("arquivo da anotação excluída ficou")
	}
	must(t, s.DeleteTask(a.ID))
	if _, err := os.Stat(n2.Image); !os.IsNotExist(err) {
		t.Fatal("arquivo da anotação da tarefa excluída ficou")
	}
	if fs := imageFiles(t, s); len(fs) != 1 || filepath.Join(dir, fs[0]) != nb.Image {
		t.Fatalf("depois de excluir a tarefa a: %v (esperado só %s)", fs, nb.Image)
	}
	// arquivo sumido do disco: a anotação continua listada e excluir não falha
	must(t, os.Remove(nb.Image))
	if ns, _ := s.TaskNotes(b.ID); len(ns) != 2 || ns[0].Image != nb.Image {
		t.Fatalf("anotação com arquivo sumido: %+v", ns)
	}
	must(t, s.DeleteTaskNote(nb.ID))
}

// TestTaskNotesMigration abre um banco da versão 4 (anotações sem imagem) e confere a v5.
func TestTaskNotesMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "velho.db")
	db, err := sql.Open("sqlite3", path)
	must(t, err)
	for _, m := range migrations[:4] {
		_, err := db.Exec(m)
		must(t, err)
	}
	_, err = db.Exec(`PRAGMA user_version = 4;
		INSERT INTO tasks(id, comment, created) VALUES (1, 'antiga', 1);
		INSERT INTO task_notes(task_id, text, ts) VALUES (1, 'anotação antiga', 2);`)
	must(t, err)
	must(t, db.Close())

	s, err := Open(path)
	must(t, err)
	defer s.Close()
	var v int
	must(t, s.w.QueryRow(`PRAGMA user_version`).Scan(&v))
	if v != len(migrations) || v < 5 {
		t.Fatalf("versão %d depois da migração (esperada %d)", v, len(migrations))
	}
	ns, err := s.TaskNotes(1)
	must(t, err)
	if len(ns) != 1 || ns[0].Text != "anotação antiga" || ns[0].Image != "" {
		t.Fatalf("anotação antiga: %+v", ns)
	}
	ts, err := s.Tasks()
	must(t, err)
	if len(ts) != 1 || ts[0].LastImage || ts[0].LastNote != "anotação antiga" {
		t.Fatalf("tarefa antiga: %+v", ts)
	}
	// e a anotação nova com imagem funciona no banco migrado
	src := filepath.Join(t.TempDir(), "x.png")
	writePNG(t, src)
	n := model.TaskNote{TaskID: 1, TS: 3, Image: src}
	must(t, s.AddTaskNote(&n))
	if n.Image == "" || filepath.Dir(n.Image) != filepath.Join(filepath.Dir(path), noteImageDir) {
		t.Fatalf("imagem no banco migrado: %q", n.Image)
	}
}
