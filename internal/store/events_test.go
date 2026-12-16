package store

import (
	"testing"

	"whats-go/internal/model"
)

// TestEventMessage: evento gravado como tipo próprio (conteúdo e respostas no Extra), prévia
// "Evento: nome", busca pelo nome e regravação das respostas; o formato antigo (texto
// "Evento: …") continua como texto comum.
func TestEventMessage(t *testing.T) {
	s := newStore(t)
	e := model.EventInfo{Name: "Churrasco da turma", Location: "Rua das Flores, 100", Start: 2_000_000_000}
	m := &model.Message{ChatJID: chatA, ID: "ev1", SenderJID: chatA, TS: 100, Type: model.TypeEvent, Text: e.Name, Extra: e.JSON()}
	if _, err := s.PutMessage(m, true, false); err != nil {
		t.Fatal(err)
	}
	ch, err := s.Chat(chatA)
	must(t, err)
	if ch.LastPreview != "Evento: Churrasco da turma" {
		t.Errorf("prévia: %q", ch.LastPreview)
	}
	hits, err := s.SearchMessages("churrasco", "", 10)
	must(t, err)
	if len(hits) != 1 || hits[0].ID != "ev1" {
		t.Fatalf("busca pelo nome do evento: %+v", hits)
	}
	e.Respond("5511@s.whatsapp.net", model.EventGoing, 10, 0)
	m.Extra = e.JSON()
	must(t, s.UpdateMessage(m))
	got, err := s.Message(chatA, "ev1")
	must(t, err)
	info, ok := model.ParseEvent(got)
	if !ok || info.Name != "Churrasco da turma" || info.Count(model.EventGoing) != 1 || info.Location != "Rua das Flores, 100" {
		t.Errorf("evento relido: ok=%v %+v", ok, info)
	}
	old := &model.Message{ChatJID: chatA, ID: "ev0", SenderJID: chatA, TS: 50, Type: model.TypeText, Text: "Evento: Antigo"}
	if _, err := s.PutMessage(old, false, false); err != nil {
		t.Fatal(err)
	}
	if p := Preview(old); p != "Evento: Antigo" {
		t.Errorf("formato antigo: %q", p)
	}
}
