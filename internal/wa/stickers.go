package wa

// Figurinhas do seletor do compositor (model.Stickers).
//
// Favoritas do celular: o WhatsApp guarda as figurinhas favoritas no app state (índice
// "favoriteSticker", valor waSyncAction.StickerAction). A whatsmeow não tem evento próprio
// para isso: as mudanças incrementais chegam como *events.AppState genérico (só operações
// SET; REMOVE não é emitido), e na sincronização completa nada é emitido, porque o cliente
// usa EmitAppStateEventsOnFullSync = false (ligar isso reaplicaria apagar/limpar conversa
// antigos). Para ler as favoritas que já existiam na conta, readPhoneFavorites baixa o
// snapshot das coleções "regular*" uma vez e decodifica com um Processor próprio cujo
// armazenamento de versões/MACs é descartável: nada do estado de sincronização da
// whatsmeow é alterado.
//
// Favoritar/desfavoritar neste computador é só local: o formato exato do índice da
// mutação não está documentado e um patch errado iria para a conta real.
//
// Recentes do celular: chegam no histórico (HistorySync.RecentStickers, com peso de uso) ou
// em resposta ao pedido único SEND_RECENT_STICKER_BOOTSTRAP; ficam em store.PhoneStickers.
// Arquivos das favoritas ficam na pasta permanente do store (fora da limpeza do cache).
// Link vencido: stickers_recover.go.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/proto/waServerSync"
	"go.mau.fi/whatsmeow/proto/waSyncAction"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/types/events"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

var _ model.Stickers = (*Client)(nil)

// setStickerSync marca que as favoritas do celular já foram lidas uma vez nesta conta.
const setStickerSync = "wa_sticker_favs_synced"

// stickerListMax é o padrão das listas do seletor (limit <= 0).
const stickerListMax = 500

func listLimit(n int) int {
	if n <= 0 {
		return stickerListMax
	}
	return n
}

// FavoriteStickers devolve as favoritas (locais e do celular), mais recentes primeiro. Na
// primeira chamada da sessão, copia em segundo plano para a pasta permanente as que ainda
// estão no cache (versões anteriores).
func (c *Client) FavoriteStickers(limit int) ([]model.Sticker, error) {
	fs, err := c.store.FavoriteStickers(listLimit(limit))
	if err != nil {
		return nil, err
	}
	out := fs[:0]
	for _, f := range fs {
		if f.Path != "" && !fileExists(f.Path) {
			f.Path = ""
		}
		out = append(out, f)
	}
	if c.favMigrated.CompareAndSwap(false, true) {
		go func() {
			if c.baseCtx.Err() != nil {
				return
			}
			if n, err := c.store.MigrateFavoriteStickerFiles(); err != nil {
				c.log.Warnf("figurinhas favoritas: cópia para a pasta permanente: %v", err)
			} else if n > 0 {
				c.log.Infof("figurinhas favoritas: %d copiadas do cache para a pasta permanente", n)
				c.emit(model.EvStickers{})
			}
		}()
	}
	return out, nil
}

// RecentStickers: as que eu enviei (mensagens locais) e as recentes informadas pelo celular,
// mais recentes primeiro, sem repetir.
func (c *Client) RecentStickers(limit int) ([]model.Sticker, error) {
	limit = listLimit(limit)
	refs, err := c.distinctRefs(true, limit)
	if err != nil {
		return nil, err
	}
	phone, err := c.store.PhoneStickers(limit)
	if err != nil {
		return nil, err
	}
	out := c.materialize(refs, phone, nil)
	sort.SliceStable(out, func(i, j int) bool { return out[i].TS > out[j].TS })
	return out[:min(len(out), limit)], nil
}

// ReceivedStickers: as recebidas nas conversas, mais recentes primeiro, sem repetir.
func (c *Client) ReceivedStickers(limit int) ([]model.Sticker, error) {
	refs, err := c.distinctRefs(false, listLimit(limit))
	if err != nil {
		return nil, err
	}
	return c.materialize(refs, nil, nil), nil
}

