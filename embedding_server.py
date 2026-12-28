"""
BGE 本地 Embedding 服务
使用 ONNX Runtime 加载 bge-small-zh / bge-small-en 模型，
提供 OpenAI 兼容的 /v1/embeddings 接口供 Go 服务调用。

启动方式:
    python embedding_server.py

环境变量:
    BGE_MODELS_DIR  - 模型根目录 (默认 ../models)
    EMBEDDING_PORT  - 服务端口 (默认 8090)
"""

import json
import os
import sys
import time
from pathlib import Path

import numpy as np
import onnxruntime as ort
import uvicorn
from fastapi import FastAPI
from pydantic import BaseModel
from tokenizers import Tokenizer

# ======================== 配置 ========================

MODELS_DIR = Path(os.environ.get("BGE_MODELS_DIR", str(Path(__file__).parent / "models")))
PORT = int(os.environ.get("EMBEDDING_PORT", "8090"))

# ======================== 模型加载 ========================

class BGEModel:
    """单个 BGE ONNX 模型封装"""

    def __init__(self, model_dir: Path):
        self.name = model_dir.name
        model_path = model_dir / "onnx" / "model.onnx"
        tokenizer_path = model_dir / "tokenizer.json"

        if not model_path.exists():
            raise FileNotFoundError(f"ONNX 模型不存在: {model_path}")
        if not tokenizer_path.exists():
            raise FileNotFoundError(f"tokenizer.json 不存在: {tokenizer_path}")

        # 加载 tokenizer 和 ONNX session
        self.tokenizer = Tokenizer.from_file(str(tokenizer_path))
        self.tokenizer.enable_truncation(max_length=512)

        sess_opts = ort.SessionOptions()
        sess_opts.intra_op_num_threads = 2
        sess_opts.inter_op_num_threads = 2
        self.session = ort.InferenceSession(str(model_path), sess_options=sess_opts)

        # 获取输出维度
        out_shape = self.session.get_outputs()[0].shape
        self.dim = out_shape[2] if len(out_shape) == 3 else out_shape[1]
        print(f"  ✓ {self.name}: dim={self.dim}, tokenizer loaded")

    # 单批最大编码条数：临时向量化 / 批量向量化必须分批，单批不超过该值，
    # 防止一次性把大批文本 padding 到最长序列后推理导致内存暴涨。
    MAX_ENCODE_BATCH = 100

    def encode(self, texts: list[str]) -> list[list[float]]:
        """批量编码文本为 embedding 向量。

        不再一次性处理全部文本，而是按 MAX_ENCODE_BATCH 分批：
        每批独立 padding 到本批最长序列并推理，结果顺序拼接返回。
        这能避免一次性把超大 batch padding 到全局最长序列，从而拉爆内存。
        """
        if not texts:
            return []

        all_vecs: list[list[float]] = []
        batch_size = self.MAX_ENCODE_BATCH

        # 分批：每批最多 MAX_ENCODE_BATCH 条，独立 padding / 推理
        for start in range(0, len(texts), batch_size):
            batch_texts = texts[start:start + batch_size]

            # 先禁用 padding 获取实际 token 长度，再按本批最长序列 padding
            self.tokenizer.no_padding()
            pre = self.tokenizer.encode_batch(batch_texts)
            max_len = max(len(e.ids) for e in pre)
            self.tokenizer.enable_padding(length=max_len)

            # tokenize（带 padding）
            encoded = self.tokenizer.encode_batch(batch_texts)
            input_ids = np.array([e.ids for e in encoded], dtype=np.int64)
            attention_mask = np.array([e.attention_mask for e in encoded], dtype=np.int64)
            token_type_ids = np.array([e.type_ids for e in encoded], dtype=np.int64)

            # 推理
            outputs = self.session.run(
                None,
                {
                    "input_ids": input_ids,
                    "attention_mask": attention_mask,
                    "token_type_ids": token_type_ids,
                },
            )
            last_hidden = outputs[0]  # [batch, seq_len, dim]

            # Mean pooling + L2 normalize
            mask_expanded = attention_mask[:, :, np.newaxis].astype(np.float32)
            sum_embeddings = (last_hidden * mask_expanded).sum(axis=1)
            sum_mask = mask_expanded.sum(axis=1).clip(min=1e-9)
            mean_embeddings = sum_embeddings / sum_mask

            # L2 归一化
            norms = np.linalg.norm(mean_embeddings, axis=1, keepdims=True)
            norms = norms.clip(min=1e-9)
            normalized = mean_embeddings / norms

            all_vecs.extend(normalized.tolist())

        return all_vecs


# ======================== 服务 ========================

models: dict[str, BGEModel] = {}

def load_models():
    """扫描模型目录，加载所有可用的 BGE 模型"""
    if not MODELS_DIR.exists():
        print(f"⚠ 模型目录不存在: {MODELS_DIR}")
        return

    for d in sorted(MODELS_DIR.iterdir()):
        if not d.is_dir():
            continue
        onnx_path = d / "onnx" / "model.onnx"
        if not onnx_path.exists():
            continue
        try:
            m = BGEModel(d)
            models[m.name] = m
        except Exception as e:
            print(f"  ✗ {d.name}: 加载失败 - {e}")

app = FastAPI(title="BGE Embedding Server")

class EmbeddingRequest(BaseModel):
    model: str = ""
    input: list[str] = []

class EmbeddingResponse(BaseModel):
    data: list[dict]
    model: str
    usage: dict

@app.post("/v1/embeddings")
async def embeddings(req: EmbeddingRequest):
    """OpenAI 兼容的 embeddings 接口"""
    # 选择模型: 优先精确匹配名称，否则选第一个可用的
    model = None
    if req.model and req.model in models:
        model = models[req.model]
    elif models:
        # 根据请求的 model 名称做模糊匹配
        for name, m in models.items():
            if req.model and req.model in name:
                model = m
                break
        if model is None:
            model = next(iter(models.values()))

    if model is None:
        return EmbeddingResponse(data=[], model=req.model, usage={"total_tokens": 0})

    t0 = time.time()
    vectors = model.encode(req.input)
    elapsed = time.time() - t0

    data = []
    for i, vec in enumerate(vectors):
        data.append({"embedding": vec, "index": i, "object": "embedding"})

    total_chars = sum(len(t) for t in req.input)
    print(f"  [{model.name}] {len(req.input)} texts, {total_chars} chars, {elapsed:.3f}s")

    return EmbeddingResponse(
        data=data,
        model=model.name,
        usage={"prompt_tokens": total_chars, "total_tokens": total_chars},
    )

@app.get("/health")
async def health():
    return {
        "status": "ok",
        "models": {name: {"dim": m.dim} for name, m in models.items()},
    }

@app.get("/")
async def root():
    return {"service": "BGE Embedding Server", "models": list(models.keys())}


if __name__ == "__main__":
    print(f"[Embedding] 模型目录: {MODELS_DIR}")
    load_models()
    if not models:
        print("⚠ 未找到任何 BGE 模型，服务仍可启动但无法生成 embedding")
    print(f"[Embedding] 启动服务 http://localhost:{PORT}")
    uvicorn.run(app, host="0.0.0.0", port=PORT, log_level="info")