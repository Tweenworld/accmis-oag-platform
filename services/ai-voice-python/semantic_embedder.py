"""R27 BAAI/BGE-M3 1024-dim embeddings for pgvector duplicate / syndicate clustering.

Every vector is tagged with the model that produced it (``model_id``). The hashed projection
fallback lives in a different vector space from BGE-M3; if its vectors were stored in
``help_forms.narrative_embedding`` they would silently corrupt the HNSW cosine clustering that
drives SYNDICATE_MASS_VICTIM dockets. Strict mode therefore refuses the fallback entirely and
core-go is expected to persist only vectors whose ``embedding_model_id`` is ``BAAI/bge-m3``.
"""

from __future__ import annotations

import hashlib
import math
import threading
from dataclasses import dataclass
from pathlib import Path
from typing import Any, Final

from contracts import ModelUnavailable

BGE_M3_DIM: Final[int] = 1024
BGE_M3_MODEL_ID: Final[str] = "BAAI/bge-m3"
HASH_MODEL_ID: Final[str] = "hash-projection-v1"
UNAVAILABLE_MODEL_ID: Final[str] = "unavailable"
MAX_EMBED_CHARS: Final[int] = 8_000  # bounds CPU time; BGE-M3 accepts 8192 tokens


@dataclass(frozen=True, slots=True)
class Embedding:
    vector: list[float]
    model_id: str

    @property
    def is_zero(self) -> bool:
        return not any(self.vector)


def _l2_normalize(vec: list[float]) -> list[float]:
    norm = math.sqrt(math.fsum(x * x for x in vec))
    if norm <= 1e-12:
        return [0.0] * len(vec)
    return [round(x / norm, 8) for x in vec]


def hashed_projection(text: str) -> list[float]:
    """Deterministic signed feature-hashing of unigrams + bigrams (development/CI only)."""
    vec = [0.0] * BGE_M3_DIM
    tokens = text.lower().split()
    for token in tokens + [f"{a}_{b}" for a, b in zip(tokens, tokens[1:])]:
        digest = hashlib.blake2b(token.encode("utf-8"), digest_size=8).digest()
        vec[int.from_bytes(digest[:4], "little") % BGE_M3_DIM] += 1.0 if digest[4] & 1 == 0 else -1.0
    return _l2_normalize(vec)


class SemanticEmbedder:
    def __init__(self, models_dir: Path, *, allow_fallback: bool = False) -> None:
        self.model_path = models_dir / "bge-m3"
        self.allow_fallback = allow_fallback
        self._model: Any = None
        self._lock = threading.Lock()
        self._load_lock = threading.Lock()

    @property
    def loaded(self) -> bool:
        return self._model is not None

    @property
    def available(self) -> bool:
        return self._model is not None or self.allow_fallback

    @property
    def model_id(self) -> str:
        if self._model is not None:
            return BGE_M3_MODEL_ID
        return HASH_MODEL_ID if self.allow_fallback else UNAVAILABLE_MODEL_ID

    def load(self) -> None:
        with self._load_lock:
            if self._model is not None:
                return
            if not self.model_path.is_dir():
                raise ModelUnavailable("ERR_EMBEDDING_MODELS_MISSING")
            try:
                from sentence_transformers import SentenceTransformer

                self._model = SentenceTransformer(
                    str(self.model_path),
                    device="cpu",
                    local_files_only=True,
                )
            except Exception as exc:  # noqa: BLE001 - missing weights must never reach the network
                raise ModelUnavailable("ERR_EMBEDDING_MODEL_UNAVAILABLE") from exc

    def _require_model_or_fallback(self) -> None:
        if self._model is None and not self.allow_fallback:
            raise ModelUnavailable("ERR_EMBEDDING_MODEL_UNAVAILABLE")

    def embed(self, text: str) -> Embedding:
        clean = " ".join(text.split())[:MAX_EMBED_CHARS]
        if not clean:
            return Embedding([0.0] * BGE_M3_DIM, self.model_id)
        self._require_model_or_fallback()
        if self._model is None:
            return Embedding(hashed_projection(clean), HASH_MODEL_ID)
        with self._lock:
            raw = self._model.encode(clean, normalize_embeddings=True)
        vec = [float(x) for x in raw.tolist()]
        if len(vec) != BGE_M3_DIM:
            raise ModelUnavailable(f"ERR_EMBEDDING_DIMENSION:{len(vec)}")
        return Embedding(_l2_normalize(vec), BGE_M3_MODEL_ID)

    def embed_many(self, texts: list[str]) -> list[Embedding]:
        self._require_model_or_fallback()
        if self._model is None:
            return [self.embed(t) for t in texts]
        clean = [" ".join(t.split())[:MAX_EMBED_CHARS] for t in texts]
        with self._lock:
            raw = self._model.encode(clean, normalize_embeddings=True, batch_size=16)
        return [
            Embedding(_l2_normalize([float(x) for x in row]), BGE_M3_MODEL_ID)
            for row in raw.tolist()
        ]
