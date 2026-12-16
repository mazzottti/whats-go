// Package wa implementa model.Backend sobre a whatsmeow: conexão, pareamento por QR,
// recebimento e gravação de mensagens no store, envio, mídia e app state.
package wa

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	_ "github.com/mattn/go-sqlite3" // driver SQLite (cgo) para a sessão
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waCompanionReg"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
	waLog "go.mau.fi/whatsmeow/util/log"
	"google.golang.org/protobuf/proto"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

// Config configura o cliente.
type Config struct {
	DataDir string           // pasta de dados; a sessão fica em DataDir/session.db
	Store   model.Store      // obrigatório
	Media   model.MediaTools // opcional
	Log     waLog.Logger     // opcional (nil = silencioso)
}

var (
	errNoMedia      = errors.New("mensagem sem mídia")
	errNotConnected = errors.New("não conectado ao WhatsApp")
	errNotFound     = errors.New("mensagem não encontrada")
)

// Client implementa model.Backend.
type Client struct {
	cfg   Config
	store model.Store
	media model.MediaTools
	log   waLog.Logger

	container *sqlstore.Container

	mu     sync.RWMutex
	cli    *whatsmeow.Client
	subs   []func(model.Event)
	cancel context.CancelFunc
	done   chan struct{}
	runCtx context.Context

	baseCtx    context.Context
	baseCancel context.CancelFunc

	relogin   chan struct{} // pede ao laço principal um novo pareamento
	reconnect chan struct{} // pede ao laço principal uma nova conexão (ex.: fim de banimento temporário)

	// presença: a UI informa o foco da janela por SetActive; o estado é reenviado a cada conexão.
	active       atomic.Bool
	presenceMu   sync.Mutex
	presenceSent int // 0 = nada enviado nesta conexão; 1 = available; 2 = unavailable

	// fim (unix nano) da janela de sincronização offline: mensagens recebidas nela não notificam.
	offlineUntil atomic.Int64

	names    *lru[string, string]
	lidCache *lru[string, types.JID]

	connected atomic.Bool
	syncing   atomic.Bool
	syncTimer *time.Timer
	syncMu    sync.Mutex

	// chamadas recebidas ainda sem desfecho (para registrar chamada perdida)
	calls *lru[string, callInfo]

	avatarMiss *lru[string, int64] // JIDs sem foto (evita consultar o servidor toda hora)

	// pedidos de reenvio de mídia aguardando resposta
	retryMu   sync.Mutex
	retryWait map[string]chan *mediaRetryResult

	stickerQ chan stickerJob
	// leitura única das figurinhas favoritas do celular em andamento (stickers.go)
	stickerSyncing atomic.Bool
	// figurinhas do celular com link vencido (stickers_recover.go)
	favs favRecovery
	// cópia das favoritas antigas do cache para a pasta permanente já disparada nesta sessão
	favMigrated atomic.Bool
	wg          sync.WaitGroup

	x  extState     // recursos extras (extras*.go)
	ct contatoState // nota do contato e recusa de chamadas (contato.go)

	pins pinState // quem pode fixar em cada grupo (pins.go)
}

var _ model.Backend = (*Client)(nil)

func init() {
	// Identificação do aparelho vinculado (aparece no celular).
	store.SetOSInfo(model.AppName, [3]uint32{1, 0, 0})
	store.DeviceProps.PlatformType = waCompanionReg.DeviceProps_DESKTOP.Enum()
	// Histórico: pede sincronização completa limitada (~6 meses / 256 MB).
	hc := store.DeviceProps.HistorySyncConfig
	hc.FullSyncDaysLimit = proto.Uint32(180)
	hc.FullSyncSizeMbLimit = proto.Uint32(256)
	hc.StorageQuotaMb = proto.Uint32(2048)
	store.DeviceProps.RequireFullSync = proto.Bool(true)
}

