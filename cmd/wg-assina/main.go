// Comando wg-assina: chave e assinatura das versões publicadas do Whats-Go.
//
//	wg-assina gera     [-chave ARQ]                cria a chave privada (0600) e mostra a pública
//	wg-assina publica  [-chave ARQ]                mostra a pública de uma chave que já existe
//	wg-assina assina   [-chave ARQ] [-forca] SHA256SUMS
//	                                               grava SHA256SUMS.sig ao lado; recusa chave que não
//	                                               seja a embutida no programa, salvo com -forca
//	wg-assina verifica [-publica B64] [-ausentes] SHA256SUMS
//	                                               confere SHA256SUMS.sig, os nomes da lista e a soma
//	                                               de cada arquivo ao lado; -ausentes pula os que faltam
//
// Sem -publica, verifica usa as chaves embutidas no programa (internal/update/chave.go): é o que
// os apps instalados vão fazer, então rode sempre antes de publicar.
package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"whats-go/internal/update"
)

const (
	chavePadrao = "chave-release/privada.key" // pasta fora do git (.gitignore)
	uso         = "uso: wg-assina gera|publica|assina|verifica [opções] [SHA256SUMS]"
)

func main() {
	if err := roda(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "erro:", err)
		os.Exit(1)
	}
}

func roda(args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New(uso)
	}
	fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
	chave := fs.String("chave", chavePadrao, "arquivo da chave privada")
	publica := fs.String("publica", "", "chave pública em base64 (padrão: as embutidas no programa)")
	forca := fs.Bool("forca", false, "assina mesmo que a chave não seja a embutida no programa")
	ausentes := fs.Bool("ausentes", false, "não exige os arquivos da lista que não estão na pasta")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	args = append(args[:1:1], fs.Args()...)
	switch {
	case args[0] == "gera" && len(args) == 1:
		return gera(*chave, out)
	case args[0] == "publica" && len(args) == 1:
		k, err := lePrivada(*chave)
		if err != nil {
			return err
		}
		mostraPublica(out, k)
		return nil
	case args[0] == "assina" && len(args) == 2:
		return assina(*chave, args[1], *forca)
	case args[0] == "verifica" && len(args) == 2:
		return verifica(*publica, args[1], *ausentes, out)
	}
	return errors.New(uso)
}

func mostraPublica(out io.Writer, k ed25519.PrivateKey) {
	fmt.Fprintln(out, base64.StdEncoding.EncodeToString(k.Public().(ed25519.PublicKey)))
}

func gera(arq string, out io.Writer) error {
	_, k, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(arq), 0o700); err != nil {
		return err
	}
	// O_EXCL: nunca sobrescreve; perder a chave deixa os apps instalados sem atualização
	f, err := os.OpenFile(arq, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(f, base64.StdEncoding.EncodeToString(k.Seed()))
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	mostraPublica(out, k)
	return nil
}

func lePrivada(arq string) (ed25519.PrivateKey, error) {
	st, err := os.Stat(arq)
	if err != nil {
		return nil, err
	}
	if st.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("%s pode ser lido por outros usuários; rode: chmod 600 %s", arq, arq)
	}
	b, err := os.ReadFile(arq)
	if err != nil {
		return nil, err
	}
	seed, err := base64.StdEncoding.DecodeString(string(bytes.TrimSpace(b)))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, fmt.Errorf("%s não é uma chave do wg-assina", arq)
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

func assina(chave, sums string, forca bool) error {
	k, err := lePrivada(chave)
	if err != nil {
		return err
	}
	b, err := os.ReadFile(sums)
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(b)) == 0 {
		return fmt.Errorf("%s está vazio", sums)
	}
	sig := []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(k, b)) + "\n")
	if !forca && !update.ConfereAssinatura(b, sig, update.ChavesPublicas()) {
		return errors.New("esta chave não é a embutida em internal/update/chave.go, e os apps recusariam a versão; -forca assina assim mesmo")
	}
	return os.WriteFile(sums+".sig", sig, 0o644)
}

func verifica(publica, sums string, ausentes bool, out io.Writer) error {
	chaves := update.ChavesPublicas()
	if publica != "" {
		k, ok := update.LerChave(publica)
		if !ok {
			return errors.New("a chave pública informada não é válida")
		}
		chaves = []ed25519.PublicKey{k}
	}
	if len(chaves) == 0 {
		return errors.New("internal/update/chave.go ainda tem a chave de desenvolvimento")
	}
	b, err := os.ReadFile(sums)
	if err != nil {
		return err
	}
	sig, err := os.ReadFile(sums + ".sig")
	if err != nil {
		return err
	}
	if !update.ConfereAssinatura(b, sig, chaves) {
		return errors.New("a assinatura NÃO confere")
	}
	fmt.Fprintln(out, "assinatura confere")
	nomes, err := nomesDaLista(b)
	if err != nil {
		return err
	}
	for _, n := range nomes {
		esperada, err := update.SomaDe(b, n)
		if err != nil {
			return err
		}
		soma, err := somaArquivo(filepath.Join(filepath.Dir(sums), n))
		switch {
		case ausentes && errors.Is(err, os.ErrNotExist):
			fmt.Fprintln(out, "ausente:", n)
		case err != nil:
			return err
		case !bytes.Equal(soma, esperada):
			return fmt.Errorf("a soma de %s NÃO confere", n)
		default:
			fmt.Fprintln(out, "confere:", n)
		}
	}
	return nil
}

// nomesDaLista exige que a lista tenha exatamente os arquivos de uma versão, com ou sem os pacotes
// antigos do modelo.
func nomesDaLista(sums []byte) ([]string, error) {
	var nomes []string
	versao := ""
	for _, l := range strings.Split(strings.TrimSuffix(string(sums), "\n"), "\n") {
		if len(l) < 67 { // soma, dois caracteres e o nome
			return nil, fmt.Errorf("linha malformada na lista: %q", l)
		}
		nomes = append(nomes, l[66:])
		if v, ok := strings.CutPrefix(l[66:], "whats-go_"); ok {
			versao = strings.TrimSuffix(v, "_amd64.deb")
		}
	}
	quer := update.NomesPublicados(versao)
	slices.Sort(quer)
	slices.Sort(nomes)
	comAntigo := slices.Sorted(slices.Values(append(quer[:len(quer):len(quer)], update.NomesModeloAntigo()...)))
	if !slices.Equal(nomes, quer) && !slices.Equal(nomes, comAntigo) {
		return nil, fmt.Errorf("a lista deveria ter só %q, mas tem %q", quer, nomes)
	}
	return nomes, nil
}

func somaArquivo(arq string) ([]byte, error) {
	f, err := os.Open(arq)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	h := sha256.New()
	_, err = io.Copy(h, f)
	return h.Sum(nil), err
}
