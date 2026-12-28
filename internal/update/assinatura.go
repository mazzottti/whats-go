package update

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"

	"whats-go/internal/i18n"
)

// Arquivos de conferência publicados em cada versão.
const (
	SumsName = "SHA256SUMS"
	SigName  = "SHA256SUMS.sig"
)

// ChavesPublicas são as chaves embutidas que valem. Vazio = chave de desenvolvimento.
func ChavesPublicas() []ed25519.PublicKey {
	return lerChaves(append([]string{chavePublica}, chavesExtras...)...)
}

func lerChaves(textos ...string) []ed25519.PublicKey {
	var ks []ed25519.PublicKey
	for _, s := range textos {
		if b, err := base64.StdEncoding.Strict().DecodeString(s); err == nil && len(b) == ed25519.PublicKeySize {
			ks = append(ks, b)
		}
	}
	return ks
}

// LerChave lê uma chave pública em base64.
func LerChave(s string) (ed25519.PublicKey, bool) {
	if ks := lerChaves(strings.TrimSpace(s)); len(ks) == 1 {
		return ks[0], true
	}
	return nil, false
}

// ConfereAssinatura diz se sig (base64, uma linha) é a assinatura do conteúdo exato de sums por
// uma das chaves.
func ConfereAssinatura(sums, sig []byte, chaves []ed25519.PublicKey) bool {
	b, err := base64.StdEncoding.Strict().DecodeString(strings.TrimSpace(string(sig)))
	if err != nil || len(b) != ed25519.SignatureSize {
		return false
	}
	for _, k := range chaves {
		if ed25519.Verify(k, sums, b) {
			return true
		}
	}
	return false
}

// somaDe devolve a soma de nome em sums (formato do sha256sum). Nome ausente, repetido ou com
// soma malformada é erro.
func somaDe(sums []byte, nome string) ([]byte, error) {
	var achada []byte
	for _, l := range strings.Split(string(sums), "\n") {
		h, resto, ok := strings.Cut(l, " ")
		// depois do espaço vem outro espaço (texto) ou * (binário) e o nome exato
		if !ok || resto != " "+nome && resto != "*"+nome {
			continue
		}
		b, err := hex.DecodeString(h)
		if err != nil || len(b) != 32 || achada != nil {
			return nil, errors.New(i18n.T("a lista de conferência da versão está malformada"))
		}
		achada = b
	}
	if achada == nil {
		return nil, errors.New(i18n.T("a versão publicada não traz o arquivo esperado"))
	}
	return achada, nil
}

// NomesPublicados são os arquivos que SHA256SUMS lista em cada versão.
func NomesPublicados(versao string) []string {
	return []string{deb.arquivoApp(versao), deb.arquivoCompleto(versao), rpm.arquivoApp(versao), rpm.arquivoCompleto(versao), ArquivoModelo}
}

// NomesModeloAntigo são os pacotes do modelo da 1.3.0, que o "Baixar modelo" dela procura na última
// versão. Podem acompanhar uma versão, só por compatibilidade.
func NomesModeloAntigo() []string {
	return []string{"whats-go-modelo_1.0_all.deb", "whats-go-modelo-1.0-1.noarch.rpm"}
}

// SomaDe devolve a soma SHA-256 de nome na lista.
func SomaDe(sums []byte, nome string) ([]byte, error) { return somaDe(sums, nome) }
