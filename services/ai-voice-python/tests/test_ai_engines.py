from __future__ import annotations

import importlib
import io
import json
import math

import pytest
from PIL import Image

import airgap
from active_learning import (
    GoldStandardRecorder,
    evaluate_ai_extraction_quality,
    parse_override_event,
)
from contracts import ModelUnavailable
from ocr_forensics import OcrEngine, extract_payment_facts
from semantic_embedder import (
    BGE_M3_DIM,
    HASH_MODEL_ID,
    Embedding,
    SemanticEmbedder,
)
from soppec_classifier import PROTOTYPES, SoppecClassifier
from stt_tts_pipeline import VoiceSettings, normalize_kenyan_lexemes


def test_sheng_legal_normalization() -> None:
    raw = "Wakili alikula mbesha ya ploti Ruiru na amehepa"
    norm = normalize_kenyan_lexemes(raw)
    for gloss in ("advocate", "misappropriated", "plot of land", "absconded"):
        assert gloss in norm.lower()


def test_whisper_model_path_env_wins_over_size(monkeypatch) -> None:
    # scripts/bootstrap_models.sh writes a flat directory; WHISPER_MODEL_PATH must take precedence
    # so faster-whisper loads it via its os.path.isdir branch instead of resolving the HF cache.
    monkeypatch.setenv("WHISPER_MODEL_PATH", "/models/faster-whisper-large-v3-turbo")
    monkeypatch.setenv("WHISPER_MODEL_SIZE", "small")
    assert VoiceSettings().whisper_model == "/models/faster-whisper-large-v3-turbo"


def test_whisper_model_defaults_to_the_chartered_turbo(monkeypatch) -> None:
    monkeypatch.delenv("WHISPER_MODEL_PATH", raising=False)
    monkeypatch.delenv("WHISPER_MODEL_SIZE", raising=False)
    assert VoiceSettings().whisper_model == "large-v3-turbo"


def test_mpesa_fact_extraction_is_exact_and_deduplicated() -> None:
    text = (
        "QK89X2M1LP Confirmed. Ksh150,000.00 sent to ADVOCATE CHAMBERS. "
        "QK89X2M1LP duplicate. KES 1,250.50 balance."
    )
    codes, amounts = extract_payment_facts(text)
    assert codes == ["QK89X2M1LP"]
    assert amounts == ["150000.00", "1250.50"]


def test_exif_editor_and_incremental_pdf_are_flagged_without_ocr() -> None:
    img = Image.new("RGB", (200, 120), color=(245, 245, 245))
    exif = img.getexif()
    exif[305] = "Adobe Photoshop 2026 (Windows)"
    buf = io.BytesIO()
    img.save(buf, format="JPEG", exif=exif)

    # No PaddleOCR weights in CI: the engine must still produce tamper evidence and say so.
    result = OcrEngine().inspect(buf.getvalue())
    assert result.tamper_risk_score >= 0.50
    assert any("EXIF_EDITING_SOFTWARE" in flag for flag in result.tamper_indicators)
    assert "OCR_ENGINE_UNAVAILABLE" in result.review_reasons
    assert result.extracted_text == ""


def test_hashed_projection_is_unit_norm_and_never_claims_bge(tmp_path) -> None:
    embedder = SemanticEmbedder(tmp_path, allow_fallback=True)
    emb = embedder.embed("The advocate withheld client settlement money")
    assert len(emb.vector) == BGE_M3_DIM
    assert emb.model_id == HASH_MODEL_ID
    assert math.isclose(math.sqrt(sum(x * x for x in emb.vector)), 1.0, abs_tol=1e-4)
    assert embedder.embed("").is_zero


def test_strict_embedder_refuses_the_fallback(tmp_path) -> None:
    embedder = SemanticEmbedder(tmp_path, allow_fallback=False)
    assert embedder.model_id == "unavailable"
    with pytest.raises(ModelUnavailable):
        embedder.embed("withheld money")


