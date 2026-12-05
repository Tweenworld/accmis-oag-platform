"""R44 active-learning loop: quality gating plus the anonymised override gold-standard log.

The AI worker has no database credentials (KDPA 2019 s.48), so it cannot read ``help_forms`` or
write the training table itself. Core-go therefore publishes ``accmis.ai.override_recorded`` when
a State Counsel overrides an AI-suggested SOPPEC code. This module validates that event and keeps
an append-only local copy for the quarterly on-premise tuning run.

Privacy rule: the event must never carry narrative text. Only a SHA-256 of the narrative, the
codes, the model id and the confidence/margin are retained, which is enough to build a labelled
pair without putting complainant facts into a training file.
"""

from __future__ import annotations

import json
import os
import re
import threading
import time
from dataclasses import dataclass, field
from pathlib import Path
from typing import Any, Final, Sequence

from soppec_classifier import CANONICAL_SOPPEC_CODES, SYSTEM_ONLY_CODES

REVIEW_CONFIDENCE_CUTOFF: Final[float] = 0.78
TAMPER_ALERT_CUTOFF: Final[float] = 0.50
MAX_OVERRIDE_BYTES: Final[int] = 64 * 1024
DEFAULT_GOLD_STANDARD_MAX_BYTES: Final[int] = 8 * 1024 * 1024

_ID_RE: Final[re.Pattern[str]] = re.compile(r"^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$")
_SHA256_RE: Final[re.Pattern[str]] = re.compile(r"^[0-9a-f]{64}$")
_MODEL_ID_RE: Final[re.Pattern[str]] = re.compile(r"^[A-Za-z0-9][A-Za-z0-9._/-]{0,127}$")
_LANG_RE: Final[re.Pattern[str]] = re.compile(r"^[a-z]{2}$")


def _order_preserving_unique(values: Sequence[str]) -> list[str]:
    seen: set[str] = set()
    ordered: list[str] = []
    for value in values:
        if value and value not in seen:
            seen.add(value)
            ordered.append(value)
    return ordered


@dataclass(frozen=True, slots=True)
class ActiveLearningDecision:
    needs_human_verification: bool
    review_reasons: list[str]
    suggested_priority: str


def evaluate_ai_extraction_quality(
    stt_confidence: float | None,
    ocr_confidence: float | None,
    tamper_risk_score: float,
    *,
    extra_reasons: Sequence[str] = (),
) -> ActiveLearningDecision:
    reasons: list[str] = []

    if stt_confidence is not None and stt_confidence < REVIEW_CONFIDENCE_CUTOFF:
        reasons.append(f"LOW_STT_CONFIDENCE:{stt_confidence:.2f}")

    if ocr_confidence is not None and ocr_confidence < REVIEW_CONFIDENCE_CUTOFF:
        reasons.append(f"LOW_OCR_CONFIDENCE:{ocr_confidence:.2f}")

    if tamper_risk_score >= TAMPER_ALERT_CUTOFF:
        reasons.append(f"HIGH_RECEIPT_TAMPER_RISK:{tamper_risk_score:.2f}")

    reasons.extend(extra_reasons)
    reasons = _order_preserving_unique(reasons)
    priority = (
        "P0_FORENSIC_REVIEW"
        if tamper_risk_score >= TAMPER_ALERT_CUTOFF
        else ("P1_CLERK_VERIFICATION" if reasons else "AUTO_ACCEPTED")
    )

    return ActiveLearningDecision(
        needs_human_verification=bool(reasons),
        review_reasons=reasons,
        suggested_priority=priority,
    )


@dataclass(frozen=True, slots=True)
class OverrideRecord:
    job_id: str
    helpform_id: str | None
    predicted_code: str | None
    final_code: str
    model_id: str | None
    confidence: float | None
    margin: float | None
    language: str | None
    narrative_sha256: str | None

    def as_dict(self, *, recorded_at: str) -> dict[str, Any]:
        return {
            "schema": "accmis.ai.gold.v1",
            "recorded_at": recorded_at,
            "job_id": self.job_id,
            "helpform_id": self.helpform_id,
            "predicted_code": self.predicted_code,
            "final_code": self.final_code,
            "model_id": self.model_id,
            "confidence": self.confidence,
            "margin": self.margin,
            "language": self.language,
            "narrative_sha256": self.narrative_sha256,
        }


