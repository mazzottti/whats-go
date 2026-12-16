package wa

// Figurinhas do celular (favoritas e recentes) cujo link de download venceu.
//
// A figurinha que existe só no celular chega pelo app state (StickerAction) ou pelo histórico
// (StickerMetadata) com o caminho da mídia (directPath), a chave e os hashes. Esse caminho é
// um link assinado da CDN: "oe" é o vencimento (epoch em hexadecimal) e "oh" a assinatura.
// Depois de vencido o servidor responde 403/404/410, e reler o app state devolve o mesmo
// link (visto em log real). Recuperação:
//  1. a mesma figurinha numa mensagem local (mesmo FileEncSHA256, MediaKey ou FileSHA256)
//     com o arquivo no disco ou link ainda válido (só um GET, sem pedir reenvio da mensagem);
//  2. pedido de reenvio ao próprio celular: mensagem "peer" (só para o aparelho principal da
//     conta) PeerDataOperationRequestMessage do tipo UPLOAD_STICKER com o FileSHA256 de cada
//     figurinha. O celular sobe o arquivo de novo e responde com
//     PeerDataOperationRequestResponseMessage (StanzaID = ID do pedido) trazendo uma
//     StickerMessage com o link novo por figurinha.
//
// StickerFile não espera a resposta: enfileira a chave e devolve model.ErrStickerRenewing. Os
// pedidos são agrupados (renewGather), em lotes de até renewBatchMax, um lote por vez e com
// renewGap entre eles; sem resposta em renewTimeout, o lote falha. Cada chave é pedida no
// máximo uma vez a cada renewEvery na sessão (RetryStickers, manual, ignora esse intervalo,
// mas não mais que uma vez por renewRetryMin). O resultado sai em model.EvStickerFiles.
//
// SUPOSIÇÕES (sem como confirmar sem a conta real):
//   - RequestStickerReupload.fileSHA256 é string: usamos o SHA-256 do arquivo em base64
//     padrão (o mesmo formato da chave da favorita e do índice do app state);
//   - a resposta traz em StickerMessage.FileSHA256 o mesmo hash; se não trouxer, casamos por
//     FileEncSHA256 ou MediaKey;
//   - a resposta pode vir em partes: depois de cada uma, espera mais renewMore; o que não
//     veio até lá (ou até renewTimeout) conta como falha.
//
// Cada lote deixa uma linha no log do sistema (sem identificar figurinhas), para dar para
// conferir essas suposições no uso real.
//
// Nada é escrito no app state da conta.

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"net/url"
	"strconv"
	"sync"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

const (
	renewGather   = 300 * time.Millisecond // junta as chaves pedidas em sequência
	renewBatchMax = 20                     // chaves por pedido
	renewGap      = 4 * time.Second        // pausa entre lotes
	renewTimeout  = 45 * time.Second       // espera pela resposta do celular
	renewMore     = 10 * time.Second       // espera por mais partes depois de uma resposta
	renewEvery    = 4 * time.Hour          // no máximo um pedido automático por chave
	renewRetryMin = time.Minute            // "tentar de novo" manual
	favIndexTTL   = time.Minute
	favIndexMax   = 1500 // mensagens de figurinha (minhas e recebidas, cada) no índice
)

// estados de uma chave na renovação
const (
	rnQueued = iota + 1
	rnSent
	rnFailed
	rnDone
)

type renewKey struct {
	st   int
	last time.Time  // último pedido (ou falha de envio)
	fav  bool       // favorita (arquivo vai para a pasta permanente) ou recente do celular
	meta *mediaMeta // link antigo: casa a resposta por FileEncSHA256/MediaKey
}

type renewBatch struct {
	id   string
	keys []string
	resp chan *waE2E.PeerDataOperationRequestResponseMessage
}

type msgRef struct{ chat, id string }

type favRecovery struct {
	c *Client
	// substituíveis nos testes (servidor e celular falsos)
	download func(ctx context.Context, meta *mediaMeta, path string) error
	send     func(ctx context.Context, id string, msg *waE2E.Message) error
	newID    func() string
	gather   time.Duration
	gap      time.Duration
	timeout  time.Duration
	more     time.Duration
	every    time.Duration

	mu      sync.Mutex
	keys    map[string]*renewKey
	queue   []string
	wake    chan struct{}
	pending *renewBatch
	bootID  string // pedido SEND_RECENT_STICKER_BOOTSTRAP em aberto
	batches int    // lotes enviados (testes)
	idx     map[string]msgRef
	idxAt   time.Time
}

