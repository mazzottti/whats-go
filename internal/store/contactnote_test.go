package store

import (
	"strings"
	"testing"
	"unicode/utf8"

	"whats-go/internal/model"
)

func TestContactNotes(t *testing.T) {
	s := newStore(t)
	get := func(jid string) *model.ContactNote {
		t.Helper()
		n, err := s.ContactNote(jid)
		must(t, err)
		return n
	}
	set := func(jid, text string, ts int64) bool {
		t.Helper()
		ch, err := s.SetContactNote(jid, text, ts)
		must(t, err)
		return ch
	}

	if get(chatA) != nil {
		t.Fatal("nota sem nada gravado")
	}
	if !set(chatA, "  Dono da oficina.\nPrefere de manhã.  ", 10) {
		t.Fatal("nota nova não contou como mudança")
	}
	n := get(chatA)
	if n == nil || n.Text != "Dono da oficina.\nPrefere de manhã." || n.Updated != 10 || n.Hidden {
		t.Fatalf("nota gravada: %+v", n)
	}
	// esconder a linha; o mesmo texto não reexibe; texto novo reexibe
	must(t, s.HideContactNoteBar(chatA))
	if !get(chatA).Hidden {
		t.Fatal("linha não escondida")
	}
	if set(chatA, "Dono da oficina.\nPrefere de manhã.", 20) || !get(chatA).Hidden {
		t.Fatal("mesmo texto mudou a nota ou reexibiu a linha")
	}
	if !set(chatA, "Dono da Oficina Central.", 30) {
		t.Fatal("texto novo não contou como mudança")
	}
	if n := get(chatA); n.Hidden || n.Updated != 30 {
		t.Fatalf("texto novo deveria reexibir a linha: %+v", n)
	}
	// limite
	set(chatA, strings.Repeat("é", model.MaxContactNote+50), 40)
	if c := utf8.RuneCountInString(get(chatA).Text); c != model.MaxContactNote {
		t.Fatalf("nota com %d caracteres", c)
	}
	// vazio apaga
	if !set(chatA, "   ", 50) || get(chatA) != nil {
		t.Fatal("nota vazia não apagou")
	}
	var rows int
	must(t, s.r.QueryRow(`SELECT count(*) FROM contact_notes`).Scan(&rows))
	if rows != 0 {
		t.Fatalf("%d linha(s) sobrando depois de apagar", rows)
	}

	// do celular: aplica; a mesma versão de novo não desfaz a edição feita aqui
	if ch, err := s.PutRemoteContactNote(chatB, "Do celular", false, 100, 7); err != nil || !ch {
		t.Fatalf("remota: %v %v", ch, err)
	}
	if n := get(chatB); n == nil || n.Text != "Do celular" {
		t.Fatalf("remota não gravada: %+v", n)
	}
	set(chatB, "Editada aqui", 110)
	if ch, _ := s.PutRemoteContactNote(chatB, "Do celular", false, 100, 7); ch || get(chatB).Text != "Editada aqui" {
		t.Fatal("versão repetida do celular sobrescreveu a edição local")
	}
	// apagada aqui: a marca fica e a mesma versão não volta
	set(chatB, "", 120)
	if ch, _ := s.PutRemoteContactNote(chatB, "Do celular", false, 100, 7); ch || get(chatB) != nil {
		t.Fatal("nota apagada aqui voltou com a versão repetida")
	}
	// versão nova do celular vale; apagada no celular apaga
	if ch, _ := s.PutRemoteContactNote(chatB, "Nova do celular", false, 130, 8); !ch || get(chatB).Text != "Nova do celular" {
		t.Fatal("versão nova do celular não aplicada")
	}
	if ch, _ := s.PutRemoteContactNote(chatB, "x", true, 140, 9); !ch || get(chatB) != nil {
		t.Fatal("apagada no celular continuou")
	}

	// troca de conta
	set(chatA, "a", 1)
	set(chatB, "b", 1)
	must(t, s.ClearContactNotes())
	if get(chatA) != nil || get(chatB) != nil {
		t.Fatal("ClearContactNotes deixou notas")
	}
}
