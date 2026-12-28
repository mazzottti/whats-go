package update

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"whats-go/internal/model"
)

// ataque escreve o pacote malicioso com o mesmo tamanho do original.
func ataque(c *cenario) []byte {
	return bytes.Repeat([]byte("M"), len(c.arquivos[deb.arquivoApp("1.4.0")]))
}

// TestTrocaDepoisDeConferir reproduz o ataque de um programa com o mesmo usuário: o app confere, a
// janela de senha abre e o arquivo é trocado antes de chegar ao instalador.
func TestTrocaDepoisDeConferir(t *testing.T) {
	app := deb.arquivoApp("1.4.0")
	renomeia := func(c *cenario, pasta string) {
		mau := filepath.Join(filepath.Dir(pasta), "mau")
		os.WriteFile(mau, ataque(c), 0o600)
		if err := os.Rename(mau, filepath.Join(pasta, app)); err != nil {
			c.t.Fatal(err)
		}
	}
	// instala abre um descritor de escrita durante o download, antes de qualquer conferência
	instala := func(c *cenario) (*os.File, error) {
		var fd *os.File
		err := c.u.Install(context.Background(), &model.Update{Version: "1.4.0"}, func(int64, int64) {
			if fd == nil {
				fd, _ = os.OpenFile(filepath.Join(c.u.pasta, app), os.O_WRONLY, 0)
			}
		})
		return fd, err
	}
	recusado := func(c *cenario, err error) {
		c.t.Helper()
		if err == nil || !strings.Contains(err.Error(), "não confere") || c.vezes != 0 || c.pedido == nil {
			c.t.Errorf("erro %v, instalador %v, pkexec %v", err, c.comando, c.pedido)
		}
		c.limpo()
	}

	t.Run("rename na janela de senha", func(t *testing.T) {
		c := novo(t, deb)
		c.naSenha = func(p string) { renomeia(c, p) }
		recusado(c, c.instala())
	})
	t.Run("descritor aberto, na janela de senha", func(t *testing.T) {
		c := novo(t, deb)
		var fd *os.File
		c.naSenha = func(p string) {
			if _, err := fd.WriteAt(ataque(c), 0); err != nil {
				t.Fatal(err)
			}
		}
		err := c.u.Install(context.Background(), &model.Update{Version: "1.4.0"}, func(int64, int64) {
			if fd == nil {
				fd, _ = os.OpenFile(filepath.Join(c.u.pasta, app), os.O_WRONLY, 0)
			}
		})
		fd.Close()
		recusado(c, err)
	})
	t.Run("lista e assinatura do atacante", func(t *testing.T) {
		c := novo(t, deb)
		c.naSenha = func(p string) {
			_, priv, _ := ed25519.GenerateKey(rand.Reader)
			mau := &cenario{arquivos: map[string][]byte{app: ataque(c)}}
			mau.assina(priv)
			for n, b := range mau.arquivos {
				os.WriteFile(filepath.Join(p, n), b, 0o600)
			}
		}
		recusado(c, c.instala())
	})
	// com o instalador já rodando: ele tem de ver o original (executa confere o conteúdo)
	t.Run("rename com o instalador rodando", func(t *testing.T) {
		c := novo(t, deb)
		c.naInstala = func() { renomeia(c, c.u.pasta) }
		if err := c.instala(); err != nil || c.vezes != 1 {
			t.Errorf("%v, %d vezes", err, c.vezes)
		}
		c.limpo()
	})
	t.Run("descritor com o instalador rodando", func(t *testing.T) {
		c := novo(t, deb)
		c.naInstala = func() {
			fd, err := os.OpenFile(filepath.Join(c.u.pasta, app), os.O_WRONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			fd.WriteAt(ataque(c), 0)
			fd.Close()
		}
		if fd, err := instala(c); err != nil || c.vezes != 1 {
			t.Errorf("%v, %d vezes", err, c.vezes)
		} else {
			fd.Close()
		}
	})

	// o modelo não passa pelo instalador: o que for gravado é lido depois pela transcrição
	t.Run("modelo, rename na janela de senha", func(t *testing.T) {
		c := novo(t, deb)
		c.naSenha = func(p string) {
			mau := filepath.Join(filepath.Dir(p), "mau")
			os.WriteFile(mau, bytes.Repeat([]byte("M"), len(c.arquivos[ArquivoModelo])), 0o600)
			if err := os.Rename(mau, filepath.Join(p, ArquivoModelo)); err != nil {
				t.Fatal(err)
			}
		}
		recusado(c, c.u.InstallModel(context.Background(), nil))
		c.modeloGravado(false)
	})
	t.Run("modelo, descritor aberto", func(t *testing.T) {
		for _, depois := range []bool{false, true} { // antes e depois de o auxiliar copiar
			c := novo(t, deb)
			var fd *os.File
			estraga := func() {
				if _, err := fd.WriteAt([]byte("MMMM"), 0); err != nil {
					t.Fatal(err)
				}
			}
			if !depois {
				c.naSenha = func(string) { estraga() }
			}
			err := c.u.InstallModel(context.Background(), func(int64, int64) {
				if fd == nil {
					fd, _ = os.OpenFile(filepath.Join(c.u.pasta, ArquivoModelo), os.O_WRONLY, 0)
				}
			})
			if depois {
				estraga()
				if err != nil {
					t.Error(err)
				}
			} else {
				recusado(c, err)
			}
			c.modeloGravado(depois)
			fd.Close()
		}
	})
}

// baixados monta a pasta como o app a deixa, e devolve o caminho dela.
func (c *cenario) baixados() string {
	p := c.t.TempDir()
	for n, b := range c.arquivos {
		os.WriteFile(filepath.Join(p, n), b, 0o600)
	}
	return p
}

// TestAuxiliarHostil: qualquer programa do usuário pode chamar o auxiliar com o que quiser.
func TestAuxiliarHostil(t *testing.T) {
	app := deb.arquivoApp("1.4.0")
	troca := func(p, nome string, faz func(alvo string) error) {
		alvo := filepath.Join(p, nome)
		os.Remove(alvo)
		if err := faz(alvo); err != nil {
			t.Fatal(err)
		}
	}
	for nome, k := range map[string]struct {
		args  func(c *cenario, p string) []string
		texto string
	}{
		"sem argumentos":     {func(*cenario, string) []string { return nil }, "inválido"},
		"argumento a mais":   {func(_ *cenario, p string) []string { return []string{"1.4.0", p, "programa", "x"} }, "inválido"},
		"versão malformada":  {func(_ *cenario, p string) []string { return []string{"1.4", p, "programa"} }, "inválido"},
		"versão com caminho": {func(_ *cenario, p string) []string { return []string{"1.4.0/../../x", p, "programa"} }, "inválido"},
		"versão com sufixo":  {func(_ *cenario, p string) []string { return []string{"1.4.0-rc1", p, "programa"} }, "inválido"},
		"versão é opção":     {func(_ *cenario, p string) []string { return []string{"-oAPT::x=y", p, "programa"} }, "inválido"},
		"pasta relativa":     {func(*cenario, string) []string { return []string{"1.4.0", "x", "programa"} }, "inválido"},
		"pasta com ..": {func(_ *cenario, p string) []string {
			return []string{"1.4.0", p + "/../" + filepath.Base(p), "programa"}
		}, "inválido"},
		"pasta vazia":       {func(*cenario, string) []string { return []string{"1.4.0", "", "programa"} }, "inválido"},
		"conjunto antigo":   {func(_ *cenario, p string) []string { return []string{"1.4.0", p, "programa+modelo"} }, "inválido"},
		"pasta inexistente": {func(_ *cenario, p string) []string { return []string{"1.4.0", p + "/nada", "programa"} }, "como o app os deixou"},
		"conjunto estranho": {func(_ *cenario, p string) []string { return []string{"1.4.0", p, "tudo"} }, "inválido"},
		"versão igual":      {func(_ *cenario, p string) []string { return []string{"1.3.0", p, "programa"} }, "não é mais nova"},
		"versão menor":      {func(_ *cenario, p string) []string { return []string{"1.2.9", p, "programa"} }, "não é mais nova"},
		"lista de outra versão": {func(_ *cenario, p string) []string { // 1.4.0 legítima apresentada como 9.9.9
			os.Rename(filepath.Join(p, app), filepath.Join(p, deb.arquivoApp("9.9.9")))
			return []string{"9.9.9", p, "programa"}
		}, "não traz o arquivo"},
		"modelo já instalado": {func(c *cenario, p string) []string {
			os.WriteFile(filepath.Join(c.u.pastaModelo, nomeModelo), []byte("bom"), 0o644)
			return []string{"1.4.0", p, "modelo"}
		}, "já está instalado"},
		"pasta é link": {func(_ *cenario, p string) []string {
			l := filepath.Join(t.TempDir(), "link")
			os.Symlink(p, l)
			return []string{"1.4.0", l, "programa"}
		}, "como o app os deixou"},
		"link no meio do caminho": {func(_ *cenario, p string) []string {
			l := filepath.Join(t.TempDir(), "link")
			os.Symlink(filepath.Dir(p), l)
			return []string{"1.4.0", filepath.Join(l, filepath.Base(p)), "programa"}
		}, "como o app os deixou"},
		"pacote é link": {func(_ *cenario, p string) []string {
			fora := filepath.Join(t.TempDir(), "original")
			os.Rename(filepath.Join(p, app), fora) // o conteúdo até está certo
			troca(p, app, func(a string) error { return os.Symlink(fora, a) })
			return []string{"1.4.0", p, "programa"}
		}, "como o app os deixou"},
		"lista é link": {func(_ *cenario, p string) []string {
			troca(p, SumsName, func(a string) error { return os.Symlink("/etc/shadow", a) })
			return []string{"1.4.0", p, "programa"}
		}, "como o app os deixou"},
		"pacote é FIFO": {func(_ *cenario, p string) []string {
			troca(p, app, func(a string) error { return syscall.Mkfifo(a, 0o600) })
			return []string{"1.4.0", p, "programa"}
		}, "como o app os deixou"},
		"assinatura é FIFO": {func(_ *cenario, p string) []string {
			troca(p, SigName, func(a string) error { return syscall.Mkfifo(a, 0o600) })
			return []string{"1.4.0", p, "programa"}
		}, "como o app os deixou"},
		"pacote é pasta": {func(_ *cenario, p string) []string {
			troca(p, app, func(a string) error { return os.Mkdir(a, 0o700) })
			return []string{"1.4.0", p, "programa"}
		}, "como o app os deixou"},
		"pacote gigante": {func(_ *cenario, p string) []string { // esparso: não ocupa disco
			if err := os.Truncate(filepath.Join(p, app), maxApp+1); err != nil {
				t.Fatal(err)
			}
			return []string{"1.4.0", p, "programa"}
		}, "maior que o esperado"},
		"lista gigante": {func(_ *cenario, p string) []string {
			os.Truncate(filepath.Join(p, SumsName), maxSums+1)
			return []string{"1.4.0", p, "programa"}
		}, "maior que o esperado"},
		"sem assinatura": {func(_ *cenario, p string) []string {
			os.Remove(filepath.Join(p, SigName))
			return []string{"1.4.0", p, "programa"}
		}, "como o app os deixou"},
		"assinatura inválida": {func(_ *cenario, p string) []string {
			os.WriteFile(filepath.Join(p, SigName), []byte("lixo"), 0o600)
			return []string{"1.4.0", p, "programa"}
		}, "assinatura"},
		"modelo trocado": {func(_ *cenario, p string) []string {
			os.WriteFile(filepath.Join(p, ArquivoModelo), []byte("mau"), 0o600)
			return []string{"1.4.0", p, "modelo"}
		}, "não confere com a versão"},
		"modelo com lista do atacante": {func(c *cenario, p string) []string {
			_, priv, _ := ed25519.GenerateKey(rand.Reader)
			mau := &cenario{arquivos: map[string][]byte{ArquivoModelo: []byte("mau")}}
			mau.assina(priv)
			for n, b := range mau.arquivos {
				os.WriteFile(filepath.Join(p, n), b, 0o600)
			}
			return []string{"1.4.0", p, "modelo"}
		}, "assinatura"},
		"modelo é link": {func(_ *cenario, p string) []string {
			fora := filepath.Join(t.TempDir(), "original")
			os.Rename(filepath.Join(p, ArquivoModelo), fora)
			troca(p, ArquivoModelo, func(a string) error { return os.Symlink(fora, a) })
			return []string{"1.4.0", p, "modelo"}
		}, "como o app os deixou"},
		"modelo é FIFO": {func(_ *cenario, p string) []string {
			troca(p, ArquivoModelo, func(a string) error { return syscall.Mkfifo(a, 0o600) })
			return []string{"1.4.0", p, "modelo"}
		}, "como o app os deixou"},
		"modelo gigante": {func(_ *cenario, p string) []string {
			os.Truncate(filepath.Join(p, ArquivoModelo), maxModelo+1)
			return []string{"1.4.0", p, "modelo"}
		}, "maior que o esperado"},
		"modelo ausente": {func(_ *cenario, p string) []string {
			os.Remove(filepath.Join(p, ArquivoModelo))
			return []string{"1.4.0", p, "modelo"}
		}, "como o app os deixou"},
		"programa fora do pacote": {func(c *cenario, p string) []string {
			c.u.exe = "/home/eu/whats-go"
			return []string{"1.4.0", p, "programa"}
		}, "não foi instalado por um pacote"},
	} {
		t.Run(nome, func(t *testing.T) {
			c := novo(t, deb)
			args := k.args(c, c.baixados())
			err := c.auxiliar().auxilia(args)
			if err == nil || !strings.Contains(err.Error(), k.texto) {
				t.Errorf("erro %v, esperado %q", err, k.texto)
			}
			if c.vezes != 0 {
				t.Errorf("chamou o instalador: %v", c.comando)
			}
			if es, _ := os.ReadDir(c.u.pastaEstado); len(es) != 0 {
				t.Errorf("gravou em pastaEstado: %v", es)
			}
			c.limpo()
		})
	}
	// e o pedido certo, para saber que a recusa vem do que foi mudado
	for conj, n := range map[string]int{"programa": 1, "modelo": 0} {
		c := novo(t, deb)
		if err := c.auxiliar().auxilia([]string{"1.4.0", c.baixados(), conj}); err != nil {
			t.Errorf("%s: %v", conj, err)
		}
		if c.vezes != n {
			t.Errorf("%s: instalador %v", conj, c.comando)
		}
		c.modeloGravado(conj == "modelo")
		c.limpo()
	}
}

func TestAuxiliarSoRoot(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("roda como administrador")
	}
	var b bytes.Buffer
	if cod := Auxiliar("1.3.0", []string{"1.4.0", "/tmp", "programa"}, &b); cod != 1 || !strings.Contains(b.String(), "uso interno") {
		t.Errorf("%d %q", cod, b.String())
	}
}
