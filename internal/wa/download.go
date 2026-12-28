package wa

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waMmsRetry"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

type mediaRetryResult = events.MediaRetry

type stickerJob struct{ chat, id string }

// stickerWorker baixa figurinhas recebidas (pequenas) em segundo plano, uma por vez.
func (c *Client) stickerWorker() {
	defer c.wg.Done()
	for {
		select {
		case <-c.baseCtx.Done():
			return
		case j := <-c.stickerQ:
			ctx, cancel := context.WithTimeout(c.baseCtx, time.Minute)
			if _, err := c.DownloadMedia(ctx, j.chat, j.id); err != nil {
				c.log.Debugf("figurinha %s não baixada: %v", j.id, err)
			}
			cancel()
		}
	}
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}

func sanitize(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.', r == '@':
			return r
		}
		return '_'
	}, s)
}

func (c *Client) cachePath(m *model.Message) string {
	ext := extFor(m.Mime, m.FileName)
	if c.media != nil {
		return c.media.CachePath(m.ChatJID, m.ID, ext)
	}
	p := filepath.Join(c.cfg.DataDir, "media", sanitize(m.ChatJID), sanitize(m.ID)+ext)
	_ = os.MkdirAll(filepath.Dir(p), 0o700)
	return p
}

// DownloadMedia baixa a mídia para o cache em disco (streaming, sem passar tudo pela memória).
func (c *Client) DownloadMedia(ctx context.Context, chatJID, msgID string) (string, error) {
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
	if m.ViewOnceOpened() && !m.FromMe {
		return "", errors.New(i18n.T("esta mensagem de visualização única já foi aberta"))
	}
	if m.MediaPath != "" && fileExists(m.MediaPath) {
		if c.media != nil {
			c.media.Touch(m.MediaPath)
		}
		return m.MediaPath, nil
	}
	meta, err := decodeMeta(m.MediaMeta)
	if err != nil {
		return "", err
	}
	cli, err := c.connectedWA()
	if err != nil {
		return "", err
	}
	path := c.cachePath(m)
	err = downloadTo(ctx, cli, meta, path)
	if errors.Is(err, whatsmeow.ErrMediaDownloadFailedWith404) || errors.Is(err, whatsmeow.ErrMediaDownloadFailedWith410) ||
		errors.Is(err, whatsmeow.ErrMediaDownloadFailedWith403) || errors.Is(err, whatsmeow.ErrNoURLPresent) {
		// mídia expirada no servidor: pede ao celular para reenviar
		if rerr := c.mediaRetry(ctx, cli, chat, m, meta); rerr != nil {
			return "", fmt.Errorf(i18n.T("mídia expirada e o reenvio falhou: %w"), rerr)
		}
		m.MediaMeta = encodeMeta(meta)
		if uerr := c.store.UpdateMessage(m); uerr != nil {
			c.log.Warnf("UpdateMessage %s: %v", m.ID, uerr)
		}
		err = downloadTo(ctx, cli, meta, path)
	}
	if err != nil {
		return "", err
	}
	if err := c.store.SetMediaPath(m.ChatJID, m.ID, path); err != nil {
		return "", err
	}
	if c.media != nil {
		c.media.Touch(path)
	}
	c.emit(evChanged(m.ChatJID, m.ID))
	return path, nil
}

func downloadTo(ctx context.Context, cli *whatsmeow.Client, meta *mediaMeta, path string) error {
	// nome temporário único: a UI e o baixador de figurinhas podem pedir a mesma mídia ao mesmo tempo
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.part")
	if err != nil {
		return err
	}
	tmp := f.Name()
	err = cli.DownloadToFile(ctx, meta, f)
	cerr := f.Close()
	if err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

// mediaRetry envia o pedido de reenvio ao celular e espera o novo caminho.
func (c *Client) mediaRetry(ctx context.Context, cli *whatsmeow.Client, chat types.JID, m *model.Message, meta *mediaMeta) error {
	if len(meta.MediaKey) == 0 {
		return errors.New(i18n.T("sem chave de mídia"))
	}
	ch := make(chan *mediaRetryResult, 1)
	c.retryMu.Lock()
	c.retryWait[m.ID] = ch
	c.retryMu.Unlock()
	defer func() {
		c.retryMu.Lock()
		delete(c.retryWait, m.ID)
		c.retryMu.Unlock()
	}()
	if err := cli.SendMediaRetryReceipt(ctx, c.msgInfo(chat, m), meta.MediaKey); err != nil {
		return err
	}
	t := time.NewTimer(45 * time.Second)
	defer t.Stop()
	var evt *mediaRetryResult
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return errors.New(i18n.T("o celular não respondeu ao pedido de reenvio"))
	case evt = <-ch:
	}
	notif, err := whatsmeow.DecryptMediaRetryNotification(evt, meta.MediaKey)
	if err != nil {
		return err
	}
	if notif.GetResult() != waMmsRetry.MediaRetryNotification_SUCCESS || notif.GetDirectPath() == "" {
		return fmt.Errorf(i18n.T("reenvio recusado: %s"), notif.GetResult())
	}
	meta.DirectPath = notif.GetDirectPath()
	meta.URL = ""
	return nil
}

