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
// administrador, confere a cópia e instala a cópia; a do modelo, depois de conferida, ganha o nome
// que a transcrição procura. Os argumentos também podem vir de qualquer programa: nada neles, no
// ambiente ou nos arquivos dispensa uma conferência.
//
// App e auxiliar são o mesmo executável, então falam sempre a mesma versão deste protocolo
// (Install recusa se o programa em disco já não é o que está aberto).
const ArgAuxiliar = "--instala-atualizacao"

// caminhoInstalado é onde o pacote põe o programa; só ele é chamado pelo pkexec.
const caminhoInstalado = "/usr/bin/whats-go"

// conjunto diz o que instalar: o programa, pelo gerenciador de pacotes, ou o modelo de transcrição,
// um arquivo gravado em pastaEstado.
type conjunto string

const (
	soPrograma conjunto = "programa"
	soModelo   conjunto = "modelo"
)

// arquivo é o que se baixa na versão v; o nome nunca vem de fora.
func (c conjunto) arquivo(f formato, v string) arquivo {
	if c == soModelo {
		return arquivo{ArquivoModelo, maxModelo}
	}
	return arquivo{f.arquivoApp(v), maxApp}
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
		c != soPrograma && c != soModelo {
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
	if c == soModelo {
		return u.gravaModelo(v, pasta)
	}
	if err := u.recusaRetrocesso(v); err != nil {
		return err
	}
	copia, err := os.MkdirTemp(u.pastaRoot, "pacotes-")
	if err != nil {
		return traduzDisco(err)
	}
	pacote, err := u.copiaConferida(v, pasta, copia, c)
	if err != nil {
		return err
	}
	return u.instala(copia, pacote)
}

// recusaRetrocesso recusa versão igual ou mais antiga, perguntando ao gerenciador de pacotes.
func (u *Updater) recusaRetrocesso(v string) error {
	disco, ok := lerPublicada(u.versaoEmDisco(pacoteApp))
	if !ok {
		return errors.New(i18n.T("não foi possível descobrir a versão instalada"))
	}
	if nova, _ := lerPublicada(v); nova.compara(disco) <= 0 {
		return errors.New(i18n.T("a versão oferecida não é mais nova que a instalada"))
	}
	return nil
}

// gravaModelo põe o modelo de pasta em pastaEstado. A cópia já é feita lá, ilegível para os outros
// e com um nome que a transcrição não procura; só depois de conferida ganha o nome definitivo.
func (u *Updater) gravaModelo(v, pasta string) error {
	if u.ModelInstalled() {
		return errors.New(i18n.T("o modelo de transcrição já está instalado"))
	}
	for _, p := range []string{filepath.Dir(u.pastaEstado), u.pastaEstado} {
		if err := pastaDeRoot(p); err != nil {
			return err
		}
	}
	apaga := func() { os.Remove(filepath.Join(u.pastaEstado, ArquivoModelo)) }
	apaga() // sobra de uma queda no meio da cópia
	defer apaga()
	copia, err := u.copiaConferida(v, pasta, u.pastaEstado, soModelo)
	if err != nil {
		return err
	}
	if err = os.Chmod(copia, 0o644); err == nil {
		err = os.Rename(copia, filepath.Join(u.pastaEstado, nomeModelo))
	}
	if err != nil {
		return traduzDisco(err)
	}
	return nil
}

// pastaDeRoot cria a pasta (0755, qualquer que seja o umask de quem chamou) ou confere que a que
// existe é mesmo uma pasta e só quem roda escreve nela.
func pastaDeRoot(p string) error {
	err := os.Mkdir(p, 0o755)
	if err == nil {
		err = os.Chmod(p, 0o755)
	}
	if err != nil && !errors.Is(err, os.ErrExist) {
		return traduzDisco(err)
	}
	st, err := os.Lstat(p)
	if err != nil {
		return traduzDisco(err)
	}
	if !st.IsDir() || int(st.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() || st.Mode().Perm()&0o022 != 0 {
		return fmt.Errorf(i18n.T("a pasta %s não é segura"), p)
	}
	return nil
}

// copiaConferida lê a lista e a assinatura de pasta, copia o arquivo para copia, confere o que foi
// copiado e devolve o caminho. Cada origem é lida uma vez só: o que é conferido é exatamente o que ficou na cópia.
func (u *Updater) copiaConferida(v, pasta, copia string, c conjunto) (string, error) {
	dir, err := abrePasta(pasta)
	if err != nil {
		return "", errOrigem(err)
	}
	defer syscall.Close(dir)
	var sums, sig strings.Builder
	if err := copiaDe(dir, SumsName, maxSums, &sums); err != nil {
		return "", err
	}
	if err := copiaDe(dir, SigName, maxSig, &sig); err != nil {
		return "", err
	}
	if !ConfereAssinatura([]byte(sums.String()), []byte(sig.String()), u.origem.chaves) {
		return "", errAssinatura()
	}
	a := c.arquivo(u.detecta(), v)
	esperada, err := somaDe([]byte(sums.String()), a.nome)
	if err != nil {
		return "", err
	}
	caminho := filepath.Join(copia, a.nome)
	return caminho, gravaConferido(caminho, esperada, func(w io.Writer) error { return copiaDe(dir, a.nome, a.max, w) })
}

// gravaConferido cria caminho com o que traz escrever e exige a soma esperada. Sem erro, o conteúdo
// já está no disco: uma queda de energia não deixa um arquivo pela metade com cara de conferido.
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
		return errors.New(i18n.T("o arquivo baixado não confere com a versão publicada; nada foi instalado"))
	}
	if err := errors.Join(f.Sync(), f.Close()); err != nil {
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
