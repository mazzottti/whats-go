package update

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

func TestMain(m *testing.M) {
	i18n.Set(i18n.PT) // os testes conferem os textos em português
	os.Exit(m.Run())
}

func TestVersoes(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{
		{"1.3.0", "1.2.9", 1}, {"1.10.0", "1.9.9", 1}, {"2.0.0", "1.99.99", 1}, {"1.3.0", "1.3.0", 0},
		{"1.2.10", "1.2.9", 1}, {"1.2.0", "1.3.0", -1}, {"1.3.0-dev", "1.3.0", -1}, {"1.3.0-dev", "1.2.9", 1},
		{"1.3.0", "1.3.0-dev", 1},
	} {
		a, ok1 := lerVersao(c.a)
		b, ok2 := lerVersao(c.b)
		if !ok1 || !ok2 || a.compara(b) != c.want {
			t.Errorf("%s ? %s = %d, esperado %d", c.a, c.b, a.compara(b), c.want)
		}
	}
	for _, s := range []string{"", "1", "1.2", "1.2.3.4", "v1.2.3", "1.2.x", "-1.2.3", "01.2.3", "1.2.3\n", " 1.2.3",
		"1.2.3/../x", "1.2.9999999999", "1.2.3-", "1..3", "１.2.3"} {
		if _, ok := lerVersao(s); ok {
			t.Errorf("aceitou %q", s)
		}
	}
	if _, ok := lerPublicada("1.3.0-dev"); ok {
		t.Error("versão com sufixo aceita como publicada")
	}
}

func TestOrigemDeProducao(t *testing.T) {
	o := origemPadrao()
	if o.api != "https://api.github.com" || o.web != "https://github.com" {
		t.Errorf("origem: %+v", o)
	}
	for _, p := range o.permitidas {
		if !strings.HasPrefix(p, "https://") {
			t.Errorf("origem sem HTTPS: %s", p)
		}
	}
	for _, s := range []string{"http://github.com/x", "https://github.com.mau.com/x", "https://mau.com/github.com",
		"https://a@github.com/x", "https://github.com:8443/x", "file:///etc/passwd"} {
		r, _ := http.NewRequest("GET", s, nil)
		if o.aceita(r.URL) {
			t.Errorf("aceitou %s", s)
		}
	}
	if n := len(ChavesPublicas()); chavePublica == "CHAVE-DE-DESENVOLVIMENTO" && n != 0 {
		t.Errorf("a chave de desenvolvimento valeu como chave (%d)", n)
	} else if chavePublica != "CHAVE-DE-DESENVOLVIMENTO" && n != 1+len(chavesExtras) {
		t.Errorf("chave malformada em chave.go: %d válidas", n)
	}
}

// ---- cenário: GitHub falso (TLS) e sistema falso ----

type cenario struct {
	t        *testing.T
	u        *Updater
	arquivos map[string][]byte // nome → conteúdo servido
	tag      string
	antes    func(w http.ResponseWriter, r *http.Request) bool // true: já respondeu
	pedidos  []string

	pacotes   map[string]string // instalados: nome → versão
	donos     map[string]string // caminho → pacote
	programas map[string]bool   // caminhos que existem
	comando   []string          // último comando do instalador
	vezes     int
	pedido    []string           // último comando do pkexec
	senha     int                // código do pkexec: 0 = senha aceita
	naSenha   func(pasta string) // o que outro programa faz com a janela de senha aberta
	naInstala func()             // e com o instalador rodando
	cod       int
	log       string
}

func novo(t *testing.T, f formato) *cenario {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	c := &cenario{t: t, tag: "v1.4.0", arquivos: map[string][]byte{}}
	for _, n := range NomesPublicados("1.4.0") {
		c.arquivos[n] = []byte(strings.Repeat("conteúdo de "+n, 1000))
	}
	c.assina(priv)
	srv := httptest.NewTLSServer(http.HandlerFunc(c.serve))
	t.Cleanup(srv.Close)

	c.pacotes = map[string]string{pacoteApp: "1.3.0"}
	c.donos = map[string]string{"/usr/bin/whats-go": pacoteApp}
	c.programas = map[string]bool{cmdPkexec: true}
	if f == deb {
		c.programas[cmdDpkg], c.programas[cmdApt] = true, true
	} else {
		c.programas[cmdRpm], c.programas[cmdDnf] = true, true
	}
	c.u = &Updater{
		versao: "1.3.0", exe: "/usr/bin/whats-go", pasta: filepath.Join(t.TempDir(), "cache", "atualizacao"),
		pastaRoot:   filepath.Join(t.TempDir(), "root", "instalacao"),
		pastaModelo: t.TempDir(), pastaEstado: filepath.Join(t.TempDir(), "whats-go", "models"), arquitetura: "amd64", parado: 5 * time.Second,
		origem:   origem{api: srv.URL, web: srv.URL, permitidas: []string{srv.URL}, chaves: []ed25519.PublicKey{pub}},
		existe:   func(p string) bool { return c.programas[p] },
		consulta: c.consulta, executa: c.executa,
	}
	c.u.cliente = novoCliente(c.u.origem)
	c.u.cliente.Transport = srv.Client().Transport
	return c
}

