#!/usr/bin/env bash
# Gera o pacote .deb do Whats-Go em dist/.
# Uso: packaging/build-deb.sh [--sem-modelo]
#   Por padrão embute o modelo de transcrição (Whisper medium q5_0, ~514 MiB; se não existir,
#   usa o small q5_1, ~181 MiB). Transcrição na placa de vídeo (Vulkan) se existir
#   build/whisper/whisper-cli-vulkan (packaging/build-whisper-vulkan.sh); senão só CPU.
#   A NPU vai no pacote opcional whats-go-npu (packaging/build-deb-npu.sh).
#   --sem-modelo  gera um pacote pequeno; a transcrição só funciona se o modelo for
#                 colocado em ~/.local/share/whatsapp-linux/models/.
set -euo pipefail
cd "$(dirname "$0")/.."

VERSION="${VERSION:-1.0.1}"
ARCH="$(dpkg --print-architecture)"
PKG="whats-go"
ID="app.whatsmazz.WhatsMazz"
mkdir -p build
STAGE="$(mktemp -d -p "$PWD/build")" # no disco: /tmp costuma ficar na memória
trap 'rm -rf "$STAGE"' EXIT
chmod 755 "$STAGE"
COM_MODELO=1
[[ "${1:-}" == "--sem-modelo" ]] && COM_MODELO=0

echo ">> compilando o binário"
mkdir -p bin dist
CGO_ENABLED=1 go build -trimpath -tags sqlite_fts5 \
  -ldflags "-s -w -X main.version=${VERSION}" \
  -o bin/whats-go ./cmd/whats-go

echo ">> montando a árvore do pacote"
install -Dm755 bin/whats-go "$STAGE/usr/bin/whats-go"
install -Dm644 "packaging/$ID.desktop" "$STAGE/usr/share/applications/$ID.desktop"
install -Dm644 "packaging/$ID.svg" "$STAGE/usr/share/icons/hicolor/scalable/apps/$ID.svg"
install -Dm644 LICENSE "$STAGE/usr/share/doc/$PKG/copyright"

if [[ -x build/whisper/whisper-cli ]]; then
  install -Dm755 build/whisper/whisper-cli "$STAGE/usr/lib/$PKG/whisper-cli"
  install -Dm644 third_party/whisper.cpp/LICENSE "$STAGE/usr/share/doc/$PKG/whisper.cpp.LICENSE"
else
  echo "!! build/whisper/whisper-cli não existe: pacote sai sem transcrição (rode scripts/build-whisper.sh)"
fi
# Placa de vídeo (Vulkan): o app tenta este primeiro e cai para o de CPU se falhar.
if [[ -x build/whisper/whisper-cli-vulkan ]]; then
  install -Dm755 build/whisper/whisper-cli-vulkan "$STAGE/usr/lib/$PKG/whisper-cli-vulkan"
  strip "$STAGE/usr/lib/$PKG/whisper-cli-vulkan" 2>/dev/null || true
else
  echo "!! build/whisper/whisper-cli-vulkan não existe: transcrição só na CPU (rode packaging/build-whisper-vulkan.sh)"
fi
if [[ $COM_MODELO == 1 ]]; then
  # Um modelo só: o medium; o small apenas se o medium não tiver sido baixado.
  m=build/whisper/models/ggml-medium-q5_0.bin
  if [[ ! -s $m ]]; then
    echo "!! $m não existe (scripts/fetch-whisper-model.sh medium-q5_0): usando o small"
    m=build/whisper/models/ggml-small-q5_1.bin
  fi
  if [[ -s $m ]]; then
    install -Dm644 "$m" "$STAGE/usr/share/$PKG/models/$(basename "$m")"
  else
    echo "!! nenhum modelo em build/whisper/models: pacote sai sem modelo"
  fi
fi

# Corretor ortográfico: índices pt_BR/en_US (scripts/build-spell-dicts.sh) e as licenças dos dicionários.
if ls build/spell/*.fst >/dev/null 2>&1; then
  for f in build/spell/*.fst; do
    install -Dm644 "$f" "$STAGE/usr/share/$PKG/spell/$(basename "$f")"
  done
  for f in build/spell/*.copyright build/spell/FONTES.txt; do
    install -Dm644 "$f" "$STAGE/usr/share/doc/$PKG/dicionarios/$(basename "$f")"
  done
else
  echo "!! build/spell sem índices (rode scripts/build-spell-dicts.sh): pacote sai sem corretor ortográfico"
fi

SIZE_KB="$(du -sk "$STAGE" | cut -f1)"
mkdir -p "$STAGE/DEBIAN"
cat > "$STAGE/DEBIAN/control" <<CTRL
Package: $PKG
Version: $VERSION
Section: net
Priority: optional
Architecture: $ARCH
Maintainer: Felipe Mazzotti <noreply@localhost>
Installed-Size: $SIZE_KB
Conflicts: whatsapp-linux
Replaces: whatsapp-linux
Depends: libgtk-4-1 (>= 4.20), libc6, libstdc++6, libwebp7, libwebpdemux2, libwebpmux3, ffmpeg, pipewire-pulse | pulseaudio
Recommends: librlottie0-1, webp-pixbuf-loader, xdg-utils, gstreamer1.0-plugins-good, gstreamer1.0-libav, libvulkan1, mesa-vulkan-drivers
Description: Whats-Go - cliente leve de WhatsApp para Linux
 Cliente nativo (Go + GTK4) que fala direto com o WhatsApp como aparelho
 vinculado, sem navegador embutido. Uso pessoal; não oficial.
CTRL

cat > "$STAGE/DEBIAN/postinst" <<'POST'
#!/bin/sh
set -e
command -v update-desktop-database >/dev/null 2>&1 && update-desktop-database -q /usr/share/applications || true
command -v gtk-update-icon-cache >/dev/null 2>&1 && gtk-update-icon-cache -q -t -f /usr/share/icons/hicolor || true
POST
cp "$STAGE/DEBIAN/postinst" "$STAGE/DEBIAN/postrm"
chmod 755 "$STAGE/DEBIAN/postinst" "$STAGE/DEBIAN/postrm"

OUT="dist/${PKG}_${VERSION}_${ARCH}.deb"
# Compressão com memória limitada (xz/zstd multi-thread em nível alto gastam GBs, e o modelo
# quantizado quase não comprime): zstd nível 3 com 1 thread, poucas dezenas de MB.
TMPDIR="$PWD/build" dpkg-deb --root-owner-group -Zzstd -z3 --threads-max=1 --build "$STAGE" "$OUT" >/dev/null
echo ">> pronto: $OUT"
dpkg-deb -I "$OUT" | sed -n '1,20p'
echo
echo "Instalar:  sudo apt install ./$OUT"
echo "Remover:   sudo apt remove $PKG"
echo
echo "Transcrição na NPU (opcional, pacote separado): packaging/build-whisper-openvino.sh e"
echo "packaging/build-deb-npu.sh geram dist/whats-go-npu_${VERSION}_${ARCH}.deb"
