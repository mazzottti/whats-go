#!/usr/bin/env bash
# Compila o whisper.cpp (CPU, Release, libs estáticas) e copia o binário para build/whisper/whisper-cli.
# Uso: scripts/build-whisper.sh [tag]   (padrão: WHISPER_TAG ou v1.9.6)
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
TAG="${1:-${WHISPER_TAG:-v1.9.6}}"
SRC="$ROOT/third_party/whisper.cpp"
OUT="$ROOT/build/whisper"
JOBS="${JOBS:-$(nproc)}"

if [ ! -d "$SRC/.git" ]; then
    mkdir -p "$ROOT/third_party"
    git clone --depth 1 --branch "$TAG" https://github.com/ggml-org/whisper.cpp "$SRC"
else
    git -C "$SRC" fetch --depth 1 origin tag "$TAG"
    git -C "$SRC" checkout -q "$TAG"
fi

# GGML_NATIVE=OFF: binário portátil (não usa só as instruções desta CPU);
# as variantes de CPU ficam embutidas via GGML_CPU_ALL_VARIANTS só com libs dinâmicas,
# então aqui fixamos um alvo x86-64 razoável (AVX2/FMA/F16C), presente em CPUs desde ~2013.
# GGML_OPENMP=OFF: usa o pool de threads do próprio ggml, sem depender de libgomp.
cmake -S "$SRC" -B "$SRC/build" \
    -DCMAKE_BUILD_TYPE=Release \
    -DBUILD_SHARED_LIBS=OFF \
    -DGGML_NATIVE=OFF \
    -DGGML_AVX=ON -DGGML_AVX2=ON -DGGML_FMA=ON -DGGML_F16C=ON -DGGML_BMI2=ON \
    -DGGML_CUDA=OFF -DGGML_VULKAN=OFF -DGGML_METAL=OFF -DGGML_OPENMP=OFF \
    -DWHISPER_BUILD_TESTS=OFF -DWHISPER_BUILD_SERVER=OFF \
    -DWHISPER_SDL2=OFF -DWHISPER_CURL=OFF

cmake --build "$SRC/build" --config Release -j "$JOBS" --target whisper-cli

mkdir -p "$OUT"
install -m 0755 "$SRC/build/bin/whisper-cli" "$OUT/whisper-cli"
strip "$OUT/whisper-cli" || true
echo "ok: $OUT/whisper-cli"
ldd "$OUT/whisper-cli" || true
