package update

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

const (
	pacoteApp    = "whats-go"
	pacoteModelo = "whats-go-modelo"
	versaoModelo = "1.0" // versão própria do pacote do modelo
)

// Caminhos absolutos: nada é procurado no PATH, que a pessoa (ou um programa dela) pode trocar.
const (
	cmdDpkg   = "/usr/bin/dpkg-query"
	cmdRpm    = "/usr/bin/rpm"
	cmdApt    = "/usr/bin/apt-get"
	cmdDnf    = "/usr/bin/dnf"
	cmdPkexec = "/usr/bin/pkexec"
)

type formato int

const (
	semPacote formato = iota
	deb
	rpm
)

func (f formato) arquivoApp(versao string) string {
	if f == deb {
		return pacoteApp + "_" + versao + "_amd64.deb"
	}
	return pacoteApp + "-" + versao + "-1.x86_64.rpm"
}

func (f formato) arquivoModelo() string {
	if f == deb {
		return pacoteModelo + "_" + versaoModelo + "_all.deb"
	}
	return pacoteModelo + "-" + versaoModelo + "-1.noarch.rpm"
}

// instalador monta o comando que instala os arquivos (caminhos absolutos).
func (f formato) instalador(arquivos []string) []string {
	if f == deb {
		return append([]string{cmdApt, "install", "-y",
			"--no-install-recommends",       // só as dependências
			"--no-remove",                   // desiste se fosse preciso remover algum pacote
			"-o", "DPkg::Lock::Timeout=120", // espera outra instalação terminar
			// arquivo de configuração alterado: mantém o da pessoa, sem perguntar
			"-o", "DPkg::Options::=--force-confdef", "-o", "DPkg::Options::=--force-confold",
		}, arquivos...)
	}
	// O dnf já não remove pacotes sem --allowerasing e espera sozinho a vez. allow_downgrade=False
	// só vale para as dependências: um arquivo local mais antigo o dnf5 instala assim mesmo, e quem
	// recusa retrocesso é confereInstaladas. Pacote local sem assinatura GPG é aceito pelo dnf
	// (localpkg_gpgcheck=0 é o padrão); a nossa assinatura já foi conferida.
	return append([]string{cmdDnf, "install", "-y",
		"--setopt=install_weak_deps=False", "--setopt=allow_downgrade=False"}, arquivos...)
}

// donoDeb e donoRpm dizem se o arquivo pertence ao pacote.
func (u *Updater) donoDeb(arquivo, pacote string) bool {
	if !u.existe(cmdDpkg) {
		return false
	}
	out, err := u.consulta(cmdDpkg, "-S", arquivo)
	if err != nil {
		return false
	}
	for _, l := range strings.Split(out, "\n") { // "pacote[:arquitetura][, outro]: /caminho"
		donos, ok := strings.CutSuffix(l, ": "+arquivo)
		if !ok {
			continue
		}
		for _, d := range strings.Split(donos, ", ") {
			if nome, _, _ := strings.Cut(d, ":"); nome == pacote {
				return true
			}
		}
	}
	return false
}

func (u *Updater) donoRpm(arquivo, pacote string) bool {
	if !u.existe(cmdRpm) {
		return false
	}
	out, err := u.consulta(cmdRpm, "-qf", "--qf", `%{NAME}\n`, arquivo)
	if err != nil {
		return false
	}
	for _, l := range strings.Split(out, "\n") {
		if l == pacote {
			return true
		}
	}
	return false
}

func (u *Updater) dono(f formato, arquivo, pacote string) bool {
	if f == deb {
		return u.donoDeb(arquivo, pacote)
	}
	return u.donoRpm(arquivo, pacote)
}

// detecta descobre, uma vez, por qual formato o programa em execução foi instalado. Ter os dois
// gerenciadores na máquina é normal; o que vale é quem é o dono do executável. Se os dois se
// dizem donos, não dá para saber qual usar: semPacote.
func (u *Updater) detecta() formato {
	u.umaVez.Do(func() {
		if u.arquitetura != "amd64" || u.exe != caminhoInstalado || u.existe("/run/ostree-booted") { // só há pacote amd64; ostree não usa dnf
			return
		}
		d, r := u.donoDeb(u.exe, pacoteApp), u.donoRpm(u.exe, pacoteApp)
		switch {
		case d && !r && u.existe(cmdApt):
			u.formato = deb
		case r && !d && u.existe(cmdDnf):
			u.formato = rpm
		}
	})
	return u.formato
}

