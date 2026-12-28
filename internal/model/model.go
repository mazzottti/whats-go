// Package model é o contrato entre store, wa, media e ui.
// Não importa GTK, whatsmeow nem SQLite. Mudanças aqui afetam todos os pacotes.
package model

import "context"

const (
	AppID   = "app.whatsgo.WhatsGo" // igual ao nome do .desktop (sem extensão)
	AppName = "Whats-Go"
	DataDir = "whatsapp-linux" // dentro de $XDG_DATA_HOME; nome antigo, mantido para não perder conversas e pareamento
)

type MsgType string

const (
	TypeText        MsgType = "text"
	TypeImage       MsgType = "image"
	TypeVideo       MsgType = "video"
	TypeGIF         MsgType = "gif"   // vídeo mp4 com gifPlayback
	TypeAudio       MsgType = "audio" // arquivo de áudio
	TypeVoice       MsgType = "voice" // mensagem de voz (ptt)
	TypeDocument    MsgType = "document"
	TypeSticker     MsgType = "sticker"  // webp, pode ser animado
	TypeLocation    MsgType = "location" // Extra: {"lat":..,"lng":..,"name":..,"address":..}
	TypeContact     MsgType = "contact"  // Extra: {"contacts":[{"name":..,"vcard":..}]}
	TypePoll        MsgType = "poll"     // Text = pergunta; Extra: {"options":[{"name":..,"voters":[jid..]}],"max":n}
	TypeSystem      MsgType = "system"   // evento de grupo, chamada perdida etc.; Text já legível
	TypeRevoked     MsgType = "revoked"  // apagada para todos
	TypeUnsupported MsgType = "unsupported"
)

type Status int

const (
	StatusError     Status = -1
	StatusPending   Status = 0 // relógio
	StatusSent      Status = 1 // um tique
	StatusDelivered Status = 2 // dois tiques
	StatusRead      Status = 3 // dois tiques azuis
	StatusPlayed    Status = 4 // áudio ouvido
)

type Chat struct {
	JID         string
	Name        string // já resolvido para exibição (contato, push name, assunto do grupo ou número)
	IsGroup     bool
	LastTS      int64 // unix, segundos
	LastPreview string
	// remetente da última mensagem, só em grupo e quando não fui eu (prévia "Nome: texto")
	LastSender, LastSenderName string
	LastFromMe                 bool
	LastStatus                 Status
	Unread                     int // -1 = marcada como não lida manualmente
	Pinned                     bool
	MutedUntil                 int64 // unix; 0 = não silenciada; -1 = para sempre
	Archived                   bool
	AvatarPath                 string // arquivo em disco, vazio = usar iniciais
}

type Reaction struct {
	SenderJID string `json:"s"`
	Emoji     string `json:"e"`
}

type Message struct {
	Seq        int64 // rowid no SQLite; cursor de paginação junto com TS
	ChatJID    string
	ID         string
	SenderJID  string // usuário sem device (ex.: 5511...@s.whatsapp.net)
	SenderName string // nome de exibição no momento do recebimento (útil em grupos)
	FromMe     bool
	TS         int64 // unix, segundos
	Type       MsgType
	Text       string // corpo ou legenda

	QuotedID      string
	QuotedSender  string // JID
	QuotedPreview string

	Status Status

	Thumb     []byte // JPEG pequeno embutido (poucos KB); nil se não houver
	MediaMeta []byte // opaco: o pacote wa serializa aqui o necessário para baixar depois
	MediaPath string // caminho local se já baixada/enviada
	Mime      string
	FileName  string
	FileSize  int64
	Duration  int // segundos (áudio/vídeo)
	Width     int
	Height    int
	Waveform  []byte // 64 amostras 0..100 para mensagem de voz

	Starred    bool
	Edited     bool
	Forwarded  bool
	ViewOnce   bool
	Mentions   []string // JIDs mencionados
	Reactions  []Reaction
	Transcript string // transcrição local de áudio
	Extra      string // JSON específico do tipo (ver MsgType)
}

// Cursor identifica uma posição na conversa para paginação.
type Cursor struct {
	TS  int64
	Seq int64
}