// New abre (ou cria) a sessão em DataDir/session.db.
func New(cfg Config) (*Client, error) {
	if cfg.Store == nil {
		return nil, errors.New(i18n.T("wa: Config.Store é obrigatório"))
	}
	if cfg.DataDir == "" {
		return nil, errors.New(i18n.T("wa: Config.DataDir é obrigatório"))
	}
	if cfg.Log == nil {
		cfg.Log = waLog.Noop
	}
	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		return nil, err
	}
	dsn := "file:" + filepath.Join(cfg.DataDir, "session.db") +
		"?_foreign_keys=on&_journal_mode=WAL&_busy_timeout=10000&_synchronous=NORMAL"
	ctx := context.Background()
	container, err := sqlstore.New(ctx, "sqlite3", dsn, cfg.Log.Sub("Database")) // i18n: não traduz
	if err != nil {
		return nil, fmt.Errorf(i18n.T("wa: abrindo sessão: %w"), err)
	}
	c := &Client{
		cfg:        cfg,
		store:      cfg.Store,
		media:      cfg.Media,
		log:        cfg.Log,
		container:  container,
		relogin:    make(chan struct{}, 1),
		reconnect:  make(chan struct{}, 1),
		names:      newLRU[string, string](2048),
		lidCache:   newLRU[string, types.JID](2048),
		calls:      newLRU[string, callInfo](32),
		avatarMiss: newLRU[string, int64](1024),
		retryWait:  make(map[string]chan *mediaRetryResult),
		stickerQ:   make(chan stickerJob, 256),
	}
	c.baseCtx, c.baseCancel = context.WithCancel(context.Background())
	// Carrega o dispositivo já, para SelfJID/DisplayName funcionarem antes de Start.
	if dev, err := container.GetFirstDevice(ctx); err == nil {
		c.cli = c.newWAClient(dev)
	}
	c.x.init()
	c.favs.init(c)
	c.wg.Add(3)
	go c.favs.loop()
	go c.stickerWorker()
	go c.autoDownloadWorker()
	return c, nil
}

func (c *Client) newWAClient(dev *store.Device) *whatsmeow.Client {
	cli := whatsmeow.NewClient(dev, c.log.Sub("Client")) // i18n: não traduz
	cli.EnableAutoReconnect = true
	cli.InitialAutoReconnect = true
	cli.AutomaticMessageRerequestFromPhone = true
	cli.AutoTrustIdentity = true
	cli.UseRetryMessageStore = true
	cli.EmitAppStateEventsOnFullSync = false // contatos em massa vão direto ao store da whatsmeow
	cli.AddEventHandler(c.handleEvent)
	return cli
}

// wa devolve o cliente whatsmeow atual (pode trocar após logout).
func (c *Client) wa() *whatsmeow.Client {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.cli
}

// bg é o contexto de fundo do cliente (cancelado em Close).
func (c *Client) bg() context.Context { return c.baseCtx }

func (c *Client) opCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(c.baseCtx, 90*time.Second)
}

// Subscribe registra um receptor de eventos.
func (c *Client) Subscribe(fn func(model.Event)) {
	c.mu.Lock()
	c.subs = append(c.subs, fn)
	c.mu.Unlock()
}

func (c *Client) emit(e model.Event) {
	c.mu.RLock()
	subs := c.subs
	c.mu.RUnlock()
	for _, fn := range subs {
		fn(e)
	}
}

func evChat(jid string) model.Event         { return model.EvChat{JID: jid} }
func evChatsReset() model.Event             { return model.EvChatsReset{} }
func evChanged(chat, id string) model.Event { return model.EvMessageChanged{ChatJID: chat, ID: id} }

func (c *Client) emitConn(st model.ConnState, qr, errText string) {
	c.emit(model.EvConn{State: st, QR: qr, Err: errText})
}

// SelfJID devolve o próprio JID (sem dispositivo) ou "".
func (c *Client) SelfJID() string {
	j := c.selfJID()
	if j.IsEmpty() {
		return ""
	}
	return j.String()
}

