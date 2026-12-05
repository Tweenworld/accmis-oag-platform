"""Wire contract between core-go and the sovereign AI worker (AGENTS.md section 9.2).

Inbound (stream ACCMIS_EVENTS):
  accmis.intake.voice_submitted   {"kind"?: "VOICE", "job_id", "helpform_id"?, "language"?,
                                   "narrative_text"?, exactly one of "audio_base64" | "audio_object"}
  accmis.intake.ocr_requested     {"kind"?: "OCR", "job_id", "helpform_id"?,
                                   exactly one of "image_base64" | "image_object"}
  accmis.ai.override_recorded     see active_learning.parse_override_event

Outbound:
  accmis.intake.ai_completed      {"schema", "completion_id", "kind", "status": "COMPLETED"|"FAILED",
                                   "job_id", ...}

  Delivery is AT-LEAST-ONCE. Each job has exactly one ``completion_id``
  (``ai-<kind>-<job_id>``), shared by its COMPLETED and FAILED envelopes and used as the
  ``Nats-Msg-Id``. JetStream only deduplicates inside the stream's duplicate window (2 minutes by
  default). A result republished from the worker's local outbox after a longer NATS outage, or a
  job redelivered after that window, can therefore arrive twice. The consumer (core-go) MUST apply
  the first terminal envelope per ``completion_id`` and ignore any later one, for example with a
  UNIQUE constraint on ``completion_id``.

  A COMPLETED voice job returns ``readback_wav_base64`` when the Piper read-back fits the inline
  budget. Above it, the WAV is written to ``READBACK_BUCKET`` and returned as
  ``readback_object`` (same ``{bucket,name,sha256}`` shape as inbound media) with an empty
  ``readback_wav_base64``, so a long confirmation clip can never overflow the 1 MiB NATS payload
  and wedge the message in a publish/NAK loop.

Why the size budgets differ
---------------------------
NATS payloads default to 1 MiB and base64 adds 33%, so inline media is deliberately capped well
below the stream limit. Anything larger travels through the JetStream Object Store on the same
NATS cluster, so the worker gains no new network path and still holds no database or S3
credentials. An object reference carries the SHA-256 that core-go sealed under s.106B; the worker
verifies it before inference, so it never transcribes bytes other than the sealed evidence.

A permanent contract violation is reported as ``InvalidJob``. Media that is well-formed on the
wire but cannot be decoded is ``InvalidMedia``. Both are terminal for the message; transient
provider failures must use a different exception so the handler can NAK with backoff.
"""

from __future__ import annotations

import base64
import binascii
import json
import os
import re
from dataclasses import dataclass
from typing import Any, Final

SCHEMA: Final[str] = "accmis.ai.v1"
STREAM: Final[str] = "ACCMIS_EVENTS"
VOICE_SUBJECT: Final[str] = "accmis.intake.voice_submitted"
OCR_SUBJECT: Final[str] = "accmis.intake.ocr_requested"
COMPLETED_SUBJECT: Final[str] = "accmis.intake.ai_completed"
OVERRIDE_SUBJECT: Final[str] = "accmis.ai.override_recorded"

KIND_VOICE: Final[str] = "VOICE"
KIND_OCR: Final[str] = "OCR"

# Hard media caps, whether the bytes arrive inline or through the Object Store.
MAX_AUDIO_BYTES: Final[int] = 25 * 1024 * 1024
MAX_IMAGE_BYTES: Final[int] = 16 * 1024 * 1024
MAX_NARRATIVE_CHARS: Final[int] = 20_000

# Defence in depth beneath NATS' own max_payload (1 MiB by default).
MAX_ENVELOPE_BYTES: Final[int] = 1_000_000
MAX_INLINE_MEDIA_BYTES: Final[int] = 700_000

# Outbound read-back audio: keep the inline path small enough that the rest of the completion
# envelope (1024-dim vector, transcript, candidates) still fits beneath the NATS payload ceiling.
READBACK_BUCKET: Final[str] = "accmis-ai-readback"
MAX_INLINE_READBACK_BYTES: Final[int] = 512 * 1024
# Read-back confirmation clips are disposable: 24h covers the clerk/citizen confirmation window
# without keeping a second copy of any voice recording beyond it.
READBACK_TTL_SECONDS: Final[int] = 24 * 60 * 60

_ID_RE: Final[re.Pattern[str]] = re.compile(r"^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$")
_BUCKET_RE: Final[re.Pattern[str]] = re.compile(r"^[A-Za-z0-9_-]{1,64}$")
_OBJECT_NAME_RE: Final[re.Pattern[str]] = re.compile(r"^[A-Za-z0-9][A-Za-z0-9._/=-]{0,255}$")
_SHA256_RE: Final[re.Pattern[str]] = re.compile(r"^[0-9a-f]{64}$")
_LANG_RE: Final[re.Pattern[str]] = re.compile(r"^[a-z]{2}$")


