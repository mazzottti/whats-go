package model

import (
	"testing"
	"time"
)

func TestEventRespond(t *testing.T) {
	var e EventInfo
	const ana = "ana@s.whatsapp.net"
	if !e.Respond(ana, EventMaybe, 100, 0) || e.Responses[ana].R != EventMaybe {
		t.Fatal("primeira resposta não gravou")
	}
	if e.Respond(ana, EventMaybe, 100, 0) {
		t.Error("resposta repetida idêntica contou como mudança")
	}
	if e.Respond(ana, EventNotGoing, 50, 0) || e.Responses[ana].R != EventMaybe {
		t.Error("resposta mais antiga sobrescreveu a mais recente")
	}
	if !e.Respond(ana, EventGoing, 200, 1) || e.Responses[ana].R != EventGoing || e.Responses[ana].Guests != 1 {
		t.Error("resposta mais recente não valeu")
	}
	e.Respond("beto", EventGoing, 1, 0)
	e.Respond("carla", EventNotGoing, 1, 0)
	if e.Count(EventGoing) != 2 || e.Count(EventNotGoing) != 1 || e.Count(EventMaybe) != 0 {
		t.Errorf("contagem: %+v", e.Responses)
	}
	if !e.Respond("carla", "", 5, 0) || e.Count(EventNotGoing) != 0 {
		t.Error("resposta vazia mais recente não apagou")
	}
	if e.Respond("", EventGoing, 1, 0) {
		t.Error("resposta sem autor aceita")
	}
}

func TestEventValidateAndText(t *testing.T) {
	for _, c := range []struct {
		e  EventInfo
		ok bool
	}{
		{EventInfo{Name: "x", Start: 10}, true},
		{EventInfo{Name: " ", Start: 10}, false},
		{EventInfo{Name: "x"}, false},
		{EventInfo{Name: "x", Start: 10, End: 10}, false},
		{EventInfo{Name: "x", Start: 10, End: 11}, true},
	} {
		if (c.e.Validate() == nil) != c.ok {
			t.Errorf("Validate(%+v) = %v", c.e, c.e.Validate())
		}
	}
	start := time.Date(2026, 12, 20, 12, 0, 0, 0, time.Local).Unix()
	e := EventInfo{Location: "Rua A", Start: start}
	m := &Message{Type: TypeEvent, Text: "Churrasco", Extra: e.JSON()}
	if got, want := EventText(m), "Evento: Churrasco\n20/12/2026 12:00\nRua A"; got != want {
		t.Errorf("EventText = %q, quer %q", got, want)
	}
	if _, ok := ParseEvent(&Message{Type: TypeEvent, Text: "x", Extra: "lixo"}); ok {
		t.Error("Extra inválido aceito")
	}
	if !(&EventInfo{Start: 10}).Past(time.Unix(11, 0)) || (&EventInfo{Start: 10, End: 20}).Past(time.Unix(11, 0)) {
		t.Error("Past")
	}
}