// Store é implementado por internal/store (SQLite). Seguro para uso concorrente.
// Métodos que buscam um item devolvem (nil, nil) quando não existe.
type Store interface {
	Close() error

	// --- conversas ---
	// Chats devolve conversas ordenadas: fixadas primeiro, depois last_ts desc.
	Chats(archived bool) ([]Chat, error)
	Chat(jid string) (*Chat, error)
	// EnsureChat cria a conversa se não existir; se name != "", atualiza o nome.
	EnsureChat(jid, name string, isGroup bool) error
	SetChatName(jid, name string) error
	// SetChatFlags altera só os ponteiros não nulos.
	SetChatFlags(jid string, pinned *bool, mutedUntil *int64, archived *bool) error
	SetChatAvatar(jid, path string) error
	SetUnread(jid string, n int) error
	DeleteChat(jid string) error // apaga a conversa e as mensagens
	ClearChat(jid string) error  // apaga só as mensagens
	// SearchChats busca por nome (case/acentos-insensível na medida do possível).
	SearchChats(q string) ([]Chat, error)

	// --- mensagens ---
	// PutMessage insere; se (chat,id) já existe, não altera e devolve inserted=false.
	// bumpChat: atualiza last_* da conversa se m.TS >= last_ts (cria a conversa se preciso).
	// incUnread: soma 1 em unread (só faz sentido com !m.FromMe).
	// Preenche m.Seq.
	PutMessage(m *Message, bumpChat, incUnread bool) (inserted bool, err error)
	// PutMessages insere em lote numa transação (sincronização de histórico), sem tocar em chats.
	PutMessages(ms []*Message) error
	// RecalcChat recalcula last_* da conversa a partir da mensagem mais recente.
	RecalcChat(jid string) error
	Message(chatJID, id string) (*Message, error)
	// MessagesBefore devolve até limit mensagens mais antigas que o cursor (nil = as mais recentes),
	// em ordem cronológica crescente.
	MessagesBefore(chatJID string, before *Cursor, limit int) ([]Message, error)
	// MessagesAfter devolve até limit mensagens mais novas que o cursor, em ordem crescente.
	MessagesAfter(chatJID string, after Cursor, limit int) ([]Message, error)
	// FirstUnread devolve a primeira não lida dada a contagem (só contam as de outros, sem
	// sistema nem apagadas); com contagem maior que o histórico, a mais antiga que conta.
	FirstUnread(chatJID string, unread int) (*Message, error)
	// UpdateMessage regrava todos os campos mutáveis da mensagem (chave: ChatJID+ID).
	UpdateMessage(m *Message) error
	// SetStatus só sobe o status (nunca rebaixa, exceto para StatusError). changed indica alteração.
	SetStatus(chatJID, id string, st Status) (changed bool, err error)
	SetMediaPath(chatJID, id, path string) error
	SetTranscript(chatJID, id, text string) error
	SetStarred(chatJID, id string, starred bool) error
	// SetReaction define a reação de sender; emoji "" remove.
	SetReaction(chatJID, id, senderJID, emoji string) error
	DeleteMessage(chatJID, id string) error
	// Starred devolve as favoritas; chatJID "" = todas as conversas. Mais recentes primeiro.
	Starred(chatJID string, limit int) ([]Message, error)
	// SearchMessages busca texto; chatJID "" = todas as conversas. Mais recentes primeiro.
	SearchMessages(q, chatJID string, limit int) ([]Message, error)
	// ClearMediaPaths zera media_path das mensagens (e das figurinhas favoritas) cujo
	// arquivo foi removido do cache.
	ClearMediaPaths(paths []string) error

	// --- figurinhas (seletor do compositor) ---
	// StickerMessages devolve até limit mensagens de figurinha (todas as conversas),
	// mais recentes primeiro.
	StickerMessages(limit int) ([]Message, error)
	// StickerRefs percorre as mensagens de figurinha minhas (fromMe) ou recebidas, mais
	// recentes primeiro, lendo só as colunas de StickerRef; fn devolve false para parar.
	StickerRefs(fromMe bool, fn func(StickerRef) bool) error
	// FavoriteStickers devolve as favoritas, mais recentes primeiro.
	FavoriteStickers(limit int) ([]Sticker, error)
	FavoriteSticker(key string) (*Sticker, error)
	// PutFavoriteSticker insere ou substitui (chave Sticker.Key).
	PutFavoriteSticker(s *Sticker) error
	// DeleteFavoriteSticker apaga a favorita e o arquivo dela na pasta permanente.
	DeleteFavoriteSticker(key string) error
	SetFavoriteStickerPath(key, path string) error
	// KeepFavoriteStickerFile copia src (WebP ou Lottie) para a pasta permanente das
	// favoritas (ao lado do banco, fora do cache), aponta a favorita para a cópia e devolve
	// o caminho. Se src já está na pasta, só grava o caminho. Erro se a chave não é favorita
	// ou se o banco está só na memória.
	KeepFavoriteStickerFile(key, src string) (string, error)
	// MigrateFavoriteStickerFiles copia para a pasta permanente as favoritas cujo arquivo
	// ainda está em outro lugar (cache). Devolve quantas foram copiadas.
	MigrateFavoriteStickerFiles() (int, error)
	// PutPhoneStickers grava (substitui pela chave) figurinhas recentes informadas pelo
	// celular; PhoneStickers as devolve, mais recentes primeiro.
	PutPhoneStickers(ss []Sticker) error
	PhoneStickers(limit int) ([]Sticker, error)
	PhoneSticker(key string) (*Sticker, error)
	// ClearStickers apaga favoritas, recentes do celular e os arquivos permanentes (troca de conta).
	ClearStickers() error

	// --- tarefas (tasks.go) ---
	// Tasks devolve todas: pendentes com prazo (vencimento mais próximo primeiro), pendentes
	// sem prazo (mais recentes primeiro) e, por fim, as concluídas (concluída por último primeiro).
	// Cada uma vem com a contagem de anotações e a mais recente (Notes, LastNote, LastImage).
	Tasks() ([]Task, error)
	// PutTask insere (ID 0; preenche t.ID) ou regrava a tarefa inteira.
	PutTask(t *Task) error
	// DeleteTask apaga a tarefa e as anotações dela (com os arquivos das imagens).
	DeleteTask(id int64) error
	// TaskNotes devolve as anotações da tarefa em ordem cronológica.
	TaskNotes(taskID int64) ([]TaskNote, error)
	// AddTaskNote grava a anotação e preenche n.ID. Com n.Image, copia a imagem para a pasta
	// do Store (recusa o que não for imagem ou passar de MaxNoteImage) e troca n.Image pelo
	// caminho da cópia; se a gravação falhar, a cópia é apagada.
	AddTaskNote(n *TaskNote) error
	// SetTaskNoteText troca o texto da anotação (marcar um item de checklist).
	SetTaskNoteText(id int64, text string) error
	// DeleteTaskNote apaga a anotação e o arquivo da imagem dela.
	DeleteTaskNote(id int64) error

	// --- nota sobre o contato (contactnote.go) ---
	ContactNoteStore

	// --- configurações simples chave/valor ---
	Setting(key string) (string, error)
	SetSetting(key, value string) error
}

