package update

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"syscall"
	"time"

	"whats-go/internal/i18n"
)

// origem diz de onde vêm as versões e quem as assina.
type origem struct {
	api, web   string   // esquema://host
	permitidas []string // únicos esquema://host aceitos, inclusive em redirecionamento
	chaves     []ed25519.PublicKey
}

// falha é um erro com texto para a pessoa e a causa para errors.Is.
type falha struct {
	msg   string
	causa error
}

func (e *falha) Error() string { return e.msg }
func (e *falha) Unwrap() error { return e.causa }

var (
	errEndereco = errors.New("endereço fora da lista")    // i18n: não traduz (vira falha)
	errParado   = errors.New("download parado")           // i18n: não traduz (vira falha)
	errGrande   = errors.New("resposta grande demais")    // i18n: não traduz (vira falha)
	errAusente  = errors.New("arquivo ausente na versão") // i18n: não traduz (vira falha)
)

func novoCliente(o origem) *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			Proxy:               http.ProxyFromEnvironment,
			TLSClientConfig:     &tls.Config{MinVersion: tls.VersionTLS12},
			TLSHandshakeTimeout: 20 * time.Second,
			ForceAttemptHTTP2:   true,
			DisableCompression:  true, // o tamanho recebido tem de ser o do arquivo
			IdleConnTimeout:     30 * time.Second,
		},
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if len(via) >= 5 || !o.aceita(r.URL) {
				return errEndereco
			}
			return nil
		},
	}
}

func (o origem) aceita(u *url.URL) bool {
	return u.User == nil && slices.Contains(o.permitidas, u.Scheme+"://"+u.Host)
}

// porPrazo é quanto precisa chegar a cada u.parado (4 KB/s com um minuto): um servidor que manda
// a conta-gotas não prende o download para sempre.
const porPrazo = 256 << 10

// baixa copia end para w, até max bytes. Desiste se passar u.parado sem receber porPrazo bytes.
func (u *Updater) baixa(ctx context.Context, end string, max int64, w io.Writer) error {
	ctx, cancela := context.WithCancelCause(ctx)
	defer cancela(nil)
	vigia := time.AfterFunc(u.parado, func() { cancela(errParado) })
	defer vigia.Stop()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, end, nil)
	if err != nil {
		return traduz(ctx, err)
	}
	if !u.origem.aceita(req.URL) {
		return traduz(ctx, errEndereco)
	}
	agente := "whats-go/dev"
	if _, ok := lerVersao(u.versao); ok {
		agente = "whats-go/" + u.versao
	}
	req.Header.Set("User-Agent", agente)
	if end == u.urlUltima() {
		req.Header.Set("Accept", "application/vnd.github+json") // i18n: não traduz
	}
	resp, err := u.cliente.Do(req)
	if err != nil {
		return traduz(ctx, err)
	}
	defer resp.Body.Close()
	switch c := resp.StatusCode; {
	case c == http.StatusOK:
	case c == http.StatusForbidden, c == http.StatusTooManyRequests:
		return errors.New(i18n.T("o GitHub limitou as consultas desta rede; tente de novo mais tarde"))
	case c == http.StatusNotFound:
		return &falha{i18n.T("a versão publicada não tem os arquivos esperados"), errAusente}
	default:
		return fmt.Errorf(i18n.T("o GitHub respondeu com erro (%d)"), c)
	}
	if resp.ContentLength > max {
		return traduz(ctx, errGrande)
	}
	novos := 0
	n, err := io.Copy(w, io.LimitReader(leitor(func(p []byte) (int, error) {
		n, err := resp.Body.Read(p)
		if novos += n; novos >= porPrazo {
			novos = 0
			vigia.Reset(u.parado)
		}
		return n, err
	}), max+1))
	if err == nil && n > max {
		err = errGrande
	}
	return traduz(ctx, err)
}

type leitor func([]byte) (int, error)

func (f leitor) Read(p []byte) (int, error) { return f(p) }

// baixaPequeno traz um arquivo de controle para a memória.
func (u *Updater) baixaPequeno(ctx context.Context, end string, max int64) ([]byte, error) {
	ctx, cancela := context.WithTimeout(ctx, time.Minute)
	defer cancela()
	var b bytes.Buffer
	if err := u.baixa(ctx, end, max, &b); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// traduz troca o erro de rede ou de disco por um texto claro, mantendo a causa.
func traduz(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	var disco *os.PathError
	if errors.As(err, &disco) && !errors.Is(err, syscall.ENOSPC) && !errors.Is(err, syscall.EDQUOT) {
		return traduzDisco(err)
	}
	var rede net.Error
	var cert *tls.CertificateVerificationError
	msg := i18n.T("sem contato com o GitHub; confira a conexão com a internet")
	switch {
	case errors.Is(err, errEndereco):
		msg = i18n.T("o servidor indicou um endereço de download desconhecido")
	case errors.Is(err, errGrande):
		msg = i18n.T("o servidor mandou um arquivo maior que o esperado")
	case errors.Is(err, syscall.ENOSPC), errors.Is(err, syscall.EDQUOT):
		msg = i18n.T("não há espaço em disco para baixar a atualização")
	case errors.Is(context.Cause(ctx), errParado), errors.Is(err, context.DeadlineExceeded):
		msg = i18n.T("o GitHub não respondeu a tempo")
	case errors.Is(err, context.Canceled):
		msg = i18n.T("operação cancelada")
	case errors.As(err, &cert):
		msg = i18n.T("a conexão com o GitHub não é segura (certificado recusado)")
	case errors.Is(err, io.ErrUnexpectedEOF):
		msg = i18n.T("o download foi interrompido; tente de novo")
	case errors.As(err, &rede) && rede.Timeout():
		msg = i18n.T("o GitHub não respondeu a tempo")
	}
	return &falha{msg, err}
}