// FrequentStickers: contagem dos meus envios locais + peso informado pelo celular (Uses), da
// mais usada para a menos (empate: a usada mais recentemente primeiro).
func (c *Client) FrequentStickers(limit int) ([]model.Sticker, error) {
	limit = listLimit(limit)
	uses := map[string]float64{}
	var refs []keyedRef
	err := c.store.StickerRefs(true, func(r model.StickerRef) bool {
		k := refKey(&r)
		if _, ok := uses[k]; !ok {
			refs = append(refs, keyedRef{k, r})
		}
		uses[k]++
		return true
	})
	if err != nil {
		return nil, err
	}
	phone, err := c.store.PhoneStickers(5000)
	if err != nil {
		return nil, err
	}
	for _, p := range phone {
		uses[p.Key] += p.Uses
	}
	out := c.materialize(refs, phone, uses)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Uses != out[j].Uses {
			return out[i].Uses > out[j].Uses
		}
		return out[i].TS > out[j].TS
	})
	return out[:min(len(out), limit)], nil
}

type keyedRef struct {
	key string
	r   model.StickerRef
}

// distinctRefs percorre as mensagens de figurinha (só as colunas leves) até achar limit
// figurinhas diferentes.
func (c *Client) distinctRefs(fromMe bool, limit int) ([]keyedRef, error) {
	seen := map[string]bool{}
	var out []keyedRef
	err := c.store.StickerRefs(fromMe, func(r model.StickerRef) bool {
		if k := refKey(&r); !seen[k] {
			seen[k] = true
			out = append(out, keyedRef{k, r})
		}
		return len(out) < limit
	})
	return out, err
}

// materialize monta os itens: das mensagens (lidas uma a uma, só as escolhidas) e das
// recentes do celular, sem repetir a chave (a mensagem tem prioridade: miniatura e arquivo
// local). uses != nil preenche Uses.
func (c *Client) materialize(refs []keyedRef, phone []model.Sticker, uses map[string]float64) []model.Sticker {
	out := make([]model.Sticker, 0, len(refs)+len(phone))
	at := map[string]int{}
	for _, kr := range refs {
		m, err := c.store.Message(kr.r.ChatJID, kr.r.ID)
		if err != nil || m == nil {
			continue
		}
		s, ok := stickerFromMessage(m)
		if !ok {
			continue
		}
		s.Key = kr.key
		s.Uses = uses[kr.key]
		at[s.Key] = len(out)
		out = append(out, s)
	}
	for _, p := range phone {
		if i, dup := at[p.Key]; dup {
			out[i].TS = max(out[i].TS, p.TS)
			continue
		}
		if path := c.stickerCachePath(p.Key, p.Lottie); fileExists(path) {
			p.Path = path
		}
		if uses != nil {
			p.Uses = uses[p.Key]
		}
		at[p.Key] = len(out)
		out = append(out, p)
	}
	return out
}

// refKey é stickerKey sem decodificar o JSON inteiro: o campo "s" (FileSHA256 em base64) é o
// primeiro `"s":` do JSON gerado por encodeMeta (a ordem dos campos é a da struct e nenhum
// valor de texto contém aspas sem escape). Sem ele, cai em stickerKey.
func refKey(r *model.StickerRef) string {
	if i := bytes.Index(r.Meta, []byte(`"s":"`)); i >= 0 && bytes.Index(r.Meta, []byte(`"s":`)) == i {
		v := r.Meta[i+5:]
		if j := bytes.IndexByte(v, '"'); j == 44 && !bytes.HasPrefix(v, []byte("AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")) {
			return string(v[:44])
		}
	}
	return stickerKey(&model.Message{ChatJID: r.ChatJID, ID: r.ID, MediaMeta: r.Meta, MediaPath: r.Path})
}

// stickerCachePath: arquivo em cache de uma figurinha que veio só do celular.
func (c *Client) stickerCachePath(key string, lottie bool) string {
	ext, mime := ".webp", "image/webp"
	if lottie {
		ext, mime = ".was", "application/was"
	}
	if c.media != nil {
		return c.media.CachePath("stickers", key, ext)
	}
	return c.cachePath(&model.Message{ChatJID: "stickers", ID: sanitize(key), Mime: mime, FileName: "f" + ext})
}

