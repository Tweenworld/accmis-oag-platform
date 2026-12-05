"""R44 active-learning loop: quality gating plus the anonymised override gold-standard log.

The AI worker has no database credentials (KDPA 2019 s.48), so it cannot read ``help_forms`` or
write the training table itself. Core-go therefore publishes ``accmis.ai.override_recorded`` when
a State Counsel overrides an AI-suggested SOPPEC code. This module validates that event and keeps
an append-only local copy for the quarterly on-premise tuning run.

Privacy rule: the event must never carry narrative text. Only a SHA-256 of the narrative, the
codes, the model id and the confidence/margin are retained, which is enough to build a labelled
pair without putting complainant facts into a training file.

Producer contract (core-go): every event carries ``override_id`` plus
``(complaint_id, allegation_index, overrider_sub)`` and is published with
``Nats-Msg-Id: override:<override_id>``. The worker also derives a local identity from all stable
fields (see :meth:`OverrideRecord.identity`) so an at-least-once redelivery is appended once even
when an older producer omitted ``override_id``.
"""

from __future__ import annotations

import hashlib
import json
import os
import re
import threading
import time
from collections.abc import Sequence
from dataclasses import dataclass, field
from pathlib import Path
from typing import Any, Final

from durable_files import fsync_directory
from soppec_classifier import CANONICAL_SOPPEC_CODES, SYSTEM_ONLY_CODES

REVIEW_CONFIDENCE_CUTOFF: Final[float] = 0.78
TAMPER_ALERT_CUTOFF: Final[float] = 0.50
MAX_OVERRIDE_BYTES: Final[int] = 64 * 1024
DEFAULT_GOLD_STANDARD_MAX_BYTES: Final[int] = 8 * 1024 * 1024

