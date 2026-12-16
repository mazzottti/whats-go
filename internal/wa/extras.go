package wa

// Recursos opcionais (model.Extras): perfil, contatos, grupos, mensagens temporárias, status,
// privacidade, pareamento por código e prévia de links. Estado próprio fica em extState,
// cujo valor zero é utilizável depois de init (chamado em New).

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

var _ model.Extras = (*Client)(nil)

var errNotPaired = errors.New("nenhuma conta vinculada: pareie o aparelho primeiro")

// extState guarda o estado dos recursos extras (tudo limitado em tamanho).
type extState struct {
	eph *lru[string, ephVal] // temporizador por conversa (espelho do store)

	statusMu sync.Mutex // serializa leitura-alteração-gravação do arquivo de status

	groupsMu sync.Mutex
	groups   *joinedCache

	blockMu sync.Mutex
	blocked map[string]bool // usuários bloqueados (número ou LID), só enquanto válido
	blockAt time.Time

	previews *lru[string, linkPreview] // prévias buscadas pela UI (URL → dados)

	dlQ chan dlJob // fila de download automático

	// histórico sob demanda (history_demand.go): pedidos em andamento por conversa
	histMu      sync.Mutex
	hist        map[string]*histReq
	histSend    func(ctx context.Context, msg *waE2E.Message) (reqID string, err error) // testes: substitui o envio pela rede
	histTimeout time.Duration                                                           // testes: 0 = histDemandTimeout
}

func (x *extState) init() {
	x.eph = newLRU[string, ephVal](512)
	x.previews = newLRU[string, linkPreview](32)
	x.dlQ = make(chan dlJob, 32)
	x.hist = map[string]*histReq{}
}

// extrasEvent recebe todos os eventos depois do tratamento principal (handleEvent).
func (c *Client) extrasEvent(raw any) {
	switch evt := raw.(type) {
	case *events.Message:
		c.extrasOnMessage(evt)
	case *events.GroupInfo:
		if evt.Ephemeral != nil {
			secs := uint32(0)
			if evt.Ephemeral.IsEphemeral {
				secs = evt.Ephemeral.DisappearingTimer
			}
			ts := evt.Timestamp
			if ts.IsZero() {
				ts = time.Now()
			}
			c.noteEphemeral(evt.JID.String(), secs, ts.Unix(), true)
		}
		if len(evt.Join) > 0 || len(evt.Leave) > 0 || evt.Name != nil || evt.Delete != nil {
			c.forgetJoinedGroups()
		}
	case *events.JoinedGroup:
		c.forgetJoinedGroups()
		if evt.IsEphemeral {
			c.noteEphemeral(evt.JID.String(), evt.DisappearingTimer, time.Now().Unix(), false)
		}
	case *events.Blocklist:
		c.forgetBlocklist()
	case *events.LoggedOut:
		c.forgetJoinedGroups()
		c.forgetBlocklist()
	case *events.Connected:
		c.schedulePhoneSync()
	case *events.AppState:
		c.onAppStateSticker(evt)
	}
}

// extrasOnMessage: status, temporizador e download automático (mensagem já gravada por onMessage).
func (c *Client) extrasOnMessage(evt *events.Message) {
	if evt.Info.Chat == types.StatusBroadcastJID {
		c.onStatusMessage(evt, true)
		return
	}
	if skipChat(evt.Info.Chat) || evt.Info.Category == "peer" {
		return
	}
	c.trackEphemeralFromMessage(evt)
	c.pinsOnMessage(evt) // fixar, guardar e marca de temporária (pins.go)
	c.maybeAutoDownload(evt)
}

// readyWA devolve o cliente pareado e conectado, com erros claros em pt-BR.
func (c *Client) readyWA() (*whatsmeow.Client, error) {
	cli := c.wa()
	if cli == nil || cli.Store == nil || cli.Store.ID == nil {
		return nil, errNotPaired
	}
	if !cli.IsConnected() {
		return nil, errNotConnected
	}
	return cli, nil
}

