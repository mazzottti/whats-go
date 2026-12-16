package model

import "errors"

// Etiquetas das conversas (as "listas" personalizadas do WhatsApp). Sincronizadas com o
// celular pelo app state: label_edit (nome, cor, exclusão) e label_jid (conversa marcada).

// Label é uma etiqueta.
type Label struct {
	ID    string // id no WhatsApp (número em texto)
	Name  string
	Color int // índice de cor do WhatsApp; a interface mostra Color % LabelColors
	// Kind é o tipo da lista no WhatsApp (LabelEditAction.ListType), guardado só para ser
	// reenviado igual ao renomear; opaco para a interface.
	Kind  int
	Order int // posição (LabelEditAction.orderIndex)
	Count int // conversas com a etiqueta (só leitura)
}

// LabelColors é quantos tons a interface oferece.
const LabelColors = 8

// LabelStore é a parte do banco (internal/store) que guarda as etiquetas.
type LabelStore interface {
	// Labels devolve as etiquetas visíveis (sem as listas do sistema), por Order e id, com Count
	// (conversas existentes marcadas).
	Labels() ([]Label, error)
	// ChatLabels devolve, numa consulta só, conversa → ids das etiquetas visíveis dela, na
	// ordem de Labels.
	ChatLabels() (map[string][]string, error)
	// PutLabel cria ou regrava a etiqueta. hidden = lista do sistema (não aparece, mas o id
	// fica reservado).
	PutLabel(l Label, hidden bool) error
	// NewLabelID reserva um id que ainda não foi usado neste banco (maior id numérico já visto + 1).
	NewLabelID() (string, error)
	// DeleteLabel apaga a etiqueta e as marcações dela.
	DeleteLabel(id string) error
	// SetChatLabel marca ou desmarca a conversa (a etiqueta pode ainda não existir: a marcação
	// pode chegar do celular antes dela).
	SetChatLabel(chatJID, labelID string, on bool) error
	// ClearLabels apaga todas as etiquetas e marcações (troca de conta).
	ClearLabels() error
}

// Labels é implementado pelos backends com etiquetas (wa e demo). Opcional: a interface testa
// backend.(model.Labels). Tudo vale primeiro neste computador; se o celular não puder ser
// avisado, a operação devolve um erro que satisfaz errors.Is(err, ErrLabelNotSynced).
type Labels interface {
	// Labels e ChatLabels são rápidos (locais); ver LabelStore.
	Labels() ([]Label, error)
	ChatLabels() (map[string][]string, error)
	// CreateLabel cria a etiqueta e devolve o id (válido mesmo com ErrLabelNotSynced).
	CreateLabel(name string, color int) (string, error)
	EditLabel(id, name string, color int) error
	DeleteLabel(id string) error
	SetChatLabel(chatJID, labelID string, on bool) error
}

// ErrLabelNotSynced: a mudança vale neste computador, mas não chegou ao celular.
var ErrLabelNotSynced = errors.New("a etiqueta foi salva neste computador, mas não chegou ao celular")

// EvLabels: as etiquetas ou as marcações mudaram.
type EvLabels struct{}

func (EvLabels) isEvent() {}
