#!/usr/bin/env bash
# Monta o componente NPU da transcrição em build/whisper/npu/ (usado por build-deb-npu.sh):
#   whisper-cli-openvino   whisper.cpp com o encoder no OpenVINO (RUNPATH $ORIGIN/lib)
#   lib/                   só o runtime do OpenVINO + frontend IR + plugin NPU (~28 MB)
#   models/                encoder do modelo convertido para IR FP16 (medium: ~614 MB)
#
# Sem sudo: o OpenVINO vem do arquivo oficial (storage.openvinotoolkit.org, sha256 conferido),
# a conversão roda num venv em build/whisper/venv. O compilador do modelo para a NPU NÃO vai
# no pacote: vem do driver (intel-driver-compiler-npu), que o usuário instala.
#
# Pesado (compilação + conversão com pico de ~3,5 GB): rode isolado, por exemplo
#   systemd-run --user --scope -q -p MemoryMax=4G -p MemorySwapMax=0 -- packaging/build-whisper-openvino.sh
# Uso: packaging/build-whisper-openvino.sh [modelo]   (padrão: medium; o ggml usado é ggml-medium-q5_0.bin)
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
SRC="$ROOT/third_party/whisper.cpp"
W="$ROOT/build/whisper"
JOBS="${JOBS:-4}"
MODEL="${1:-medium}"
GGML_BASE="${GGML_BASE:-ggml-medium-q5_0}" # nome do modelo ggml que o app usa (o encoder segue esse nome)

OV_VER=2026.3.1
OV_PKG=openvino_toolkit_ubuntu24_2026.3.1.22476.56d9685302d_x86_64 # a variante ubuntu24 traz o plugin NPU
OV_URL="https://storage.openvinotoolkit.org/repositories/openvino/packages/$OV_VER/linux/$OV_PKG.tgz"
OV="$W/sdk/openvino"

declare -A PT_SHA=(
  [medium]=345ae4da62f9b3d59415adc60127b97c714f32e89e936602e85993674d08dcb1
  [small]=9ecf779972d90ba49c06d968637d720dd632c55bbf19d441fb42bf17a411e794
)

[[ -d "$SRC" ]] || { echo "falta $SRC (rode scripts/build-whisper.sh antes)"; exit 1; }
mkdir -p "$W/dl/ov" "$W/dl/pt"

# 1. OpenVINO (só para compilar e para copiar as bibliotecas de runtime)
if [[ ! -f "$OV/setupvars.sh" ]]; then
  echo ">> baixando OpenVINO $OV_VER"
  (cd "$W/dl/ov" && curl -fsSLO "$OV_URL" && curl -fsSLO "$OV_URL.sha256" && sha256sum -c "$OV_PKG.tgz.sha256")
  rm -rf "$OV" && mkdir -p "$OV"
  tar xzf "$W/dl/ov/$OV_PKG.tgz" -C "$OV" --strip-components=1
fi

# 2. whisper-cli com OpenVINO (sem Vulkan: o decoder roda na CPU)
echo ">> compilando whisper-cli com OpenVINO"
(
  set +u; source "$OV/setupvars.sh" >/dev/null; set -u
  cmake -S "$SRC" -B "$W/b-npu" \
    -DCMAKE_BUILD_TYPE=Release -DBUILD_SHARED_LIBS=OFF -DCMAKE_SKIP_RPATH=ON \
    '-DCMAKE_EXE_LINKER_FLAGS=-Wl,-rpath,$ORIGIN/lib' \
    -DGGML_NATIVE=OFF -DGGML_AVX=ON -DGGML_AVX2=ON -DGGML_FMA=ON -DGGML_F16C=ON -DGGML_BMI2=ON \
    -DGGML_VULKAN=OFF -DGGML_CUDA=OFF -DGGML_METAL=OFF -DGGML_OPENMP=OFF -DWHISPER_OPENVINO=ON \
    -DWHISPER_BUILD_TESTS=OFF -DWHISPER_BUILD_SERVER=OFF -DWHISPER_SDL2=OFF -DWHISPER_CURL=OFF
  cmake --build "$W/b-npu" --config Release -j "$JOBS" --target whisper-cli
)

NPU="$W/npu"
mkdir -p "$NPU/lib" "$NPU/models"
install -m 0755 "$W/b-npu/bin/whisper-cli" "$NPU/whisper-cli-openvino"
strip "$NPU/whisper-cli-openvino" || true
L="$OV/runtime/lib/intel64"
rm -f "$NPU"/lib/*
cp -a "$L"/libopenvino.so.2631 "$L"/libopenvino.so.$OV_VER \
      "$L"/libopenvino_ir_frontend.so.2631 "$L"/libopenvino_ir_frontend.so.$OV_VER \
      "$L"/libopenvino_intel_npu_plugin.so "$NPU/lib/"
strip --strip-unneeded "$NPU"/lib/*.so* 2>/dev/null || true

# 3. Encoder em IR FP16
OUT="$NPU/models/$GGML_BASE-encoder-openvino.xml"
if [[ ! -s "$OUT" ]]; then
  PT="$W/dl/pt/$MODEL.pt"
  if [[ ! -s "$PT" ]]; then
    echo ">> baixando checkpoint $MODEL"
    curl -fL --retry 3 -o "$PT.part" "https://openaipublic.azureedge.net/main/whisper/models/${PT_SHA[$MODEL]}/$MODEL.pt"
    echo "${PT_SHA[$MODEL]}  $PT.part" | sha256sum -c
    mv "$PT.part" "$PT"
  fi
  if [[ ! -x "$W/venv/bin/python" ]]; then
    echo ">> criando venv da conversão"
    python3 -m venv --without-pip "$W/venv"
    python3 -m pip --python "$W/venv/bin/python" install -q pip
    "$W/venv/bin/pip" install -q torch --index-url https://download.pytorch.org/whl/cpu
    "$W/venv/bin/pip" install -q "openvino==$OV_VER" openai-whisper onnxscript onnx
  fi
  echo ">> convertendo o encoder (pico de ~3,5 GB de RAM)"
  "$W/venv/bin/python" -I "$ROOT/packaging/openvino-convert-encoder.py" "$PT" "$OUT"
fi

echo "ok: $NPU"
du -sh "$NPU"/*
ldd "$NPU/whisper-cli-openvino" | grep -E "openvino|not found" || true
