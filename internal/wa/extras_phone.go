package wa

import (
	"context"
	"errors"
	"strings"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"

	"whats-go/internal/i18n"
)

// normalizePhone converte números em formatos comuns para dígitos internacionais (sem "+").
// Sem código de país, assume Brasil (+55). Aceita: "+55 (11) 98888-7777", "5511988887777",
// "(11) 98888-7777", "011 98888 7777", "0 21 11 98888-7777" (código de operadora),
// "0055 11 ...", "+1 415 555 1234".
func normalizePhone(s string) (string, error) {
	s = strings.TrimSpace(s)
	if i := strings.Index(s, "@"); i >= 0 {
		s = s[:i] // aceita "5511...@s.whatsapp.net"
	}
	intl := strings.HasPrefix(s, "+")
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == ' ', r == '-', r == '(', r == ')', r == '.', r == '+', r == '/':
		default:
			return "", errors.New(i18n.T("número de telefone inválido: use só dígitos, espaços, parênteses, hífen e +"))
		}
	}
	d := b.String()
	if d == "" {
		return "", errors.New(i18n.T("informe um número de telefone"))
	}
	if strings.HasPrefix(d, "00") {
		intl, d = true, d[2:]
	}
	if !intl {
		if strings.HasPrefix(d, "0") {
			// discagem nacional: 0 + [operadora] + DDD + número
			d = strings.TrimLeft(d, "0")
			if len(d) == 12 || len(d) == 13 {
				d = d[2:] // tira o código da operadora
			}
			if len(d) != 10 && len(d) != 11 {
				return "", errors.New(i18n.T("número nacional inválido: use DDD + número"))
			}
			d = "55" + d
		} else {
			switch len(d) {
			case 8, 9:
				return "", errors.New(i18n.T("informe o DDD junto com o número"))
			case 10, 11:
				if d[0] == '1' && len(d) == 11 && !validDDD(d[:2]) {
					break // provável número dos EUA/Canadá com o 1
				}
				d = "55" + d
			}
		}
	}
	if strings.HasPrefix(d, "55") && (len(d) == 12 || len(d) == 13) && !validDDD(d[2:4]) {
		return "", errors.New(i18n.T("DDD inválido"))
	}
	if len(d) < 8 || len(d) > 15 {
		return "", errors.New(i18n.T("número de telefone inválido"))
	}
	return d, nil
}

// validDDD: DDDs brasileiros vão de 11 a 99, sem zero no segundo dígito.
func validDDD(dd string) bool {
	return len(dd) == 2 && dd[0] >= '1' && dd[0] <= '9' && dd[1] >= '1' && dd[1] <= '9'
}

// brVariants devolve o número e, para celulares brasileiros, a variante com/sem o nono dígito
// (contas antigas continuam registradas sem ele).
func brVariants(d string) []string {
	out := []string{d}
	if !strings.HasPrefix(d, "55") {
		return out
	}
	local := d[4:]
	switch {
	case len(d) == 13 && local[0] == '9' && local[1] >= '6':
		out = append(out, d[:4]+local[1:])
	case len(d) == 12 && local[0] >= '6':
		out = append(out, d[:4]+"9"+local)
	}
	return out
}

// CheckPhone diz se o número tem WhatsApp e devolve o JID (número) canônico.
func (c *Client) CheckPhone(ctx context.Context, phone string) (string, bool, error) {
	d, err := normalizePhone(phone)
	if err != nil {
		return "", false, err
	}
	cli, err := c.readyWA()
	if err != nil {
		return "", false, err
	}
	ctx, cancel := c.ctxOp(ctx, 30*time.Second)
	defer cancel()
	vars := brVariants(d)
	q := make([]string, len(vars))
	for i, v := range vars {
		q[i] = "+" + v
	}
	res, err := cli.IsOnWhatsApp(ctx, q)
	if err != nil {
		return "", false, ptErr("consultando o número", err)
	}
	for _, v := range vars { // respeita a ordem de preferência
		for _, r := range res {
			if !r.IsIn || strings.TrimPrefix(r.Query, "+") != v {
				continue
			}
			j := r.PhoneNumber
			if j.IsEmpty() {
				j = r.JID
			}
			j = c.norm(j)
			if j.Server == types.LegacyUserServer {
				j.Server = types.DefaultUserServer
			}
			return j.String(), true, nil
		}
	}
	for _, r := range res { // resposta sem eco da consulta
		if r.IsIn {
			j := r.PhoneNumber
			if j.IsEmpty() {
				j = r.JID
			}
			return c.norm(j).String(), true, nil
		}
	}
	return "", false, nil
}

// PairPhone pede um código de pareamento de 8 caracteres (alternativa ao QR). Exige o laço de
// pareamento em andamento (tela de QR): usa a mesma conexão, e o QR continua valendo. O código
// expira quando o ciclo de QR acaba (~160 s); depois disso é preciso pedir outro.
func (c *Client) PairPhone(ctx context.Context, phone string) (string, error) {
	d, err := normalizePhone(phone)
	if err != nil {
		return "", err
	}
	c.mu.RLock()
	running := c.cancel != nil
	c.mu.RUnlock()
	if !running {
		return "", errors.New(i18n.T("a conexão não foi iniciada"))
	}
	ctx, cancel := c.ctxOp(ctx, 45*time.Second)
	defer cancel()
	// espera a conexão de pareamento (a mesma que gera o QR) ficar pronta
	var cli *whatsmeow.Client
	for {
		cli = c.wa()
		if cli != nil && cli.Store != nil && cli.Store.ID != nil {
			return "", errors.New(i18n.T("este aparelho já está vinculado a uma conta"))
		}
		if cli != nil && cli.IsConnected() {
			break
		}
		if !sleepCtx(ctx, 200*time.Millisecond) {
			return "", errors.New(i18n.T("a conexão de pareamento não ficou pronta; tente de novo quando o QR aparecer"))
		}
	}
	code, err := cli.PairPhone(ctx, d, true, whatsmeow.PairClientChrome, "Chrome (Linux)")
	if err != nil {
		return "", ptErr("pedindo código de pareamento", err)
	}
	return code, nil
}
