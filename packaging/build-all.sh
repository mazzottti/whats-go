#!/usr/bin/env bash
# Gera em dist/ tudo o que vai numa versão publicada: o pacote leve e o completo, em .deb e .rpm, o
# modelo de transcrição avulso, que o app baixa quando pedem, e o SHA256SUMS deles.
# Uso: [VERSION=X.Y.Z] [CHAVE_RELEASE=/caminho/da/chave] [MODELO_ANTIGO=1] packaging/build-all.sh
#   CHAVE_RELEASE  chave privada do cmd/wg-assina (caminho absoluto); sem ela o SHA256SUMS sai sem assinar.
#   MODELO_ANTIGO  inclui os dois pacotes whats-go-modelo 1.0 que já estão em dist/ (os publicados na
#                  1.3.0, sem regerar): o "Baixar modelo" da 1.3.0 os procura na última versão.
set -euo pipefail
cd "$(dirname "$0")/.."

export VERSION="${VERSION:-1.3.1}"
packaging/build-deb.sh
packaging/build-rpm.sh

cd dist
MODELO="whats-go-modelo-1.0.bin" # update.ArquivoModelo: o número só muda se o modelo mudar
cp ../build/whisper/models/ggml-medium-q5_0.bin "$MODELO"
arquivos=("whats-go_${VERSION}_amd64.deb" "whats-go-completo_${VERSION}_amd64.deb"
  "whats-go-${VERSION}-1.x86_64.rpm" "whats-go-completo-${VERSION}-1.x86_64.rpm" "$MODELO")
[[ -z ${MODELO_ANTIGO:-} ]] || arquivos+=(whats-go-modelo_1.0_all.deb whats-go-modelo-1.0-1.noarch.rpm)
rm -f SHA256SUMS SHA256SUMS.sig # a assinatura antiga não vale para as somas novas
sha256sum "${arquivos[@]}" > SHA256SUMS
cat SHA256SUMS
cd ..

# Assinatura (SHA256SUMS.sig), conferida em seguida com a chave pública embutida no programa.
if [[ -z ${CHAVE_RELEASE:-} ]]; then
  echo "!! CHAVE_RELEASE não definida: SHA256SUMS sem assinatura"
else
  go run -tags sqlite_fts5 ./cmd/wg-assina assina -chave "$CHAVE_RELEASE" dist/SHA256SUMS
  go run -tags sqlite_fts5 ./cmd/wg-assina verifica dist/SHA256SUMS
  echo ">> pronto: dist/SHA256SUMS.sig"
fi
