from __future__ import annotations

import importlib
import io
import json
import math

import pytest
from PIL import Image

import active_learning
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


def test_glossary_ignores_non_ascii_case_folds() -> None:
    # The long s (U+017F) case-folds to "s" under re.IGNORECASE; it must pass through, not KeyError.
    assert normalize_kenyan_lexemes("\u017fhamba yangu") == "\u017fhamba yangu"


def test_glossary_keeps_unicode_word_boundaries() -> None:
    # "doh" is a glossary key; it must not be glossed inside the longer Unicode word "Dohány".
    assert normalize_kenyan_lexemes("Doh\u00e1ny ilikuwa DOH") == "Doh\u00e1ny ilikuwa DOH (money)"


def test_pdf_editor_in_a_later_revision_is_flagged() -> None:
    from ocr_forensics import _pdf_forensics

    pdf = (
        b"%PDF-1.7\n1 0 obj << /Producer (HP Scanjet Pro) /CreationDate (D:20260101120000) >> endobj\n"
        b"%%EOF\n"
        b"2 0 obj << /Producer (Adobe Photoshop 2026) /ModDate (D:20260301090000) >> endobj\n"
        b"%%EOF\n"
    )
    risk, flags = _pdf_forensics(pdf)
    assert "PDF_PRODUCER_EDITOR:PHOTOSHOP" in flags
    assert "PDF_INCREMENTAL_SAVES:1" in flags
    assert "PDF_MODIFIED_AFTER_CREATION" in flags
    assert risk >= 0.85


@pytest.mark.parametrize("missing", ["det/inference.pdmodel", "rec/inference.pdiparams", "cls/inference.pdmodel"])
def test_ocr_load_refuses_incomplete_models_before_constructing_paddle(tmp_path, missing) -> None:
    from ocr_forensics import PADDLE_MODEL_FILES, PADDLE_MODEL_PARTS, missing_paddle_files

    base = tmp_path / "paddleocr"
    for part in PADDLE_MODEL_PARTS:
        (base / part).mkdir(parents=True)
        for name in PADDLE_MODEL_FILES:
            (base / part / name).write_bytes(b"weights")
    assert missing_paddle_files(base) == []
    (base / missing).unlink()

    with pytest.raises(ModelUnavailable) as exc_info:
        OcrEngine(tmp_path).load()
    assert exc_info.value.code == "ERR_OCR_MODELS_MISSING"


def test_ocr_load_refuses_without_a_models_dir() -> None:
    with pytest.raises(ModelUnavailable) as exc_info:
        OcrEngine().load()
    assert exc_info.value.code == "ERR_OCR_MODELS_MISSING"


def test_readback_failure_preserves_the_transcript(monkeypatch) -> None:
    from stt_tts_pipeline import VoiceEngine

    engine = VoiceEngine(VoiceSettings())
    segment = type("Seg", (), {"text": "Wakili alikula mbesha", "avg_logprob": -0.1, "end": 1.0, "start": 0.0})()
    info = type("Info", (), {"language": "sw"})()
    engine._whisper = type("W", (), {"transcribe": lambda self, *a, **k: ([segment], info)})()

    def boom(text, language):
        raise RuntimeError("piper crashed")

    monkeypatch.setattr(engine, "synthesize_readback", boom)
    monkeypatch.setattr(
        "stt_tts_pipeline.decode_audio_bounded",
        lambda data, max_seconds: [0.0] * 16_000,
    )

    result = engine.transcribe(b"audio", "sw")
    assert result.raw_transcript == "Wakili alikula mbesha"
    assert result.readback_wav_bytes is None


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


def test_override_recorder_deduplicates_redelivery_by_identity(tmp_path) -> None:
    payload = json.dumps(
        {
            "job_id": "job-79",
            "override_id": "ovr-1",
            "complaint_id": "ACC/2026/00417",
            "allegation_index": 0,
            "overrider_sub": "counsel-kamau",
            "predicted_code": "FAILURE_TO_ACCOUNT",
            "final_code": "WITHHOLDING_FUNDS",
        }
    ).encode()
    record = parse_override_event(payload)
    path = tmp_path / "overrides.jsonl"
    recorder = GoldStandardRecorder(path)

    assert recorder.record(record, record.identity) is True
    assert recorder.record(record, record.identity) is True

    lines = path.read_text(encoding="utf-8").splitlines()
    assert len(lines) == 1
    assert json.loads(lines[0])["override_id"] == "ovr-1"