def _optional_string(payload: dict[str, Any], key: str, pattern: re.Pattern[str]) -> str | None:
    value = payload.get(key)
    if value is None:
        return None
    if not isinstance(value, str) or not pattern.fullmatch(value):
        raise ValueError(f"ERR_INVALID_OVERRIDE_{key.upper()}")
    return value


def _optional_float(payload: dict[str, Any], key: str, low: float, high: float) -> float | None:
    value = payload.get(key)
    if value is None:
        return None
    if isinstance(value, bool) or not isinstance(value, (int, float)):
        raise ValueError(f"ERR_INVALID_OVERRIDE_{key.upper()}")
    number = float(value)
    if not low <= number <= high:
        raise ValueError(f"ERR_INVALID_OVERRIDE_{key.upper()}")
    return round(number, 4)


def parse_override_event(data: bytes) -> OverrideRecord:
    if len(data) > MAX_OVERRIDE_BYTES:
        raise ValueError("ERR_OVERRIDE_TOO_LARGE")
    try:
        payload = json.loads(data)
    except (UnicodeDecodeError, json.JSONDecodeError, RecursionError) as exc:
        raise ValueError("ERR_INVALID_OVERRIDE_ENVELOPE") from exc
    if not isinstance(payload, dict):
        raise ValueError("ERR_INVALID_OVERRIDE_ENVELOPE")

    job_id = payload.get("job_id")
    if not isinstance(job_id, str) or not _ID_RE.fullmatch(job_id):
        raise ValueError("ERR_INVALID_OVERRIDE_JOB_ID")
    helpform_id = _optional_string(payload, "helpform_id", _ID_RE)
    language = _optional_string(payload, "language", _LANG_RE)
    model_id = _optional_string(payload, "model_id", _MODEL_ID_RE)
    narrative_sha256 = _optional_string(payload, "narrative_sha256", _SHA256_RE)

    predicted_code = payload.get("predicted_code", payload.get("ai_suggested_code"))
    if predicted_code is not None:
        if (
            not isinstance(predicted_code, str)
            or predicted_code not in CANONICAL_SOPPEC_CODES
            or predicted_code in SYSTEM_ONLY_CODES
        ):
            raise ValueError("ERR_INVALID_OVERRIDE_PREDICTED_CODE")
    final_code = payload.get("final_code")
    if (
        not isinstance(final_code, str)
        or final_code not in CANONICAL_SOPPEC_CODES
        or final_code in SYSTEM_ONLY_CODES
    ):
        raise ValueError("ERR_INVALID_OVERRIDE_FINAL_CODE")

    return OverrideRecord(
        job_id=job_id,
        helpform_id=helpform_id,
        predicted_code=predicted_code,
        final_code=final_code,
        model_id=model_id,
        confidence=_optional_float(payload, "confidence", 0.0, 1.0),
        margin=_optional_float(payload, "margin", -2.0, 2.0),
        language=language,
        narrative_sha256=narrative_sha256,
    )


@dataclass
class GoldStandardRecorder:
    """Append-only JSONL writer with single-generation rotation."""

    path: Path
    enabled: bool = True
    max_bytes: int = DEFAULT_GOLD_STANDARD_MAX_BYTES
    last_error: str | None = None
    _lock: threading.Lock = field(default_factory=threading.Lock, repr=False)

    def record(self, record: OverrideRecord) -> bool:
        if not self.enabled:
            return True
        line = json.dumps(
            record.as_dict(recorded_at=time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())),
            ensure_ascii=False,
            sort_keys=True,
            separators=(",", ":"),
        ).encode("utf-8") + b"\n"

        with self._lock:
            try:
                self.path.parent.mkdir(parents=True, exist_ok=True)
                if self.path.exists() and self.path.stat().st_size + len(line) > self.max_bytes:
                    os.replace(self.path, self.path.with_suffix(self.path.suffix + ".1"))
                fd = os.open(self.path, os.O_APPEND | os.O_CREAT | os.O_WRONLY, 0o600)
                try:
                    view = memoryview(line)
                    while view:
                        written = os.write(fd, view)
                        if written <= 0:  # pragma: no cover - defensive
                            raise OSError("short write")
                        view = view[written:]
                    os.fsync(fd)
                finally:
                    os.close(fd)
            except OSError as exc:  # disk full or read-only volume: surface, do not lie
                self.last_error = f"{type(exc).__name__}:{exc.errno}"
                return False
        return True
