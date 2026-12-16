package model

import "errors"

// Mensagens fixadas no topo da conversa e mensagens temporárias guardadas. As duas ações
// valem para todos na conversa: saem como mensagem de protocolo e voltam do celular e dos
// outros participantes.

// MaxPins é o máximo de mensagens fixadas por conversa; a quarta substitui a mais antiga.
const MaxPins = 3

// PinDurations são os prazos oferecidos ao fixar, em segundos: 24 horas, 7 dias e 30 dias.
var PinDurations = []int{86400, 604800, 2592000}

// Pin é o estado de fixação de uma mensagem. Só a ação mais nova (TS) de cada mensagem vale.
type Pin struct {
	ChatJID, MsgID string
	By             string // JID de quem fixou ou desafixou
	TS             int64  // milissegundos da ação
	Until          int64  // unix em que a fixação vence (só com Pinned)
	Pinned         bool
}

// Keep é o estado de uma mensagem temporária: existir já diz que ela é temporária.
type Keep struct {
	ChatJID, MsgID string
	By             string // JID de quem guardou ou desfez
	TS             int64  // milissegundos da ação; 0 = nenhuma ação ainda
	Kept           bool
	// Locked: quem enviou a mensagem desfez o guardar; ninguém mais pode guardá-la (só ele).
	Locked bool
}

// PinStore guarda fixadas e guardadas (implementado por internal/store). Seguro para uso
// concorrente.
type PinStore interface {
	// ApplyPin grava a ação se ela for tão nova quanto a gravada (TS). Fixar além de MaxPins
	// desafixa as mais antigas. changed = algo mudou.
	ApplyPin(p Pin) (changed bool, err error)
	// PinRows devolve todas as linhas da conversa (inclusive desafixadas e vencidas), para
	// desfazer uma ação que falhou com RestorePins.
	PinRows(chatJID string) ([]Pin, error)
	RestorePins(chatJID string, rows []Pin) error
	// Pins devolve as fixadas válidas em now (unix): mensagem existente e não apagada, não
	// vencida; a fixada mais recentemente primeiro, no máximo MaxPins.
	Pins(chatJID string, now int64) ([]Pin, error)

	// MarkEphemeral registra que a mensagem é temporária (não muda uma já registrada).
	MarkEphemeral(chatJID, msgID string) error
	// KeepOf devolve o estado da mensagem temporária; nil = não é temporária.
	KeepOf(chatJID, msgID string) (*Keep, error)
	// ApplyKeep grava a ação se ela for tão nova quanto a gravada; force grava sempre
	// (desfazer uma ação que falhou).
	ApplyKeep(k Keep, force bool) (changed bool, err error)
	// KeptIDs devolve os IDs das mensagens guardadas da conversa.
	KeptIDs(chatJID string) ([]string, error)
}

// Pins é implementado pelos backends que fixam e guardam mensagens. Opcional: a UI testa
// `backend.(model.Pins)`. As leituras são locais e rápidas; as ações usam a rede e, se o
// envio falhar, devolvem o estado local ao anterior (com EvPins/EvMessageChanged) e o erro.
type Pins interface {
	PinnedMessages(chatJID string) ([]Pin, error)
	// PinMessage fixa a mensagem para todos por secs (um de PinDurations).
	PinMessage(chatJID, msgID string, secs int) error
	UnpinMessage(chatJID, msgID string) error

	KeepOf(chatJID, msgID string) (*Keep, error)
	KeptIDs(chatJID string) ([]string, error)
	// KeepMessage guarda (ou deixa de guardar) uma mensagem temporária para todos.
	KeepMessage(chatJID, msgID string, keep bool) error
}

// EvPins: as fixadas da conversa mudaram.
type EvPins struct{ ChatJID string }

func (EvPins) isEvent() {}

var (
	ErrPinAdmin     = errors.New("só administradores podem fixar mensagens neste grupo")
	ErrPinDuration  = errors.New("prazo inválido: use 24 horas, 7 dias ou 30 dias")
	ErrKeepLocked   = errors.New("quem enviou esta mensagem não permite que ela seja guardada")
	ErrNotEphemeral = errors.New("só mensagens temporárias podem ser guardadas")
	ErrPinRevoked   = errors.New("a mensagem foi apagada")
)