// stickerFromMessage monta o item do seletor; ok=false sem como obter o arquivo.
func stickerFromMessage(m *model.Message) (model.Sticker, bool) {
	if m.Type != model.TypeSticker {
		return model.Sticker{}, false
	}
	s := model.Sticker{Key: stickerKey(m), ChatJID: m.ChatJID, MsgID: m.ID, Thumb: m.Thumb, Mime: m.Mime,
		Width: m.Width, Height: m.Height, TS: m.TS, Meta: m.MediaMeta, Lottie: isLottieMsg(m)}
	if fileExists(m.MediaPath) {
		s.Path = m.MediaPath
	}
	if meta, err := decodeMeta(m.MediaMeta); err == nil {
		s.Animated = meta.Animated
	} else if s.Path == "" {
		return s, false
	}
	return s, true
}

// stickerKey identifica a figurinha pelo SHA-256 do arquivo (o mesmo em reenvios).
func stickerKey(m *model.Message) string {
	if meta, err := decodeMeta(m.MediaMeta); err == nil && len(meta.FileSHA256) == 32 {
		return base64.StdEncoding.EncodeToString(meta.FileSHA256)
	}
	if h := fileHash(m.MediaPath); h != "" {
		return h
	}
	return "msg:" + m.ChatJID + "|" + m.ID
}

