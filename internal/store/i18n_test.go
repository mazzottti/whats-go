package store

import (
	"testing"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

// A prévia da conversa é gravada em português e traduzida ao ler, só quando a última mensagem
// não é texto escrito pela pessoa.
func TestChatPreviewEnglish(t *testing.T) {
	t.Setenv("LANGUAGE", "pt_BR")
	s := newStore(t)
	sys := msg(group, "s1", 10, "Ana adicionou Beto e você")
	sys.Type, sys.SenderJID, sys.SenderName = model.TypeSystem, chatA, "Ana"
	_, err := s.PutMessage(sys, true, false)
	must(t, err)
	txt := msg(chatA, "t1", 10, "Ele saiu")
	_, err = s.PutMessage(txt, true, false)
	must(t, err)
	img := msg(chatA+"x", "i1", 10, "praia")
	img.Type = model.TypeImage
	_, err = s.PutMessage(img, true, false)
	must(t, err)

	i18n.Set(i18n.EN)
	defer i18n.Set(i18n.PT)
	for jid, want := range map[string]string{group: "Ana added Beto and you", chatA: "Ele saiu", chatA + "x": "Photo: praia"} {
		c, err := s.Chat(jid)
		if err != nil || c == nil || c.LastPreview != want {
			t.Errorf("%s: %+v %v, esperado %q", jid, c, err, want)
		}
	}
	if c, _ := s.Chat(group); c.LastSender != chatA || c.LastSenderName != "Ana" {
		t.Errorf("remetente da última mensagem: %+v", c)
	}
}