class InvalidJob(ValueError):
    """Permanent contract violation: retrying cannot succeed, so the message is terminated."""

    def __init__(self, code: str, job_id: str | None = None, helpform_id: str | None = None) -> None:
        super().__init__(code)
        self.code = code
        self.job_id = job_id
        self.helpform_id = helpform_id


class InvalidMedia(ValueError):
    """The payload is well-formed on the wire but is not decodable media (permanent failure)."""

    def __init__(self, code: str) -> None:
        super().__init__(code)
        self.code = code


class ModelUnavailable(RuntimeError):
    """A required model is not loaded yet. The job is retried, never silently degraded."""

    def __init__(self, code: str) -> None:
        super().__init__(code)
        self.code = code


class EnvelopeTooLarge(RuntimeError):
    """The completion cannot fit the NATS payload ceiling even after media offload (permanent)."""

    code = "ERR_COMPLETION_TOO_LARGE"


@dataclass(frozen=True, slots=True)
class BlobRef:
    bucket: str
    name: str
    sha256: str

    def as_dict(self) -> dict[str, str]:
        return {"bucket": self.bucket, "name": self.name, "sha256": self.sha256}


@dataclass(frozen=True, slots=True)
class Payload:
    """Exactly one of `inline` / `ref` is set."""

    inline: bytes | None
    ref: BlobRef | None
    max_bytes: int


@dataclass(frozen=True, slots=True)
class VoiceJob:
    job_id: str
    helpform_id: str | None
    language: str | None
    narrative_text: str
    audio: Payload


@dataclass(frozen=True, slots=True)
class OcrJob:
    job_id: str
    helpform_id: str | None
    image: Payload


def _configured_buckets() -> frozenset[str]:
    """Optional allow-list for Object Store buckets (empty = no restriction)."""
    raw = os.getenv("AI_OBJECT_BUCKETS", "").strip()
    return frozenset(item.strip() for item in raw.split(",") if item.strip())


