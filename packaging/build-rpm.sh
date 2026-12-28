#!/usr/bin/env bash
# Gera em dist/ os dois .rpm (Fedora), leve e completo, com os mesmos arquivos dos .deb da mesma versão.
# Antes: packaging/build-deb.sh. Precisa do rpmbuild (no Ubuntu: sudo apt install rpm).
# Uso: packaging/build-rpm.sh
set -euo pipefail
cd "$(dirname "$0")/.."

VERSION="${VERSION:-1.3.1}"
PKG="whats-go"
TOP="$(mktemp -d -p "$PWD/build")" # no disco: /tmp costuma ficar na memória
trap 'rm -rf "$TOP"' EXIT

# empacota NOME RELEASE [linhas a mais na especificação]: NOME é o do arquivo; o do pacote é whats-go
# nos dois, para que um substitua o outro.
empacota() {
  local deb="$PWD/dist/$1_${VERSION}_amd64.deb" rpm="dist/$1-$VERSION-1.x86_64.rpm"
  [[ -f $deb ]] || { echo "falta $deb (rode packaging/build-deb.sh)"; exit 1; }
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
Release: $2
Summary: Whats-Go, cliente leve de WhatsApp para Linux
License: Apache-2.0
URL: https://github.com/mazzottti/whats-go
Requires: gtk4 >= 4.20, ca-certificates, /usr/bin/ffmpeg, /usr/bin/ffprobe, hicolor-icon-theme
Requires(pre): coreutils
Recommends: rlottie, webp-pixbuf-loader, xdg-utils, gstreamer1-plugins-good, gstreamer1-plugin-libav
Recommends: pipewire-pulseaudio, vulkan-loader, mesa-vulkan-drivers
${3:-}

%description
Cliente nativo (Go + GTK 4) que fala direto com o WhatsApp como aparelho
vinculado, sem navegador embutido. Uso pessoal; não oficial.

%install
mkdir -p %{buildroot}
dpkg-deb -x "$deb" %{buildroot}

%files
/usr/bin/$PKG
/usr/lib/$PKG
/usr/share/$PKG
/usr/share/applications/*.desktop
/usr/share/icons/hicolor/scalable/apps/*.svg
%doc /usr/share/doc/$PKG

%postun
[ "\$1" != 0 ] || rm -rf /var/lib/$PKG || :
SPEC

  # zstd nível 3 com 1 thread: nível alto gastaria muita memória.
  rpmbuild -bb --quiet --target x86_64 --define "_topdir $TOP" --define "_tmppath $TOP" --define "_binary_payload w3T1.zstdio" "$TOP/$PKG.spec"
  mv "$TOP/RPMS/x86_64/$PKG-$VERSION-$2.x86_64.rpm" "$rpm"
  echo ">> pronto: $rpm"
}

empacota "$PKG" 1 "
%pre
$(sed 's/%/%%/g' packaging/preinst.sh)"
# A release diferente é para o dnf: com a mesma, ele diria que o pacote já está instalado a quem
# troca o leve pelo completo da mesma versão. O whats-go-modelo da 1.3.0 tem o mesmo arquivo do
# modelo: o completo toma o lugar dele. No %post, apaga a cópia de /var/lib, que ficou repetida.
empacota "$PKG-completo" 1.completo "Obsoletes: whats-go-modelo < 2

%post
rm -f /var/lib/$PKG/models/ggml-medium-q5_0.bin"
echo "Instalar:  sudo dnf install ./dist/$PKG-completo-$VERSION-1.x86_64.rpm   (ou $PKG-$VERSION-1, sem o modelo)"
