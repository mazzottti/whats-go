package i18n

import "testing"

func TestStored(t *testing.T) {
	if got := Stored("Ana adicionou Beto"); got != "Ana adicionou Beto" {
		t.Fatalf("em português mudou: %q", got)
	}
	use(EN)
	defer use(PT)
	for pt, en := range map[string]string{
		"Mensagem apagada": "Deleted message",
		"Mensagem não suportada neste aplicativo. Veja no celular.": "Message not supported in this app. Check your phone.",
		"Chamada de vídeo perdida":                                  "Missed video call",
		"Chamada de voz (1:05)":                                     "Voice call (1:05)",
		"Chamada de voz recusada":                                   "Declined voice call",
		"Ana adicionou Beto e você":                                 "Ana added Beto and you",
		"Ana adicionou Beto, Caio e Duda":                           "Ana added Beto, Caio and Duda",
		"Você adicionou +55 11 90000-0000":                          "You added +55 11 90000-0000",
		"Alguém adicionou você":                                     "Someone added you",
		"Ana removeu Beto":                                          "Ana removed Beto",
		"Ana removeu Beto como admin":                               "Ana removed Beto as admin",
		"Ana tornou você admin":                                     "Ana made you admin",
		"Beto saiu":                                                 "Beto left",
		"Você e Beto saiu":                                          "You and Beto left",
		"Beto entrou usando o link de convite":                      "Beto joined using the invite link",
		"Você entrou usando o link de convite":                      "You joined using the invite link",
		"Ana mudou o nome do grupo para “Família”":                  "Ana changed the group name to “Família”",
		"Você criou o grupo “Turma e amigos”":                       "You created the group “Turma e amigos”",
		"Ana ativou as mensagens temporárias (7 dias)":              "Ana turned on disappearing messages (7 days)",
		"Você ativou as mensagens temporárias (24 horas)":           "You turned on disappearing messages (24 hours)",
		"Ana ativou as mensagens temporárias (1 horas)":             "Ana turned on disappearing messages (1 hour)",
		"Você desativou as mensagens temporárias":                   "You turned off disappearing messages",
		"Ana enviou o histórico de mensagens":                       "Ana sent the message history",
		"Ana enviou o histórico de mensagens para Beto":             "Ana sent the message history to Beto",
		"Ana enviou o histórico de mensagens para você. Veja essas mensagens no celular.": "Ana sent the message history to you. See these messages on your phone.",
		"Ana Souza fixou uma mensagem":         "Ana Souza pinned a message",
		"Ana mudou de número":                  "Ana changed their phone number",
		"Convite para o grupo “Turma”\nVenha!": "Invitation to join the group “Turma”\nVenha!",
		"Foto: praia de manhã":                 "Photo: praia de manhã",
		"Mensagem de voz (0:21)":               "Voice message (0:21)",
		"🎤 Mensagem de voz (0:21)":             "🎤 Voice message (0:21)",
		"Contato: 2 contatos":                  "Contact: 2 contacts",
		"Enquete: Pizza ou sushi?":             "Poll: Pizza ou sushi?",
		"Você":                                 "You",
		// não são textos do app: ficam como estão
		"Bom dia":                  "Bom dia",
		"Fotos da festa":           "Fotos da festa",
		"Ana adicionou":            "Ana adicionou",
		"Chamada de voz amanhã?":   "Chamada de voz amanhã?",
		"mudou de número de novo?": "mudou de número de novo?",
		"":                         "",
	} {
		if got := Stored(pt); got != en {
			t.Errorf("Stored(%q) = %q, esperado %q", pt, got, en)
		}
	}
	// prévias que podem ser texto da pessoa: só rótulos
	for pt, en := range map[string]string{
		"Ele saiu":                    "Ele saiu",
		"já entrou":                   "já entrou",
		"Ana adicionou Beto":          "Ana adicionou Beto",
		"Foto: legenda":               "Photo: legenda",
		"Mensagem de voz (1:02)":      "Voice message (1:02)",
		"Figurinha":                   "Sticker",
		"Foto de visualização única":  "View once photo",
		"Vídeo de visualização única": "View once video",
		"Áudio de visualização única": "View once audio",
	} {
		if got := StoredLabel(pt); got != en {
			t.Errorf("StoredLabel(%q) = %q, esperado %q", pt, got, en)
		}
	}
}