func (c *cenario) assina(k ed25519.PrivateKey) {
	var b strings.Builder
	for n, d := range c.arquivos {
		if !strings.HasPrefix(n, SumsName) {
			fmt.Fprintf(&b, "%x  %s\n", sha256.Sum256(d), n)
		}
	}
	c.arquivos[SumsName] = []byte(b.String())
	c.arquivos[SigName] = []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(k, []byte(b.String()))) + "\n")
}

func (c *cenario) serve(w http.ResponseWriter, r *http.Request) {
	c.pedidos = append(c.pedidos, r.URL.Path)
	if ua := r.Header.Get("User-Agent"); ua != "whats-go/"+c.u.versao && ua != "whats-go/dev" {
		c.t.Errorf("User-Agent: %q", ua)
	}
	if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
		c.t.Error("pedido com credencial")
	}
	if c.antes != nil && c.antes(w, r) {
		return
	}
	if r.URL.Path == "/repos/"+repo+"/releases/latest" {
		if r.Header.Get("Accept") != "application/vnd.github+json" {
			c.t.Errorf("Accept: %q", r.Header.Get("Accept"))
		}
		type asset struct {
			Name string `json:"name"`
			Size int    `json:"size"`
			URL  string `json:"browser_download_url"`
		}
		as := []asset{}
		for n, d := range c.arquivos {
			as = append(as, asset{n, len(d), "https://mau.example/" + n}) // o app não usa este campo
		}
		json.NewEncoder(w).Encode(map[string]any{"tag_name": c.tag, "html_url": "https://mau.example", "assets": as})
		return
	}
	nome, ok := strings.CutPrefix(r.URL.Path, "/"+repo+"/releases/download/"+c.tag+"/")
	d, existe := c.arquivos[nome]
	if !ok || !existe {
		http.NotFound(w, r)
		return
	}
	w.Write(d)
}

func (c *cenario) consulta(nome string, args ...string) (string, error) {
	alvo := args[len(args)-1]
	nao := errors.New("código 1")
	switch args[0] {
	case "-S":
		if p := c.donos[alvo]; p != "" {
			return "outro, " + p + ":amd64: " + alvo + "\n", nil
		}
	case "-qf":
		if p := c.donos[alvo]; p != "" {
			return p + "\n", nil
		}
	case "-W":
		if v := c.pacotes[alvo]; v != "" {
			return "installed " + v, nil
		}
	case "-q":
		if v := c.pacotes[alvo]; v != "" {
			return v + "\n", nil
		}
	default:
		c.t.Errorf("consulta inesperada: %s %v", nome, args)
	}
	return "", nao
}

// auxiliar é o programa instalado rodando como administrador, com a pasta de root de mentira.
func (c *cenario) auxiliar() *Updater {
	return &Updater{
		versao: c.u.versao, exe: c.u.exe, pasta: "/nao/usada", pastaRoot: c.u.pastaRoot, pastaModelo: c.u.pastaModelo, pastaEstado: c.u.pastaEstado,
		arquitetura: c.u.arquitetura, root: true, parado: c.u.parado, origem: c.u.origem,
		existe: c.u.existe, consulta: c.u.consulta, executa: c.executa,
	}
}

// executa faz o papel do pkexec e do instalador: confere os arquivos e "instala".
func (c *cenario) executa(cmd []string, log *os.File) (int, error) {
	if cmd[0] == cmdPkexec {
		c.pedido = cmd
		if len(cmd) != 6 || cmd[1] != "/usr/bin/whats-go" || cmd[2] != ArgAuxiliar {
			c.t.Fatalf("comando do pkexec: %v", cmd)
		}
		if c.senha != 0 {
			log.WriteString(c.log)
			return c.senha, nil
		}
		if c.naSenha != nil {
			c.naSenha(cmd[4])
		}
		if err := c.auxiliar().auxilia(cmd[3:]); err != nil {
			fmt.Fprintln(log, "algum aviso do sistema\n"+err.Error())
			return 1, nil
		}
		return 0, nil
	}
	c.comando, c.vezes = cmd, c.vezes+1
	if c.naInstala != nil {
		c.naInstala()
	}
	log.WriteString(c.log)
	if c.cod != 0 {
		return c.cod, nil
	}
	n := 0
	for _, a := range cmd {
		if !strings.HasSuffix(a, ".deb") && !strings.HasSuffix(a, ".rpm") {
			continue
		}
		n++
		if !strings.HasPrefix(a, c.u.pastaRoot+"/pacotes-") {
			c.t.Errorf("instalador recebeu arquivo que o usuário altera: %s", a)
		}
		if st, err := os.Stat(filepath.Dir(a)); err != nil || st.Mode().Perm() != 0o700 {
			c.t.Errorf("pasta da cópia: %v %v", st, err)
		}
		b, err := os.ReadFile(a)
		if err != nil || string(b) != string(c.arquivos[filepath.Base(a)]) {
			c.t.Errorf("instalador recebeu %s errado: %v", a, err)
		}
		c.pacotes[pacoteApp] = strings.TrimPrefix(c.tag, "v")
	}
	if n == 0 {
		c.t.Errorf("instalador sem arquivo: %v", cmd)
	}
	return 0, nil
}