// Start conecta (ou inicia pareamento) em segundo plano.
func (c *Client) Start(ctx context.Context) error {
	c.mu.Lock()
	if c.cancel != nil {
		c.mu.Unlock()
		return nil
	}
	runCtx, cancel := context.WithCancel(ctx)
	c.runCtx, c.cancel = runCtx, cancel
	done := make(chan struct{})
	c.done = done
	c.mu.Unlock()
	go func() {
		defer close(done)
		c.run(runCtx)
	}()
	return nil
}

// Stop desconecta e encerra o laço de conexão. Pode ser seguido de novo Start.
func (c *Client) Stop() {
	c.mu.Lock()
	cancel, done := c.cancel, c.done
	c.cancel, c.done = nil, nil
	cli := c.cli
	c.mu.Unlock()
	if cancel == nil {
		return
	}
	cancel()
	if cli != nil {
		cli.Disconnect()
	}
	if done != nil {
		<-done
	}
	c.connected.Store(false)
}

// Close encerra tudo e fecha o banco da sessão (o store do app não é fechado aqui).
func (c *Client) Close() error {
	c.Stop()
	// eventos atrasados da whatsmeow não devem chegar ao store depois que o app o fechar
	if cli := c.wa(); cli != nil {
		cli.RemoveEventHandlers()
	}
	c.baseCancel()
	c.wg.Wait()
	return c.container.Close()
}

// Logout desvincula o aparelho, apaga a sessão e volta a gerar QR.
func (c *Client) Logout() error {
	cli := c.wa()
	if cli == nil || cli.Store.ID == nil {
		return errNotConnected
	}
	ctx, cancel := c.opCtx()
	defer cancel()
	err := cli.Logout(ctx)
	if err != nil {
		// força a remoção local mesmo se o servidor não respondeu
		cli.Disconnect()
		_ = cli.Store.Delete(ctx)
	}
	c.connected.Store(false)
	c.names.Clear()
	c.lidCache.Clear()
	c.emitConn(model.ConnLoggedOut, "", "")
	select {
	case c.relogin <- struct{}{}:
	default:
	}
	return nil
}

// run é o laço de vida da conexão: pareia quando não há sessão e repareia após logout.
func (c *Client) run(ctx context.Context) {
	// pedidos antigos (ex.: Logout chamado com o laço parado) não valem para esta execução
	drain(c.relogin)
	drain(c.reconnect)
	for ctx.Err() == nil {
		cli := c.wa()
		if cli == nil || cli.Store.Deleted {
			dev, err := c.container.GetFirstDevice(ctx)
			if err != nil {
				c.emitConn(model.ConnDisconnected, "", fmt.Sprintf(i18n.T("sessão: %v"), err))
				if !sleepCtx(ctx, 10*time.Second) {
					return
				}
				continue
			}
			cli = c.newWAClient(dev)
			c.mu.Lock()
			old := c.cli
			c.cli = cli
			c.mu.Unlock()
			if old != nil {
				old.RemoveEventHandlers()
			}
		}
		if cli.BackgroundEventCtx != ctx {
			cli.BackgroundEventCtx = ctx
		}
		c.emitConn(model.ConnConnecting, "", "")
		if cli.Store.ID == nil {
			if !c.pair(ctx, cli) {
				continue
			}
		} else {
			// sessão existente: se a conta mudou, o app.db não pode misturar conversas
			c.checkAccount(*cli.Store.ID, false)
			if err := cli.ConnectContext(ctx); err != nil {
				c.emitConn(model.ConnDisconnected, "", err.Error())
				if !sleepCtx(ctx, 15*time.Second) {
					return
				}
				continue
			}
		}
		// conectado (ou reconectando sozinho): espera fim, logout ou novo pareamento
		select {
		case <-ctx.Done():
			cli.Disconnect()
			return
		case <-c.reconnect:
			cli.Disconnect()
		case <-c.relogin:
			cli.Disconnect()
			// a whatsmeow apaga a sessão em paralelo ao evento LoggedOut; espera e garante a remoção
			for i := 0; i < 10 && !cli.Store.Deleted; i++ {
				if !sleepCtx(ctx, 500*time.Millisecond) {
					return
				}
			}
			if !cli.Store.Deleted {
				dctx, cancel := context.WithTimeout(ctx, 30*time.Second)
				if err := cli.Store.Delete(dctx); err != nil {
					c.log.Warnf("apagando sessão após logout: %v", err)
				}
				cancel()
			}
		}
	}
}