def test_override_recorder_keeps_distinct_overrides_of_one_job(tmp_path) -> None:
    base = {
        "job_id": "job-80",
        "complaint_id": "ACC/2026/00417",
        "predicted_code": "FAILURE_TO_ACCOUNT",
        "final_code": "WITHHOLDING_FUNDS",
    }
    path = tmp_path / "overrides.jsonl"
    recorder = GoldStandardRecorder(path)
    for index, override_id in ((0, "ovr-1"), (1, "ovr-2")):
        payload = json.dumps(
            {**base, "override_id": override_id, "allegation_index": index}
        ).encode()
        record = parse_override_event(payload)
        assert recorder.record(record, record.identity) is True

    assert len(path.read_text(encoding="utf-8").splitlines()) == 2


def test_override_recorder_rolls_back_a_partial_append(tmp_path, monkeypatch) -> None:
    record = parse_override_event(json.dumps({"job_id": "job-81", "final_code": "WITHHOLDING_FUNDS"}).encode())
    path = tmp_path / "overrides.jsonl"
    recorder = GoldStandardRecorder(path)
    real_write = active_learning.os.write
    calls = {"n": 0}

    def flaky_write(fd: int, data) -> int:
        if calls["n"] == 0:
            calls["n"] += 1
            real_write(fd, bytes(data[:10]))
            raise OSError(28, "disk full")
        return real_write(fd, data)

    monkeypatch.setattr(active_learning.os, "write", flaky_write)

    assert recorder.record(record) is False
    assert path.stat().st_size == 0
    assert recorder.record(record) is True
    assert len(path.read_text(encoding="utf-8").splitlines()) == 1


def test_failed_rotation_never_truncates_the_existing_log(tmp_path, monkeypatch) -> None:
    path = tmp_path / "overrides.jsonl"
    existing = b'{"identity":"old","final_code":"WITHHOLDING_FUNDS"}\n'
    path.write_bytes(existing)
    recorder = GoldStandardRecorder(path, max_bytes=len(existing) + 1)
    record = parse_override_event(json.dumps({"job_id": "job-83", "final_code": "WITHHOLDING_FUNDS"}).encode())

    def refuse_rotation(src, dst) -> None:
        raise OSError(30, "read-only file system")

    monkeypatch.setattr(active_learning.os, "replace", refuse_rotation)

    assert recorder.record(record) is False
    assert path.read_bytes() == existing


@pytest.mark.parametrize("rotate", [False, True])
def test_override_recorder_retries_failed_directory_sync(tmp_path, monkeypatch, rotate) -> None:
    path = tmp_path / "overrides.jsonl"
    existing = b'{"identity":"old","final_code":"WITHHOLDING_FUNDS"}\n'
    if rotate:
        path.write_bytes(existing)
    recorder = GoldStandardRecorder(path, max_bytes=len(existing) + 1)
    record = parse_override_event(json.dumps({"job_id": "job-84", "final_code": "WITHHOLDING_FUNDS"}).encode())

    def refuse_parent_sync(directory) -> None:
        if directory == tmp_path:
            assert path.exists()
            if rotate:
                assert path.with_suffix(".jsonl.1").read_bytes() == existing
            raise OSError(5, "sync failed")

    with monkeypatch.context() as failure:
        failure.setattr(active_learning, "fsync_directory", refuse_parent_sync)
        assert recorder.record(record) is False
        assert recorder.record(record) is False

    assert recorder.record(record) is True
    assert recorder.record(record) is True
    assert len(path.read_bytes().splitlines()) == 1
    if rotate:
        assert path.with_suffix(".jsonl.1").read_bytes() == existing


def test_override_recorder_isolates_a_torn_trailing_line(tmp_path) -> None:
    path = tmp_path / "overrides.jsonl"
    path.write_bytes(b'{"identity":"old","final_code":"WITHHOLDING_FUNDS"}\n{"identity":')
    recorder = GoldStandardRecorder(path)
    record = parse_override_event(json.dumps({"job_id": "job-82", "final_code": "WITHHOLDING_FUNDS"}).encode())

    assert recorder.record(record) is True

    lines = path.read_text(encoding="utf-8").splitlines()
    assert json.loads(lines[0])["identity"] == "old"
    assert json.loads(lines[-1])["job_id"] == "job-82"


def test_airgap_blocks_database_drivers() -> None:
    airgap.enforce()
    with pytest.raises(airgap.ZeroDBViolation):
        importlib.import_module("psycopg")