// fileHash devolve o SHA-256 (base64) de um arquivo pequeno; "" se não der.
func fileHash(path string) string {
	if path == "" {
		return ""
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	h := sha256.New()
	if n, err := io.Copy(h, io.LimitReader(f, 4<<20+1)); err != nil || n > 4<<20 {
		return ""
	}
	return base64.StdEncoding.EncodeToString(h.Sum(nil))
}

func (c *Client) IsFavoriteSticker(chatJID, msgID string) bool {
	m, err := c.store.Message(chatJID, msgID)
	if err != nil || m == nil || m.Type != model.TypeSticker {
		return false
	}
	f, err := c.store.FavoriteSticker(stickerKey(m))
	return err == nil && f != nil
}

// SetFavoriteSticker favorita/desfavorita localmente a figurinha de uma mensagem. O arquivo,
// se já baixado, é copiado para a pasta permanente (desfavoritar apaga a cópia).
func (c *Client) SetFavoriteSticker(chatJID, msgID string, fav bool) error {
	m, err := c.store.Message(chatJID, msgID)
	if err != nil {
		return err
	}
	if m == nil || m.Type != model.TypeSticker {
		return errors.New(i18n.T("a mensagem não é uma figurinha"))
	}
	key := stickerKey(m)
	if !fav {
		err = c.store.DeleteFavoriteSticker(key)
	} else {
		s := model.Sticker{Key: key, ChatJID: m.ChatJID, MsgID: m.ID, Thumb: m.Thumb, Mime: m.Mime,
			Width: m.Width, Height: m.Height, TS: time.Now().Unix(), Meta: m.MediaMeta, Lottie: isLottieMsg(m)}
		if meta, e := decodeMeta(m.MediaMeta); e == nil {
			s.Animated = meta.Animated
		}
		src := m.MediaPath
		if old, _ := c.store.FavoriteSticker(key); old != nil {
			s.Phone = old.Phone
			if fileExists(old.Path) {
				s.Path, src = old.Path, ""
			}
		}
		if err = c.store.PutFavoriteSticker(&s); err == nil && fileExists(src) {
			c.keepFavorite(key, src, false)
		}
	}
	if err == nil {
		c.emit(model.EvStickers{})
	}
	return err
}

// keepFavorite guarda o arquivo da favorita na pasta permanente e devolve o caminho a usar.
// drop: src é uma cópia só da favorita (no cache) e sai depois de copiada. Sem pasta
// permanente (banco na memória), a favorita aponta para src.
func (c *Client) keepFavorite(key, src string, drop bool) string {
	p, err := c.store.KeepFavoriteStickerFile(key, src)
	if err != nil {
		c.log.Debugf("figurinha favorita %s fora da pasta permanente: %v", key, err)
		_ = c.store.SetFavoriteStickerPath(key, src)
		return src
	}
	if drop && p != src {
		os.Remove(src)
	}
	return p
}

// RemoveFavoriteSticker tira a favorita só deste computador (o celular não é avisado; se ela
// for favoritada de novo lá, volta pela sincronização).
func (c *Client) RemoveFavoriteSticker(key string) error {
	if err := c.store.DeleteFavoriteSticker(key); err != nil {
		return err
	}
	c.emit(model.EvStickers{})
	return nil
}

// StickerFile garante o arquivo local. Ordem: arquivo já conhecido; mensagem de origem;
// figurinha do celular (favorita ou recente) pelo link guardado. Link recusado ou vencido:
// mesma figurinha numa mensagem local, senão pede o reenvio ao celular e devolve já
// model.ErrStickerRenewing (stickers_recover.go). Favoritas ficam na pasta permanente.
func (c *Client) StickerFile(ctx context.Context, s model.Sticker) (string, error) {
	if fileExists(s.Path) {
		if c.media != nil {
			c.media.Touch(s.Path)
		}
		return s.Path, nil
	}
	var fav *model.Sticker
	if s.Key != "" {
		fav, _ = c.store.FavoriteSticker(s.Key)
	}
	if fav != nil {
		if fileExists(fav.Path) {
			return fav.Path, nil
		}
		s.Meta, s.Lottie = fav.Meta, fav.Lottie // o link pode ter sido renovado
		if s.MsgID == "" {
			s.ChatJID, s.MsgID = fav.ChatJID, fav.MsgID
		}
	} else if s.Phone && s.Key != "" {
		if p, _ := c.store.PhoneSticker(s.Key); p != nil {
			s.Meta = p.Meta
		}
	}
	if s.ChatJID != "" && s.MsgID != "" {
		if m, _ := c.store.Message(s.ChatJID, s.MsgID); m != nil {
			p, err := c.DownloadMedia(ctx, s.ChatJID, s.MsgID)
			if err != nil || fav == nil {
				return p, err
			}
			return c.keepFavorite(s.Key, p, false), nil
		}
	}
	meta, err := decodeMeta(s.Meta)
	if err != nil {
		return "", errors.New(i18n.T("figurinha sem dados para baixar"))
	}
	path := c.stickerCachePath(s.Key, s.Lottie)
	if !fileExists(path) {
		got, err := c.favs.fetch(ctx, s, meta, path, fav != nil)
		if err != nil {
			if errors.Is(err, model.ErrStickerExpired) || errors.Is(err, model.ErrStickerRenewing) {
				return "", err
			}
			return "", ptErr("baixar a figurinha", err)
		}
		if got != path { // recuperada por mensagem local (já ligada à favorita)
			return got, nil
		}
	}
	if c.media != nil {
		c.media.Touch(path)
	}
	if fav != nil {
		return c.keepFavorite(s.Key, path, true), nil
	}
	return path, nil
}

// RetryStickers pede de novo ao celular as figurinhas que falharam (ação manual).
func (c *Client) RetryStickers(keys []string) { c.favs.retry(keys) }

// StickerSound baixa (uma vez, para o cache) o som de uma figurinha com áudio.
func (c *Client) StickerSound(ctx context.Context, chatJID, msgID string) (string, error) {
	chat, err := c.chatJID(chatJID)
	if err != nil {
		return "", err
	}
	m, err := c.store.Message(chat.String(), msgID)
	if err != nil {
		return "", err
	}
	if m == nil {
		return "", errNotFound
	}
	meta, err := decodeMeta(m.MediaMeta)
	if err != nil || meta.Audio == nil {
		return "", errors.New(i18n.T("esta figurinha não tem som"))
	}
	path := c.cachePath(&model.Message{ChatJID: m.ChatJID, ID: m.ID + "-som", Mime: meta.Audio.Mime})
	if fileExists(path) {
		if c.media != nil {
			c.media.Touch(path)
		}
		return path, nil
	}
	cli, err := c.connectedWA()
	if err != nil {
		return "", err
	}
	if err := downloadTo(ctx, cli, meta.Audio, path); err != nil {
		if linkGone(err) {
			return "", errors.New(i18n.T("o som desta figurinha não está mais disponível no servidor"))
		}
		return "", ptErr("baixar o som da figurinha", err)
	}
	if c.media != nil {
		c.media.Touch(path)
	}
	return path, nil
}

// downloadSticker baixa uma favorita do celular. O app state não traz o SHA-256 do arquivo
// (só o do cifrado): quando o palpite tirado do índice não bate, o arquivo já foi
// autenticado pelo HMAC da mídia e decifrado, e é aceito se for mesmo uma figurinha
// (WebP ou o ZIP .was das Lottie).
func downloadSticker(ctx context.Context, cli *whatsmeow.Client, meta *mediaMeta, path string) error {
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.part")
	if err != nil {
		return err
	}
	tmp := f.Name()
	err = cli.DownloadToFile(ctx, meta, f)
	cerr := f.Close()
	if errors.Is(err, whatsmeow.ErrInvalidMediaSHA256) && isStickerFile(tmp) {
		err = nil
	}
	if err == nil {
		err = cerr
	}
	if err == nil && !isStickerFile(tmp) {
		err = errors.New(i18n.T("o arquivo baixado não é uma figurinha (nem WebP nem Lottie)"))
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

// isStickerFile confere o cabeçalho: RIFF/WEBP ou ZIP (Lottie .was).
func isStickerFile(path string) bool {
	hdr := readHead(path, 16)
	return len(hdr) >= 12 && string(hdr[:4]) == "RIFF" && string(hdr[8:12]) == "WEBP" ||
		len(hdr) >= 4 && string(hdr[:4]) == "PK\x03\x04"
}

// isLottieMsg: figurinha Lottie (marcada na conversão da mensagem).
func isLottieMsg(m *model.Message) bool { return strings.Contains(m.Extra, `"lottie":true`) }

// webpAnimated diz se o WebP tem animação (bit de animação do bloco VP8X).
func webpAnimated(path string) bool {
	hdr := readHead(path, 21)
	return len(hdr) >= 21 && string(hdr[:4]) == "RIFF" && string(hdr[8:12]) == "WEBP" &&
		string(hdr[12:16]) == "VP8X" && hdr[20]&0x02 != 0
}

func readHead(path string, n int) []byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	b := make([]byte, n)
	k, _ := io.ReadFull(f, b)
	return b[:k]
}

// --- favoritas vindas do celular (app state) ------------------------------------

// onAppStateSticker trata a mutação "favoriteSticker" (SET) recebida incrementalmente.
func (c *Client) onAppStateSticker(evt *events.AppState) {
	if len(evt.Index) == 0 || evt.Index[0] != appstate.IndexFavoriteSticker || evt.SyncActionValue == nil {
		return
	}
	if c.applyPhoneFavorite(evt.Index, evt.SyncActionValue) {
		c.emit(model.EvStickers{})
	}
}

// applyPhoneFavorite grava/remove uma favorita do celular. Devolve true se mudou algo.
func (c *Client) applyPhoneFavorite(index []string, v *waSyncAction.SyncActionValue) bool {
	act := v.GetStickerAction()
	key := phoneStickerKey(index, act)
	if key == "" {
		return false
	}
	old, _ := c.store.FavoriteSticker(key)
	if act == nil || !act.GetIsFavorite() {
		if old == nil {
			return false
		}
		return c.store.DeleteFavoriteSticker(key) == nil
	}
	s := phoneSticker(key, act, v.GetTimestamp())
	if old == nil || !bytes.Equal(old.Meta, s.Meta) {
		c.favs.forget(key) // link novo: vale tentar de novo
	}
	if old != nil {
		s.Path, s.ChatJID, s.MsgID, s.Thumb = old.Path, old.ChatJID, old.MsgID, old.Thumb
		if s.TS == 0 {
			s.TS = old.TS
		}
	}
	if s.TS == 0 {
		s.TS = time.Now().Unix()
	}
	return c.store.PutFavoriteSticker(&s) == nil
}

// phoneStickerKey: o segundo elemento do índice identifica a figurinha; sem ele, usa os
// hashes da ação.
func phoneStickerKey(index []string, act *waSyncAction.StickerAction) string {
	if len(index) > 1 && index[1] != "" {
		return index[1]
	}
	if act == nil {
		return ""
	}
	if h := act.GetImageHash(); h != "" {
		return h
	}
	if len(act.GetFileEncSHA256()) > 0 {
		return "enc:" + base64.StdEncoding.EncodeToString(act.GetFileEncSHA256())
	}
	return ""
}

func phoneSticker(key string, act *waSyncAction.StickerAction, tsMillis int64) model.Sticker {
	meta := &mediaMeta{Kind: "sticker", DirectPath: act.GetDirectPath(), URL: act.GetURL(), MediaKey: act.GetMediaKey(),
		FileEncSHA256: act.GetFileEncSHA256(), FileLength: act.GetFileLength(), Mime: act.GetMimetype()}
	// o SHA-256 do arquivo não vem na ação; se a chave for um hash de 32 bytes em base64, serve
	// de palpite para a verificação do download (ver StickerFile)
	for _, cand := range []string{key, act.GetImageHash()} {
		if b, err := base64.StdEncoding.DecodeString(cand); err == nil && len(b) == 32 && !bytes.Equal(b, meta.FileEncSHA256) {
			meta.FileSHA256 = b
			break
		}
	}
	if len(meta.FileSHA256) == 0 {
		meta.FileSHA256 = make([]byte, 32) // força a verificação (e o caminho de StickerFile)
	}
	var ts int64
	if tsMillis > 0 {
		ts = tsMillis / 1000
	}
	mime := act.GetMimetype()
	if mime == "" {
		mime = "image/webp"
	}
	return model.Sticker{Key: key, Mime: mime, Width: int(act.GetWidth()), Height: int(act.GetHeight()),
		Lottie: act.GetIsLottie(), TS: ts, Meta: encodeMeta(meta), Phone: true}
}

// schedulePhoneSync lê as favoritas e as etiquetas do celular uma vez por conta, em segundo plano,
// um pouco depois de conectar (fora da rajada inicial).
func (c *Client) schedulePhoneSync() {
	cli := c.wa()
	if cli == nil || cli.Store == nil || cli.Store.ID == nil {
		return
	}
	done := "1:" + cli.Store.ID.User // por conta: outra conta pareada lê de novo
	favDone, _ := c.store.Setting(setStickerSync)
	bootDone, _ := c.store.Setting(setStickerBoot)
	labelDone, _ := c.store.Setting(setLabelSync)
	if favDone == done && bootDone == done && labelDone == done {
		return
	}
	if !c.stickerSyncing.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer c.stickerSyncing.Store(false)
		// espera passar a rajada inicial e a sincronização do histórico (até ~30 min);
		// se não der, tenta na próxima conexão
		for i := 0; ; i++ {
			select {
			case <-c.baseCtx.Done():
				return
			case <-time.After(45 * time.Second):
			}
			if !c.connected.Load() || i >= 40 {
				return
			}
			if !c.syncing.Load() {
				break
			}
		}
		ctx, cancel := context.WithTimeout(c.baseCtx, 3*time.Minute)
		defer cancel()
		if bootDone != done {
			c.requestRecentBootstrap(ctx, done)
		}
		if labelDone != done && c.readAllLabels(ctx) {
			_ = c.store.SetSetting(setLabelSync, done)
		}
		if favDone == done {
			return
		}
		n, err := c.readPhoneFavorites(ctx)
		if err != nil {
			c.log.Warnf("figurinhas favoritas do celular não lidas: %v", err)
			return
		}
		c.log.Infof("figurinhas favoritas do celular: %d", n)
		_ = c.store.SetSetting(setStickerSync, done)
		c.emit(model.EvStickers{})
	}()
}

// setStickerBoot marca que as recentes do celular já foram pedidas uma vez nesta conta.
const setStickerBoot = "wa_sticker_recent_boot"

// requestRecentBootstrap pede uma vez por conta as figurinhas recentes do celular
// (SEND_RECENT_STICKER_BOOTSTRAP, sem parâmetros). SUPOSIÇÃO: a resposta vem como bloco de
// histórico com RecentStickers (importHistoryStickers) ou como resposta "peer" com uma
// StickerMessage por figurinha (onRecentBootstrap). Se nada voltar, não insiste nem avisa.
func (c *Client) requestRecentBootstrap(ctx context.Context, done string) {
	r := &c.favs
	id := r.newID()
	r.mu.Lock()
	r.bootID = id
	r.mu.Unlock()
	msg := &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
		Type: waE2E.ProtocolMessage_PEER_DATA_OPERATION_REQUEST_MESSAGE.Enum(),
		PeerDataOperationRequestMessage: &waE2E.PeerDataOperationRequestMessage{
			PeerDataOperationRequestType: waE2E.PeerDataOperationRequestType_SEND_RECENT_STICKER_BOOTSTRAP.Enum(),
		},
	}}
	if err := r.send(ctx, id, msg); err != nil {
		c.log.Debugf("figurinhas recentes do celular não pedidas: %v", err)
		return // tenta de novo na próxima conexão
	}
	_ = c.store.SetSetting(setStickerBoot, done)
}

