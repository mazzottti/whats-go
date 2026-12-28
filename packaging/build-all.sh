#!/usr/bin/env bash
# Gera em dist/ tudo o que vai numa versão publicada: whats-go e whats-go-modelo, em .deb e .rpm,
# e o SHA256SUMS dos quatro.
# Uso: [VERSION=X.Y.Z] [CHAVE_RELEASE=/caminho/da/chave] packaging/build-all.sh
#   CHAVE_RELEASE  chave privada do cmd/wg-assina (caminho absoluto); sem ela o SHA256SUMS sai sem assinar.
set -euo pipefail
cd "$(dirname "$0")/.."

export VERSION="${VERSION:-1.3.0}" VERSION_MODELO="${VERSION_MODELO:-1.0}"
packaging/build-deb.sh
packaging/build-rpm.sh
packaging/build-deb-modelo.sh
packaging/build-rpm-modelo.sh

cd dist
rm -f SHA256SUMS SHA256SUMS.sig # a assinatura antiga não vale para as somas novas
sha256sum "whats-go_${VERSION}_amd64.deb" "whats-go-${VERSION}-1.x86_64.rpm" \
  "whats-go-modelo_${VERSION_MODELO}_all.deb" "whats-go-modelo-${VERSION_MODELO}-1.noarch.rpm" > SHA256SUMS
cat SHA256SUMS
cd ..

# Assinatura (SHA256SUMS.sig), conferida em seguida com a chave pública embutida no programa.
if [[ -z ${CHAVE_RELEASE:-} ]]; then
  echo "!! CHAVE_RELEASE não definida: SHA256SUMS sem assinatura"
elif [[ ! -d cmd/wg-assina ]]; then
  echo "!! cmd/wg-assina não existe: SHA256SUMS sem assinatura"
else
  go run -tags sqlite_fts5 ./cmd/wg-assina assina -chave "$CHAVE_RELEASE" dist/SHA256SUMS
  go run -tags sqlite_fts5 ./cmd/wg-assina verifica dist/SHA256SUMS
  echo ">> pronto: dist/SHA256SUMS.sig"
fi
