package i18n

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func TestSystemLang(t *testing.T) {
	for _, k := range []string{"LANGUAGE", "LC_ALL", "LC_MESSAGES"} {
		t.Setenv(k, "")
	}
	for v, want := range map[string]string{"pt_BR.UTF-8": PT, "pt_PT": PT, "en_US.UTF-8": EN, "de_DE.UTF-8": EN, "C.UTF-8": PT, "": PT} {
		t.Setenv("LANG", v)
		if got := SystemLang(); got != want {
			t.Errorf("LANG=%q: %s, esperado %s", v, got, want)
		}
	}
}

func TestSet(t *testing.T) {
	t.Setenv("LANGUAGE", "pt_BR")
	defer func() { system, forced = "", false; use(PT) }()
	Set(EN)
	if !English() || os.Getenv("LANGUAGE") != "en" || Locale() != "pt_BR" || SystemLang() != PT {
		t.Errorf("inglês forçado: lang=%s LANGUAGE=%s sistema=%s", lang, os.Getenv("LANGUAGE"), Locale())
	}
	Set("")
	if English() {
		t.Error("automático não voltou ao idioma do sistema")
	}
}

// chamadas cujo texto não aparece para o usuário
var internalCalls = regexp.MustCompile(`^(dbg|log\..*|slog\..*|flag\..*|panic|.*\.(Debugf|Infof|Warnf|Errorf|Debug|Info|Warn)|t\..*)$`)

var verb = regexp.MustCompile(`%[-+# 0-9.]*[a-zA-Z%]`)

// TestTables confere se todo texto em português do código tem tradução, se os verbos de
// formato batem e se a mesma chave não foi traduzida de dois jeitos. Texto que de fato não
// se traduz leva o comentário "i18n: não traduz" na linha.
func TestTables(t *testing.T) {
	en := map[string]string{}
	for _, tb := range tables {
		for k, v := range tb() {
			if old, ok := en[k]; ok && old != v {
				t.Errorf("%q tem duas traduções: %q e %q", k, old, v)
			}
			en[k] = v
			if a, b := strings.Join(verb.FindAllString(k, -1), ""), strings.Join(verb.FindAllString(v, -1), ""); a != b {
				t.Errorf("verbos diferentes: %q → %q", k, v)
			}
		}
	}
	portuguese := regexp.MustCompile(`[À-ÿ]|^[A-Z][a-z]+( [a-z]|$|…)`)
	missing := 0
	files, _ := filepath.Glob("../*/*.go")
	cmd, _ := filepath.Glob("../../cmd/whats-go/*.go")
	for _, f := range append(files, cmd...) {
		base := filepath.Base(f)
		if regexp.MustCompile(`_test\.go$|^selftest|^screenshot|^stress|^simulate|^en_`).MatchString(base) ||
			strings.Contains(f, "/demo/") || strings.Contains(f, "/i18n/") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(string(src), "\n")
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, f, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.ImportSpec:
				return false
			case *ast.Field:
				if n.Tag != nil {
					return false
				}
			case *ast.CallExpr:
				var name strings.Builder
				switch fn := n.Fun.(type) {
				case *ast.Ident:
					name.WriteString(fn.Name)
				case *ast.SelectorExpr:
					if x, ok := fn.X.(*ast.Ident); ok {
						name.WriteString(x.Name)
					}
					name.WriteString("." + fn.Sel.Name)
				}
				if s := name.String(); s != "fmt.Errorf" && internalCalls.MatchString(s) {
					return false
				}
			case *ast.BasicLit:
				if n.Kind != token.STRING {
					return true
				}
				s, _ := strconv.Unquote(n.Value)
				pos := fset.Position(n.Pos())
				if len(s) < 3 || !portuguese.MatchString(s) || strings.Contains(lines[pos.Line-1], "i18n: não traduz") {
					return true
				}
				if _, ok := en[s]; !ok {
					missing++
					t.Errorf("sem tradução: %s:%d %q", strings.TrimPrefix(f, "../../"), pos.Line, s)
				}
			}
			return true
		})
	}
	if missing > 0 {
		t.Logf("%d textos sem tradução", missing)
	}
}
