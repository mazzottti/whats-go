package store

import (
	"fmt"
	"testing"

	"whats-go/internal/model"
)

func TestLabels(t *testing.T) {
	s := newStore(t)
	const chatB = "5511999990002@s.whatsapp.net"
	for _, j := range []string{chatA, chatB} {
		must(t, s.EnsureChat(j, "", false))
	}
	must(t, s.PutLabel(model.Label{ID: "2", Name: "Família", Color: 1, Kind: 5, Order: 1}, false))
	must(t, s.PutLabel(model.Label{ID: "1", Name: "Trabalho", Color: 0, Kind: 5, Order: 1}, false))
	must(t, s.PutLabel(model.Label{ID: "7", Name: "Não lidas", Kind: 1}, true)) // lista do sistema
	must(t, s.PutLabel(model.Label{ID: "10", Name: "Pagar", Color: 2, Kind: 5, Order: 0}, false))
	must(t, s.SetChatLabel(chatA, "1", true))
	must(t, s.SetChatLabel(chatA, "1", true)) // repetido não duplica
	must(t, s.SetChatLabel(chatA, "10", true))
	must(t, s.SetChatLabel(chatB, "1", true))
	must(t, s.SetChatLabel(chatB, "7", true))                          // lista do sistema: não aparece
	must(t, s.SetChatLabel("5511999990009@s.whatsapp.net", "2", true)) // conversa ainda inexistente
	must(t, s.SetChatLabel(chatA, "99", true))                         // etiqueta ainda inexistente

	ls, err := s.Labels()
	must(t, err)
	if got := fmt.Sprint(ls); got != fmt.Sprint([]model.Label{
		{ID: "10", Name: "Pagar", Color: 2, Kind: 5, Order: 0, Count: 1},
		{ID: "1", Name: "Trabalho", Color: 0, Kind: 5, Order: 1, Count: 2},
		{ID: "2", Name: "Família", Color: 1, Kind: 5, Order: 1, Count: 0},
	}) {
		t.Fatalf("Labels: %s", got)
	}
	cl, err := s.ChatLabels()
	must(t, err)
	if fmt.Sprint(cl[chatA]) != "[10 1]" || fmt.Sprint(cl[chatB]) != "[1]" {
		t.Fatalf("ChatLabels: %v", cl)
	}

	// a etiqueta que chega depois da marcação passa a valer
	must(t, s.PutLabel(model.Label{ID: "99", Name: "Viagem", Order: 2}, false))
	cl, _ = s.ChatLabels()
	if fmt.Sprint(cl[chatA]) != "[10 1 99]" {
		t.Fatalf("marcação anterior à etiqueta: %v", cl[chatA])
	}

	// renomear regrava; desmarcar tira
	must(t, s.PutLabel(model.Label{ID: "1", Name: "Serviço", Color: 3, Kind: 5, Order: 1}, false))
	must(t, s.SetChatLabel(chatB, "1", false))
	ls, _ = s.Labels()
	if ls[1].Name != "Serviço" || ls[1].Color != 3 || ls[1].Count != 1 {
		t.Fatalf("renomear/desmarcar: %+v", ls[1])
	}

	// ids novos não colidem nem reaproveitam um apagado
	id, err := s.NewLabelID()
	must(t, err)
	if id != "100" {
		t.Fatalf("NewLabelID = %s (esperado 100)", id)
	}
	must(t, s.DeleteLabel("99"))
	id2, _ := s.NewLabelID()
	if id2 != "101" {
		t.Fatalf("NewLabelID depois de apagar = %s", id2)
	}
	cl, _ = s.ChatLabels()
	if fmt.Sprint(cl[chatA]) != "[10 1]" {
		t.Fatalf("apagar a etiqueta não tirou a marcação: %v", cl[chatA])
	}

	// apagar a conversa apaga as marcações dela
	must(t, s.DeleteChat(chatA))
	var n int
	must(t, s.r.QueryRow(`SELECT count(*) FROM chat_labels WHERE chat_jid = ?`, chatA).Scan(&n))
	if n != 0 {
		t.Fatalf("apagar a conversa deixou %d marcações", n)
	}

	// troca de conta
	must(t, s.ClearLabels())
	ls, _ = s.Labels()
	cl, _ = s.ChatLabels()
	if len(ls) != 0 || len(cl) != 0 {
		t.Fatalf("ClearLabels: %v %v", ls, cl)
	}
	if id, _ := s.NewLabelID(); id != "1" {
		t.Fatalf("NewLabelID depois de ClearLabels = %s", id)
	}
}
