#!/usr/bin/env bash
# Gera em dist/ o pacote .rpm do modelo de transcrição, com os mesmos arquivos do .deb.
# Antes: packaging/build-deb-modelo.sh. Precisa do rpmbuild (no Ubuntu: sudo apt install rpm).
# Uso: packaging/build-rpm-modelo.sh
set -euo pipefail
cd "$(dirname "$0")/.."

VERSION="${VERSION_MODELO:-1.0}"
PKG="whats-go-modelo"
DEB="$PWD/dist/${PKG}_${VERSION}_all.deb"
[[ -f $DEB ]] || { echo "falta $DEB (rode packaging/build-deb-modelo.sh)"; exit 1; }
TOP="$(mktemp -d -p "$PWD/build")" # no disco: /tmp costuma ficar na memória
trap 'rm -rf "$TOP"' EXIT

# Sem Conflicts nem Obsoletes com o whats-go antigo, que trazia o modelo dentro: o arquivo é
# idêntico, e o rpm aceita dois donos para o mesmo arquivo e só o apaga quando o último sai.
# Obsoletes removeria o programa. Se o modelo mudar, acrescente "Conflicts: whats-go < 1.3.0".
cat > "$TOP/$PKG.spec" <<SPEC
%global __os_install_post %{nil}
Name: $PKG
Version: $VERSION
Release: 1
Summary: Modelo de transcrição de áudio do Whats-Go
License: MIT
URL: https://github.com/mazzottti/whats-go
BuildArch: noarch
Enhances: whats-go

%description
Modelo usado pelo Whats-Go para transcrever mensagens de voz neste
computador, sem enviar o áudio a nenhum serviço.

%install
mkdir -p %{buildroot}
dpkg-deb -x "$DEB" %{buildroot}

%files
/usr/share/whats-go
%doc /usr/share/doc/$PKG
SPEC

# zstd nível 3 com 1 thread: o modelo quase não comprime e nível alto gastaria GBs de memória.
rpmbuild -bb --quiet --target noarch --define "_topdir $TOP" --define "_tmppath $TOP" --define "_binary_payload w3T1.zstdio" "$TOP/$PKG.spec"
install -Dm644 "$TOP/RPMS/noarch/$PKG-$VERSION-1.noarch.rpm" "dist/$PKG-$VERSION-1.noarch.rpm"
echo ">> pronto: dist/$PKG-$VERSION-1.noarch.rpm"
