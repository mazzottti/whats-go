#!/usr/bin/env bash
# Gera o pacote .rpm (Fedora) em dist/ com os mesmos arquivos do .deb da mesma versão.
# Antes: packaging/build-deb.sh. Precisa do rpmbuild (no Ubuntu: sudo apt install rpm).
# Uso: packaging/build-rpm.sh
set -euo pipefail
cd "$(dirname "$0")/.."

VERSION="${VERSION:-1.3.0}"
PKG="whats-go"
DEB="$PWD/dist/${PKG}_${VERSION}_amd64.deb"
[[ -f $DEB ]] || { echo "falta $DEB (rode packaging/build-deb.sh)"; exit 1; }
TOP="$(mktemp -d -p "$PWD/build")" # no disco: /tmp costuma ficar na memória
trap 'rm -rf "$TOP"' EXIT

# As bibliotecas (GTK, libwebp, glibc) o rpmbuild descobre sozinho pelos binários; aqui entram só
# os programas que o app chama. Vulkan fica opcional: sem ele a transcrição usa o processador.
cat > "$TOP/$PKG.spec" <<SPEC
%global debug_package %{nil}
%global __os_install_post %{nil}
%global _build_id_links none
%global __requires_exclude ^libvulkan
%global __provides_exclude .*
Name: $PKG
Version: $VERSION
Release: 1
Summary: Whats-Go, cliente leve de WhatsApp para Linux
License: Apache-2.0
URL: https://github.com/mazzottti/whats-go
Requires: gtk4 >= 4.20, ca-certificates, /usr/bin/ffmpeg, /usr/bin/ffprobe, hicolor-icon-theme
Recommends: whats-go-modelo, rlottie, webp-pixbuf-loader, xdg-utils, gstreamer1-plugins-good, gstreamer1-plugin-libav
Recommends: pipewire-pulseaudio, vulkan-loader, mesa-vulkan-drivers

%description
Cliente nativo (Go + GTK 4) que fala direto com o WhatsApp como aparelho
vinculado, sem navegador embutido. Uso pessoal; não oficial.

%install
mkdir -p %{buildroot}
dpkg-deb -x "$DEB" %{buildroot}

%files
/usr/bin/$PKG
/usr/lib/$PKG
/usr/share/$PKG
/usr/share/applications/*.desktop
/usr/share/icons/hicolor/scalable/apps/*.svg
%doc /usr/share/doc/$PKG
SPEC

# zstd nível 3 com 1 thread: nível alto gastaria muita memória.
rpmbuild -bb --quiet --target x86_64 --define "_topdir $TOP" --define "_tmppath $TOP" --define "_binary_payload w3T1.zstdio" "$TOP/$PKG.spec"
install -Dm644 "$TOP/RPMS/x86_64/$PKG-$VERSION-1.x86_64.rpm" "dist/$PKG-$VERSION-1.x86_64.rpm"
echo ">> pronto: dist/$PKG-$VERSION-1.x86_64.rpm"
echo "Instalar:  sudo dnf install ./dist/$PKG-$VERSION-1.x86_64.rpm"