def _b64_max_chars(nbytes: int) -> int:
    return ((nbytes + 2) // 3) * 4


def _load_object(data: bytes) -> dict[str, Any]:
    if len(data) > MAX_ENVELOPE_BYTES:
        raise InvalidJob("ERR_ENVELOPE_TOO_LARGE")
    try:
        job = json.loads(data)
    except (ValueError, RecursionError) as exc:
        # ValueError covers JSONDecodeError, UnicodeDecodeError and CPython's integer-string
        # limit (a 5,000-digit integer in an ignored field raises plain ValueError).
        raise InvalidJob("ERR_INVALID_ENVELOPE") from exc
    if not isinstance(job, dict):
        raise InvalidJob("ERR_INVALID_ENVELOPE")
    return job


def _identifier(job: dict[str, Any], key: str, *, required: bool) -> str | None:
    value = job.get(key)
    if value is None and not required:
        return None
    if not isinstance(value, str) or not _ID_RE.fullmatch(value):
        raise InvalidJob(f"ERR_INVALID_{key.upper()}")
    return value


def _kind(job: dict[str, Any], expected: str) -> None:
    kind = job.get("kind")
    if kind is not None and kind != expected:
        raise InvalidJob("ERR_KIND_MISMATCH")


def _payload(
    job: dict[str, Any],
    stem: str,
    max_bytes: int,
    ids: tuple[str, str | None],
    allowed_buckets: frozenset[str] | None,
) -> Payload:
    inline_key, ref_key = f"{stem}_base64", f"{stem}_object"
    has_inline, has_ref = job.get(inline_key) is not None, job.get(ref_key) is not None
    if has_inline == has_ref:
        raise InvalidJob(f"ERR_{stem.upper()}_PAYLOAD_REQUIRED", *ids)

    if has_inline:
        raw = job[inline_key]
        if not isinstance(raw, str) or not raw:
            raise InvalidJob(f"ERR_INVALID_{stem.upper()}_ENCODING", *ids)
        # Reject before decoding: base64 expands 3 bytes into 4 characters.
        if len(raw) > _b64_max_chars(MAX_INLINE_MEDIA_BYTES):
            raise InvalidJob(f"ERR_INLINE_{stem.upper()}_TOO_LARGE", *ids)
        try:
            data = base64.b64decode(raw, validate=True)
        except (binascii.Error, ValueError) as exc:
            raise InvalidJob(f"ERR_INVALID_{stem.upper()}_ENCODING", *ids) from exc
        if not data:
            raise InvalidJob(f"ERR_EMPTY_{stem.upper()}", *ids)
        if len(data) > max_bytes:
            raise InvalidJob(f"ERR_{stem.upper()}_TOO_LARGE", *ids)
        return Payload(inline=data, ref=None, max_bytes=max_bytes)

    ref = job[ref_key]
    if not isinstance(ref, dict):
        raise InvalidJob(f"ERR_INVALID_{stem.upper()}_OBJECT", *ids)
    bucket, name, sha = ref.get("bucket"), ref.get("name"), ref.get("sha256")
    if not (
        isinstance(bucket, str)
        and _BUCKET_RE.fullmatch(bucket)
        and isinstance(name, str)
        and _OBJECT_NAME_RE.fullmatch(name)
        and ".." not in name
        and isinstance(sha, str)
        and _SHA256_RE.fullmatch(sha)
    ):
        raise InvalidJob(f"ERR_INVALID_{stem.upper()}_OBJECT", *ids)
    buckets = _configured_buckets() if allowed_buckets is None else allowed_buckets
    if buckets and bucket not in buckets:
        raise InvalidJob(f"ERR_{stem.upper()}_BUCKET_NOT_ALLOWED", *ids)
    return Payload(inline=None, ref=BlobRef(bucket, name, sha), max_bytes=max_bytes)


def parse_voice_job(data: bytes, *, allowed_buckets: frozenset[str] | None = None) -> VoiceJob:
    job = _load_object(data)
    _kind(job, KIND_VOICE)
    job_id = _identifier(job, "job_id", required=True)
    assert job_id is not None
    helpform_id = _identifier(job, "helpform_id", required=False)
    ids = (job_id, helpform_id)

    language = job.get("language")
    if language is not None and (not isinstance(language, str) or not _LANG_RE.fullmatch(language)):
        raise InvalidJob("ERR_INVALID_LANGUAGE", *ids)

    narrative = job.get("narrative_text", "")
    if not isinstance(narrative, str) or len(narrative) > MAX_NARRATIVE_CHARS:
        raise InvalidJob("ERR_INVALID_NARRATIVE_TEXT", *ids)

    audio = _payload(job, "audio", MAX_AUDIO_BYTES, ids, allowed_buckets)
    return VoiceJob(job_id, helpform_id, language, narrative, audio)


def parse_ocr_job(data: bytes, *, allowed_buckets: frozenset[str] | None = None) -> OcrJob:
    job = _load_object(data)
    _kind(job, KIND_OCR)
    job_id = _identifier(job, "job_id", required=True)
    assert job_id is not None
    helpform_id = _identifier(job, "helpform_id", required=False)
    image = _payload(job, "image", MAX_IMAGE_BYTES, (job_id, helpform_id), allowed_buckets)
    return OcrJob(job_id, helpform_id, image)


def best_effort_ids(data: bytes) -> tuple[str | None, str | None]:
    """Recovers routable ids from an envelope that failed validation (for FAILED completions)."""
    try:
        job = json.loads(data)
    except (UnicodeDecodeError, json.JSONDecodeError, RecursionError, ValueError):
        return None, None
    if not isinstance(job, dict):
        return None, None

    def ok(value: object) -> str | None:
        return value if isinstance(value, str) and _ID_RE.fullmatch(value) else None

    return ok(job.get("job_id")), ok(job.get("helpform_id"))


def completion_id(kind: str, job_id: str) -> str:
    """The one terminal identity per job (envelope field and ``Nats-Msg-Id``)."""
    return f"ai-{kind.lower()}-{job_id}"


def completion_envelope(
    kind: str,
    job_id: str,
    helpform_id: str | None,
    *,
    status: str,
    **fields: Any,
) -> dict[str, Any]:
    """Single source of truth for the outbound envelope shape."""
    envelope: dict[str, Any] = {
        "schema": SCHEMA,
        "completion_id": completion_id(kind, job_id),
        "kind": kind,
        "status": status,
        "job_id": job_id,
        "helpform_id": helpform_id,
    }
    envelope.update(fields)
    return envelope


def failed_completion(
    kind: str,
    job_id: str,
    helpform_id: str | None,
    code: str,
    *,
    retryable: bool = False,
    attempts: int = 0,
) -> dict[str, Any]:
    return completion_envelope(
        kind,
        job_id,
        helpform_id,
        status="FAILED",
        error_code=code,
        retryable=retryable,
        attempts=attempts,
        needs_human_verification=True,
        review_reasons=[code],
    )
