package wa

// Ponto de injeção para testes de integração e para o modo --simulate: entrega eventos
// sintéticos da whatsmeow ao mesmo handler registrado no cliente real, sem rede.
// Nada aqui é usado no funcionamento normal do app.

import (
	"context"
	"errors"

	"go.mau.fi/whatsmeow/proto/waAdv"
	"go.mau.fi/whatsmeow/types"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

// InjectForTest entrega evt aos handlers registrados na whatsmeow, exatamente como um
// evento vindo da rede (mesma função de despacho da biblioteca).
func (c *Client) InjectForTest(evt any) {
	if cli := c.wa(); cli != nil {
		cli.DangerousInternals().DispatchEvent(evt)
	}
}

// PairForTest marca a sessão como pareada com a conta jid (e lid, opcional) sem rede,
// gravando o aparelho no session.db para que os stores da whatsmeow (contatos, LIDs,
// segredos de mensagem) funcionem. O cliente continua desconectado.
func (c *Client) PairForTest(jid, lid, pushName string) error {
	cli := c.wa()
	if cli == nil || cli.Store == nil {
		return errors.New(i18n.T("wa: sem dispositivo"))
	}
	j, err := parseJID(jid)
	if err != nil {
		return err
	}
	if j.Device == 0 {
		j.Device = 1 // aparelho vinculado
	}
	cli.Store.ID = &j
	if lid != "" {
		l, err := parseJID(lid)
		if err != nil {
			return err
		}
		cli.Store.LID = l
	}
	cli.Store.PushName = pushName
	if cli.Store.Account == nil {
		// identidade assinada falsa (só para satisfazer o esquema do session.db)
		cli.Store.Account = &waAdv.ADVSignedDeviceIdentity{
			Details: []byte{0}, AccountSignature: make([]byte, 64), AccountSignatureKey: make([]byte, 32), DeviceSignature: make([]byte, 64),
		}
	}
	return cli.Store.Save(context.Background())
}

// PutContactForTest grava nome salvo e push name no store de contatos da whatsmeow (o que a
// biblioteca faz antes de emitir events.Contact / events.PushName). Requer PairForTest.
func (c *Client) PutContactForTest(jid, fullName, pushName string) error {
	cli := c.wa()
	if cli == nil || cli.Store == nil || cli.Store.Contacts == nil {
		return errors.New(i18n.T("wa: sessão não pareada"))
	}
	j, err := parseJID(jid)
	if err != nil {
		return err
	}
	ctx := context.Background()
	if fullName != "" {
		if err := cli.Store.Contacts.PutContactName(ctx, j, fullName, ""); err != nil {
			return err
		}
	}
	if pushName != "" {
		if _, _, err := cli.Store.Contacts.PutPushName(ctx, j, pushName); err != nil {
			return err
		}
	}
	return nil
}

// PutLIDForTest grava o mapeamento LID→número no store da whatsmeow. Requer PairForTest.
func (c *Client) PutLIDForTest(lid, pn string) error {
	cli := c.wa()
	if cli == nil || cli.Store == nil || cli.Store.LIDs == nil {
		return errors.New(i18n.T("wa: sessão não pareada"))
	}
	l, err := parseJID(lid)
	if err != nil {
		return err
	}
	p, err := parseJID(pn)
	if err != nil {
		return err
	}
	if l.Server != types.HiddenUserServer {
		return errors.New(i18n.T("wa: lid inválido"))
	}
	return cli.Store.LIDs.PutLIDMapping(context.Background(), l, p)
}

// EndSyncForTest encerra já o estado "sincronizando" (normalmente ele termina 20 s depois do
// último bloco de histórico) e avisa "conectado" se o cliente se considera conectado.
func (c *Client) EndSyncForTest() {
	c.syncMu.Lock()
	if c.syncTimer != nil {
		c.syncTimer.Stop()
	}
	c.syncMu.Unlock()
	if c.syncing.Swap(false) && c.connected.Load() {
		c.emitConn(model.ConnConnected, "", "")
	}
}
