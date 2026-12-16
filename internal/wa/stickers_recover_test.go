package wa

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waSyncAction"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"

	"whats-go/internal/model"
)

// Servidor falso da CDN: os caminhos em gone respondem com o código dado (403/404/410).
type fakeCDN struct {
	mu    sync.Mutex
	gone  map[string]error
	calls int
}

func (f *fakeCDN) download(_ context.Context, meta *mediaMeta, path string) error {
	f.mu.Lock()
	f.calls++
	err := f.gone[meta.GetDirectPath()]
	f.mu.Unlock()
	if err != nil {
		return fmt.Errorf("%w (falso)", err)
	}
	return os.WriteFile(path, []byte("RIFF\x00\x00\x00\x00WEBPVP8 "+meta.GetDirectPath()), 0o600)
}

func (f *fakeCDN) expire(path string, err error) { f.mu.Lock(); f.gone[path] = err; f.mu.Unlock() }
func (f *fakeCDN) n() int                        { f.mu.Lock(); defer f.mu.Unlock(); return f.calls }

// Celular falso: grava os pedidos de reenvio e, se answer != nil, responde como o aparelho
// principal (evento entregue pelo mesmo caminho da rede: handleEvent).
type fakePhone struct {
	c       *Client
	mu      sync.Mutex
	batches [][]string
	at      []time.Time
	boot    int
	answer  func(id string, keys []string) *events.Message
	fail    error
}

func (p *fakePhone) send(_ context.Context, id string, msg *waE2E.Message) error {
	req := msg.GetProtocolMessage().GetPeerDataOperationRequestMessage()
	if req.GetPeerDataOperationRequestType() == waE2E.PeerDataOperationRequestType_SEND_RECENT_STICKER_BOOTSTRAP {
		p.mu.Lock()
		p.boot++
		fail := p.fail
		p.mu.Unlock()
		return fail
	}
	var keys []string
	for _, r := range req.GetRequestStickerReupload() {
		keys = append(keys, r.GetFileSHA256())
	}
	p.mu.Lock()
	p.batches = append(p.batches, keys)
	p.at = append(p.at, time.Now())
	answer, fail := p.answer, p.fail
	p.mu.Unlock()
	if fail != nil {
		return fail
	}
	if answer != nil {
		if evt := answer(id, keys); evt != nil {
			go p.c.handleEvent(evt)
		}
	}
	return nil
}

func (p *fakePhone) sent() [][]string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([][]string(nil), p.batches...)
}

func shaOf(name string) []byte { h := sha256.Sum256([]byte(name)); return h[:] }
func keyOf(name string) string { return base64.StdEncoding.EncodeToString(shaOf(name)) }

// link vencido pelo "oe" (1990): nem tenta o GET
const oldPath = "/v/t62.15575-24/1_n.enc?ccb=11-4&oh=x&oe=5F5E1000&_nc_sid=5e03e0"

// link que ainda "valeria" pelo oe, mas o servidor recusa
const livePath = "/v/t62.15575-24/2_n.enc?ccb=11-4&oh=y&oe=7FFFFFFF&_nc_sid=5e03e0"

func phoneAction(name, path string) *waSyncAction.StickerAction {
	return &waSyncAction.StickerAction{DirectPath: proto.String(path + "&k=" + name), MediaKey: []byte("chave-" + name),
		FileEncSHA256: []byte("enc-" + name), Mimetype: proto.String("image/webp"), IsFavorite: proto.Bool(true)}
}

// putPhoneFav grava a favorita como chega do app state (chave = SHA-256 do arquivo em base64).
func putPhoneFav(t *testing.T, c *Client, name, path string) model.Sticker {
	t.Helper()
	c.applyPhoneFavorite([]string{appstate.IndexFavoriteSticker, keyOf(name)},
		&waSyncAction.SyncActionValue{Timestamp: proto.Int64(time.Now().UnixMilli()), StickerAction: phoneAction(name, path)})
	f, _ := c.store.FavoriteSticker(keyOf(name))
	if f == nil {
		t.Fatal("favorita não gravada")
	}
	return *f
}

