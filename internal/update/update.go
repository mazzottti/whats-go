// Package update procura versões novas no GitHub e as instala pelo gerenciador de pacotes do
// sistema. Implementa model.Updater, sem GTK e só com a biblioteca padrão.
//
// O que é confiado: a chave pública embutida (chave.go) e nada mais. A API só diz qual é a última
// versão; endereços e nomes de arquivo são montados aqui a partir do número dela. SHA256SUMS só
// vale com assinatura, e o pacote só chega ao instalador com a soma que está lá. A conferência que
// decide é a do auxiliar, já como administrador (auxiliar.go).
//
// O que fica de fora: quem controlasse o GitHub poderia mostrar como "última" uma versão antiga
// legítima, desde que mais nova que a instalada, e assim atrasar uma correção. Lembrar a maior
// versão já vista não resolve bem: a tag não é assinada, e uma falsa "v999.0.0" (ou uma versão
// retirada do ar) deixaria o app sem atualizar para sempre.
package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

const (
	repo = "mazzottti/whats-go"

	maxJSON   = 2 << 20
	maxSums   = 64 << 10
	maxSig    = 1 << 10
	maxApp    = 400 << 20
	maxModelo = 1 << 30
)

// Updater implementa model.Updater. Os campos existem para os testes; New põe os de verdade.
type Updater struct {
	versao      string // do programa em execução
	exe         string // caminho real do executável
	pasta       string // onde o app baixa os arquivos
	pastaRoot   string // onde o auxiliar confere a cópia dos pacotes; só do administrador
	pastaModelo string // modelo de transcrição que veio num pacote
	pastaEstado string // modelo baixado pelo app ou guardado pelo pacote leve (packaging/preinst.sh)
	arquitetura string
	root        bool // já é administrador: sem pkexec
	parado      time.Duration
	origem      origem
	cliente     *http.Client

	existe   func(caminho string) bool
	consulta func(nome string, args ...string) (string, error)     // saída padrão
	executa  func(cmd []string, log *os.File) (cod int, err error) // instalador

	umaVez  sync.Once
	formato formato
}

var _ model.Updater = (*Updater)(nil)

// New cria o atualizador para a versão em execução. Os downloads ficam em cacheDir; como
// administrador, numa pasta do sistema, que outros usuários não alteram.
func New(versao, cacheDir string) *Updater {
	u := &Updater{
		versao: versao, pasta: filepath.Join(cacheDir, "atualizacao"),
		pastaRoot: "/var/cache/whats-go-instalacao", pastaModelo: "/usr/share/whats-go/models",
		pastaEstado: "/var/lib/whats-go/models",
		arquitetura: arquitetura, root: os.Geteuid() == 0, parado: time.Minute, origem: origemPadrao(),
		existe: existeReal, consulta: consultaReal, executa: executaReal,
	}
	if u.root {
		u.pasta = "/var/cache/whats-go-atualizacao"
	}
	if exe, err := os.Executable(); err == nil {
		if real, err := filepath.EvalSymlinks(exe); err == nil {
			u.exe = real
		}
	}
	u.cliente = novoCliente(u.origem)
	return u
}

func (u *Updater) urlUltima() string {
	return u.origem.api + "/repos/" + repo + "/releases/latest"
}

func (u *Updater) urlArquivo(versao, nome string) string {
	return u.origem.web + "/" + repo + "/releases/download/v" + versao + "/" + nome
}

// ultima consulta a última versão publicada e o tamanho de cada arquivo dela.
func (u *Updater) ultima(ctx context.Context) (string, map[string]int64, error) {
	defer u.cliente.CloseIdleConnections()
	b, err := u.baixaPequeno(ctx, u.urlUltima(), maxJSON)
	if errors.Is(err, errAusente) {
		return "", nil, &falha{i18n.T("nenhuma versão publicada foi encontrada"), err}
	}
	if err != nil {
		return "", nil, err
	}
	var r struct {
		Tag    string `json:"tag_name"`
		Assets []struct {
			Name string `json:"name"`
			Size int64  `json:"size"`
		} `json:"assets"`
	}
	errJSON := json.Unmarshal(b, &r)
	v, ok := strings.CutPrefix(r.Tag, "v")
	if _, valida := lerPublicada(v); errJSON != nil || !ok || !valida {
		return "", nil, &falha{i18n.T("o GitHub deu uma resposta que o app não entendeu"), errJSON}
	}
	tam := make(map[string]int64, len(r.Assets))
	for _, a := range r.Assets {
		if a.Size > 0 && a.Size <= maxModelo { // absurdo conta como desconhecido
			tam[a.Name] = a.Size
		}
	}
	return v, tam, nil
}