// onRecentBootstrap grava as recentes vindas na resposta ao pedido de requestRecentBootstrap.
func (c *Client) onRecentBootstrap(resp *waE2E.PeerDataOperationRequestResponseMessage) {
	r := &c.favs
	r.mu.Lock()
	ok := r.bootID != "" && resp.GetStanzaID() == r.bootID
	if ok {
		r.bootID = ""
	}
	r.mu.Unlock()
	if !ok {
		return
	}
	now := time.Now().Unix()
	var ss []model.Sticker
	for i, res := range resp.GetPeerDataOperationResult() {
		sm := res.GetStickerMessage()
		if sm == nil || len(sm.GetFileSHA256()) != 32 {
			continue
		}
		meta := metaFromSticker(sm)
		raw := encodeMeta(meta)
		if raw == nil {
			continue
		}
		ss = append(ss, model.Sticker{Key: base64.StdEncoding.EncodeToString(sm.GetFileSHA256()), Mime: orWebP(sm.GetMimetype()),
			Width: int(sm.GetWidth()), Height: int(sm.GetHeight()), Animated: sm.GetIsAnimated(), Lottie: sm.GetIsLottie(),
			TS: now - int64(i), Meta: raw, Phone: true})
	}
	if len(ss) > 0 && c.store.PutPhoneStickers(ss) == nil {
		c.log.Infof("figurinhas recentes do celular: %d", len(ss))
		c.emit(model.EvStickers{})
	}
}