// ---------------------------------------------------------------------------
// Eventos emitidos pelo Backend. Chegam em goroutine qualquer; a UI deve
// reencaminhar para a thread principal (glib.IdleAdd).

type ConnState string

const (
	ConnConnecting   ConnState = "connecting"
	ConnQR           ConnState = "qr"      // QR em EvConn.QR; pareamento necessário
	ConnSyncing      ConnState = "syncing" // pareado, recebendo histórico
	ConnConnected    ConnState = "connected"
	ConnDisconnected ConnState = "disconnected" // vai reconectar sozinho
	ConnLoggedOut    ConnState = "logged_out"   // sessão removida; novo QR virá
)

type Event interface{ isEvent() }

type EvConn struct {
	State ConnState
	QR    string // conteúdo do QR quando State == ConnQR
	Err   string
}

// EvChat: a conversa mudou (nova mensagem, não lidas, nome, flags) ou foi apagada.
type EvChat struct {
	JID     string
	Deleted bool
}

// EvChatsReset: muitas conversas mudaram (histórico); recarregar a lista inteira.
type EvChatsReset struct{}

type EvMessageNew struct {
	ChatJID, ID string
	Notify      bool // true = mensagem recebida ao vivo de outra pessoa, conversa não silenciada
}

// EvMessageChanged: status, reação, edição, revogação, mídia baixada, transcrição etc.
type EvMessageChanged struct {
	ChatJID, ID string
	Deleted     bool // removida do banco (apagar para mim)
}

type EvTyping struct {
	ChatJID, SenderJID string
	Typing             bool
	Audio              bool // gravando áudio
}

type EvPresence struct {
	JID      string
	Online   bool
	LastSeen int64 // unix; 0 = desconhecido
}

func (EvConn) isEvent()           {}
func (EvChat) isEvent()           {}
func (EvChatsReset) isEvent()     {}
func (EvMessageNew) isEvent()     {}
func (EvMessageChanged) isEvent() {}
func (EvTyping) isEvent()         {}
func (EvPresence) isEvent()       {}

// ---------------------------------------------------------------------------

type SendOpts struct {
	QuotedID string // responder a esta mensagem
	// conversa de onde vem a mensagem citada, quando não é a de destino (responder em
	// particular a uma mensagem de grupo); "" = a própria conversa
	QuotedChat string
	Mentions   []string // JIDs
	// visualização única (só foto ou vídeo em SendMedia): a mensagem fica gravada com
	// ViewOnce e sem a mídia (sem MediaPath, miniatura nem dados para baixar de novo)
	ViewOnce bool
}

