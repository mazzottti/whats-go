package update

// chavePublica é a chave ed25519 (base64) que confere as versões publicadas. A privada fica
// fora do repositório (cmd/wg-assina).
const chavePublica = "T0COaA6HsH4PJu494V7JoYN+nbhI3SO8vp35RZD9lJo="

// chavesExtras são outras chaves aceitas, para troca de chave: publique uma versão que aceite a
// antiga e a nova, e só depois passe a assinar com a nova.
var chavesExtras = []string{}