func (r *favRecovery) init(c *Client) {
	r.c = c
	r.keys = map[string]*renewKey{}
	r.wake = make(chan struct{}, 1)
	r.gather, r.gap, r.timeout, r.more, r.every = renewGather, renewGap, renewTimeout, renewMore, renewEvery
	r.download = func(ctx context.Context, meta *mediaMeta, path string) error {
		cli, err := c.connectedWA()
		if err != nil {
			return err
		}
		return downloadSticker(ctx, cli, meta, path)
	}
	r.send = func(ctx context.Context, id string, msg *waE2E.Message) error {
		cli, err := c.readyWA()
		if err != nil {
			return err
		}
		// o mesmo que cli.SendPeerMessage, mas com o ID escolhido antes (a resposta pode
		// chegar antes de o envio retornar)
		_, err = cli.SendMessage(ctx, cli.Store.ID.ToNonAD(), msg, whatsmeow.SendRequestExtra{Peer: true, ID: id})
		return err
	}
	r.newID = func() string {
		if cli := c.wa(); cli != nil {
			return string(cli.GenerateMessageID())
		}
		return fmt.Sprintf("STK%d", time.Now().UnixNano())
	}
}

// reset esquece tudo (troca de conta).
func (r *favRecovery) reset() {
	r.mu.Lock()
	r.keys = map[string]*renewKey{}
	r.queue = nil
	r.idx = nil
	r.bootID = ""
	r.mu.Unlock()
}

// linkGone: o servidor recusou o link (vencido ou revogado).
func linkGone(err error) bool {
	return errors.Is(err, whatsmeow.ErrMediaDownloadFailedWith403) || errors.Is(err, whatsmeow.ErrMediaDownloadFailedWith404) ||
		errors.Is(err, whatsmeow.ErrMediaDownloadFailedWith410)
}

// linkExpiry lê o vencimento ("oe", epoch em hexadecimal) do caminho/URL da mídia.
func linkExpiry(p string) (time.Time, bool) {
	u, err := url.Parse(p)
	if err != nil {
		return time.Time{}, false
	}
	oe := u.Query().Get("oe")
	if oe == "" {
		return time.Time{}, false
	}
	v, err := strconv.ParseInt(oe, 16, 64)
	if err != nil || v <= 0 {
		return time.Time{}, false
	}
	return time.Unix(v, 0), true
}

// forget apaga o estado da chave (link novo pelo app state ou pelo histórico).
func (r *favRecovery) forget(key string) {
	r.mu.Lock()
	delete(r.keys, key)
	r.mu.Unlock()
}

// state devolve o erro a usar já, sem rede, para a chave: renovando ou falhou há pouco.
func (r *favRecovery) state(key string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	k := r.keys[key]
	switch {
	case k == nil:
		return nil
	case k.st == rnQueued || k.st == rnSent:
		return model.ErrStickerRenewing
	case k.st == rnFailed && time.Since(k.last) < r.every:
		return model.ErrStickerExpired
	}
	return nil
}