func (c *cenario) instala() error {
	return c.u.Install(context.Background(), &model.Update{Version: "1.4.0"}, nil)
}

// recusa confere que a instalação falha com o texto, sem chamar o instalador nem deixar arquivos.
func (c *cenario) recusa(texto string) {
	c.t.Helper()
	err := c.instala()
	if err == nil || !strings.Contains(err.Error(), texto) {
		c.t.Errorf("erro %v, esperado %q", err, texto)
	}
	if c.vezes != 0 {
		c.t.Errorf("chamou o instalador: %v", c.comando)
	}
	c.limpo()
}

func (c *cenario) limpo() {
	c.t.Helper()
	for _, p := range []string{c.u.pasta, c.u.pastaRoot} {
		if es, _ := os.ReadDir(p); len(es) != 0 {
			c.t.Errorf("sobraram arquivos em %s: %v", p, es)
		}
	}
}

// completo: o modelo veio dentro do pacote do programa.
func (c *cenario) completo() {
	m := filepath.Join(c.u.pastaModelo, nomeModelo)
	os.WriteFile(m, nil, 0o644)
	c.donos[m] = pacoteApp
}

// modeloGravado confere o que há em pastaEstado: nada, ou só o modelo publicado, legível por todos.
func (c *cenario) modeloGravado(quer bool) {
	c.t.Helper()
	es, _ := os.ReadDir(c.u.pastaEstado)
	if !quer {
		if len(es) != 0 || c.u.ModelInstalled() {
			c.t.Errorf("sobrou em %s: %v", c.u.pastaEstado, es)
		}
		return
	}
	m := filepath.Join(c.u.pastaEstado, nomeModelo)
	b, err := os.ReadFile(m)
	if err != nil || len(es) != 1 || string(b) != string(c.arquivos[ArquivoModelo]) {
		c.t.Errorf("modelo gravado errado: %v %v", es, err)
	}
	for p, modo := range map[string]os.FileMode{m: 0o644, c.u.pastaEstado: 0o755, filepath.Dir(c.u.pastaEstado): 0o755} {
		if st, err := os.Stat(p); err != nil || st.Mode().Perm() != modo {
			c.t.Errorf("%s: %v %v", p, st, err)
		}
	}
}

// ---- Check ----

func TestCheck(t *testing.T) {
	c := novo(t, deb)
	up, err := c.u.Check(context.Background())
	if err != nil || up == nil {
		t.Fatal(up, err)
	}
	if want := int64(len(c.arquivos[deb.arquivoApp("1.4.0")])); up.Version != "1.4.0" || up.Size != want ||
		up.Page != c.u.origem.web+"/mazzottti/whats-go/releases/tag/v1.4.0" {
		t.Errorf("%+v (tamanho esperado %d)", up, want)
	}
	c.completo()
	if up2, _ := c.u.Check(context.Background()); up2.Size != up.Size {
		t.Errorf("tamanho para quem tem o completo: %d, esperado %d", up2.Size, up.Size)
	}
	delete(c.arquivos, deb.arquivoApp("1.4.0"))
	if up3, _ := c.u.Check(context.Background()); up3.Size != 0 {
		t.Errorf("tamanho com arquivo faltando: %d", up3.Size)
	}
	for v, avisa := range map[string]bool{"1.4.0": false, "1.10.0": false, "1.4.1-dev": false, "1.4.0-dev": true, "1.3.9": true} {
		c.u.versao = v
		if up, err := c.u.Check(context.Background()); err != nil || (up != nil) != avisa {
			t.Errorf("instalada %s: %v %v", v, up, err)
		}
	}
	n := len(c.pedidos)
	for _, v := range []string{"", "qualquer", "1.2"} {
		c.u.versao = v
		if up, err := c.u.Check(context.Background()); err == nil || up != nil {
			t.Errorf("versão %q: %v %v", v, up, err)
		}
	}
	if len(c.pedidos) != n {
		t.Error("consultou a rede sem saber a própria versão")
	}
}

func TestTamanhoAbsurdo(t *testing.T) {
	c := novo(t, deb)
	for _, n := range []int64{maxApp + 1, 1<<63 - 1, -5} {
		c.antes = func(w http.ResponseWriter, _ *http.Request) bool {
			fmt.Fprintf(w, `{"tag_name":"v1.4.0","assets":[{"name":%q,"size":%d}]}`, deb.arquivoApp("1.4.0"), n)
			return true
		}
		if up, err := c.u.Check(context.Background()); err != nil || up.Size != 0 {
			t.Errorf("%d: %+v %v", n, up, err)
		}
	}
}

