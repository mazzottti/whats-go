package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"whats-go/internal/update"
)

func TestGeraAssinaVerifica(t *testing.T) {
	d := t.TempDir()
	chave, sums := filepath.Join(d, "k", "privada.key"), filepath.Join(d, "SHA256SUMS")
	var pub bytes.Buffer
	if err := roda([]string{"gera", "-chave", chave}, &pub); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(chave); st.Mode().Perm() != 0o600 {
		t.Errorf("permissão da chave: %v", st.Mode())
	}
	if roda([]string{"gera", "-chave", chave}, io.Discard) == nil {
		t.Error("sobrescreveu a chave")
	}
	p := strings.TrimSpace(pub.String())
	pub.Reset()
	if err := roda([]string{"publica", "-chave", chave}, &pub); err != nil || strings.TrimSpace(pub.String()) != p {
		t.Errorf("publica: %v %q, esperado %q", err, pub.String(), p)
	}

	nomes := update.NomesPublicados("1.4.0")
	lista := func(nomes ...string) {
		var b strings.Builder
		for _, n := range nomes {
			fmt.Fprintf(&b, "%x  %s\n", sha256.Sum256([]byte(n)), n)
			os.WriteFile(filepath.Join(d, filepath.Base(n)), []byte(n), 0o644)
		}
		os.WriteFile(sums, []byte(b.String()), 0o644)
	}
	assina := func() {
		t.Helper()
		if err := roda([]string{"assina", "-chave", chave, "-forca", sums}, io.Discard); err != nil {
			t.Fatal(err)
		}
	}
	verifica := func(mais ...string) error {
		return roda(append(append([]string{"verifica", "-publica", p}, mais...), sums), io.Discard)
	}
	lista(nomes...)
	if err := roda([]string{"assina", "-chave", chave, sums}, io.Discard); err == nil || !strings.Contains(err.Error(), "não é a embutida") {
		t.Errorf("assinou com chave que os apps não aceitam: %v", err)
	}
	if _, err := os.Stat(sums + ".sig"); err == nil {
		t.Error("deixou assinatura recusada em disco")
	}
	assina()
	if b, _ := os.ReadFile(sums + ".sig"); bytes.Count(b, []byte("\n")) != 1 {
		t.Errorf("assinatura deveria ter uma linha: %q", b)
	}
	if err := verifica(); err != nil {
		t.Error(err)
	}
	if roda([]string{"verifica", sums}, io.Discard) == nil {
		t.Error("verifica aceitou uma chave que não é a embutida")
	}
	os.Remove(filepath.Join(d, nomes[1]))
	if verifica() == nil {
		t.Error("aceitou pacote ausente")
	}
	if err := verifica("-ausentes"); err != nil {
		t.Error(err)
	}
	os.WriteFile(filepath.Join(d, nomes[0]), []byte("trocado"), 0o644)
	if err := verifica("-ausentes"); err == nil || !strings.Contains(err.Error(), "soma") {
		t.Errorf("pacote trocado: %v", err)
	}
	antigos := update.NomesModeloAntigo()
	troca := func(i int, nome string) []string {
		ns := slices.Clone(nomes)
		ns[i] = nome
		return ns
	}
	for _, ruim := range [][]string{nomes[1:], nomes[:len(nomes)-1], append(slices.Clone(nomes), "extra.deb"), troca(3, nomes[2]),
		troca(2, "whats-go-1.3.0-1.x86_64.rpm"), troca(0, "dist/"+nomes[0]), append(slices.Clone(nomes), antigos[0])} {
		lista(ruim...)
		assina()
		if verifica() == nil {
			t.Errorf("aceitou a lista %q", ruim)
		}
	}
	lista(append(slices.Clone(nomes), antigos...)...) // com os pacotes do modelo que a 1.3.0 procura
	assina()
	if err := verifica(); err != nil {
		t.Error(err)
	}
	lista(nomes...)
	if verifica() == nil {
		t.Error("aceitou lista trocada")
	}
	os.Chmod(chave, 0o644)
	if roda([]string{"assina", "-chave", chave, "-forca", sums}, io.Discard) == nil {
		t.Error("usou chave legível por outros")
	}
}
