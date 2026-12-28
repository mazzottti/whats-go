package update

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestCompativelCom130 roda o atualizador publicado na 1.3.0, tirado da tag, contra uma versão com
// os arquivos de hoje: quem ficou na 1.3.0 tem de conseguir sair dela. Os cenários estão em
// testdata/compat130.go.txt, que usa os ajudantes de teste da própria 1.3.0.
func TestCompativelCom130(t *testing.T) {
	raiz, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	tar := filepath.Join(dir, "v130.tar")
	if out, err := exec.Command("git", "-C", raiz, "archive", "-o", tar, "v1.3.0",
		"go.mod", "go.sum", "internal/update", "internal/i18n", "internal/model").CombinedOutput(); err != nil {
		t.Skipf("sem o código da v1.3.0: %s", out)
	}
	if out, err := exec.Command("tar", "-xf", tar, "-C", dir).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	b, err := os.ReadFile("testdata/compat130.go.txt")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "internal/update/compat130_test.go"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	c := exec.Command("go", "test", "-count=1", "-run", "^TestVersaoNova$", "-v", "./internal/update")
	c.Dir = dir
	c.Env = append(os.Environ(), "PUBLICADOS="+strings.Join(NomesPublicados("1.4.0"), " "),
		"MODELO_ANTIGO="+strings.Join(NomesModeloAntigo(), " "))
	out, err := c.CombinedOutput()
	if n := strings.Count(string(out), "--- PASS: TestVersaoNova/"); err != nil || n != 8 {
		t.Errorf("%v, %d cenários\n%s", err, n, out)
	}
}