// fetch baixa a figurinha do celular para path, com a recuperação descrita no topo.
// Devolve o caminho baixado (path ou o arquivo de uma mensagem local).
func (r *favRecovery) fetch(ctx context.Context, s model.Sticker, meta *mediaMeta, path string, fav bool) (string, error) {
	if err := r.state(s.Key); err != nil {
		return "", err
	}
	exp, known := linkExpiry(meta.GetDirectPath())
	if !known || exp.After(time.Now()) {
		err := r.download(ctx, meta, path)
		if err == nil || !linkGone(err) {
			return path, err
		}
		r.c.log.Infof("figurinha %s: servidor recusou o download: %v", s.Key, err)
	}
	if p, ok := r.fromLocal(ctx, s, meta, fav); ok {
		return p, nil
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	return "", r.request(s.Key, meta, fav, false)
}

// request enfileira o pedido de reenvio da chave. Devolve ErrStickerRenewing (pedido feito
// ou em andamento) ou ErrStickerExpired (falhou há menos de renewEvery).
func (r *favRecovery) request(key string, meta *mediaMeta, fav, manual bool) error {
	if key == "" || meta == nil {
		return model.ErrStickerExpired
	}
	r.mu.Lock()
	k := r.keys[key]
	switch {
	case k == nil:
		k = &renewKey{}
		r.keys[key] = k
	case k.st == rnQueued || k.st == rnSent:
		r.mu.Unlock()
		return model.ErrStickerRenewing
	case !k.last.IsZero() && time.Since(k.last) < r.every && !manual,
		!k.last.IsZero() && time.Since(k.last) < renewRetryMin:
		r.mu.Unlock()
		return model.ErrStickerExpired
	}
	k.st, k.fav, k.meta = rnQueued, fav, meta
	r.queue = append(r.queue, key)
	r.mu.Unlock()
	select {
	case r.wake <- struct{}{}:
	default:
	}
	return model.ErrStickerRenewing
}

// retry: "tentar de novo" manual para as chaves que falharam.
func (r *favRecovery) retry(keys []string) {
	c := r.c
	for _, key := range keys {
		var raw []byte
		fav := false
		if f, _ := c.store.FavoriteSticker(key); f != nil {
			raw, fav = f.Meta, true
		} else if p, _ := c.store.PhoneSticker(key); p != nil {
			raw = p.Meta
		}
		if meta, err := decodeMeta(raw); err == nil {
			_ = r.request(key, meta, fav, true)
		}
	}
}

// loop envia os lotes, um por vez (goroutine iniciada em New).
func (r *favRecovery) loop() {
	defer r.c.wg.Done()
	ctx := r.c.baseCtx
	for {
		select {
		case <-ctx.Done():
			return
		case <-r.wake:
		}
		if !sleepCtx(ctx, r.gather) {
			return
		}
		for {
			b := r.take()
			if b == nil {
				break
			}
			r.run(ctx, b)
			if !sleepCtx(ctx, r.gap) {
				return
			}
		}
	}
}

// take tira da fila o próximo lote (até renewBatchMax chaves) e o marca como em andamento.
// Chave esquecida ou já pedida enquanto esperava (forget) é pulada.
func (r *favRecovery) take() *renewBatch {
	r.mu.Lock()
	defer r.mu.Unlock()
	var keys []string
	now := time.Now()
	for len(r.queue) > 0 && len(keys) < renewBatchMax {
		k := r.queue[0]
		r.queue = r.queue[1:]
		if st := r.keys[k]; st != nil && st.st == rnQueued {
			st.st, st.last = rnSent, now
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return nil
	}
	b := &renewBatch{id: r.newID(), keys: keys,
		resp: make(chan *waE2E.PeerDataOperationRequestResponseMessage, renewBatchMax)}
	r.pending = b
	r.batches++
	return b
}

func stickerReuploadMsg(keys []string) *waE2E.Message {
	req := &waE2E.PeerDataOperationRequestMessage{
		PeerDataOperationRequestType: waE2E.PeerDataOperationRequestType_UPLOAD_STICKER.Enum(),
	}
	for _, k := range keys {
		req.RequestStickerReupload = append(req.RequestStickerReupload,
			&waE2E.PeerDataOperationRequestMessage_RequestStickerReupload{FileSHA256: proto.String(k)})
	}
	return &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
		Type:                            waE2E.ProtocolMessage_PEER_DATA_OPERATION_REQUEST_MESSAGE.Enum(),
		PeerDataOperationRequestMessage: req,
	}}
}

// run envia um lote e espera a resposta (inteira ou em partes) ou o prazo; baixa o que veio e
// avisa a interface.
func (r *favRecovery) run(ctx context.Context, b *renewBatch) {
	defer func() {
		r.mu.Lock()
		if r.pending == b {
			r.pending = nil
		}
		r.mu.Unlock()
	}()
	sctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	err := r.send(sctx, b.id, stickerReuploadMsg(b.keys))
	cancel()
	if err != nil {
		log.Printf("figurinhas: pedido de reenvio ao celular não enviado: %v", err)
		r.finish(b.keys, nil)
		return
	}
	r.mu.Lock()
	cand := map[string]*renewKey{}
	for _, k := range b.keys {
		if st := r.keys[k]; st != nil { // nil: a conta trocou ou o link foi renovado por fora
			cand[k] = st
		}
	}
	r.mu.Unlock()
	ready := map[string]string{}
	start, parts, results := time.Now(), 0, 0
	codes := map[string]int{}
	t := time.NewTimer(r.timeout)
	defer t.Stop()
	for waiting := true; waiting && len(cand) > 0 && results < len(b.keys); {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			waiting = false
		case resp := <-b.resp:
			parts++
			for _, res := range resp.GetPeerDataOperationResult() {
				results++
				codes[res.GetMediaUploadResult().String()]++
			}
			r.apply(ctx, resp, cand, ready)
			t.Reset(r.more)
		}
	}
	log.Printf("figurinhas: pedidas %d ao celular; %d resposta(s) em %.0f s com %d resultado(s) %v; %d pronta(s)",
		len(b.keys), parts, time.Since(start).Seconds(), results, codes, len(ready))
	r.finish(b.keys, ready)
}