func orWebP(mime string) string {
	if mime == "" {
		return "image/webp"
	}
	return mime
}

// importHistoryStickers grava as figurinhas recentes e favoritas que vieram num bloco de
// histórico. Devolve true se havia alguma.
func (c *Client) importHistoryStickers(data *waHistorySync.HistorySync) bool {
	rs, fs := data.GetRecentStickers(), data.GetFavoriteStickers()
	if len(rs)+len(fs) == 0 {
		return false
	}
	now := time.Now().Unix()
	var recent []model.Sticker
	for i, sm := range rs {
		if s, ok := historySticker(sm); ok {
			if s.TS == 0 {
				s.TS = now - int64(i)
			}
			c.favs.forget(s.Key) // link novo
			recent = append(recent, s)
		}
	}
	if err := c.store.PutPhoneStickers(recent); err != nil {
		c.log.Warnf("gravando figurinhas recentes do celular: %v", err)
	}
	if len(fs) == 0 {
		return true
	}
	// a mesma favorita pode já existir com a chave do índice do app state: casa pelos hashes
	byHash := map[string]string{}
	if old, err := c.store.FavoriteStickers(100000); err == nil {
		for _, f := range old {
			if m, err := decodeMeta(f.Meta); err == nil {
				for _, h := range hashKeys(m) {
					byHash[h] = f.Key
				}
			}
		}
	}
	for i, sm := range fs {
		s, ok := historySticker(sm)
		if !ok {
			continue
		}
		s.Uses = 0
		key := s.Key
		if m, err := decodeMeta(s.Meta); err == nil {
			for _, h := range hashKeys(m) {
				if k, ok := byHash[h]; ok {
					key = k
					break
				}
			}
		}
		if old, _ := c.store.FavoriteSticker(key); old != nil {
			if !bytes.Equal(old.Meta, s.Meta) {
				old.Meta = s.Meta
				c.favs.forget(key)
				_ = c.store.PutFavoriteSticker(old)
			}
			continue
		}
		s.TS = now - int64(i)
		_ = c.store.PutFavoriteSticker(&s)
	}
	return true
}

