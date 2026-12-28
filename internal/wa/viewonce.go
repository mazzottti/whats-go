package wa

import (
	"context"
	"os"
	"time"

	"go.mau.fi/whatsmeow/types"

	"whats-go/internal/model"
)

// MarkViewOnceOpened implementa model.ViewOnceOpener (ver internal/model/viewonce.go).
func (c *Client) MarkViewOnceOpened(ctx context.Context, chatJID, msgID string) error {
	chat, err := c.chatJID(chatJID)
	if err != nil {
		return err
	}
	m, err := c.store.Message(chat.String(), msgID)
	if err != nil || m == nil || m.FromMe || !m.ViewOnce || m.ViewOnceOpened() {
		return err
	}
	m.MarkViewOnceOpened()
	if err := c.store.UpdateMessage(m); err != nil {
		return err
	}
	c.emit(evChanged(m.ChatJID, m.ID))
	if !c.sendReadReceipts() {
		return nil // como no celular: sem confirmações de leitura, quem enviou não vê "Aberta"
	}
	cli, err := c.connectedWA()
	if err != nil {
		c.log.Warnf("visualização única %s: recibo não enviado: %v", msgID, err)
		return nil
	}
	sender, _ := types.ParseJID(m.SenderJID)
	// "played" na visualização única = aberta (types.ReceiptTypePlayed); também tira a mídia
	// dos meus outros aparelhos
	if err := cli.MarkRead(ctx, []types.MessageID{msgID}, time.Now(), chat, sender, types.ReceiptTypePlayed); err != nil {
		c.log.Warnf("visualização única %s: recibo: %v", msgID, err)
	}
	return nil
}

// viewOnceOpenedElsewhere: outro aparelho meu abriu as mensagens ids (recibo "played" ou
// "played-self" vindo de mim). As de visualização única recebidas passam a abertas aqui também,
// salvo com "rever" ligada, e o arquivo baixado é apagado.
func (c *Client) viewOnceOpenedElsewhere(chatJID string, ids []string) {
	if c.setting(model.SetViewOnceKeep) == "1" {
		return
	}
	for _, id := range ids {
		m, err := c.store.Message(chatJID, id)
		if err != nil || m == nil || m.FromMe || !m.ViewOnce || m.ViewOnceOpened() {
			continue
		}
		path := m.MediaPath
		m.MarkViewOnceOpened()
		if c.store.UpdateMessage(m) != nil {
			continue
		}
		if path != "" {
			_ = os.Remove(path)
		}
		c.emit(evChanged(chatJID, id))
	}
}