// apply grava os links novos de uma resposta e baixa os arquivos: a chave sai de cand e, se o
// arquivo veio, entra em ready com o caminho.
func (r *favRecovery) apply(ctx context.Context, resp *waE2E.PeerDataOperationRequestResponseMessage, cand map[string]*renewKey, ready map[string]string) {
	c := r.c
	for _, res := range resp.GetPeerDataOperationResult() {
		sm := res.GetStickerMessage()
		if sm == nil || sm.GetDirectPath() == "" && sm.GetURL() == "" {
			continue
		}
		key := matchReupload(sm, cand)
		if key == "" {
			log.Print("figurinhas: o celular mandou uma figurinha que não corresponde a nenhuma pedida")
			continue
		}
		st := cand[key]
		delete(cand, key)
		meta := metaFromSticker(sm)
		if len(meta.FileSHA256) != 32 && st.meta != nil {
			meta.FileSHA256 = st.meta.FileSHA256
		}
		path, err := c.saveRenewed(ctx, key, st.fav, meta, sm)
		if err != nil {
			log.Printf("figurinhas: link novo, mas o download falhou: %v", err)
			continue
		}
		ready[key] = path
	}
}

// matchReupload acha a chave pedida que corresponde à figurinha da resposta.
func matchReupload(sm *waE2E.StickerMessage, cand map[string]*renewKey) string {
	if len(sm.GetFileSHA256()) == 32 {
		if k := base64.StdEncoding.EncodeToString(sm.GetFileSHA256()); cand[k] != nil {
			return k
		}
	}
	for k, st := range cand {
		if st == nil || st.meta == nil {
			continue
		}
		if len(st.meta.FileEncSHA256) > 0 && bytes.Equal(st.meta.FileEncSHA256, sm.GetFileEncSHA256()) ||
			len(st.meta.MediaKey) > 0 && bytes.Equal(st.meta.MediaKey, sm.GetMediaKey()) {
			return k
		}
	}
	return ""
}

// saveRenewed grava o link novo (favorita ou recente do celular) e baixa o arquivo.
func (c *Client) saveRenewed(ctx context.Context, key string, fav bool, meta *mediaMeta, sm *waE2E.StickerMessage) (string, error) {
	raw := encodeMeta(meta)
	lottie := sm.GetIsLottie()
	if fav {
		f, _ := c.store.FavoriteSticker(key)
		if f == nil {
			return "", errors.New(i18n.T("não é mais favorita"))
		}
		f.Meta, lottie = raw, f.Lottie || lottie
		if err := c.store.PutFavoriteSticker(f); err != nil {
			return "", err
		}
	} else if p, _ := c.store.PhoneSticker(key); p != nil {
		p.Meta = raw
		if err := c.store.PutPhoneStickers([]model.Sticker{*p}); err != nil {
			return "", err
		}
	}
	path := c.stickerCachePath(key, lottie)
	dctx, cancel := context.WithTimeout(ctx, time.Minute)
	err := c.favs.download(dctx, meta, path)
	cancel()
	if err != nil {
		return "", err
	}
	if fav {
		return c.keepFavorite(key, path, true), nil
	}
	return path, nil
}

// finish encerra as chaves do lote: as de ready ficam prontas, as demais falham. Emite o evento.
func (r *favRecovery) finish(keys []string, ready map[string]string) {
	ev := model.EvStickerFiles{Ready: ready}
	r.mu.Lock()
	for _, k := range keys {
		st := r.keys[k]
		if st == nil {
			continue
		}
		if _, ok := ready[k]; ok {
			st.st = rnDone
		} else {
			st.st = rnFailed
			ev.Failed = append(ev.Failed, k)
		}
	}
	r.mu.Unlock()
	r.c.emit(ev)
}