func renewedSticker(name string) *waE2E.StickerMessage {
	return &waE2E.StickerMessage{DirectPath: proto.String("/v/novo/" + name + "?oe=7FFFFFFF"), MediaKey: []byte("chave-" + name),
		FileSHA256: shaOf(name), FileEncSHA256: []byte("enc-novo-" + name), Mimetype: proto.String("image/webp")}
}

// peerResp monta a resposta do celular ao pedido id.
func peerResp(id string, sender types.JID, fromMe bool, ss ...*waE2E.StickerMessage) *events.Message {
	var res []*waE2E.PeerDataOperationRequestResponseMessage_PeerDataOperationResult
	for _, s := range ss {
		res = append(res, &waE2E.PeerDataOperationRequestResponseMessage_PeerDataOperationResult{StickerMessage: s})
	}
	return &events.Message{
		Info: types.MessageInfo{MessageSource: types.MessageSource{Chat: tMe, Sender: sender, IsFromMe: fromMe},
			ID: "RESP-" + id, Category: "peer", Timestamp: time.Now()},
		Message: &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
			Type: waE2E.ProtocolMessage_PEER_DATA_OPERATION_REQUEST_RESPONSE_MESSAGE.Enum(),
			PeerDataOperationRequestResponseMessage: &waE2E.PeerDataOperationRequestResponseMessage{
				PeerDataOperationRequestType: waE2E.PeerDataOperationRequestType_UPLOAD_STICKER.Enum(),
				StanzaID:                     proto.String(id), PeerDataOperationResult: res,
			}}},
	}
}

// answerAll: o celular reenvia todas as figurinhas pedidas.
func answerAll(id string, keys []string) *events.Message {
	var ss []*waE2E.StickerMessage
	for _, k := range keys {
		ss = append(ss, renewedSticker(nameOf[k]))
	}
	return peerResp(id, tMe, true, ss...)
}

var nameOf = map[string]string{}

func init() {
	for i := range 200 {
		n := fmt.Sprintf("f%d", i)
		nameOf[keyOf(n)] = n
	}
	for _, n := range []string{"fav1", "fav2", "fav3", "a", "b", "c"} {
		nameOf[keyOf(n)] = n
	}
}

type recoverEnv struct {
	c     *Client
	fs    *fakeStore
	cdn   *fakeCDN
	phone *fakePhone
	log   *evLog
}

func newRecoverEnv(t *testing.T) *recoverEnv {
	c, fs, l := newTestClient(t)
	fs.keepDir = t.TempDir()
	cdn := &fakeCDN{gone: map[string]error{}}
	ph := &fakePhone{c: c}
	c.favs.download = cdn.download
	c.favs.send = ph.send
	c.favs.gather, c.favs.gap, c.favs.timeout = 20*time.Millisecond, 30*time.Millisecond, 300*time.Millisecond
	c.favs.more = 150 * time.Millisecond
	return &recoverEnv{c, fs, cdn, ph, l}
}

// files devolve os eventos EvStickerFiles recebidos.
func (e *recoverEnv) files() []model.EvStickerFiles {
	e.log.mu.Lock()
	defer e.log.mu.Unlock()
	var out []model.EvStickerFiles
	for _, ev := range e.log.evs {
		if f, ok := ev.(model.EvStickerFiles); ok {
			out = append(out, f)
		}
	}
	return out
}

// result: o último resultado da chave (caminho, veio, houve resultado).
func (e *recoverEnv) result(key string) (string, bool, bool) {
	fs := e.files()
	for i := len(fs) - 1; i >= 0; i-- {
		f := fs[i]
		if p, ok := f.Ready[key]; ok {
			return p, true, true
		}
		for _, k := range f.Failed {
			if k == key {
				return "", false, true
			}
		}
	}
	return "", false, false
}

