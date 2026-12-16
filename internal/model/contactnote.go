package model

import (
	"strings"
	"unicode/utf8"
)

// Nota sobre o contato (ou grupo): texto livre, visível só para o usuário. Fica no app.db;
// nada é enviado ao WhatsApp. O celular pode mandar notas pelo app state (note_edit), que
// substituem a daqui.

// ContactNote é a nota de uma conversa.
type ContactNote struct {
	ChatJID string
	Text    string
	Updated int64 // unix
	// Hidden: a linha "Nota: …" foi fechada nesta conversa e só volta quando a nota mudar.
	Hidden bool
}

// MaxContactNote é o tamanho máximo da nota, em caracteres.
const MaxContactNote = 1000

// CleanContactNote tira espaços das pontas e corta no limite.
func CleanContactNote(s string) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > MaxContactNote {
		s = strings.TrimSpace(string([]rune(s)[:MaxContactNote]))
	}
	return s
}

// ContactNoteStore guarda as notas (internal/store; parte de Store).
type ContactNoteStore interface {
	// ContactNote devolve a nota da conversa; (nil, nil) se não houver.
	ContactNote(chatJID string) (*ContactNote, error)
	// SetContactNote grava a nota (CleanContactNote); "" apaga. Texto diferente do atual
	// volta a mostrar a linha na conversa. changed = o texto mudou.
	SetContactNote(chatJID, text string, ts int64) (changed bool, err error)
	// HideContactNoteBar esconde a linha "Nota: …" da conversa até a nota mudar.
	HideContactNoteBar(chatJID string) error
	// PutRemoteContactNote aplica uma nota vinda do celular. mark identifica a versão
	// recebida: a mesma versão entregue de novo (reconexão) não sobrescreve o que foi editado
	// aqui depois. deleted apaga. changed = o texto mudou.
	PutRemoteContactNote(chatJID, text string, deleted bool, ts, mark int64) (changed bool, err error)
	// ClearContactNotes apaga todas (troca de conta).
	ClearContactNotes() error
}

// EvContactNote: a nota da conversa mudou (recebida do celular ou apagada na troca de conta;
// ChatJID "" = todas).
type EvContactNote struct{ ChatJID string }

func (EvContactNote) isEvent() {}

// SetRejectCalls: "1" recusa chamadas individuais recebidas ao vivo; "0" (padrão) não.
const SetRejectCalls = "reject_calls"

// RejectedCallText é o aviso na conversa de uma chamada recusada automaticamente.
func RejectedCallText(video bool) string {
	if video {
		return "Chamada de vídeo recusada"
	}
	return "Chamada de voz recusada"
}
