//go:build updatetest

package update

import (
	"os"
	"strings"
)

// Compilação de teste de ponta a ponta (contêiner): a origem e a chave vêm do ambiente.
// NUNCA publique um programa compilado com esta tag (trava_pacote.go impede junto com pacote).
//
//	WHATSGO_UPDATE_BASE  ex.: http://127.0.0.1:8099, faz o papel de api.github.com e github.com
//	WHATSGO_UPDATE_KEY   chave pública em base64
//
// O pkexec limpa o ambiente: para o auxiliar, ponha as mesmas duas linhas NOME=valor em
// /etc/whats-go-updatetest.
func origemPadrao() origem {
	if b, err := os.ReadFile("/etc/whats-go-updatetest"); err == nil {
		for _, l := range strings.Split(string(b), "\n") {
			if k, v, ok := strings.Cut(strings.TrimSpace(l), "="); ok && strings.HasPrefix(k, "WHATSGO_UPDATE_") && os.Getenv(k) == "" {
				os.Setenv(k, v)
			}
		}
	}
	base := os.Getenv("WHATSGO_UPDATE_BASE")
	return origem{api: base, web: base, permitidas: []string{base}, chaves: lerChaves(os.Getenv("WHATSGO_UPDATE_KEY"))}
}