type Participant struct {
	JID, Name string
	Admin     bool
}

type GroupInfo struct {
	JID, Name, Topic string
	Participants     []Participant
}

type Contact struct {
	JID, Name, Phone string
}

// Backend é o que a UI enxerga da conexão com o WhatsApp. Implementado por internal/wa
// (real) e por internal/demo (dados falsos). Todos os métodos podem bloquear em rede:
// a UI deve chamá-los fora da thread principal, exceto os marcados como "rápido".
type Backend interface {
	// Subscribe registra um receptor de eventos. Rápido.
	Subscribe(fn func(Event))
	// Start conecta (ou inicia o pareamento por QR) e retorna logo; o estado vem por EvConn.
	Start(ctx context.Context) error
	Stop()
	Logout() error
	SelfJID() string // rápido; "" se não pareado
	// DisplayName resolve um JID para nome de exibição. Rápido (cache local).
	DisplayName(jid string) string

	SendText(chatJID, text string, o SendOpts) error
	// SendMedia envia um arquivo local. kind: image, video, gif, audio, voice, document, sticker.
	// A mensagem aparece no store como pendente antes do upload terminar.
	SendMedia(chatJID, path string, kind MsgType, caption string, o SendOpts) error
	SendLocation(chatJID string, lat, lng float64, name string, o SendOpts) error
	SendContact(chatJID string, c Contact, o SendOpts) error
	SendPoll(chatJID, question string, options []string, maxSelect int) error
	VotePoll(chatJID, msgID string, options []string) error
	SendReaction(chatJID, msgID, emoji string) error // "" remove
	EditMessage(chatJID, msgID, newText string) error
	RevokeMessage(chatJID, msgID string) error // apagar para todos
	DeleteForMe(chatJID, msgID string) error
	StarMessage(chatJID, msgID string, starred bool) error
	ForwardMessage(fromChatJID, msgID, toChatJID string) error

	// MarkRead envia confirmações de leitura das não lidas e zera o contador.
	MarkRead(chatJID string) error
	MarkUnread(chatJID string) error
	SetTyping(chatJID string, typing, audio bool)
	SubscribePresence(jid string)

	PinChat(chatJID string, pinned bool) error
	MuteChat(chatJID string, until int64) error // 0 = reativar som, -1 = para sempre
	ArchiveChat(chatJID string, archived bool) error
	DeleteChat(chatJID string) error

	// DownloadMedia baixa a mídia para o cache em disco (se ainda não estiver) e devolve o caminho.
	DownloadMedia(ctx context.Context, chatJID, msgID string) (path string, err error)
	// Transcribe transcreve áudio localmente, grava no store e emite EvMessageChanged.
	Transcribe(ctx context.Context, chatJID, msgID string) (string, error)
	// Avatar devolve o caminho da foto de perfil em cache, baixando se necessário. "" = sem foto.
	Avatar(ctx context.Context, jid string) (string, error)

	GroupInfo(ctx context.Context, jid string) (*GroupInfo, error)
	Contacts() ([]Contact, error) // para "nova conversa"
}

// ---------------------------------------------------------------------------

type MediaInfo struct {
	Mime     string
	Size     int64
	Width    int
	Height   int
	Duration int // segundos
}

// MediaTools é implementado por internal/media. Usa ffmpeg/whisper como subprocessos,
// para não manter nada disso na memória do app.
type MediaTools interface {
	// CachePath devolve onde gravar a mídia de uma mensagem (cria diretórios). ext com ponto.
	CachePath(chatJID, msgID, ext string) string
	// AvatarPath devolve onde gravar a foto de perfil de um JID.
	AvatarPath(jid string) string
	Probe(path string) (MediaInfo, error)
	// Thumbnail gera JPEG pequeno (lado maior ~100px, <10 KB) de imagem, vídeo ou sticker.
	Thumbnail(path string) ([]byte, error)
	// ToVoiceNote converte para ogg/opus mono 16 kHz e calcula a waveform (64 amostras 0..100).
	ToVoiceNote(ctx context.Context, src string) (dst string, waveform []byte, duration int, err error)
	// ToMP4 converte GIF/vídeo para mp4 h264 compatível com o WhatsApp.
	ToMP4(ctx context.Context, src string) (dst string, err error)
	// ToSticker converte imagem para webp 512x512.
	ToSticker(ctx context.Context, src string) (dst string, err error)
	// Transcribe devolve o texto de um arquivo de áudio (whisper.cpp, pt-BR automático).
	Transcribe(ctx context.Context, path string) (string, error)
	// Touch marca o arquivo como usado agora (para a limpeza LRU).
	Touch(path string)
}
