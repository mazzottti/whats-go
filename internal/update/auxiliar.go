package update

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"whats-go/internal/i18n"
)

// O auxiliar é este mesmo programa, já instalado, chamado pelo pkexec como administrador:
//
//	/usr/bin/whats-go --instala-atualizacao VERSÃO PASTA CONJUNTO
//
// É aqui que mora a segurança da instalação. A pasta de download é da pessoa, e qualquer programa
// dela pode trocar os arquivos a qualquer momento, até com a janela de senha aberta; o que o app
// conferiu antes só serve para dar erro cedo. O auxiliar copia tudo para uma pasta só do
// administrador, confere a cópia e instala a cópia. Os argumentos também podem vir de qualquer
// programa: nada neles, no ambiente ou nos arquivos dispensa uma conferência.
//
// App e auxiliar são o mesmo executável, então falam sempre a mesma versão deste protocolo
// (Install recusa se o programa em disco já não é o que está aberto).
const ArgAuxiliar = "--instala-atualizacao"

// caminhoInstalado é onde o pacote põe o programa; só ele é chamado pelo pkexec.
const caminhoInstalado = "/usr/bin/whats-go"

// conjunto diz quais pacotes instalar.
type conjunto string

const (
	soPrograma     conjunto = "programa"
	soModelo       conjunto = "modelo"
	programaModelo conjunto = "programa+modelo"
)

func (c conjunto) temPrograma() bool { return c != soModelo }
func (c conjunto) temModelo() bool   { return c != soPrograma }

// arquivos são os pacotes do conjunto na versão v; os nomes nunca vêm de fora.
func (c conjunto) arquivos(f formato, v string) []arquivo {
	var as []arquivo
	if c.temPrograma() {
		as = append(as, arquivo{f.arquivoApp(v), maxApp})
	}
	if c.temModelo() {
		as = append(as, arquivo{f.arquivoModelo(), maxModelo})
	}
	return as
}

// Auxiliar atende ArgAuxiliar e devolve o código de saída. Não usa a interface, o banco nem
// configurações. A última linha de saida é o motivo da falha.
func Auxiliar(versao string, args []string, saida io.Writer) int {
	falhou := func(err error) int {
		fmt.Fprintln(saida, err)
		return 1 // nunca 126 nem 127, que são do pkexec
	}
	if os.Geteuid() != 0 {
		return falhou(errors.New(i18n.T("esta opção é de uso interno do atualizador")))
	}
	if err := New(versao, "").auxilia(args); err != nil {
		return falhou(err)
	}
	return 0
}

