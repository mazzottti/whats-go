package store

import (
	"testing"

	"whats-go/internal/model"
)

// FirstUnread conta para trás só as mensagens que entram no contador: de outros, sem
// sistema nem apagadas. Minhas, de sistema e apagadas intercaladas não deslocam o ponto.
func TestFirstUnread(t *testing.T) {
	s := newStore(t)
	const c = "120363000000000009@g.us"
	put := func(id string, ts int64, fromMe bool, typ model.MsgType) {
		m := msg(c, id, ts, id)
		m.FromMe = fromMe
		m.Type = typ
		if _, err := s.PutMessage(m, false, false); err != nil {
			t.Fatal(err)
		}
	}
	put("o1", 1, false, model.TypeText) // mais antiga
	put("o2", 2, false, model.TypeText)
	put("sys", 3, false, model.TypeSystem)
	put("eu1", 4, true, model.TypeText)
	put("o3", 5, false, model.TypeImage)
	put("rev", 6, false, model.TypeRevoked)
	put("eu2", 7, true, model.TypeText)
	put("o4", 8, false, model.TypeText)
	put("o5", 8, false, model.TypeSticker) // mesmo ts: desempata pelo seq
	put("sys2", 9, false, model.TypeSystem)

	for _, tc := range []struct {
		unread int
		want   string
	}{
		{1, "o5"}, {2, "o4"}, {3, "o3"}, {4, "o2"}, {5, "o1"},
		{6, "o1"}, {500, "o1"}, // contador maior que o histórico: a mais antiga que conta
	} {
		m, err := s.FirstUnread(c, tc.unread)
		if err != nil {
			t.Fatal(err)
		}
		if m == nil || m.ID != tc.want {
			t.Fatalf("unread=%d: %+v, esperado %s", tc.unread, m, tc.want)
		}
	}
	for _, n := range []int{0, -1} {
		if m, _ := s.FirstUnread(c, n); m != nil {
			t.Fatalf("unread=%d devolveu %s", n, m.ID)
		}
	}
	// conversa só com minhas e de sistema: nada conta
	const d = "5511900000001@s.whatsapp.net"
	m := msg(d, "x", 1, "x")
	m.FromMe = true
	s.PutMessage(m, false, false)
	if m, _ := s.FirstUnread(d, 3); m != nil {
		t.Fatalf("sem mensagens que contam: %s", m.ID)
	}
}

// A prévia segue a mensagem própria quando ela não é anterior à última (mesmo segundo
// inclusive); uma própria com hora anterior (relógio atrasado, sem o ajuste do wa) não troca
// a prévia, e mensagens antigas do histórico também não.
func TestOwnMessagePreview(t *testing.T) {
	s := newStore(t)
	const c = "5511988887777@s.whatsapp.net"
	in := msg(c, "in", 100, "pergunta")
	_, err := s.PutMessage(in, true, true)
	must(t, err)
	out := msg(c, "out", 100, "resposta")
	out.FromMe = true
	_, err = s.PutMessage(out, true, false)
	must(t, err)
	ch, _ := s.Chat(c)
	if ch.LastPreview != "resposta" || !ch.LastFromMe {
		t.Fatalf("mesmo segundo: %q minha=%v", ch.LastPreview, ch.LastFromMe)
	}
	old := msg(c, "hist", 50, "antiga")
	old.FromMe = true
	_, err = s.PutMessage(old, true, false)
	must(t, err)
	if ch, _ = s.Chat(c); ch.LastPreview != "resposta" {
		t.Fatalf("mensagem antiga mudou a prévia: %q", ch.LastPreview)
	}
}
