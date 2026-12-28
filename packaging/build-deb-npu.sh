#!/usr/bin/env bash
# Gera o pacote opcional whats-go-npu em dist/: transcrição na NPU (Intel AI Boost) via
# OpenVINO. Instala em /usr/lib/whats-go/npu/; o app principal detecta em tempo de execução
# e usa na ordem placa de vídeo → NPU → CPU.
# Antes: packaging/build-whisper-openvino.sh (monta build/whisper/npu/).
# Uso: packaging/build-deb-npu.sh
set -euo pipefail
cd "$(dirname "$0")/.."

VERSION="${VERSION:-1.3.0}"
ARCH="$(dpkg --print-architecture)"
PKG="whats-go-npu"
SRC=build/whisper/npu
mkdir -p build
STAGE="$(mktemp -d -p "$PWD/build")" # no disco: /tmp costuma ficar na memória
trap 'rm -rf "$STAGE"' EXIT
chmod 755 "$STAGE"

[[ -x $SRC/whisper-cli-openvino ]] || { echo "falta $SRC (rode packaging/build-whisper-openvino.sh)"; exit 1; }
shopt -s nullglob
encs=("$SRC"/models/*-encoder-openvino.xml)
((${#encs[@]})) || { echo "falta o encoder em $SRC/models"; exit 1; }

DEST="$STAGE/usr/lib/whats-go/npu"
install -Dm755 "$SRC/whisper-cli-openvino" "$DEST/whisper-cli-openvino"
mkdir -p "$DEST/lib" "$DEST/models"
cp -a "$SRC"/lib/* "$DEST/lib/"
chmod 644 "$DEST"/lib/*.so* 2>/dev/null || true
for x in "${encs[@]}"; do
  install -Dm644 "$x" "$DEST/models/$(basename "$x")"
  install -Dm644 "${x%.xml}.bin" "$DEST/models/$(basename "${x%.xml}").bin"
done
install -Dm644 build/whisper/sdk/openvino/docs/licensing/LICENSE "$STAGE/usr/share/doc/$PKG/LICENSE.openvino" 2>/dev/null ||
  install -Dm644 /dev/null "$STAGE/usr/share/doc/$PKG/LICENSE.openvino"

SIZE_KB="$(du -sk "$STAGE" | cut -f1)"
mkdir -p "$STAGE/DEBIAN"
# Os pacotes intel-* do driver da NPU vêm do GitHub (intel/linux-npu-driver), não do repositório
# do Ubuntu: ficam em Recommends para não bloquear a instalação; sem eles o app usa a CPU.
cat > "$STAGE/DEBIAN/control" <<CTRL
Package: $PKG
Version: $VERSION
Section: net
Priority: optional
Architecture: $ARCH
Maintainer: Felipe Mazzotti <noreply@localhost>
Installed-Size: $SIZE_KB
Conflicts: whatsapp-linux-npu
Replaces: whatsapp-linux-npu
Depends: whats-go, libc6, libstdc++6, libtbb12
Recommends: whats-go-modelo, libze1, intel-level-zero-npu, intel-driver-compiler-npu
Description: Whats-Go - transcrição de áudio na NPU (opcional)
 Runtime mínimo do OpenVINO e encoder do Whisper convertido para rodar a
 transcrição na NPU Intel (Core Ultra). Usado só quando não há placa de vídeo
 utilizável; precisa do driver da NPU (intel-level-zero-npu e
 intel-driver-compiler-npu). A primeira transcrição compila o modelo (~30 s)
 e guarda ~600 MB em ~/.cache/whatsapp-linux/ov-cache.
CTRL

OUT="dist/${PKG}_${VERSION}_${ARCH}.deb"
mkdir -p dist
# Compressão com memória limitada (o encoder FP16 quase não comprime): zstd 3, 1 thread.
TMPDIR="$PWD/build" dpkg-deb --root-owner-group -Zzstd -z3 --threads-max=1 --build "$STAGE" "$OUT" >/dev/null
echo ">> pronto: $OUT"
dpkg-deb -I "$OUT" | sed -n '1,20p'
