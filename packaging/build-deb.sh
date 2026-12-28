#!/usr/bin/env bash
# Gera em dist/ os dois .deb do Whats-Go, o leve (whats-go_*) e o completo (whats-go-completo_*). O
# nome do pacote é whats-go nos dois, então um substitui o outro; o completo só acrescenta o modelo
# de transcrição (Whisper medium q5_0, ~514 MiB, de scripts/fetch-whisper-model.sh medium-q5_0).
# Uso: packaging/build-deb.sh
#   Transcrição na placa de vídeo (Vulkan) se existir build/whisper/whisper-cli-vulkan
#   (packaging/build-whisper-vulkan.sh); senão só CPU.
#   A NPU vai no pacote opcional whats-go-npu (packaging/build-deb-npu.sh).
set -euo pipefail
cd "$(dirname "$0")/.."

VERSION="${VERSION:-1.3.1}"
ARCH="$(dpkg --print-architecture)"
PKG="whats-go"
ID="app.whatsgo.WhatsGo"
MODELO=build/whisper/models/ggml-medium-q5_0.bin
[[ -s $MODELO ]] || { echo "falta $MODELO (rode scripts/fetch-whisper-model.sh medium-q5_0)"; exit 1; }
mkdir -p build
STAGE="$(mktemp -d -p "$PWD/build")" # no disco: /tmp costuma ficar na memória
trap 'rm -rf "$STAGE"' EXIT
chmod 755 "$STAGE"

echo ">> compilando o binário"
mkdir -p bin dist
CGO_ENABLED=1 go build -trimpath -tags "sqlite_fts5 pacote" \
  -ldflags "-s -w -X main.version=${VERSION}" \
  -o bin/whats-go ./cmd/whats-go

echo ">> montando a árvore do pacote"
install -Dm755 bin/whats-go "$STAGE/usr/bin/whats-go"
install -Dm644 "packaging/$ID.desktop" "$STAGE/usr/share/applications/$ID.desktop"
install -Dm644 "packaging/$ID.svg" "$STAGE/usr/share/icons/hicolor/scalable/apps/$ID.svg"
install -Dm644 LICENSE "$STAGE/usr/share/doc/$PKG/copyright"
install -Dm644 packaging/modelo-copyright "$STAGE/usr/share/doc/$PKG/modelo.copyright" # o leve baixa o modelo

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

mkdir -p "$STAGE/DEBIAN"
cat > "$STAGE/DEBIAN/postinst" <<'POST'
#!/bin/sh
set -e
command -v update-desktop-database >/dev/null 2>&1 && update-desktop-database -q /usr/share/applications || true
command -v gtk-update-icon-cache >/dev/null 2>&1 && gtk-update-icon-cache -q -t -f /usr/share/icons/hicolor || true
POST
cp "$STAGE/DEBIAN/postinst" "$STAGE/DEBIAN/postrm"
# modelo baixado pelo app ou guardado pelo preinst
echo '[ "$1" != purge ] || rm -rf /var/lib/whats-go || true' >> "$STAGE/DEBIAN/postrm"
install -m755 packaging/preinst.sh "$STAGE/DEBIAN/preinst"
chmod 755 "$STAGE/DEBIAN/postinst" "$STAGE/DEBIAN/postrm"

# empacota ARQUIVO [linhas a mais no control]
empacota() {
  local size_kb
  size_kb="$(du -sk --exclude=DEBIAN "$STAGE" | cut -f1)"
  cat > "$STAGE/DEBIAN/control" <<CTRL
Package: $PKG
Version: $VERSION
Section: net
Priority: optional
Architecture: $ARCH
Maintainer: Felipe Mazzotti <noreply@localhost>
Installed-Size: $size_kb
Conflicts: whatsapp-linux${2:-}
Replaces: whatsapp-linux${2:-}
Depends: libgtk-4-1 (>= 4.20), ca-certificates, libc6, libstdc++6, libwebp7, libwebpdemux2, libwebpmux3, ffmpeg, pipewire-pulse | pulseaudio
Recommends: librlottie0-1, webp-pixbuf-loader, xdg-utils, gstreamer1.0-plugins-good, gstreamer1.0-libav, libvulkan1, mesa-vulkan-drivers
Description: Whats-Go - cliente leve de WhatsApp para Linux
 Cliente nativo (Go + GTK4) que fala direto com o WhatsApp como aparelho
 vinculado, sem navegador embutido. Uso pessoal; não oficial.
CTRL
  # Compressão com memória limitada (xz/zstd multi-thread em nível alto gastam GBs): zstd nível 3
  # com 1 thread, poucas dezenas de MB.
  TMPDIR="$PWD/build" dpkg-deb --root-owner-group -Zzstd -z3 --threads-max=1 --build "$STAGE" "$1" >/dev/null
  echo ">> pronto: $1"
  dpkg-deb -I "$1" | sed -n '1,20p'
}

LEVE="dist/${PKG}_${VERSION}_${ARCH}.deb" COMPLETO="dist/${PKG}-completo_${VERSION}_${ARCH}.deb"
empacota "$LEVE"

install -Dm644 "$MODELO" "$STAGE/usr/share/$PKG/models/${MODELO##*/}"
rm "$STAGE/DEBIAN/preinst" # o modelo vem no pacote: nada a guardar
# e o de /var/lib, se havia, ficou repetido
echo "rm -f /var/lib/$PKG/models/${MODELO##*/}" >> "$STAGE/DEBIAN/postinst"
# O whats-go-modelo da 1.3.0 tem o mesmo arquivo: este pacote toma o lugar dele.
empacota "$COMPLETO" ", whats-go-modelo"
echo
echo "Instalar:  sudo apt install ./$COMPLETO   (ou ./$LEVE, sem o modelo de transcrição)"
echo "Remover:   sudo apt purge $PKG"
echo
echo "Transcrição na NPU (opcional, pacote separado): packaging/build-whisper-openvino.sh e"
echo "packaging/build-deb-npu.sh geram dist/whats-go-npu_${VERSION}_${ARCH}.deb"
