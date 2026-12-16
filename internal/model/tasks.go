package model

// Tarefas: lista de afazeres local, criada a partir de mensagens ou avulsa. Nada é enviado
// ao WhatsApp.

// Task é uma tarefa. Os campos Msg* são um retrato da mensagem no momento em que a tarefa
// foi criada: continuam valendo se a mensagem for apagada ou editada depois.
type Task struct {
	ID      int64  // 0 = ainda não gravada
	ChatJID string // conversa de origem; "" = tarefa avulsa
	MsgID   string

	MsgType  MsgType
	Preview  string // prévia legível da mensagem (texto, "🎤 Mensagem de voz (0:21)", nome do documento…)
	Sender   string // nome do remetente ("Você" para mim)
	ChatName string
	MsgTS    int64  // unix, segundos
	Thumb    []byte // miniatura da mídia (JPEG pequeno); nil se não houver

	Comment string
	Created int64 // unix
	Due     int64 // unix do início do dia do prazo (horário local); 0 = sem prazo
	Done    int64 // unix da conclusão; 0 = pendente

	// Só leitura (preenchidos por Store.Tasks; PutTask ignora).
	Notes     int    // quantidade de anotações
	LastNote  string // texto da anotação mais recente
	LastImage bool   // a anotação mais recente tem imagem
}

// TaskNote é uma anotação escrita no detalhe da tarefa: texto, imagem ou os dois.
type TaskNote struct {
	ID     int64 // 0 = ainda não gravada
	TaskID int64
	Text   string
	TS     int64 // unix
	// Image é a imagem anexada ("" = nenhuma). O Store é dono do arquivo: em AddTaskNote é o
	// caminho de origem, que ele copia para a pasta dele; em TaskNotes volta o caminho completo
	// da cópia (que pode ter sumido do disco).
	Image string
}

// MaxNoteImage é o tamanho máximo da imagem de uma anotação.
const MaxNoteImage = 20 << 20

// EvTasks: as tarefas ou as anotações mudaram (o painel e o detalhe abertos se releem).
type EvTasks struct{}

func (EvTasks) isEvent() {}