func drain(ch chan struct{}) {
	select {
	case <-ch:
	default:
	}
}

// pair conduz o pareamento por QR. true = pareado e conectado.
func (c *Client) pair(ctx context.Context, cli *whatsmeow.Client) bool {
	qrCh, err := cli.GetQRChannel(ctx)
	if err != nil {
		c.emitConn(model.ConnDisconnected, "", err.Error())
		sleepCtx(ctx, 5*time.Second)
		return false
	}
	if err := cli.ConnectContext(ctx); err != nil {
		c.emitConn(model.ConnDisconnected, "", err.Error())
		sleepCtx(ctx, 10*time.Second)
		return false
	}
	// Só QR expirado volta logo; erros (cliente desatualizado, pareamento recusado etc.) esperam mais
	// para não martelar o servidor.
	wait := 30 * time.Second
	for {
		var item whatsmeow.QRChannelItem
		var ok bool
		select {
		case <-ctx.Done():
			// Disconnect não gera evento: sem isto o canal de QR poderia nunca fechar e Stop travaria.
			cli.Disconnect()
			return false
		case item, ok = <-qrCh:
		}
		if !ok {
			break
		}
		switch item.Event {
		case whatsmeow.QRChannelEventCode:
			c.emitConn(model.ConnQR, item.Code, "")
		case whatsmeow.QRChannelSuccess.Event:
			c.syncing.Store(true)
			c.emitConn(model.ConnSyncing, "", "")
			return true
		case whatsmeow.QRChannelTimeout.Event:
			// QR expirou sem leitura: gera outro ciclo
			wait = 2 * time.Second
			c.emitConn(model.ConnDisconnected, "", i18n.T("QR expirou"))
		case whatsmeow.QRChannelEventError:
			msg := i18n.T("erro no pareamento")
			if item.Error != nil {
				msg = item.Error.Error()
			}
			c.emitConn(model.ConnDisconnected, "", msg)
		case whatsmeow.QRChannelClientOutdated.Event:
			wait = 5 * time.Minute
			c.emitConn(model.ConnDisconnected, "", i18n.T("versão do cliente desatualizada (atualizar whatsmeow)"))
		default:
			c.emitConn(model.ConnDisconnected, "", item.Event)
		}
	}
	cli.Disconnect()
	sleepCtx(ctx, wait)
	return false
}

// SetActive informa se a janela está em foco. Ativo = presença "disponível" (o celular deixa de
// notificar e os recibos de entrega ficam normais); inativo = "indisponível". Idempotente, não
// bloqueia e é seguro sem conexão: o estado é guardado e reenviado a cada conexão.
// Estado inicial: inativo.
func (c *Client) SetActive(active bool) {
	if c.active.Swap(active) == active {
		return
	}
	if cli := c.wa(); cli == nil || !cli.IsLoggedIn() {
		return // será enviado ao conectar
	}
	go c.syncPresence()
}

// resetPresence esquece o que foi enviado (nova conexão) e reenvia o estado atual.
func (c *Client) resetPresence() {
	c.presenceMu.Lock()
	c.presenceSent = 0
	c.presenceMu.Unlock()
	go c.syncPresence()
}

