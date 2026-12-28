package model

import "context"

// Extras reúne recursos além do bate-papo básico. É opcional: a UI testa
// `backend.(model.Extras)` e esconde o que não houver. Todos os métodos podem
// bloquear em rede (chamar fora da thread principal), salvo indicação.

type Profile struct {
	JID       string
	Name      string // push name (próprio) ou nome de exibição
	About     string // recado
	Phone     string // formatado
	Avatar    string // caminho local; "" = sem foto
	Business  bool
	Blocked   bool
	Groups    []Chat // grupos em comum (pode vir vazio)
	Ephemeral int    // segundos do temporizador de mensagens temporárias da conversa; 0 = desligado
}

type PrivacyValue string // "all", "contacts", "contact_blacklist", "none", "match_last_seen", "known" ...

type Privacy struct {
	LastSeen     PrivacyValue
	Online       PrivacyValue
	ProfilePhoto PrivacyValue
	About        PrivacyValue
	ReadReceipts PrivacyValue // "all" ou "none"
	GroupAdd     PrivacyValue
	CallAdd      PrivacyValue
}

// StatusItem é uma atualização de status (story) de um contato.
type StatusItem struct {
	ID        string
	SenderJID string
	TS        int64
	Type      MsgType // text, image, video, voice
	Text      string  // texto ou legenda
	Thumb     []byte
	MediaPath string // preenchido após DownloadStatus
	Seen      bool
	Extra     string // JSON: {"bg":"#rrggbb","font":n} para status de texto
}

type StatusFeed struct {
	SenderJID string
	Name      string
	Items     []StatusItem // ordem cronológica; só as últimas 24 h
}

type Extras interface {
	// --- perfil próprio ---
	MyProfile(ctx context.Context) (*Profile, error)
	SetMyName(ctx context.Context, name string) error
	SetMyAbout(ctx context.Context, about string) error
	SetMyAvatar(ctx context.Context, imagePath string) error // "" remove

	// --- contatos ---
	ContactProfile(ctx context.Context, jid string) (*Profile, error)
	Block(ctx context.Context, jid string, blocked bool) error
	Blocked(ctx context.Context) ([]Contact, error)
	// CheckPhone diz se o número tem WhatsApp e devolve o JID (para "nova conversa" por número).
	CheckPhone(ctx context.Context, phone string) (jid string, ok bool, err error)

	// --- grupos ---
	CreateGroup(ctx context.Context, name string, participants []string) (jid string, err error)
	LeaveGroup(ctx context.Context, jid string) error
	SetGroupName(ctx context.Context, jid, name string) error
	SetGroupTopic(ctx context.Context, jid, topic string) error
	SetGroupAvatar(ctx context.Context, jid, imagePath string) error
	// UpdateParticipants: action = "add", "remove", "promote", "demote".
	UpdateParticipants(ctx context.Context, jid string, participants []string, action string) error
	GroupInviteLink(ctx context.Context, jid string, reset bool) (string, error)
	JoinGroupLink(ctx context.Context, link string) (jid string, err error)
	// JoinGroupInvite aceita o convite recebido numa mensagem (não é o link): grupo, quem
	// convidou, código e validade (Unix, 0 = sem prazo) vêm da própria mensagem.
	JoinGroupInvite(ctx context.Context, group, inviter, code string, expiration int64) (jid string, err error)
	// SetGroupSettings: ponteiros nulos não alteram. announce = só admins enviam; locked = só admins editam dados.
	SetGroupSettings(ctx context.Context, jid string, announce, locked *bool) error

	// --- conversa ---
	// SetEphemeral define mensagens temporárias (0, 86400, 604800 ou 7776000 segundos).
	SetEphemeral(ctx context.Context, chatJID string, seconds int) error
	ClearChat(ctx context.Context, chatJID string) error // limpa as mensagens, mantém a conversa

	// --- status (stories) ---
	StatusFeeds() ([]StatusFeed, error) // rápido (local)
	DownloadStatus(ctx context.Context, senderJID, id string) (path string, err error)
	MarkStatusSeen(ctx context.Context, senderJID, id string) error
	PostTextStatus(ctx context.Context, text string) error
	PostMediaStatus(ctx context.Context, path string, kind MsgType, caption string) error

	// --- privacidade e conta ---
	GetPrivacy(ctx context.Context) (*Privacy, error)
	SetPrivacy(ctx context.Context, field string, value PrivacyValue) error // field: "last", "online", "profile", "status", "readreceipts", "groupadd", "calladd"
	// PairPhone inicia o pareamento por código (alternativa ao QR) e devolve o código de 8 caracteres.
	PairPhone(ctx context.Context, phone string) (code string, err error)
	// LinkPreview busca título/descrição/miniatura de uma URL para anexar ao texto enviado.
	LinkPreview(ctx context.Context, url string) (title, desc string, thumb []byte, err error)

	// --- histórico ---
	// RequestHistory pede ao celular (aparelho principal) até count mensagens anteriores à
	// mais antiga que existe neste computador. Retorna assim que o pedido sai; o resultado
	// chega por EvHistoryLoaded (sempre, inclusive por tempo esgotado). Um pedido repetido
	// para a mesma conversa enquanto o anterior não terminou é ignorado. Exige ao menos uma
	// mensagem local na conversa (é a referência do pedido); sem ela, devolve erro.
	RequestHistory(ctx context.Context, chatJID string, count int) error
}

// EvHistoryLoaded: terminou um pedido de RequestHistory. Added = mensagens novas gravadas
// (0 = o celular não tem mais nada); Err != "" = falhou (texto pronto para exibir).
type EvHistoryLoaded struct {
	ChatJID string
	Added   int
	Err     string
}

func (EvHistoryLoaded) isEvent() {}

// EvStatus: o feed de status mudou.
type EvStatus struct{ SenderJID string }

func (EvStatus) isEvent() {}

// Chaves de configuração (Store.Setting) compartilhadas entre UI e backend.
const (
	SetTheme          = "theme"           // "", "light", "dark"
	SetAppLang        = "app_lang"        // interface: "" (padrão, idioma do sistema), "pt" ou "en"; vale ao reiniciar
	SetBubbleColor    = "bubble_color"    // cor do balão enviado: "" (verde, padrão) ou "blue" (#284686)
	SetNotify         = "notify"          // "1" (padrão) ou "0"
	SetNotifyPreview  = "notify_preview"  // "1" (padrão) mostra o texto; "0" esconde
	SetNotifySound    = "notify_sound"    // "1" ou "0"
	SetCacheMaxMB     = "cache_max_mb"    // teto do cache de mídia; padrão 300
	SetWhisperLang    = "whisper_lang"    // "auto" (padrão), "pt", ...
	SetAutoDownload   = "auto_download"   // "none" (padrão), "images", "all"
	SetEnterSends     = "enter_sends"     // "1" (padrão) ou "0"
	SetReadReceipts   = "send_read"       // "1" (padrão): enviar confirmações de leitura
	SetAutoTranscribe = "auto_transcribe" // "0" (padrão) ou "1": transcrever áudios recebidos ao abrir
	SetSpellLang      = "spell_lang"      // corretor: "auto" (padrão, idioma do sistema), "pt", "en", "pt+en", "off"
	SetViewOnceKeep   = "view_once_keep"  // "0" (padrão): visualização única abre uma vez; "1": pode rever (viewonce.go)
)