// (a) O defeito do log real: link recusado (403/410/404) e o app state devolvendo o mesmo
// link. Sem o reenvio pelo celular a figurinha não vem; com o celular respondendo, vem.
func TestStickerDefectExpiredLinkRenewedByPhone(t *testing.T) {
	for _, code := range []error{whatsmeow.ErrMediaDownloadFailedWith403, whatsmeow.ErrMediaDownloadFailedWith410, whatsmeow.ErrMediaDownloadFailedWith404} {
		t.Run(code.Error(), func(t *testing.T) {
			e := newRecoverEnv(t)
			s := putPhoneFav(t, e.c, "fav1", livePath)
			e.cdn.expire(livePath+"&k=fav1", code)
			// releitura do app state: o mesmo link (o que acontecia na conta real)
			putPhoneFav(t, e.c, "fav1", livePath)

			// sem resposta do celular: pede, espera o prazo e falha
			_, err := e.c.StickerFile(context.Background(), s)
			if !errors.Is(err, model.ErrStickerRenewing) {
				t.Fatalf("esperado ErrStickerRenewing, veio %v", err)
			}
			waitFor(t, func() bool { _, _, done := e.result(s.Key); return done }, "falha do reenvio")
			if _, ok, _ := e.result(s.Key); ok {
				t.Fatal("sem resposta do celular a figurinha não poderia ter vindo")
			}
			if _, err := e.c.StickerFile(context.Background(), s); !errors.Is(err, model.ErrStickerExpired) {
				t.Fatalf("depois da falha: %v", err)
			}

			// com o celular respondendo (tentar de novo manual)
			e.phone.mu.Lock()
			e.phone.answer = answerAll
			e.phone.mu.Unlock()
			e.c.favs.mu.Lock()
			e.c.favs.keys[s.Key].last = time.Now().Add(-2 * renewRetryMin)
			e.c.favs.mu.Unlock()
			e.c.RetryStickers([]string{s.Key})
			waitFor(t, func() bool { _, ok, _ := e.result(s.Key); return ok }, "figurinha reenviada")
			p, _, _ := e.result(s.Key)
			if filepath.Dir(p) != e.fs.keepDir || !fileExists(p) {
				t.Fatalf("arquivo fora da pasta permanente: %q", p)
			}
			f, _ := e.fs.FavoriteSticker(s.Key)
			m, _ := decodeMeta(f.Meta)
			if f.Path != p || !strings.HasPrefix(m.DirectPath, "/v/novo/") {
				t.Fatalf("favorita sem o link novo: %+v / %+v", f, m)
			}
			if got, err := e.c.StickerFile(context.Background(), s); err != nil || got != p {
				t.Fatalf("StickerFile depois do reenvio: %q %v", got, err)
			}
			if n := len(e.phone.sent()); n != 2 {
				t.Fatalf("pedidos ao celular: %d (esperado 2)", n)
			}
		})
	}
}