// onPeerResponse trata a resposta do celular a um pedido nosso (figurinhas). A whatsmeow não
// trata estes tipos; chamada antes do processamento comum das mensagens. Devolve true se a
// mensagem era uma resposta de pedido "peer" (tratada aqui ou ignorada).
func (c *Client) onPeerResponse(evt *events.Message) bool {
	resp := evt.Message.GetProtocolMessage().GetPeerDataOperationRequestResponseMessage()
	if resp == nil {
		return false
	}
	// só do aparelho principal da própria conta
	if !evt.Info.IsFromMe || evt.Info.Sender.Device != 0 {
		return true
	}
	r := &c.favs
	// UPLOAD_STICKER vale 0, o mesmo que campo ausente: o que decide é o StanzaID ser nosso
	switch resp.GetPeerDataOperationRequestType() {
	case waE2E.PeerDataOperationRequestType_UPLOAD_STICKER:
		r.mu.Lock()
		b := r.pending
		r.mu.Unlock()
		if b != nil && resp.GetStanzaID() == b.id {
			select {
			case b.resp <- resp:
			default:
			}
		}
	case waE2E.PeerDataOperationRequestType_SEND_RECENT_STICKER_BOOTSTRAP:
		c.onRecentBootstrap(resp)
	}
	return true
}

// --- figurinha igual numa mensagem local ------------------------------------------------

// fromLocal procura a figurinha nas mensagens locais. Só usa o arquivo já baixado ou um GET
// do link da mensagem (sem pedir o reenvio da mensagem ao celular, que faria esperar).
// Favorita achada fica ligada à mensagem.
func (r *favRecovery) fromLocal(ctx context.Context, s model.Sticker, meta *mediaMeta, fav bool) (string, bool) {
	c := r.c
	ref, ok := r.lookup(meta)
	if !ok {
		return "", false
	}
	m, _ := c.store.Message(ref.chat, ref.id)
	if m == nil {
		return "", false
	}
	p := m.MediaPath
	if !fileExists(p) {
		mm, err := decodeMeta(m.MediaMeta)
		if err != nil {
			return "", false
		}
		p = c.cachePath(m)
		if err := r.download(ctx, mm, p); err != nil {
			return "", false
		}
		_ = c.store.SetMediaPath(m.ChatJID, m.ID, p)
	}
	if fav {
		if f, _ := c.store.FavoriteSticker(s.Key); f != nil {
			f.ChatJID, f.MsgID = ref.chat, ref.id
			if len(f.Thumb) == 0 {
				f.Thumb = m.Thumb
			}
			_ = c.store.PutFavoriteSticker(f)
			p = c.keepFavorite(s.Key, p, false)
		}
	}
	r.forget(s.Key)
	c.log.Infof("figurinha %s: recuperada pela mensagem %s", s.Key, ref.id)
	return p, true
}

// lookup consulta o índice (hash → mensagem), remontado no máximo uma vez por favIndexTTL.
func (r *favRecovery) lookup(meta *mediaMeta) (msgRef, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.idx == nil || time.Since(r.idxAt) > favIndexTTL {
		r.idx = map[string]msgRef{}
		r.idxAt = time.Now()
		for _, mine := range []bool{true, false} {
			n := 0
			_ = r.c.store.StickerRefs(mine, func(sr model.StickerRef) bool {
				n++
				if mm, err := decodeMeta(sr.Meta); err == nil {
					for _, k := range hashKeys(mm) {
						if _, dup := r.idx[k]; !dup {
							r.idx[k] = msgRef{sr.ChatJID, sr.ID}
						}
					}
				}
				return n < favIndexMax
			})
		}
	}
	for _, k := range hashKeys(meta) {
		if ref, ok := r.idx[k]; ok {
			return ref, true
		}
	}
	return msgRef{}, false
}

// hashKeys: identificadores da mídia (o SHA-256 todo zero é o marcador de "desconhecido").
func hashKeys(m *mediaMeta) []string {
	var out []string
	add := func(prefix string, b []byte) {
		if len(b) == 0 || bytes.Count(b, []byte{0}) == len(b) {
			return
		}
		out = append(out, prefix+base64.StdEncoding.EncodeToString(b))
	}
	add("e:", m.FileEncSHA256)
	add("k:", m.MediaKey)
	add("s:", m.FileSHA256)
	return out
}