// auxilia confere os argumentos e instala.
func (u *Updater) auxilia(args []string) error {
	invalido := errors.New(i18n.T("pedido de instalação inválido"))
	if len(args) != 3 {
		return invalido
	}
	v, pasta, c := args[0], args[1], conjunto(args[2])
	if _, ok := lerPublicada(v); !ok || !filepath.IsAbs(pasta) || filepath.Clean(pasta) != pasta ||
		c != soPrograma && c != soModelo && c != programaModelo {
		return invalido
	}
	if err := u.podeInstalar(); err != nil {
		return err
	}
	// um sinal (Ctrl+C no terminal, fim da sessão) não pode derrubar o auxiliar com o instalador
	// no meio; recebidos e descartados aqui, voltam ao normal no processo do instalador
	sinais := make(chan os.Signal, 1)
	signal.Notify(sinais, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(sinais)

	// a trava fica presa até o instalador terminar
	solta, err := preparaPasta(u.pastaRoot)
	if err != nil {
		return err
	}
	defer solta()
	if err := u.confereInstaladas(v, c); err != nil {
		return err
	}
	copia, err := os.MkdirTemp(u.pastaRoot, "pacotes-")
	if err != nil {
		return traduzDisco(err)
	}
	caminhos, err := u.copiaConferida(v, pasta, copia, c)
	if err != nil {
		return err
	}
	return u.instala(copia, caminhos)
}

// confereInstaladas recusa retrocesso e reinstalação, perguntando ao gerenciador de pacotes.
func (u *Updater) confereInstaladas(v string, c conjunto) error {
	if c.temPrograma() {
		disco, ok := lerPublicada(u.versaoEmDisco(pacoteApp))
		if !ok {
			return errors.New(i18n.T("não foi possível descobrir a versão instalada"))
		}
		if nova, _ := lerPublicada(v); nova.compara(disco) <= 0 {
			return errors.New(i18n.T("a versão oferecida não é mais nova que a instalada"))
		}
	}
	if c.temModelo() && u.versaoEmDisco(pacoteModelo) != "" {
		return errors.New(i18n.T("o pacote do modelo de transcrição já está instalado"))
	}
	return nil
}

// copiaConferida copia a lista, a assinatura e os pacotes de pasta para copia e confere o que foi
// copiado. Cada origem é lida uma vez só: o que é conferido é exatamente o que ficou na cópia.
func (u *Updater) copiaConferida(v, pasta, copia string, c conjunto) ([]string, error) {
	dir, err := abrePasta(pasta)
	if err != nil {
		return nil, errOrigem(err)
	}
	defer syscall.Close(dir)
	var sums, sig strings.Builder
	if err := copiaDe(dir, SumsName, maxSums, &sums); err != nil {
		return nil, err
	}
	if err := copiaDe(dir, SigName, maxSig, &sig); err != nil {
		return nil, err
	}
	if !ConfereAssinatura([]byte(sums.String()), []byte(sig.String()), u.origem.chaves) {
		return nil, errAssinatura()
	}
	as := c.arquivos(u.detecta(), v)
	somas, err := somasDe([]byte(sums.String()), as)
	if err != nil {
		return nil, err
	}
	var caminhos []string
	for i, a := range as {
		caminho := filepath.Join(copia, a.nome)
		if err := gravaConferido(caminho, somas[i], func(w io.Writer) error { return copiaDe(dir, a.nome, a.max, w) }); err != nil {
			return nil, err
		}
		caminhos = append(caminhos, caminho)
	}
	return caminhos, nil
}

// somasDe acha a soma de cada pacote; falha antes de copiar ou baixar qualquer um.
func somasDe(sums []byte, as []arquivo) ([][]byte, error) {
	somas := make([][]byte, len(as))
	for i, a := range as {
		s, err := somaDe(sums, a.nome)
		if err != nil {
			return nil, err
		}
		somas[i] = s
	}
	return somas, nil
}

// gravaConferido cria caminho com o que traz escrever e exige a soma esperada.
func gravaConferido(caminho string, esperada []byte, traz func(io.Writer) error) error {
	f, err := os.OpenFile(caminho, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return traduzDisco(err)
	}
	defer f.Close()
	h := sha256.New()
	if err := traz(io.MultiWriter(f, h)); err != nil {
		return err
	}
	if string(h.Sum(nil)) != string(esperada) {
		return errors.New(i18n.T("o pacote baixado não confere com a versão publicada; nada foi instalado"))
	}
	if err := f.Close(); err != nil {
		return traduzDisco(err)
	}
	return nil
}

// abrePasta abre um caminho absoluto componente por componente, sem seguir link em nenhum.
func abrePasta(caminho string) (int, error) {
	const flags = syscall.O_RDONLY | syscall.O_DIRECTORY | syscall.O_NOFOLLOW | syscall.O_CLOEXEC
	fd, err := syscall.Open("/", flags, 0)
	for _, parte := range strings.Split(caminho, "/") {
		if err != nil {
			return -1, err
		}
		if parte == "" {
			continue
		}
		var prox int
		prox, err = syscall.Openat(fd, parte, flags, 0)
		syscall.Close(fd)
		fd = prox
	}
	return fd, err
}

// copiaDe copia para w o arquivo nome da pasta aberta dir: só arquivo comum, sem seguir link, até
// max bytes. O_NONBLOCK: um FIFO no lugar do arquivo não prende o auxiliar.
func copiaDe(dir int, nome string, max int64, w io.Writer) error {
	fd, err := syscall.Openat(dir, nome, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return errOrigem(err)
	}
	f := os.NewFile(uintptr(fd), nome)
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return errOrigem(err)
	}
	n := st.Size()
	if n <= max { // o arquivo pode crescer durante a cópia
		n, err = io.Copy(w, io.LimitReader(f, max+1))
	}
	if n > max {
		err = errGrande
	}
	return traduz(context.Background(), err)
}

// errOrigem não diz mais que isto: a pasta foi escolhida por quem chamou.
func errOrigem(err error) error {
	return &falha{i18n.T("os arquivos baixados não estão como o app os deixou; tente de novo"), err}
}

func errAssinatura() error {
	return errors.New(i18n.T("a assinatura da versão não confere; nada foi instalado"))
}