func TestCheckErros(t *testing.T) {
	status := func(cod int) func(http.ResponseWriter, *http.Request) bool {
		return func(w http.ResponseWriter, _ *http.Request) bool { w.WriteHeader(cod); return true }
	}
	corpo := func(s string) func(http.ResponseWriter, *http.Request) bool {
		return func(w http.ResponseWriter, _ *http.Request) bool { w.Write([]byte(s)); return true }
	}
	for nome, k := range map[string]struct {
		antes func(http.ResponseWriter, *http.Request) bool
		texto string
	}{
		"403":            {status(403), "limitou as consultas"},
		"429":            {status(429), "limitou as consultas"},
		"404":            {status(404), "nenhuma versão publicada"},
		"500":            {status(500), "erro (500)"},
		"lixo":           {corpo("<html>"), "não entendeu"},
		"vazio":          {corpo("{}"), "não entendeu"},
		"tag maliciosa":  {corpo(`{"tag_name":"v9.9.9/../../x"}`), "não entendeu"},
		"tag sem v":      {corpo(`{"tag_name":"9.9.9"}`), "não entendeu"},
		"tag com sufixo": {corpo(`{"tag_name":"v9.9.9-rc1"}`), "não entendeu"},
		"gigante":        {corpo(strings.Repeat(" ", maxJSON+1)), "maior que o esperado"},
		"gigante sem tamanho": {func(w http.ResponseWriter, _ *http.Request) bool {
			for range maxJSON>>20 + 1 {
				w.Write(make([]byte, 1<<20))
				w.(http.Flusher).Flush()
			}
			return true
		}, "maior que o esperado"},
		"conta-gotas": {func(w http.ResponseWriter, r *http.Request) bool {
			for r.Context().Err() == nil {
				w.Write([]byte(" "))
				w.(http.Flusher).Flush()
				time.Sleep(20 * time.Millisecond)
			}
			return true
		}, "não respondeu a tempo"},
		"parado": {func(w http.ResponseWriter, r *http.Request) bool {
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			return true
		}, "não respondeu a tempo"},
	} {
		t.Run(nome, func(t *testing.T) {
			c := novo(t, deb)
			c.antes = k.antes
			c.u.parado = 300 * time.Millisecond
			if up, err := c.u.Check(context.Background()); up != nil || err == nil || !strings.Contains(err.Error(), k.texto) {
				t.Errorf("%v %v, esperado %q", up, err, k.texto)
			}
		})
	}
	c := novo(t, deb)
	fechado := httptest.NewTLSServer(nil)
	c.u.origem.api, c.u.origem.permitidas = fechado.URL, []string{fechado.URL}
	fechado.Close()
	if _, err := c.u.Check(context.Background()); err == nil || !strings.Contains(err.Error(), "sem contato") {
		t.Errorf("sem rede: %v", err)
	}
	ctx, cancela := context.WithCancel(context.Background())
	cancela()
	if _, err := novo(t, deb).u.Check(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelado: %v", err)
	}
	c = novo(t, deb)
	c.u.cliente.Transport = &http.Transport{} // não conhece o certificado do servidor
	if _, err := c.u.Check(context.Background()); err == nil || !strings.Contains(err.Error(), "certificado") {
		t.Errorf("certificado: %v", err)
	}
}

func TestRedirecionamento(t *testing.T) {
	for _, tls := range []bool{true, false} {
		tocado := false
		h := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { tocado = true })
		fora := httptest.NewUnstartedServer(h)
		if tls {
			fora.StartTLS()
		} else {
			fora.Start()
		}
		c := novo(t, deb)
		c.antes = func(w http.ResponseWriter, r *http.Request) bool {
			if !strings.HasSuffix(r.URL.Path, ".deb") {
				return false
			}
			http.Redirect(w, r, fora.URL+"/x.deb", http.StatusFound)
			return true
		}
		c.recusa("endereço de download desconhecido")
		if tocado {
			t.Error("chegou a pedir ao servidor de fora")
		}
		fora.Close()
	}
	// dentro da lista, segue
	c := novo(t, deb)
	c.antes = func(w http.ResponseWriter, r *http.Request) bool {
		if strings.HasSuffix(r.URL.Path, ".deb") {
			w.Write(c.arquivos[filepath.Base(r.URL.Path)])
			return true
		}
		return false
	}
	if err := c.instala(); err != nil {
		t.Error(err)
	}
}

// ---- escolha do pacote ----