_ID_RE: Final[re.Pattern[str]] = re.compile(r"^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$")
_COMPLAINT_REF_RE: Final[re.Pattern[str]] = re.compile(r"^ACC/\d{4}/\d{5}$")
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
    override_id: str | None = None
    complaint_id: str | None = None
    allegation_index: int | None = None
    overrider_sub: str | None = None

    @property
    def identity(self) -> str:
        """Stable deduplication key for one override event, independent of delivery count.

        ``override_id`` is the primary identity; the complaint/allegation/overrider triple keeps
        distinct overrides of the same job apart, and the code pair covers older producers that
        did not yet send ``override_id``.
        """
        material = "\x1f".join(
            (
                self.override_id or "",
                self.complaint_id or "",
                "" if self.allegation_index is None else str(self.allegation_index),
                self.overrider_sub or "",
                self.job_id,
                self.helpform_id or "",
                self.predicted_code or "",
                self.final_code,
                self.narrative_sha256 or "",
            )
        )
        return hashlib.sha256(material.encode("utf-8")).hexdigest()

    def as_dict(self, *, recorded_at: str) -> dict[str, Any]:
        return {
            "schema": "accmis.ai.gold.v1",
            "recorded_at": recorded_at,
            "identity": self.identity,
            "override_id": self.override_id,
            "complaint_id": self.complaint_id,
            "allegation_index": self.allegation_index,
            "overrider_sub": self.overrider_sub,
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
    except (ValueError, RecursionError) as exc:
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
    override_id = _optional_string(payload, "override_id", _ID_RE)
    complaint_id = _optional_string(payload, "complaint_id", _COMPLAINT_REF_RE)
    overrider_sub = _optional_string(payload, "overrider_sub", _ID_RE)
    allegation_index = payload.get("allegation_index")
    if allegation_index is not None and (
        isinstance(allegation_index, bool)
        or not isinstance(allegation_index, int)
        or not 0 <= allegation_index <= 10_000
    ):
        raise ValueError("ERR_INVALID_OVERRIDE_ALLEGATION_INDEX")

    predicted_code = payload.get("predicted_code", payload.get("ai_suggested_code"))
    if predicted_code is not None and (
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
        override_id=override_id,
        complaint_id=complaint_id,
        allegation_index=allegation_index,
        overrider_sub=overrider_sub,
    )


@dataclass
class GoldStandardRecorder:
    """Append-only JSONL writer with single-generation rotation and atomic deduplication."""

    path: Path
    enabled: bool = True
    max_bytes: int = DEFAULT_GOLD_STANDARD_MAX_BYTES
    last_error: str | None = None
    _lock: threading.Lock = field(default_factory=threading.Lock, repr=False)
    _identities: set[str] = field(default_factory=set, repr=False)
    _identities_loaded: bool = field(default=False, repr=False)
    _tail_damaged: bool = field(default=False, repr=False)

    def _rotated_path(self) -> Path:
        return self.path.with_suffix(self.path.suffix + ".1")

    def _load_identities_locked(self) -> None:
        """Rebuild the deduplication index, skipping any torn line left by an old crash.

        The reader never truncates: a malformed line is ignored and new records are written after
        a newline boundary (see ``record``), so one bad byte can never poison later appends.
        """
        for candidate in (self.path, self._rotated_path()):
            try:
                raw = candidate.read_bytes()
            except OSError:
                continue
            for raw_line in raw.split(b"\n"):
                if not raw_line.strip():
                    continue
                try:
                    entry = json.loads(raw_line)
                except ValueError:
                    continue
                if isinstance(entry, dict):
                    identity = entry.get("identity")
                    if isinstance(identity, str) and identity:
                        self._identities.add(identity)
        self._identities_loaded = True

    def _ends_with_newline(self) -> bool:
        try:
            with self.path.open("rb") as fh:
                fh.seek(-1, os.SEEK_END)
                return fh.read(1) == b"\n"
        except OSError:
            return True

    def record(self, record: OverrideRecord, identity: str | None = None) -> bool:
        if not self.enabled:
            return True
        if self._tail_damaged:
            # A previous partial write could not be rolled back; refuse to append to that tail.
            self.last_error = "ERR_GOLD_STANDARD_TAIL_DAMAGED"
            return False
        dedupe_id = identity or record.identity
        line = json.dumps(
            record.as_dict(recorded_at=time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())),
            ensure_ascii=False,
            sort_keys=True,
            separators=(",", ":"),
        ).encode("utf-8") + b"\n"

        with self._lock:
            if not self._identities_loaded:
                self._load_identities_locked()
            if dedupe_id in self._identities:
                # At-least-once redelivery: the override is already in the gold-standard log.
                return True

            # Savepoint for rollback. It stays None until the append is about to start, so a
            # failure in mkdir/stat/rotation can never truncate the existing log.
            savepoint: int | None = None
            try:
                self.path.parent.mkdir(parents=True, exist_ok=True)
                start_size = 0
                if self.path.exists():
                    current_size = self.path.stat().st_size
                    if current_size and current_size + len(line) > self.max_bytes:
                        os.replace(self.path, self._rotated_path())
                    else:
                        # A torn tail from an older version may lack a trailing newline; start on
                        # a fresh line so the malformed fragment stays isolated and skippable.
                        start_size = current_size
                        if not self._ends_with_newline():
                            line = b"\n" + line
                fd = os.open(self.path, os.O_APPEND | os.O_CREAT | os.O_WRONLY, 0o600)
                try:
                    # Sync the entries before appending. Retry even for an existing file: an
                    # earlier attempt may have created or rotated it before failing to sync.
                    for parent in self.path.resolve().parents:
                        fsync_directory(parent)
                    savepoint = start_size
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
                # Roll back a partial append so the next attempt starts at a clean line boundary.
                if savepoint is not None:
                    try:
                        os.truncate(self.path, savepoint)
                    except OSError:
                        self._tail_damaged = True
                return False
            self._identities.add(dedupe_id)
        return True