// Check implementa model.Updater. Compilação de desenvolvimento ("1.3.0-dev") conta como
// anterior à 1.3.0: é avisada, mas nunca instala (podeInstalar). Versão vazia ou malformada dá
// erro, porque não há o que comparar.
func (u *Updater) Check(ctx context.Context) (*model.Update, error) {
	atual, ok := lerVersao(u.versao)
	if !ok {
		return nil, errors.New(i18n.T("a versão deste programa é desconhecida; não dá para procurar atualização"))
	}
	v, tam, err := u.ultima(ctx)
	if err != nil {
		return nil, err
	}
	if nova, _ := lerPublicada(v); nova.compara(atual) <= 0 {
		return nil, nil
	}
	up := &model.Update{Version: v, Page: u.origem.web + "/" + repo + "/releases/tag/v" + v}
	if f := u.detecta(); f != semPacote {
		up.Size = soPrograma.arquivo(f, v).tamanho(tam)
	}
	return up, nil
}

// arquivo é um dos publicados, a baixar.
type arquivo struct {
	nome string
	max  int64
}

// tamanho informado em tam; 0 se desconhecido.
func (a arquivo) tamanho(tam map[string]int64) int64 {
	if n := tam[a.nome]; n <= a.max {
		return n
	}
	return 0
}

// CanInstall implementa model.Updater.
func (u *Updater) CanInstall() bool { return u.podeInstalar() == nil }

func (u *Updater) podeInstalar() error {
	switch _, publicada := lerPublicada(u.versao); {
	case !publicada:
		return errors.New(i18n.T("esta é uma compilação de desenvolvimento; ela não se atualiza sozinha"))
	case len(u.origem.chaves) == 0:
		return errors.New(i18n.T("este programa foi compilado sem a chave que confere as atualizações"))
	case u.detecta() == semPacote:
		return errors.New(i18n.T("o programa não foi instalado por um pacote .deb ou .rpm que o app saiba atualizar"))
	case !u.root && !u.existe(cmdPkexec):
		return errors.New(i18n.T("falta o pkexec, que pede a senha de administrador"))
	}
	return nil
}

// Install implementa model.Updater. Instala sempre o pacote leve; o modelo de quem tem o completo é
// guardado pelo próprio pacote (packaging/preinst.sh).
func (u *Updater) Install(ctx context.Context, up *model.Update, progress func(done, total int64)) error {
	if err := u.podeInstalar(); err != nil {
		return err
	}
	if up == nil {
		return errors.New(i18n.T("nenhuma versão para instalar"))
	}
	nova, ok := lerPublicada(up.Version)
	if atual, _ := lerPublicada(u.versao); !ok || nova.compara(atual) <= 0 {
		return errors.New(i18n.T("a versão oferecida não é mais nova que a instalada"))
	}
	// atualizado por fora com o app aberto: o disco já tem esta versão ou outra mais nova
	if disco, ok := lerPublicada(u.versaoEmDisco(pacoteApp)); ok && disco.compara(nova) >= 0 {
		return nil
	}
	if err := u.baixaEInstala(ctx, up.Version, soPrograma, up.Size, progress); err != nil {
		return err
	}
	if v, ok := lerPublicada(u.versaoEmDisco(pacoteApp)); !ok || v != nova {
		return errors.New(i18n.T("o instalador terminou, mas a versão nova não foi instalada"))
	}
	return nil
}

// ModelInstalled implementa model.Updater: há um modelo no sistema, venha ele de um pacote ou de
// InstallModel.
func (u *Updater) ModelInstalled() bool {
	for _, p := range []string{u.pastaModelo, u.pastaEstado} {
		if m, _ := filepath.Glob(filepath.Join(p, "ggml-*.bin")); len(m) > 0 {
			return true
		}
	}
	return false
}

// InstallModel implementa model.Updater.
func (u *Updater) InstallModel(ctx context.Context, progress func(done, total int64)) error {
	if u.ModelInstalled() {
		return nil
	}
	if err := u.podeInstalar(); err != nil {
		return err
	}
	v, tam, err := u.ultima(ctx)
	if err != nil {
		return err
	}
	if err := u.baixaEInstala(ctx, v, soModelo, soModelo.arquivo(u.detecta(), v).tamanho(tam), progress); err != nil {
		return err
	}
	if !u.ModelInstalled() {
		return errors.New(i18n.T("o instalador terminou, mas o modelo de transcrição não foi instalado"))
	}
	return nil
}