// Link sabidamente vencido (oe no passado): nem tenta o GET e não espera o celular.
func TestStickerKnownExpiredSkipsDownload(t *testing.T) {
	e := newRecoverEnv(t)
	e.phone.answer = answerAll
	s := putPhoneFav(t, e.c, "fav2", oldPath)
	start := time.Now()
	if _, err := e.c.StickerFile(context.Background(), s); !errors.Is(err, model.ErrStickerRenewing) {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 100*time.Millisecond {
		t.Fatalf("StickerFile esperou %v", d)
	}
	if e.cdn.n() != 0 {
		t.Fatalf("tentou o link vencido: %d", e.cdn.n())
	}
	// enquanto renova, outra chamada não pede de novo
	if _, err := e.c.StickerFile(context.Background(), s); !errors.Is(err, model.ErrStickerRenewing) {
		t.Fatal(err)
	}
	waitFor(t, func() bool { _, ok, _ := e.result(s.Key); return ok }, "reenvio")
	if n := len(e.phone.sent()); n != 1 {
		t.Fatalf("pedidos: %d", n)
	}
}

func TestFavoriteExpiredRecoveredByLocalMessage(t *testing.T) {
	e := newRecoverEnv(t)
	c, fs := e.c, e.fs
	// a mesma figurinha (mesmo arquivo cifrado) chegou numa conversa e está no disco
	ev := stickerEvt("S9", shaOf("outro"))
	ev.Message.StickerMessage.FileEncSHA256 = []byte("enc-fav3")
	c.handleEvent(ev)
	file := filepath.Join(t.TempDir(), "s9.webp")
	_ = os.WriteFile(file, []byte("RIFF\x00\x00\x00\x00WEBPVP8 "), 0o600)
	chat := tAna.String()
	if err := fs.SetMediaPath(chat, "S9", file); err != nil {
		t.Fatal(err)
	}
	s := putPhoneFav(t, c, "fav3", livePath)
	e.cdn.expire(livePath+"&k=fav3", whatsmeow.ErrMediaDownloadFailedWith403)
	p, err := c.StickerFile(context.Background(), s)
	if err != nil || filepath.Dir(p) != fs.keepDir {
		t.Fatalf("esperada a cópia do arquivo da mensagem, veio %q, %v", p, err)
	}
	f, _ := fs.FavoriteSticker(s.Key)
	if f == nil || f.MsgID != "S9" || f.ChatJID != chat || f.Path != p || !f.Phone {
		t.Fatalf("favorita não ligada à mensagem: %+v", f)
	}
	if len(e.phone.sent()) != 0 || !fileExists(file) {
		t.Fatal("não devia pedir ao celular nem mexer no arquivo da mensagem")
	}
}

// (b) resposta parcial, chave desconhecida, outro remetente, pedido de outro ID.
func TestStickerRenewResponses(t *testing.T) {
	e := newRecoverEnv(t)
	a := putPhoneFav(t, e.c, "a", oldPath)
	b := putPhoneFav(t, e.c, "b", oldPath)
	e.phone.answer = func(id string, keys []string) *events.Message {
		other := types.NewJID(tMe.User, types.DefaultUserServer)
		other.Device = 3
		// ignoradas: de outro aparelho da conta, de outra pessoa, de outro pedido
		e.c.handleEvent(peerResp(id, other, true, renewedSticker("a"), renewedSticker("b")))
		e.c.handleEvent(peerResp(id, tAna, false, renewedSticker("a"), renewedSticker("b")))
		e.c.handleEvent(peerResp("OUTRO", tMe, true, renewedSticker("a"), renewedSticker("b")))
		// a de verdade: só "a" e uma que ninguém pediu
		return peerResp(id, tMe, true, renewedSticker("a"), renewedSticker("c"))
	}
	for _, s := range []model.Sticker{a, b} {
		if _, err := e.c.StickerFile(context.Background(), s); !errors.Is(err, model.ErrStickerRenewing) {
			t.Fatal(err)
		}
	}
	waitFor(t, func() bool { return len(e.files()) == 1 }, "resultado")
	time.Sleep(50 * time.Millisecond)
	fs := e.files()
	if len(fs) != 1 || len(fs[0].Ready) != 1 || fs[0].Ready[a.Key] == "" || len(fs[0].Failed) != 1 || fs[0].Failed[0] != b.Key {
		t.Fatalf("resultado: %+v", fs)
	}
	if bs := e.phone.sent(); len(bs) != 1 || len(bs[0]) != 2 {
		t.Fatalf("lotes: %v", bs)
	}
	if _, err := e.c.StickerFile(context.Background(), b); !errors.Is(err, model.ErrStickerExpired) {
		t.Fatalf("b: %v", err)
	}
	if f, _ := e.fs.FavoriteSticker(keyOf("c")); f != nil {
		t.Fatal("figurinha não pedida foi gravada")
	}
	// a resposta tardia (depois do fim do lote) não muda nada
	e.c.handleEvent(peerResp("STK", tMe, true, renewedSticker("b")))
	if len(e.files()) != 1 {
		t.Fatal("resposta tardia gerou evento")
	}
}

// (b) resposta em duas partes: as duas valem, num evento só.
func TestStickerRenewInParts(t *testing.T) {
	e := newRecoverEnv(t)
	a, b := putPhoneFav(t, e.c, "a", oldPath), putPhoneFav(t, e.c, "b", oldPath)
	e.phone.answer = func(id string, _ []string) *events.Message {
		go func() {
			time.Sleep(60 * time.Millisecond)
			e.c.handleEvent(peerResp(id, tMe, true, renewedSticker("b")))
		}()
		return peerResp(id, tMe, true, renewedSticker("a"))
	}
	for _, s := range []model.Sticker{a, b} {
		_, _ = e.c.StickerFile(context.Background(), s)
	}
	waitFor(t, func() bool { return len(e.files()) == 1 }, "resultado")
	if f := e.files()[0]; len(f.Ready) != 2 || len(f.Failed) != 0 {
		t.Fatalf("%+v", f)
	}
}

// chave esquecida (link novo por outro caminho) enquanto espera na fila não derruba o app.
func TestStickerRenewForgottenInQueue(t *testing.T) {
	e := newRecoverEnv(t)
	e.phone.answer = answerAll
	a, b := putPhoneFav(t, e.c, "a", oldPath), putPhoneFav(t, e.c, "b", oldPath)
	for _, s := range []model.Sticker{a, b} {
		_, _ = e.c.StickerFile(context.Background(), s)
	}
	e.c.favs.forget(a.Key)
	waitFor(t, func() bool { return len(e.files()) == 1 }, "resultado")
	if bs := e.phone.sent(); len(bs) != 1 || len(bs[0]) != 1 || bs[0][0] != b.Key {
		t.Fatalf("lotes: %v", bs)
	}
}

// (b) sem resposta: falha só depois do prazo.
func TestStickerRenewTimeout(t *testing.T) {
	e := newRecoverEnv(t)
	e.c.favs.timeout = 250 * time.Millisecond
	s := putPhoneFav(t, e.c, "a", oldPath)
	start := time.Now()
	_, _ = e.c.StickerFile(context.Background(), s)
	waitFor(t, func() bool { return len(e.files()) == 1 }, "prazo")
	if d := time.Since(start); d < 250*time.Millisecond {
		t.Fatalf("falhou antes do prazo: %v", d)
	}
	if f := e.files()[0]; len(f.Ready) != 0 || len(f.Failed) != 1 {
		t.Fatalf("%+v", f)
	}
	// envio que falha (sem conexão) também encerra com falha, sem esperar o prazo
	e.phone.mu.Lock()
	e.phone.fail = errors.New("sem conexão")
	e.phone.mu.Unlock()
	b := putPhoneFav(t, e.c, "b", oldPath)
	start = time.Now()
	_, _ = e.c.StickerFile(context.Background(), b)
	waitFor(t, func() bool { return len(e.files()) == 2 }, "falha de envio")
	if d := time.Since(start); d > 200*time.Millisecond {
		t.Fatalf("falha de envio esperou o prazo: %v", d)
	}
}

// (c) agrupamento e limites: lotes de até 20, um por vez, com pausa; uma tentativa por chave.
func TestStickerRenewBatching(t *testing.T) {
	e := newRecoverEnv(t)
	e.c.favs.gap = 80 * time.Millisecond
	e.phone.answer = answerAll
	var favs []model.Sticker
	for i := range 45 {
		favs = append(favs, putPhoneFav(t, e.c, fmt.Sprintf("f%d", i), oldPath))
	}
	for _, s := range favs {
		if _, err := e.c.StickerFile(context.Background(), s); !errors.Is(err, model.ErrStickerRenewing) {
			t.Fatal(err)
		}
	}
	waitFor(t, func() bool { return len(e.files()) == 3 }, "três lotes")
	bs := e.phone.sent()
	if len(bs) != 3 || len(bs[0]) != 20 || len(bs[1]) != 20 || len(bs[2]) != 5 {
		t.Fatalf("lotes: %d %v", len(bs), bs)
	}
	e.phone.mu.Lock()
	for i := 1; i < len(e.phone.at); i++ {
		if d := e.phone.at[i].Sub(e.phone.at[i-1]); d < 80*time.Millisecond {
			t.Errorf("lote %d saiu %v depois do anterior", i, d)
		}
	}
	e.phone.mu.Unlock()
	seen := map[string]bool{}
	for _, b := range bs {
		for _, k := range b {
			if seen[k] {
				t.Fatalf("chave pedida duas vezes: %s", k)
			}
			seen[k] = true
		}
	}
	// limite por chave: falhou agora, não pede de novo sozinho; o manual pede uma vez
	e.phone.mu.Lock()
	e.phone.answer = nil
	e.phone.mu.Unlock()
	e.c.favs.timeout = 50 * time.Millisecond
	x := putPhoneFav(t, e.c, "fav1", oldPath)
	_, _ = e.c.StickerFile(context.Background(), x)
	waitFor(t, func() bool { _, _, done := e.result(x.Key); return done }, "falha")
	n := len(e.phone.sent())
	for range 3 {
		if _, err := e.c.StickerFile(context.Background(), x); !errors.Is(err, model.ErrStickerExpired) {
			t.Fatal(err)
		}
	}
	e.c.RetryStickers([]string{x.Key}) // falhou há menos de renewRetryMin: ignorado
	time.Sleep(100 * time.Millisecond)
	if len(e.phone.sent()) != n {
		t.Fatal("pediu de novo antes do intervalo")
	}
	e.c.favs.mu.Lock()
	e.c.favs.keys[x.Key].last = time.Now().Add(-2 * renewRetryMin)
	e.c.favs.mu.Unlock()
	e.c.RetryStickers([]string{x.Key, x.Key, "desconhecida"})
	waitFor(t, func() bool { return len(e.phone.sent()) == n+1 }, "tentar de novo")
	if b := e.phone.sent()[n]; len(b) != 1 || b[0] != x.Key {
		t.Fatalf("tentar de novo: %v", b)
	}
}

func TestLinkHelpers(t *testing.T) {
	if tm, ok := linkExpiry(oldPath); !ok || tm.Unix() != 0x5F5E1000 {
		t.Fatalf("oe: %v %v", tm, ok)
	}
	if _, ok := linkExpiry("/v/x.enc?oh=1"); ok {
		t.Fatal("sem oe")
	}
	m := &mediaMeta{URL: "https://mmg.whatsapp.net/v/t62.15575-24/1_n.enc?ccb=11-4&oe=5F5E1000&mms3=true"}
	if got := m.GetDirectPath(); got != "/v/t62.15575-24/1_n.enc?ccb=11-4&oe=5F5E1000&mms3=true" {
		t.Fatalf("caminho tirado da URL: %q", got)
	}
	m.DirectPath = "/v/a"
	if m.GetDirectPath() != "/v/a" {
		t.Fatal("directPath tem prioridade")
	}
	// pedido montado como o protocolo espera
	msg := stickerReuploadMsg([]string{"k1", "k2"})
	req := msg.GetProtocolMessage().GetPeerDataOperationRequestMessage()
	if msg.GetProtocolMessage().GetType() != waE2E.ProtocolMessage_PEER_DATA_OPERATION_REQUEST_MESSAGE ||
		req.PeerDataOperationRequestType == nil || req.GetPeerDataOperationRequestType() != waE2E.PeerDataOperationRequestType_UPLOAD_STICKER ||
		len(req.GetRequestStickerReupload()) != 2 || req.GetRequestStickerReupload()[1].GetFileSHA256() != "k2" {
		t.Fatalf("pedido: %v", msg)
	}
}