func TestCanInstall(t *testing.T) {
	for nome, k := range map[string]struct {
		muda func(*cenario)
		want formato
		pode bool
	}{
		"deb":               {func(*cenario) {}, deb, true},
		"desenvolvimento":   {func(c *cenario) { c.u.versao = "1.3.0-dev" }, deb, false},
		"versão vazia":      {func(c *cenario) { c.u.versao = "" }, deb, false},
		"sem pkexec":        {func(c *cenario) { delete(c.programas, cmdPkexec) }, deb, false},
		"root sem pkexec":   {func(c *cenario) { delete(c.programas, cmdPkexec); c.u.root = true }, deb, true},
		"sem apt":           {func(c *cenario) { delete(c.programas, cmdApt) }, semPacote, false},
		"cópia do programa": {func(c *cenario) { c.u.exe = "/opt/whats-go"; c.donos["/opt/whats-go"] = pacoteApp }, semPacote, false},
		"sem dono":          {func(c *cenario) { c.u.exe = "/home/eu/whats-go" }, semPacote, false},
		"dono é outro":      {func(c *cenario) { c.donos[c.u.exe] = "whats-go-npu" }, semPacote, false},
		"outra arquitetura": {func(c *cenario) { c.u.arquitetura = "arm64" }, semPacote, false},
		"ostree":            {func(c *cenario) { c.programas["/run/ostree-booted"] = true }, semPacote, false},
		"sem chave":         {func(c *cenario) { c.u.origem.chaves = nil }, deb, false},
		"dois donos": {func(c *cenario) {
			c.programas[cmdRpm], c.programas[cmdDnf] = true, true
		}, semPacote, false},
		"rpm instalado, dono é o dpkg": {func(c *cenario) {
			c.programas[cmdRpm], c.programas[cmdDnf] = true, true
			antes := c.u.consulta
			c.u.consulta = func(n string, a ...string) (string, error) {
				if n == cmdRpm {
					return "", errors.New("código 1")
				}
				return antes(n, a...)
			}
		}, deb, true},
	} {
		t.Run(nome, func(t *testing.T) {
			c := novo(t, deb)
			k.muda(c)
			if f, p := c.u.detecta(), c.u.CanInstall(); f != k.want || p != k.pode {
				t.Errorf("formato %d, pode %v; esperado %d, %v", f, p, k.want, k.pode)
			}
			if !k.pode {
				c.u.Install(context.Background(), &model.Update{Version: "1.4.0"}, nil)
				c.u.InstallModel(context.Background(), nil)
				if len(c.pedidos) != 0 || c.vezes != 0 {
					t.Errorf("Install agiu mesmo assim: %v %v", c.pedidos, c.comando)
				}
			}
		})
	}
	if c := novo(t, rpm); c.u.detecta() != rpm || !c.u.CanInstall() {
		t.Error("rpm não detectado")
	}
}

// ---- Install ----