// historySticker converte a figurinha do histórico. SUPOSIÇÃO: lastStickerSentTS em
// milissegundos (aceita segundos).
func historySticker(sm *waHistorySync.StickerMetadata) (model.Sticker, bool) {
	key := sm.GetImageHash()
	if len(sm.GetFileSHA256()) == 32 {
		key = base64.StdEncoding.EncodeToString(sm.GetFileSHA256())
	}
	meta := &mediaMeta{Kind: "sticker", DirectPath: sm.GetDirectPath(), URL: sm.GetURL(), MediaKey: sm.GetMediaKey(),
		FileSHA256: sm.GetFileSHA256(), FileEncSHA256: sm.GetFileEncSHA256(), FileLength: sm.GetFileLength(), Mime: sm.GetMimetype()}
	raw := encodeMeta(meta)
	if key == "" || raw == nil {
		return model.Sticker{}, false
	}
	ts := sm.GetLastStickerSentTS()
	if ts > 1e11 {
		ts /= 1000
	}
	return model.Sticker{Key: key, Mime: orWebP(sm.GetMimetype()), Width: int(sm.GetWidth()), Height: int(sm.GetHeight()),
		Lottie: sm.GetIsLottie(), TS: ts, Meta: raw, Phone: true, Uses: float64(sm.GetWeight())}, true
}