// baixaEInstala baixa o arquivo do conjunto na versão v, confere e pede a instalação. O que foi
// baixado é apagado em qualquer desfecho.
func (u *Updater) baixaEInstala(ctx context.Context, v string, c conjunto, total int64, progress func(done, total int64)) error {
	defer u.cliente.CloseIdleConnections()
	// o auxiliar é o programa em disco: tem de ser o mesmo que está aberto
	if disco := u.versaoEmDisco(pacoteApp); disco == "" {
		return errors.New(i18n.T("não foi possível descobrir a versão instalada"))
	} else if disco != u.versao {
		return errors.New(i18n.T("o programa foi trocado com o app aberto; feche e abra o app e tente de novo"))
	}
	solta, err := preparaPasta(u.pasta)
	if err != nil {
		return err
	}
	defer solta()
	// o auxiliar não segue links; se a pasta pessoal passa por algum, ele recebe o caminho final
	pasta, err := filepath.EvalSymlinks(u.pasta)
	if err != nil {
		return traduzDisco(err)
	}

	sums, err := u.baixaPequeno(ctx, u.urlArquivo(v, SumsName), maxSums)
	if err != nil {
		return err
	}
	sig, err := u.baixaPequeno(ctx, u.urlArquivo(v, SigName), maxSig)
	if err != nil && !errors.Is(err, errAusente) {
		return err
	}
	if err != nil || !ConfereAssinatura(sums, sig, u.origem.chaves) {
		return errAssinatura()
	}
	a := c.arquivo(u.detecta(), v)
	esperada, err := somaDe(sums, a.nome)
	if err != nil {
		return err
	}
	for nome, b := range map[string][]byte{SumsName: sums, SigName: sig} {
		if err := os.WriteFile(filepath.Join(pasta, nome), b, 0o600); err != nil {
			return traduzDisco(err)
		}
	}
	p := &progresso{total: total, avisa: progress}
	err = gravaConferido(filepath.Join(pasta, a.nome), esperada, func(w io.Writer) error {
		return u.baixa(ctx, u.urlArquivo(v, a.nome), a.max, io.MultiWriter(w, p))
	})
	if err != nil {
		return err
	}
	p.fim()
	if err := ctx.Err(); err != nil {
		return traduz(ctx, err)
	}
	return u.pedeInstalacao(pasta, v, c)
}

// preparaPasta cria uma pasta só de quem roda (0700), trava contra outra instalação ao
// mesmo tempo e a esvazia. A função devolvida esvazia de novo e solta a trava.
func preparaPasta(pasta string) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(pasta), 0o700); err != nil {
		return nil, traduzDisco(err)
	}
	if err := os.Mkdir(pasta, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, traduzDisco(err)
	}
	// O_NOFOLLOW: um link no lugar da pasta é recusado
	d, err := os.OpenFile(pasta, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, traduzDisco(err)
	}
	if st, err := d.Stat(); err != nil || int(st.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() || d.Chmod(0o700) != nil {
		d.Close()
		return nil, errors.New(i18n.T("a pasta de download da atualização não é segura"))
	}
	if syscall.Flock(int(d.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		d.Close()
		return nil, errors.New(i18n.T("já há uma atualização em andamento"))
	}
	esvazia := func() {
		es, _ := os.ReadDir(pasta)
		for _, e := range es {
			_ = os.RemoveAll(filepath.Join(pasta, e.Name()))
		}
	}
	esvazia()
	return func() { esvazia(); d.Close() }, nil
}

func traduzDisco(err error) error {
	if errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT) {
		return traduz(context.Background(), err)
	}
	return &falha{fmt.Sprintf(i18n.T("não foi possível gravar o download: %v"), err), err}
}

// progresso conta os bytes baixados e avisa no máximo dez vezes por segundo.
type progresso struct {
	feito, total int64
	avisa        func(done, total int64)
	ultimo       time.Time
}

func (p *progresso) Write(b []byte) (int, error) {
	p.feito += int64(len(b))
	if p.feito > p.total {
		p.total = 0 // o tamanho informado estava errado
	}
	if p.avisa != nil && time.Since(p.ultimo) >= 100*time.Millisecond {
		p.ultimo = time.Now()
		p.avisa(p.feito, p.total)
	}
	return len(b), nil
}

func (p *progresso) fim() {
	if p.avisa != nil {
		p.avisa(p.feito, p.total)
	}
}