func (c *Client) onMediaRetry(evt *events.MediaRetry) {
	c.retryMu.Lock()
	ch := c.retryWait[evt.MessageID]
	c.retryMu.Unlock()
	if ch != nil {
		select {
		case ch <- evt:
		default:
		}
	}
}

// Transcribe garante o download, transcreve localmente e grava o texto.
func (c *Client) Transcribe(ctx context.Context, chatJID, msgID string) (string, error) {
	if c.media == nil {
		return "", errors.New(i18n.T("transcrição indisponível (sem ferramentas de mídia)"))
	}
	chat, err := c.chatJID(chatJID)
	if err != nil {
		return "", err
	}
	path, err := c.DownloadMedia(ctx, chat.String(), msgID)
	if err != nil {
		return "", err
	}
	text, err := c.media.Transcribe(ctx, path)
	if err != nil {
		return "", err
	}
	if err := c.store.SetTranscript(chat.String(), msgID, text); err != nil {
		return text, err
	}
	c.emit(evChanged(chat.String(), msgID))
	return text, nil
}

var avatarHTTP = &http.Client{Timeout: 30 * time.Second}

// Avatar devolve a foto de perfil em cache, baixando a miniatura se preciso. "" = sem foto.
func (c *Client) Avatar(ctx context.Context, jid string) (string, error) {
	j, err := c.chatJID(jid)
	if err != nil {
		return "", err
	}
	key := j.String()
	ch, _ := c.store.Chat(key)
	if ch != nil && ch.AvatarPath != "" && fileExists(ch.AvatarPath) {
		return ch.AvatarPath, nil
	}
	if ts, ok := c.avatarMiss.Get(key); ok && time.Since(time.Unix(ts, 0)) < 6*time.Hour {
		return "", nil
	}
	path := ""
	if c.media != nil {
		path = c.media.AvatarPath(key)
	} else {
		path = filepath.Join(c.cfg.DataDir, "avatars", sanitize(key)+".jpg")
	}
	if ch == nil && fileExists(path) {
		return path, nil
	}
	cli, err := c.connectedWA()
	if err != nil {
		return "", err
	}
	info, err := cli.GetProfilePictureInfo(ctx, j, &whatsmeow.GetProfilePictureParams{Preview: true})
	if errors.Is(err, whatsmeow.ErrProfilePictureNotSet) || errors.Is(err, whatsmeow.ErrProfilePictureUnauthorized) || (err == nil && info == nil) {
		c.avatarMiss.Put(key, time.Now().Unix())
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if err := httpDownload(ctx, info.URL, path); err != nil {
		return "", err
	}
	if ch != nil {
		if err := c.store.SetChatAvatar(key, path); err == nil {
			c.emit(evChat(key))
		}
	}
	return path, nil
}

func httpDownload(ctx context.Context, url, path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := avatarHTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf(i18n.T("foto de perfil: HTTP %d"), resp.StatusCode)
	}
	tmp := path + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, io.LimitReader(resp.Body, 5<<20))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

// onPicture invalida a foto em cache quando ela muda.
func (c *Client) onPicture(evt *events.Picture) {
	key := c.norm(evt.JID).String()
	c.avatarMiss.Delete(key)
	ch, err := c.store.Chat(key)
	if err != nil || ch == nil {
		return
	}
	if ch.AvatarPath != "" {
		os.Remove(ch.AvatarPath)
	}
	if c.store.SetChatAvatar(key, "") == nil {
		c.emit(evChat(key))
	}
}