func TestInstall(t *testing.T) {
	for _, f := range []formato{deb, rpm} {
		for _, completo := range []bool{false, true} { // o pacote é sempre o leve
			c := novo(t, f)
			if completo {
				c.completo()
			}
			up, err := c.u.Check(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			var feito, total int64
			if err := c.u.Install(context.Background(), up, func(d, tt int64) {
				if d < feito {
					t.Error("progresso andou para trás")
				}
				feito, total = d, tt
			}); err != nil {
				t.Fatal(err)
			}
			if feito != up.Size || total != up.Size {
				t.Errorf("progresso final %d/%d, esperado %d", feito, total, up.Size)
			}
			copia := filepath.Dir(c.comando[len(c.comando)-1])
			if want := f.instalador(filepath.Join(copia, f.arquivoApp("1.4.0"))); c.vezes != 1 || !slices.Equal(c.comando, want) {
				t.Errorf("comando %v (%d vezes), esperado %v", c.comando, c.vezes, want)
			}
			if want := []string{cmdPkexec, "/usr/bin/whats-go", ArgAuxiliar, "1.4.0", c.u.pasta, "programa"}; !slices.Equal(c.pedido, want) {
				t.Errorf("pedido %v, esperado %v", c.pedido, want)
			}
			if st, _ := os.Stat(c.u.pasta); st.Mode().Perm() != 0o700 {
				t.Errorf("pasta: %v", st.Mode())
			}
			c.limpo()
		}
	}
}

func TestInstallRoot(t *testing.T) {
	c := novo(t, deb)
	c.u.root = true
	if err := c.instala(); err != nil || c.comando[0] != cmdApt || c.pedido != nil {
		t.Errorf("%v %v", err, c.comando)
	}
	c.limpo()
}

func TestRetrocesso(t *testing.T) {
	for _, v := range []string{"1.3.0", "1.2.9", "0.9.0", "", "9.9.9/../x", "v1.4.0", "1.4.0-rc1"} {
		c := novo(t, deb)
		if err := c.u.Install(context.Background(), &model.Update{Version: v}, nil); err == nil {
			t.Errorf("aceitou %q", v)
		}
		if len(c.pedidos)+c.vezes != 0 {
			t.Errorf("%q: agiu", v)
		}
	}
	if err := novo(t, deb).u.Install(context.Background(), nil, nil); err == nil {
		t.Error("aceitou nil")
	}
	// o disco já está adiante do programa aberto: nada a fazer, basta reiniciar
	for _, v := range []string{"1.4.0", "1.5.0"} {
		c := novo(t, deb)
		c.pacotes[pacoteApp] = v
		if err := c.instala(); err != nil || len(c.pedidos)+c.vezes != 0 {
			t.Errorf("disco em %s: %v %v", v, err, c.pedidos)
		}
	}
	c := novo(t, deb)
	c.pacotes[pacoteApp] = ""
	c.recusa("versão instalada")
	// trocado por fora por outra versão, ainda anterior: o auxiliar em disco não é este programa
	c = novo(t, deb)
	c.pacotes[pacoteApp] = "1.3.5"
	c.recusa("trocado com o app aberto")
	// tag nova com arquivos assinados de uma versão antiga
	c = novo(t, deb)
	c.tag = "v9.9.9"
	c.arquivos[deb.arquivoApp("9.9.9")] = c.arquivos[deb.arquivoApp("1.4.0")]
	err := c.u.Install(context.Background(), &model.Update{Version: "9.9.9"}, nil)
	if err == nil || !strings.Contains(err.Error(), "não traz o arquivo") || c.vezes != 0 {
		t.Errorf("reaproveitou assinatura antiga: %v", err)
	}
}

func TestConferencia(t *testing.T) {
	app := deb.arquivoApp("1.4.0")
	_, outra, _ := ed25519.GenerateKey(rand.Reader)
	for nome, k := range map[string]struct {
		muda  func(*cenario)
		texto string
	}{
		"sem assinatura":     {func(c *cenario) { delete(c.arquivos, SigName) }, "assinatura"},
		"sem lista":          {func(c *cenario) { delete(c.arquivos, SumsName) }, "arquivos esperados"},
		"assinatura vazia":   {func(c *cenario) { c.arquivos[SigName] = nil }, "assinatura"},
		"assinatura é lixo":  {func(c *cenario) { c.arquivos[SigName] = []byte("lixo!") }, "assinatura"},
		"outra chave":        {func(c *cenario) { c.assina(outra) }, "assinatura"},
		"lista trocada":      {func(c *cenario) { c.arquivos[SumsName] = append(c.arquivos[SumsName], '\n') }, "assinatura"},
		"pacote trocado":     {func(c *cenario) { c.arquivos[app] = []byte("malicioso") }, "não confere com a versão"},
		"pacote ausente":     {func(c *cenario) { delete(c.arquivos, app) }, "arquivos esperados"},
		"assinatura gigante": {func(c *cenario) { c.arquivos[SigName] = make([]byte, maxSig+1) }, "maior que o esperado"},
		"lista gigante":      {func(c *cenario) { c.arquivos[SumsName] = make([]byte, maxSums+1) }, "maior que o esperado"},
		"pacote se diz gigante": {func(c *cenario) {
			c.antes = func(w http.ResponseWriter, r *http.Request) bool {
				if strings.HasSuffix(r.URL.Path, ".deb") {
					w.Header().Set("Content-Length", fmt.Sprint(maxApp+1))
					w.WriteHeader(200)
					return true
				}
				return false
			}
		}, "maior que o esperado"},
		"interrompido": {func(c *cenario) {
			c.antes = func(w http.ResponseWriter, r *http.Request) bool {
				if strings.HasSuffix(r.URL.Path, ".deb") {
					w.Header().Set("Content-Length", "5000")
					w.Write(make([]byte, 1000))
					return true
				}
				return false
			}
		}, "interrompido"},
	} {
		t.Run(nome, func(t *testing.T) {
			c := novo(t, deb)
			k.muda(c)
			c.recusa(k.texto)
		})
	}
	// nome inesperado: só o pacote de outra versão na lista assinada
	c := novo(t, deb)
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	c.u.origem.chaves = []ed25519.PublicKey{pub}
	c.arquivos["../"+app] = c.arquivos[app]
	delete(c.arquivos, app)
	c.assina(priv)
	c.recusa("não traz o arquivo")
	// rotação: segunda chave da lista
	c = novo(t, deb)
	c.assina(priv)
	c.u.origem.chaves = append(c.u.origem.chaves, pub)
	if err := c.instala(); err != nil {
		t.Errorf("segunda chave: %v", err)
	}
}

func TestSomaDe(t *testing.T) {
	h := strings.Repeat("ab", 32)
	for s, ok := range map[string]bool{
		h + "  a.deb\n":                   true,
		h + " *a.deb":                     true,
		h + "  b\n" + h + "  a.deb\n":     true,
		"":                                false,
		h + " a.deb":                      false,
		h + "  xa.deb":                    false,
		h + "  a.deb ":                    false,
		h + "  ./a.deb":                   false,
		h[2:] + "  a.deb":                 false,
		"zz" + h[2:] + "  a.deb":          false,
		h + "  a.deb\n" + h + "  a.deb\n": false,
	} {
		if _, err := somaDe([]byte(s), "a.deb"); (err == nil) != ok {
			t.Errorf("%q: %v", s, err)
		}
	}
}

func TestCancelarDownload(t *testing.T) {
	c := novo(t, deb)
	ctx, cancela := context.WithCancel(context.Background())
	defer cancela()
	c.antes = func(w http.ResponseWriter, r *http.Request) bool {
		if !strings.HasSuffix(r.URL.Path, ".deb") {
			return false
		}
		w.Write(make([]byte, 1000))
		w.(http.Flusher).Flush()
		cancela()
		<-r.Context().Done()
		return true
	}
	err := c.u.Install(ctx, &model.Update{Version: "1.4.0"}, nil)
	if !errors.Is(err, context.Canceled) || errors.Is(err, model.ErrUpdateCanceled) || c.vezes != 0 {
		t.Errorf("%v", err)
	}
	c.limpo()
}

func TestInstaladorFalha(t *testing.T) {
	for _, k := range []struct {
		cod       int
		log       string
		root      bool
		cancelado bool
		texto     string
	}{
		{cod: 126, cancelado: true},
		{cod: 127, log: "Error executing command as another user: Not authorized\n", cancelado: true},
		{cod: 127, log: "Error executing command as another user: No authentication agent found.\n", texto: "mostrar o pedido de senha"},
		{cod: 127, log: "Error creating textual authentication agent: Error opening current controlling terminal for the process (`/dev/tty'): No such device or address\n", texto: "mostrar o pedido de senha"},
		{cod: 100, log: "Lendo...\nE: dependências quebradas\n", texto: "(código 100): E: dependências quebradas"},
		{cod: 127, root: true, log: "x", texto: "(código 127)"},
		{cod: 100, log: "E: disco\n", root: true, texto: "(código 100): E: disco"},
		{cod: 100, log: "E: Unable to acquire the dpkg frontend lock (/var/lib/dpkg/lock-frontend), is another process using it?\n", root: true, texto: "outro programa está instalando"},
		{cod: 1, log: "Transaction failed: Rpm transaction failed.\nWarning: skipped OpenPGP checks for 1 package from repository: @commandline\n", root: true, texto: "(código 1): Transaction failed"},
		{cod: 1, log: "Warning: só avisos\n", root: true, texto: "(código 1): Warning: só avisos"},
	} {
		c := novo(t, deb)
		c.cod, c.log, c.u.root = k.cod, k.log, k.root
		if k.cod >= 126 {
			c.senha = k.cod
		}
		err := c.instala()
		if err == nil || errors.Is(err, model.ErrUpdateCanceled) != k.cancelado || !strings.Contains(err.Error(), k.texto) {
			t.Errorf("%+v: %v", k, err)
		}
		c.limpo()
	}
	// diz que deu certo sem instalar
	c := novo(t, deb)
	c.u.executa = func([]string, *os.File) (int, error) { return 0, nil }
	if err := c.instala(); err == nil || !strings.Contains(err.Error(), "não foi instalada") {
		t.Errorf("%v", err)
	}
	c.u.executa = func([]string, *os.File) (int, error) { return 0, errors.New("x") }
	if err := c.instala(); err == nil || !strings.Contains(err.Error(), "abrir o instalador") {
		t.Errorf("%v", err)
	}
	c.limpo()
}

func TestPasta(t *testing.T) {
	c := novo(t, deb)
	os.MkdirAll(c.u.pasta, 0o755)
	os.Chmod(c.u.pasta, 0o755)
	resto := filepath.Join(c.u.pasta, deb.arquivoApp("1.4.0"))
	fora := filepath.Join(t.TempDir(), "intocado")
	os.WriteFile(fora, []byte("x"), 0o644)
	os.Symlink(fora, resto) // sobra de antes, como link: não pode ser seguida
	if err := c.instala(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(fora); string(b) != "x" {
		t.Error("escreveu pelo link")
	}
	if st, _ := os.Stat(c.u.pasta); st.Mode().Perm() != 0o700 {
		t.Errorf("pasta: %v", st.Mode())
	}

	c = novo(t, deb)
	os.MkdirAll(filepath.Dir(c.u.pasta), 0o700)
	os.Symlink(t.TempDir(), c.u.pasta)
	c.recusa("não foi possível gravar")

	// a pasta pessoal pode passar por um link (ex.: /home → /var/home): o auxiliar recebe o real
	c = novo(t, deb)
	real := t.TempDir()
	atalho := filepath.Join(t.TempDir(), "atalho")
	os.Symlink(real, atalho)
	c.u.pasta = filepath.Join(atalho, "atualizacao")
	if err := c.instala(); err != nil || c.pedido[4] != filepath.Join(real, "atualizacao") {
		t.Errorf("%v %v", err, c.pedido)
	}

	// o auxiliar de outra janela ainda instala: a segunda não mexe na cópia dele
	c = novo(t, deb)
	soltaRoot, err := preparaPasta(c.u.pastaRoot)
	if err != nil {
		t.Fatal(err)
	}
	emUso := filepath.Join(c.u.pastaRoot, "pacotes-1")
	os.WriteFile(emUso, nil, 0o600)
	if err := c.instala(); err == nil || !strings.Contains(err.Error(), "em andamento") || c.vezes != 0 {
		t.Errorf("%v", err)
	}
	if _, err := os.Stat(emUso); err != nil {
		t.Error("apagou a cópia da outra instalação")
	}
	soltaRoot()

	c = novo(t, deb)
	solta, err := preparaPasta(c.u.pasta)
	if err != nil {
		t.Fatal(err)
	}
	c.recusa("em andamento")
	solta()
	if err := c.instala(); err != nil {
		t.Errorf("trava não foi solta: %v", err)
	}
}

func TestInstallModel(t *testing.T) {
	antes := syscall.Umask(0o077) // as permissões não podem depender de quem chamou
	defer syscall.Umask(antes)
	for _, f := range []formato{deb, rpm} {
		c := novo(t, f)
		c.tag = "v1.3.0" // a última publicada pode ser a própria instalada
		if c.u.ModelInstalled() {
			t.Fatal("modelo antes da hora")
		}
		var total int64
		if err := c.u.InstallModel(context.Background(), func(_, tt int64) { total = tt }); err != nil {
			t.Fatal(err)
		}
		if want := []string{cmdPkexec, "/usr/bin/whats-go", ArgAuxiliar, "1.3.0", c.u.pasta, "modelo"}; !slices.Equal(c.pedido, want) || c.vezes != 0 {
			t.Errorf("pedido %v, esperado %v; instalador %v", c.pedido, want, c.comando)
		}
		if total != int64(len(c.arquivos[ArquivoModelo])) || !c.u.ModelInstalled() {
			t.Errorf("total %d, instalado %v", total, c.u.ModelInstalled())
		}
		c.modeloGravado(true)
		c.limpo()
		n := len(c.pedidos)
		if err := c.u.InstallModel(context.Background(), nil); err != nil || len(c.pedidos) != n {
			t.Errorf("de novo: %v, %v", err, c.pedidos[n:])
		}
	}
	// a sobra de uma queda no meio da cópia não conta como modelo nem atrapalha
	c := novo(t, deb)
	os.MkdirAll(c.u.pastaEstado, 0o755)
	os.Chmod(c.u.pastaEstado, 0o755)
	os.Chmod(filepath.Dir(c.u.pastaEstado), 0o755)
	os.WriteFile(filepath.Join(c.u.pastaEstado, ArquivoModelo), []byte("metade"), 0o600)
	if c.u.ModelInstalled() {
		t.Error("cópia pela metade conta como modelo")
	}
	if err := c.u.InstallModel(context.Background(), nil); err != nil {
		t.Error(err)
	}
	c.modeloGravado(true)

	for nome, k := range map[string]struct {
		muda  func(c *cenario)
		texto string
	}{
		"modelo trocado": {func(c *cenario) { c.arquivos[ArquivoModelo] = []byte("trocado") }, "não confere com a versão"},
		"modelo ausente": {func(c *cenario) { delete(c.arquivos, ArquivoModelo) }, "arquivos esperados"},
		"senha negada":   {func(c *cenario) { c.senha = 126 }, "cancelada"},
		"pasta é link": {func(c *cenario) {
			os.MkdirAll(filepath.Dir(c.u.pastaEstado), 0o755)
			os.Chmod(filepath.Dir(c.u.pastaEstado), 0o755)
			os.Symlink(c.t.TempDir(), c.u.pastaEstado)
		}, "não é segura"},
		"pasta de outros": {func(c *cenario) {
			os.MkdirAll(filepath.Dir(c.u.pastaEstado), 0o755)
			os.Chmod(filepath.Dir(c.u.pastaEstado), 0o777)
		}, "não é segura"},
	} {
		t.Run(nome, func(t *testing.T) {
			c := novo(t, deb)
			k.muda(c)
			if err := c.u.InstallModel(context.Background(), nil); err == nil || !strings.Contains(err.Error(), k.texto) || c.vezes != 0 {
				t.Errorf("%v, esperado %q", err, k.texto)
			}
			c.modeloGravado(false)
			c.limpo()
		})
	}
}

// TestExecutaReal usa programas inofensivos: código de saída e registro.
func TestExecutaReal(t *testing.T) {
	log, _ := os.Create(filepath.Join(t.TempDir(), "log"))
	defer log.Close()
	if cod, err := executaReal([]string{"/bin/sh", "-c", "echo saiu; exit 126"}, log); cod != 126 || err != nil || finalDoLog(log) != "saiu\n" {
		t.Errorf("%d %v %q", cod, err, finalDoLog(log))
	}
	if _, err := executaReal([]string{"/nao/existe"}, log); err == nil {
		t.Error("programa inexistente sem erro")
	}
	if out, err := consultaReal("/bin/echo", "a"); out != "a\n" || err != nil {
		t.Errorf("%q %v", out, err)
	}
}