// phoneFav é uma mutação "favoriteSticker" lida do snapshot.
type phoneFav struct {
	index []string
	v     *waSyncAction.SyncActionValue
}

// collectFavorites decodifica uma página de patches (sem validar MACs nem gravar estado) e
// guarda em found a última mutação de cada figurinha favorita.
func collectFavorites(ctx context.Context, proc *appstate.Processor, list *appstate.PatchList, state appstate.HashState, found map[string]phoneFav) (appstate.HashState, error) {
	muts, state, err := proc.DecodePatches(ctx, list, state, false)
	if err != nil {
		return state, err
	}
	for _, mu := range muts {
		if len(mu.Index) < 2 || mu.Index[0] != appstate.IndexFavoriteSticker {
			continue
		}
		if mu.Operation == waServerSync.SyncdMutation_REMOVE {
			delete(found, mu.Index[1])
		} else if mu.Action != nil {
			found[mu.Index[1]] = phoneFav{mu.Index, mu.Action}
		}
	}
	return state, nil
}

// noAppStateStore descarta versões e MACs: a leitura das favoritas não pode mexer no
// estado de sincronização da whatsmeow.
type noAppStateStore struct{}

func (noAppStateStore) PutAppStateVersion(context.Context, string, uint64, [128]byte) error {
	return nil
}
func (noAppStateStore) GetAppStateVersion(context.Context, string) (uint64, [128]byte, error) {
	return 0, [128]byte{}, nil
}
func (noAppStateStore) DeleteAppStateVersion(context.Context, string) error { return nil }
func (noAppStateStore) PutAppStateMutationMACs(context.Context, string, uint64, []store.AppStateMutationMAC) error {
	return nil
}
func (noAppStateStore) DeleteAppStateMutationMACs(context.Context, string, [][]byte) error {
	return nil
}
func (noAppStateStore) GetAppStateMutationMAC(context.Context, string, []byte) ([]byte, error) {
	return nil, nil
}

// stickerCollections são as coleções de app state onde a favorita pode estar.
var stickerCollections = []appstate.WAPatchName{appstate.WAPatchRegularLow, appstate.WAPatchRegularHigh, appstate.WAPatchRegular}

// readPhoneFavorites baixa (só leitura) o snapshot das coleções e aplica as favoritas
// encontradas. As favoritas "do celular" que não aparecem mais são removidas.
func (c *Client) readPhoneFavorites(ctx context.Context) (int, error) {
	cli, err := c.readyWA()
	if err != nil {
		return 0, err
	}
	dev := &store.Device{AppStateKeys: cli.Store.AppStateKeys, AppState: noAppStateStore{}}
	proc := appstate.NewProcessor(dev, c.log.Sub("Figurinhas")) // i18n: não traduz
	found := map[string]phoneFav{}
	for _, name := range stickerCollections {
		state := appstate.HashState{}
		list, err := cli.DangerousInternals().FetchAppStatePatches(ctx, name, 0, true)
		for page := 0; ; page++ {
			if err != nil {
				return 0, fmt.Errorf("%s: %w", name, err)
			}
			if state, err = collectFavorites(ctx, proc, list, state, found); err != nil {
				return 0, fmt.Errorf("%s: %w", name, err)
			}
			if !list.HasMorePatches || page >= 50 {
				break
			}
			list, err = cli.DangerousInternals().FetchAppStatePatches(ctx, name, state.Version, false)
		}
	}
	n := 0
	keep := map[string]bool{}
	for k, f := range found {
		c.applyPhoneFavorite(f.index, f.v)
		if f.v.GetStickerAction().GetIsFavorite() {
			keep[k] = true
			n++
		}
	}
	if old, err := c.store.FavoriteStickers(10000); err == nil {
		for _, f := range old {
			if f.Phone && !keep[f.Key] && f.MsgID == "" {
				_ = c.store.DeleteFavoriteSticker(f.Key)
			}
		}
	}
	return n, nil
}