// versaoEmDisco é a versão do pacote instalado agora ("" = não instalado). Pode ser mais nova
// que a do programa em execução, se alguém atualizou por fora com o app aberto.
func (u *Updater) versaoEmDisco(pacote string) string {
	if u.detecta() == deb {
		out, err := u.consulta(cmdDpkg, "-W", "-f", "${db:Status-Status} ${Version}", pacote)
		if v, ok := strings.CutPrefix(strings.TrimSpace(out), "installed "); err == nil && ok {
			return v
		}
		return ""
	}
	out, err := u.consulta(cmdRpm, "-q", "--qf", `%{VERSION}\n`, pacote)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

// modeloEmbutido diz se o modelo de transcrição veio dentro do pacote antigo do programa (antes
// da 1.3.0). Atualizar só o programa apagaria o modelo.
func (u *Updater) modeloEmbutido() bool {
	for _, m := range u.modelos() {
		if u.dono(u.detecta(), m, pacoteApp) {
			return u.versaoEmDisco(pacoteModelo) == ""
		}
	}
	return false
}

func (u *Updater) modelos() []string {
	m, _ := filepath.Glob(filepath.Join(u.pastaModelo, "ggml-*.bin"))
	return m
}

// pedeInstalacao chama o auxiliar como administrador e espera terminar. Não aceita cancelamento:
// interromper no meio deixaria o sistema pela metade. Quem já é administrador passa pelas mesmas
// conferências, sem o pkexec.
func (u *Updater) pedeInstalacao(pasta, v string, c conjunto) error {
	args := []string{v, pasta, string(c)}
	if u.root {
		return u.auxilia(args)
	}
	cod, fim, err := u.executaComLog(pasta, append([]string{cmdPkexec, caminhoInstalado, ArgAuxiliar}, args...))
	if err != nil {
		return err
	}
	switch {
	case cod == 0:
		return nil
	// 126: janela fechada; 127: senha errada ou negada, e também falta de quem mostre a janela
	// (sem agente nem terminal, o polkit atual reclama do "textual authentication agent")
	case cod == 127 && strings.Contains(fim, "authentication agent"): // i18n: não traduz
		return errors.New(i18n.T("o sistema não tem como mostrar o pedido de senha"))
	case cod == 126, cod == 127:
		return model.ErrUpdateCanceled
	case cod == 1 && ultimaLinha(fim) != "":
		return errors.New(ultimaLinha(fim)) // o motivo, já no idioma da pessoa
	}
	return falhaDoInstalador(cod, fim)
}

// instala roda o instalador do sistema sobre a cópia conferida.
func (u *Updater) instala(copia string, caminhos []string) error {
	cod, fim, err := u.executaComLog(copia, u.detecta().instalador(caminhos))
	if err == nil && cod != 0 {
		err = falhaDoInstalador(cod, fim)
	}
	return err
}

func falhaDoInstalador(cod int, fim string) error {
	if strings.Contains(fim, "Unable to acquire the dpkg") || strings.Contains(fim, "Could not get lock") { // i18n: não traduz
		return errors.New(i18n.T("outro programa está instalando ou atualizando pacotes; tente de novo daqui a pouco"))
	}
	// o dnf termina a saída com avisos ("Warning: skipped OpenPGP checks..."), depois do motivo
	linhas := strings.Split(strings.TrimSpace(fim), "\n")
	for len(linhas) > 1 && strings.HasPrefix(linhas[len(linhas)-1], "Warning: ") {
		linhas = linhas[:len(linhas)-1]
	}
	return fmt.Errorf(i18n.T("o instalador do sistema falhou (código %d): %s"), cod, ultimaLinha(strings.Join(linhas, "\n")))
}

// executaComLog roda cmd e devolve o código e o final da saída, que vai para um arquivo em pasta e
// não para um cano: assim a instalação continua mesmo que o app feche.
func (u *Updater) executaComLog(pasta string, cmd []string) (int, string, error) {
	log, err := os.OpenFile(filepath.Join(pasta, "instalador.log"), os.O_RDWR|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return 0, "", traduzDisco(err)
	}
	defer log.Close()
	cod, err := u.executa(cmd, log)
	if err != nil {
		return 0, "", &falha{i18n.T("não foi possível abrir o instalador do sistema"), err}
	}
	return cod, finalDoLog(log), nil
}

func ultimaLinha(s string) string {
	linhas := strings.Split(strings.TrimSpace(s), "\n")
	r := []rune(strings.TrimSpace(linhas[len(linhas)-1]))
	return string(r[:min(len(r), 300)])
}

// finalDoLog devolve os últimos 4 KB.
func finalDoLog(f *os.File) string {
	b := make([]byte, 4096)
	st, err := f.Stat()
	if err != nil {
		return ""
	}
	n, _ := f.ReadAt(b, max(0, st.Size()-int64(len(b))))
	return strings.ToValidUTF8(string(b[:n]), "")
}

// ambiente é o dos processos filhos. Como administrador é fixo: o HOME de quem chamou poderia
// trazer configuração dele para o rpm ou o apt.
func ambiente() []string {
	if os.Geteuid() != 0 {
		return os.Environ()
	}
	return []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "HOME=/root", "LC_ALL=C.UTF-8", "DEBIAN_FRONTEND=noninteractive"}
}

func consultaReal(nome string, args ...string) (string, error) {
	ctx, cancela := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancela()
	c := exec.CommandContext(ctx, nome, args...)
	c.Env = append(ambiente(), "LC_ALL=C", "LANGUAGE=")
	var out bytes.Buffer
	c.Stdout = &out
	err := c.Run()
	return out.String(), err
}

func executaReal(cmd []string, log *os.File) (int, error) {
	c := exec.Command(cmd[0], cmd[1:]...)
	c.Stdout, c.Stderr = log, log // sem Stdin: nenhuma pergunta espera resposta
	c.Dir = "/"
	c.Env = ambiente()
	if os.Geteuid() == 0 {
		c.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // o Ctrl+C do terminal não chega ao instalador
	}
	err := c.Run()
	var saida *exec.ExitError
	if errors.As(err, &saida) {
		return saida.ExitCode(), nil // -1 se morreu por sinal
	}
	return 0, err
}

func existeReal(caminho string) bool {
	_, err := os.Stat(caminho)
	return err == nil
}

const arquitetura = runtime.GOARCH