class _StubEmbedder:
    """One-hot vectors per SOPPEC prototype; makes the classifier test independent of CPUs."""

    model_id = "stub-onehot"

    def __init__(self) -> None:
        self._index = {code: i for i, code in enumerate(sorted(PROTOTYPES))}

    def _vector(self, text: str) -> list[float]:
        for code, texts in PROTOTYPES.items():
            if text in texts:
                vector = [0.0] * len(self._index)
                vector[self._index[code]] = 1.0
                return vector
        query = set(text.lower().split())
        scored = {
            code: max(len(query & set(prototype.lower().split())) for prototype in texts)
            for code, texts in PROTOTYPES.items()
        }
        best = max(scored, key=scored.get)
        vector = [0.0] * len(self._index)
        if scored[best]:
            vector[self._index[best]] = 1.0
        return vector

    def embed(self, text: str) -> Embedding:
        return Embedding(self._vector(text), self.model_id)

    def embed_many(self, texts: list[str]) -> list[Embedding]:
        return [self.embed(text) for text in texts]


def test_soppec_classifier_ranks_the_best_prototype_and_reports_margin() -> None:
    classifier = SoppecClassifier(_StubEmbedder())  # type: ignore[arg-type]
    suggestion = classifier.suggest_text(
        "The advocate withheld client settlement money and proceeds of sale for six months"
    )
    assert suggestion.suggested_code == "WITHHOLDING_FUNDS"
    assert suggestion.confidence >= 0.90
    assert suggestion.margin > 0.03
    assert suggestion.requires_review is False
    assert suggestion.candidates[0]["code"] == "WITHHOLDING_FUNDS"


def test_soppec_classifier_routes_ambiguous_text_to_a_human() -> None:
    classifier = SoppecClassifier(_StubEmbedder())  # type: ignore[arg-type]
    suggestion = classifier.suggest_text("xyzzy")
    assert suggestion.requires_review is True
    assert suggestion.margin < 0.03


def test_quality_gate_escalates_tamper_and_deduplicates_reasons() -> None:
    decision = evaluate_ai_extraction_quality(
        0.91,
        0.94,
        0.60,
        extra_reasons=["EMBEDDING_MODEL_UNAVAILABLE", "EMBEDDING_MODEL_UNAVAILABLE"],
    )
    assert decision.needs_human_verification is True
    assert decision.suggested_priority == "P0_FORENSIC_REVIEW"
    assert decision.review_reasons.count("EMBEDDING_MODEL_UNAVAILABLE") == 1


def test_override_event_is_parsed_without_ingesting_narrative(tmp_path) -> None:
    payload = json.dumps(
        {
            "job_id": "job-77",
            "helpform_id": "hf-77",
            "narrative_text": "Jane Wanjiku ID 12345678 phone 0712345678",
            "predicted_code": "FAILURE_TO_ACCOUNT",
            "final_code": "WITHHOLDING_FUNDS",
            "model_id": "BAAI/bge-m3",
            "confidence": 0.712,
            "margin": 0.041,
            "language": "en",
            "narrative_sha256": "b" * 64,
        }
    ).encode()
    record = parse_override_event(payload)
    assert record.final_code == "WITHHOLDING_FUNDS"
    assert not hasattr(record, "narrative_text")

    path = tmp_path / "overrides.jsonl"
    assert GoldStandardRecorder(path).record(record) is True
    contents = path.read_text(encoding="utf-8")
    assert "Jane Wanjiku" not in contents
    assert "0712345678" not in contents
    assert json.loads(contents.splitlines()[0])["final_code"] == "WITHHOLDING_FUNDS"


def test_override_event_rejects_non_canonical_codes() -> None:
    payload = json.dumps({"job_id": "job-78", "final_code": "MADE_UP_CODE"}).encode()
    with pytest.raises(ValueError):
        parse_override_event(payload)


def test_airgap_blocks_database_drivers() -> None:
    airgap.enforce()
    with pytest.raises(airgap.ZeroDBViolation):
        importlib.import_module("psycopg")
