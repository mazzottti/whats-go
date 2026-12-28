//go:build pacote

package update

// Travas da compilação de pacote (-tags "sqlite_fts5 pacote"): não compila com a chave de
// desenvolvimento (uma chave ed25519 em base64 tem 44 letras) nem junto com updatetest, que
// deixa trocar a origem das atualizações.
const (
	_ = uint(len(chavePublica) - 44) // erro aqui: chave de desenvolvimento em chave.go
	_ = uint(44 - len(chavePublica))
	_ = origemDeProducao // erro aqui: compilado com -tags updatetest
)
