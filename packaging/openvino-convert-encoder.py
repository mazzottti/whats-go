# Converte o encoder de um checkpoint do Whisper (formato openai-whisper, .pt) para o IR do
# OpenVINO em FP16, para a transcrição na NPU (pacote opcional whats-go-npu).
#
# Adaptado de third_party/whisper.cpp/models/convert-whisper-to-openvino.py (v1.9.6): mesma
# exportação (encoder -> ONNX -> IR), mas monta só o encoder a partir do checkpoint (mmap),
# para caber em ~4 GB de RAM, e grava direto em FP16 (614 MB em vez de 1,2 GB no medium).
#
# Uso: python -I openvino-convert-encoder.py <checkpoint.pt> <saida.xml>
import gc
import os
import shutil
import sys

import openvino as ov
import torch
from openvino.frontend import FrontEndManager
from whisper.model import AudioEncoder, ModelDimensions

ckpt_path, out_xml = sys.argv[1], sys.argv[2]
ck = torch.load(ckpt_path, map_location="cpu", mmap=True, weights_only=True)
d = ModelDimensions(**ck["dims"])
enc = AudioEncoder(d.n_mels, d.n_audio_ctx, d.n_audio_state, d.n_audio_head, d.n_audio_layer)
sd = {k[len("encoder."):]: v.float() for k, v in ck["model_state_dict"].items() if k.startswith("encoder.")}
enc.load_state_dict(sd)
del ck, sd
gc.collect()
enc.eval()

tmp = os.path.join(os.path.dirname(os.path.abspath(out_xml)), "onnx_tmp")
os.makedirs(tmp, exist_ok=True)
onnx_path = os.path.join(tmp, "whisper_encoder.onnx")
with torch.no_grad():
    torch.onnx.export(enc, torch.zeros((1, d.n_mels, 3000)), onnx_path,
                      input_names=["mel"], output_names=["output_features"])
del enc
gc.collect()
fe = FrontEndManager().load_by_framework("onnx")
ov_model = fe.convert(fe.load(onnx_path))
ov.save_model(ov_model, out_xml, compress_to_fp16=True)
shutil.rmtree(tmp)
print("ok", out_xml)
