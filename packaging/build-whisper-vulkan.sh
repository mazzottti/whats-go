#!/usr/bin/env bash
# Compila o whisper.cpp com Vulkan (placa de vídeo) e grava build/whisper/whisper-cli-vulkan.
# O app tenta esse binário primeiro e cai para o build/whisper/whisper-cli (CPU) se ele falhar.
# Uso: packaging/build-whisper-vulkan.sh      (fonte em third_party/whisper.cpp, de scripts/build-whisper.sh)
#
# Não precisa de sudo: se glslc/SPIRV-Headers não estiverem instalados, baixa os .deb com
# `apt-get download` e extrai em build/whisper/sdk/shaderc (nada é instalado no sistema).
# Precisa de libvulkan-dev (cabeçalhos + libvulkan.so); se faltar, também é extraído localmente.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
SRC="$ROOT/third_party/whisper.cpp"
W="$ROOT/build/whisper"
SDK="$W/sdk/shaderc"
BUILD="$W/b-vulkan"
JOBS="${JOBS:-4}" # a máquina tem pouca RAM livre: compilar o ggml-vulkan com -j alto estoura

[[ -d "$SRC" ]] || { echo "falta $SRC (rode scripts/build-whisper.sh antes)"; exit 1; }
mkdir -p "$W/sdk/bin" "$W/dl/debs"

need_debs=()
command -v glslc >/dev/null || need_debs+=(glslc libshaderc1)
[[ -f /usr/include/spirv/unified1/spirv.hpp ]] || need_debs+=(spirv-headers)
[[ -f /usr/include/vulkan/vulkan.h && -e /usr/lib/x86_64-linux-gnu/libvulkan.so ]] || need_debs+=(libvulkan-dev)
if ((${#need_debs[@]})); then
  echo ">> baixando sem instalar: ${need_debs[*]}"
  (cd "$W/dl/debs" && apt-get download "${need_debs[@]}")
  for d in "$W"/dl/debs/*.deb; do dpkg -x "$d" "$SDK"; done
fi

GLSLC="$(command -v glslc || true)"
if [[ -z "$GLSLC" ]]; then
  GLSLC="$W/sdk/bin/glslc"
  cat >"$GLSLC" <<EOF
#!/bin/sh
LD_LIBRARY_PATH="$SDK/usr/lib/x86_64-linux-gnu" exec "$SDK/usr/bin/glslc" "\$@"
EOF
  chmod +x "$GLSLC"
fi

# Mesmas opções de CPU do scripts/build-whisper.sh (binário portátil, sem OpenMP) + Vulkan.
# libvulkan.so.1 fica dinâmica (vem com o libgtk-4-1); os shaders vão embutidos no binário.
cmake -S "$SRC" -B "$BUILD" \
  -DCMAKE_BUILD_TYPE=Release -DBUILD_SHARED_LIBS=OFF \
  -DCMAKE_PREFIX_PATH="$SDK/usr" -DCMAKE_CXX_FLAGS="-isystem $SDK/usr/include" \
  -DCMAKE_LIBRARY_PATH="$SDK/usr/lib/x86_64-linux-gnu" \
  -DGGML_NATIVE=OFF -DGGML_AVX=ON -DGGML_AVX2=ON -DGGML_FMA=ON -DGGML_F16C=ON -DGGML_BMI2=ON \
  -DGGML_VULKAN=ON -DVulkan_GLSLC_EXECUTABLE="$GLSLC" \
  -DGGML_CUDA=OFF -DGGML_METAL=OFF -DGGML_OPENMP=OFF \
  -DWHISPER_BUILD_TESTS=OFF -DWHISPER_BUILD_SERVER=OFF -DWHISPER_SDL2=OFF -DWHISPER_CURL=OFF
cmake --build "$BUILD" --config Release -j "$JOBS" --target whisper-cli

install -m 0755 "$BUILD/bin/whisper-cli" "$W/whisper-cli-vulkan"
strip "$W/whisper-cli-vulkan" || true
echo "ok: $W/whisper-cli-vulkan"
ldd "$W/whisper-cli-vulkan" || true
