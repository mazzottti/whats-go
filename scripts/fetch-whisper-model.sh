#!/usr/bin/env bash
# Baixa um modelo ggml do whisper.cpp (Hugging Face) para build/whisper/models/.
# Uso: scripts/fetch-whisper-model.sh [nome]   ex.: medium-q5_0 (padrão), small-q5_1, small, base
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
NAME="${1:-medium-q5_0}"
DIR="${MODELS_DIR:-$ROOT/build/whisper/models}"
FILE="ggml-$NAME.bin"
URL="https://huggingface.co/ggerganov/whisper.cpp/resolve/main/$FILE"

mkdir -p "$DIR"
if [ -s "$DIR/$FILE" ]; then
    echo "já existe: $DIR/$FILE"
    exit 0
fi
# Baixa para arquivo temporário e só renomeia no fim (download interrompido não deixa lixo válido).
curl -fL --retry 3 -o "$DIR/$FILE.part" "$URL"
mv "$DIR/$FILE.part" "$DIR/$FILE"
ls -lh "$DIR/$FILE"