// ctxOp limita a operação de rede pelo contexto do chamador e pelo do cliente.
func (c *Client) ctxOp(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, d)
	stop := context.AfterFunc(c.baseCtx, cancel)
	return ctx, func() { stop(); cancel() }
}

// ptErr traduz erros comuns da whatsmeow para mensagens legíveis no idioma da interface (mantendo
// o original encadeado).
func ptErr(op string, err error) error {
	if err == nil {
		return nil
	}
	msg := ""
	switch {
	case errors.Is(err, errNotConnected), errors.Is(err, errNotPaired):
		return err
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, whatsmeow.ErrIQTimedOut):
		msg = "o servidor não respondeu a tempo"
	case errors.Is(err, context.Canceled):
		msg = "operação cancelada"
	case errors.Is(err, whatsmeow.ErrNotConnected):
		return errNotConnected
	case errors.Is(err, whatsmeow.ErrNotLoggedIn):
		return errNotPaired
	case errors.Is(err, whatsmeow.ErrGroupInviteLinkUnauthorized):
		msg = "só administradores podem ver ou trocar o link de convite"
	case errors.Is(err, whatsmeow.ErrNotInGroup):
		msg = "você não participa deste grupo"
	case errors.Is(err, whatsmeow.ErrGroupNotFound):
		msg = "grupo não encontrado"
	case errors.Is(err, whatsmeow.ErrInviteLinkInvalid):
		msg = "link de convite inválido"
	case errors.Is(err, whatsmeow.ErrInviteLinkRevoked):
		msg = "este link de convite foi revogado"
	case errors.Is(err, whatsmeow.ErrInvalidImageFormat):
		msg = "o WhatsApp recusou a imagem (formato inválido)"
	case errors.Is(err, whatsmeow.ErrInvalidDisappearingTimer):
		msg = "duração de mensagens temporárias inválida"
	case errors.Is(err, whatsmeow.ErrRecipientNotOnWhatsApp):
		msg = "este número não está no WhatsApp"
	case errors.Is(err, whatsmeow.ErrPhoneNumberTooShort):
		msg = "número de telefone curto demais"
	case errors.Is(err, whatsmeow.ErrPhoneNumberIsNotInternational):
		msg = "o número precisa estar no formato internacional"
	case errors.Is(err, whatsmeow.ErrIQNotAuthorized), errors.Is(err, whatsmeow.ErrIQForbidden):
		msg = "sem permissão (pode ser preciso ser administrador)"
	case errors.Is(err, whatsmeow.ErrIQNotFound):
		msg = "não encontrado no servidor"
	case errors.Is(err, whatsmeow.ErrIQNotAcceptable), errors.Is(err, whatsmeow.ErrIQBadRequest):
		msg = "o servidor recusou o pedido"
	case errors.Is(err, whatsmeow.ErrIQRateOverLimit):
		msg = "muitas tentativas; aguarde um pouco"
	case errors.Is(err, whatsmeow.ErrAppStateUpdate):
		msg = "o servidor recusou a sincronização com o celular"
	default:
		return fmt.Errorf("%s: %w", i18n.T(op), err)
	}
	return fmt.Errorf("%s: %s (%w)", i18n.T(op), i18n.T(msg), err)
}

// setting lê uma configuração compartilhada (vazio em caso de erro).
func (c *Client) setting(key string) string {
	v, err := c.store.Setting(key)
	if err != nil {
		return ""
	}
	return v
}

// userJID interpreta JID de usuário ou número de telefone vindo da UI e normaliza.
func (c *Client) userJID(s string) (types.JID, error) {
	if j, err := types.ParseJID(s); err == nil && !j.IsEmpty() && j.Server != "" && j.User != "" {
		j = c.norm(j)
		if j.Server != types.DefaultUserServer && j.Server != types.HiddenUserServer {
			return j, fmt.Errorf(i18n.T("%s não é um contato"), s)
		}
		return j, nil
	}
	digits, err := normalizePhone(s)
	if err != nil {
		return types.EmptyJID, err
	}
	return types.NewJID(digits, types.DefaultUserServer), nil
}
