package wa

import (
	"context"
	"time"

	"go.mau.fi/whatsmeow/types/events"

	"whats-go/internal/model"
)

// Download automático de mídia recebida ao vivo (configuração model.SetAutoDownload):
// "images" = fotos; "all" = fotos, vídeos, áudios e documentos. Nunca do histórico.
// Fila limitada (o excedente é descartado: fica para baixar ao clicar) e um download por vez.

const (
	autoDLMaxImage = 16 << 20 // teto por foto
	autoDLMaxOther = 32 << 20 // teto por vídeo/áudio/documento
)

type dlJob struct{ chat, id string }

// autoDownloadLimit diz se o tipo entra no modo configurado e o teto de tamanho.
func autoDownloadLimit(mode string, t model.MsgType) (int64, bool) {
	switch mode {
	case "images":
		if t == model.TypeImage {
			return autoDLMaxImage, true
		}
	case "all":
		switch t {
		case model.TypeImage:
			return autoDLMaxImage, true
		case model.TypeVideo, model.TypeGIF, model.TypeAudio, model.TypeVoice, model.TypeDocument:
			return autoDLMaxOther, true
		}
	}
	return 0, false
}

// maybeAutoDownload enfileira a mídia de uma mensagem recebida ao vivo (já gravada).
func (c *Client) maybeAutoDownload(evt *events.Message) {
	msg := evt.Message
	if evt.Info.IsFromMe || msg == nil || (msg.GetImageMessage() == nil && msg.GetVideoMessage() == nil &&
		msg.GetPtvMessage() == nil && msg.GetAudioMessage() == nil && msg.GetDocumentMessage() == nil) {
		return
	}
	mode := c.setting(model.SetAutoDownload)
	if mode != "images" && mode != "all" {
		return
	}
	chat, _ := chatAndSender(&evt.Info, c)
	select {
	case c.x.dlQ <- dlJob{chat: chat.String(), id: evt.Info.ID}:
	default:
		c.log.Debugf("fila de download automático cheia; %s fica para depois", evt.Info.ID)
	}
}

// autoDownloadWorker baixa a fila, um arquivo por vez (iniciado em New).
func (c *Client) autoDownloadWorker() {
	defer c.wg.Done()
	for {
		select {
		case <-c.baseCtx.Done():
			return
		case j := <-c.x.dlQ:
			c.autoDownload(j)
		}
	}
}

func (c *Client) autoDownload(j dlJob) {
	m, err := c.store.Message(j.chat, j.id)
	if err != nil || m == nil || m.ViewOnce || len(m.MediaMeta) == 0 || (m.MediaPath != "" && fileExists(m.MediaPath)) {
		return
	}
	limit, ok := autoDownloadLimit(c.setting(model.SetAutoDownload), m.Type)
	if !ok {
		return
	}
	size := m.FileSize
	if meta, err := decodeMeta(m.MediaMeta); err == nil && int64(meta.FileLength) > size {
		size = int64(meta.FileLength)
	}
	if size > limit {
		return
	}
	ctx, cancel := context.WithTimeout(c.baseCtx, 5*time.Minute)
	defer cancel()
	if _, err := c.DownloadMedia(ctx, j.chat, j.id); err != nil {
		c.log.Debugf("download automático de %s falhou: %v", j.id, err)
	}
}

// sendReadReceipts diz se as confirmações de leitura estão ligadas no app (padrão: sim).
func (c *Client) sendReadReceipts() bool { return c.setting(model.SetReadReceipts) != "0" }
