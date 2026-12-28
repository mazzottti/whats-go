#!/usr/bin/env bash
# Gera em dist/ o pacote .deb do modelo de transcrição (Whisper medium q5_0, ~514 MiB), separado
# do programa para que atualizar o Whats-Go não baixe o modelo de novo. Tem versão própria, que
# só muda quando o modelo mudar.
# Antes: scripts/fetch-whisper-model.sh medium-q5_0
# Uso: packaging/build-deb-modelo.sh
set -euo pipefail
cd "$(dirname "$0")/.."

VERSION="${VERSION_MODELO:-1.0}"
PKG="whats-go-modelo"
M=build/whisper/models/ggml-medium-q5_0.bin
[[ -s $M ]] || { echo "falta $M (rode scripts/fetch-whisper-model.sh medium-q5_0)"; exit 1; }
mkdir -p build dist
STAGE="$(mktemp -d -p "$PWD/build")" # no disco: /tmp costuma ficar na memória
trap 'rm -rf "$STAGE"' EXIT
chmod 755 "$STAGE"

install -Dm644 "$M" "$STAGE/usr/share/whats-go/models/$(basename "$M")"
install -Dm644 packaging/modelo-copyright "$STAGE/usr/share/doc/$PKG/copyright"

SIZE_KB="$(du -sk "$STAGE" | cut -f1)"
mkdir -p "$STAGE/DEBIAN"
# Até a 1.2.0 o modelo vinha dentro do whats-go: Replaces deixa o arquivo mudar de dono. Sem Breaks
# de propósito: com ele, instalar só o modelo sobre a 1.2.0 faz o apt remover o programa.
cat > "$STAGE/DEBIAN/control" <<CTRL
Package: $PKG
Version: $VERSION
Section: net
Priority: optional
Architecture: all
Maintainer: Felipe Mazzotti <noreply@localhost>
Installed-Size: $SIZE_KB
Enhances: whats-go
Replaces: whats-go (<< 1.3.0)
Description: Whats-Go - modelo de transcrição de áudio
 Modelo usado pelo Whats-Go para transcrever mensagens de voz neste
 computador, sem enviar o áudio a nenhum serviço.
CTRL

OUT="dist/${PKG}_${VERSION}_all.deb"
# Compressão com memória limitada (o modelo quantizado quase não comprime): zstd 3, 1 thread.
TMPDIR="$PWD/build" dpkg-deb --root-owner-group -Zzstd -z3 --threads-max=1 --build "$STAGE" "$OUT" >/dev/null
echo ">> pronto: $OUT"
dpkg-deb -I "$OUT" | sed -n '1,20p'