// syncPresence envia o estado de presença desejado se ele ainda não foi enviado nesta conexão.
// Serializado: a última chamada sempre envia o valor mais recente de c.active.
func (c *Client) syncPresence() {
	c.presenceMu.Lock()
	defer c.presenceMu.Unlock()
	cli := c.wa()
	if cli == nil || !cli.IsLoggedIn() {
		return
	}
	want, state := 2, types.PresenceUnavailable
	if c.active.Load() {
		want, state = 1, types.PresenceAvailable
	}
	if c.presenceSent == want {
		return
	}
	ctx, cancel := context.WithTimeout(c.baseCtx, 30*time.Second)
	defer cancel()
	if err := cli.SendPresence(ctx, state); err != nil {
		// ErrNoPushName logo após parear: reenviado quando o nome chegar pelo app state
		c.log.Debugf("presença %s não enviada: %v", state, err)
		return
	}
	c.presenceSent = want
}

const settingAccount = "account_jid"

// checkAccount garante que o app.db é da conta jid. Se havia outra conta gravada, apaga todas as
// conversas antes de sincronizar. fresh = pareamento novo (o histórico será reenviado): nesse caso
// também limpa dados sem dono registrado.
func (c *Client) checkAccount(jid types.JID, fresh bool) {
	if jid.IsEmpty() {
		return
	}
	acc := jid.ToNonAD().String()
	old, err := c.store.Setting(settingAccount)
	if err != nil {
		c.log.Warnf("lendo %s: %v", settingAccount, err)
		return
	}
	if old == acc {
		return
	}
	if old != "" || fresh {
		n := c.wipeChats()
		if n > 0 {
			c.log.Infof("conta mudou (%q → %s): %d conversas antigas apagadas", old, acc, n)
		}
		// figurinhas favoritas e recentes (com os arquivos permanentes) eram da outra conta
		if err := c.store.ClearStickers(); err != nil {
			c.log.Warnf("apagando figurinhas da conta anterior: %v", err)
		}
		c.favs.reset()
		c.emit(model.EvStickers{})
		c.clearContactNotes()
		c.clearLabels() // etiquetas eram da outra conta (labels.go)
	}
	if err := c.store.SetSetting(settingAccount, acc); err != nil {
		c.log.Warnf("gravando %s: %v", settingAccount, err)
	}
}

// wipeChats apaga todas as conversas (e mensagens) do app.db.
func (c *Client) wipeChats() int {
	n := 0
	for _, arch := range []bool{false, true} {
		chats, err := c.store.Chats(arch)
		if err != nil {
			c.log.Warnf("listando conversas: %v", err)
			continue
		}
		for _, ch := range chats {
			if c.store.DeleteChat(ch.JID) == nil {
				n++
			}
		}
	}
	c.names.Clear()
	c.lidCache.Clear()
	c.avatarMiss.Clear()
	if n > 0 {
		c.emit(evChatsReset())
	}
	return n
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// markSyncing liga o estado "sincronizando" e o desliga após um período sem novos blocos de histórico.
func (c *Client) markSyncing() {
	c.syncMu.Lock()
	defer c.syncMu.Unlock()
	if !c.syncing.Swap(true) {
		c.emitConn(model.ConnSyncing, "", "")
	}
	if c.syncTimer != nil {
		c.syncTimer.Stop()
	}
	c.syncTimer = time.AfterFunc(20*time.Second, func() {
		if c.syncing.Swap(false) && c.connected.Load() {
			c.emitConn(model.ConnConnected, "", "")
		}
	})
}

// connectedState informa o estado após conectar.
func (c *Client) connectedState() model.ConnState {
	if c.syncing.Load() {
		return model.ConnSyncing
	}
	return model.ConnConnected
}

func parseJID(s string) (types.JID, error) {
	j, err := types.ParseJID(s)
	if err != nil {
		return j, fmt.Errorf(i18n.T("JID inválido %q: %w"), s, err)
	}
	if j.IsEmpty() {
		return j, errors.New(i18n.T("JID vazio"))
	}
	return j, nil
}
