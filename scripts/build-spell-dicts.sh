#!/usr/bin/env bash
# Gera os índices do corretor ortográfico em build/spell/ (pt_BR.fst e en_US.fst) a partir dos
# dicionários do Hunspell instalados nesta máquina de build (pacotes hunspell-pt-br e
# hunspell-en-us). Só a máquina de build precisa deles; o app usa apenas os .fst.
# Junto vão as licenças dos dicionários e um FONTES.txt com a origem e a versão.
# Uso: scripts/build-spell-dicts.sh   (precisa de ~1,3 GB de memória para o pt_BR)
set -euo pipefail
cd "$(dirname "$0")/.."

SRC="${HUNSPELL_DIR:-/usr/share/hunspell}"
OUT="build/spell"
mkdir -p "$OUT"
go run ./scripts/spelldict -src "$SRC" -out "$OUT" pt_BR en_US

: > "$OUT/FONTES.txt"
for p in pt-br:pt_BR en-us:en_US; do
  pkg="hunspell-${p%%:*}" lang="${p##*:}"
  ver="$(dpkg-query -W -f='${Version}' "$pkg" 2>/dev/null || echo desconhecida)"
  cp "/usr/share/doc/$pkg/copyright" "$OUT/$lang.copyright"
  echo "$lang.fst: gerado de $SRC/$lang.aff e $lang.dic (pacote Debian/Ubuntu $pkg $ver); licença em $lang.copyright" >> "$OUT/FONTES.txt"
done
ls -l "$OUT"
