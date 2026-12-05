"""Air-gapped NATS JetStream AI worker (R11, R18, R27, R44).

Runtime contract
----------------
* Consumes ``accmis.intake.voice_submitted``, ``accmis.intake.ocr_requested`` and
  ``accmis.ai.override_recorded`` from the shared ``ACCMIS_EVENTS`` stream.
* Publishes ``accmis.intake.ai_completed`` for each job before ACKing it, or spools the result to
  a durable local outbox first. Delivery is at-least-once: every envelope carries the job's single
  ``completion_id`` (also the ``Nats-Msg-Id``), and core-go applies the first terminal result per
  ``completion_id`` (see ``contracts``). JetStream deduplication only covers its duplicate window.
* Holds no database, S3, or Temporal credentials. Large media travels through the JetStream
  Object Store and is SHA-256 verified against the s.106B seal before inference.

Failure policy
--------------
Permanent contract/media errors publish a FAILED completion and are terminated. Transient
failures are NAKed with exponential backoff, up to ``AI_MAX_DELIVER`` attempts, then reported as
``ERR_RETRY_EXHAUSTED``. A missing model is a readiness failure, never a silent downgrade: the
worker stops consuming until the weights appear, and ``/readyz`` reports 503.

Upgrade / replay policy
-----------------------
Consumers start at ``DeliverPolicy.NEW`` and never replay submissions retained from before they
were created. A normal restart keeps the same durables, so it resumes exactly where it stopped.
The durable names carry ``AI_DURABLE_GENERATION`` (default ``1``; ``[A-Za-z0-9_-]{1,32}``), and
bumping it creates fresh consumers. Because a NEW consumer cannot see messages published before
it was bound, a generation cutover pauses intake so that no submission lands while no consumer is
bound:

1. Pause the producers: core-go stops publishing ``accmis.intake.voice_submitted``,
   ``accmis.intake.ocr_requested`` and ``accmis.ai.override_recorded``. Hold new intake in the
   existing queue and defer override publication until step 4.
2. Wait until every old-generation durable reports ``num_pending == 0`` and
   ``num_ack_pending == 0`` (``nats consumer info``), then stop the old worker.
3. Start the worker with the new generation and wait for ``/readyz`` to return 200, which
   requires binding every new durable and verifying its subject. Readiness reflects a sampled
   watchdog check and may lag a durable deletion by one watchdog cycle (the poll interval plus
   probe time). Keep the new durables in place throughout the cutover.
4. Resume the producers, then delete the old-generation durables.
"""

from __future__ import annotations

import airgap

# Must run before any ML runtime is imported (KDPA 2019 s.48, AGENTS invariant 5).
airgap.enforce()

import asyncio
import base64
import hashlib
import hmac
import json
import logging
import os
import re
import signal
import tempfile
import threading
from collections.abc import Callable
from contextlib import suppress
from dataclasses import dataclass, field
from datetime import datetime, timezone
from functools import partial
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from typing import Any, Final

from active_learning import (
    GoldStandardRecorder,
    evaluate_ai_extraction_quality,
    parse_override_event,
)
from contracts import (
    COMPLETED_SUBJECT,
    KIND_OCR,
    KIND_VOICE,
    MAX_AUDIO_BYTES,
    MAX_ENVELOPE_BYTES,
    MAX_IMAGE_BYTES,
    MAX_INLINE_READBACK_BYTES,
    OCR_SUBJECT,
    OVERRIDE_SUBJECT,
    READBACK_BUCKET,
    READBACK_TTL_SECONDS,
    VOICE_SUBJECT,
    BlobRef,
    EnvelopeTooLarge,
    InvalidJob,
    InvalidMedia,
    ModelUnavailable,
    Payload,
    best_effort_ids,
    completion_envelope,
    completion_id,
    failed_completion,
    parse_ocr_job,
    parse_voice_job,
)
from durable_files import fsync_directory
from inference_pool import (
    configure_inference_pool,
    run_bounded_inference,
    shutdown_inference_pool,
)
from ocr_forensics import OcrEngine, ReceiptForensicsResult
from semantic_embedder import BGE_M3_MODEL_ID, UNAVAILABLE_MODEL_ID, SemanticEmbedder
from soppec_classifier import SoppecClassifier, SoppecSuggestion
from stt_tts_pipeline import (
    TranscriptionResult,
    VoiceEngine,
    VoiceSettings,
    normalize_kenyan_lexemes,
)

SERVICE_NAME: Final[str] = "accmis-ai-voice-python"
OUTBOX_FLUSH_SECONDS: Final[float] = 10.0
log = logging.getLogger("accmis.ai")


class _JsonFormatter(logging.Formatter):
    """Guarantees valid JSON log lines even when an exception message contains quotes."""

    def format(self, record: logging.LogRecord) -> str:
        payload: dict[str, Any] = {
            "ts": datetime.now(timezone.utc).isoformat(),  # noqa: UP017 - host test runtime is Python 3.10
            "level": record.levelname,
            "service": SERVICE_NAME,
            "msg": record.getMessage(),
        }
        if record.exc_info:
            payload["exc"] = self.formatException(record.exc_info)
        return json.dumps(payload, ensure_ascii=False)


def _configure_logging() -> None:
    level = os.getenv("LOG_LEVEL", "INFO").upper()
    handler = logging.StreamHandler()
    handler.setFormatter(_JsonFormatter())
    root = logging.getLogger()
    root.handlers.clear()
    root.addHandler(handler)
    root.setLevel(getattr(logging, level, logging.INFO))


def _env_int(name: str, default: int, minimum: int = 1) -> int:
    raw = os.getenv(name, "").strip()
    if not raw:
        return default
    try:
        value = int(raw)
    except ValueError as exc:
        raise ValueError(f"{name} must be an integer") from exc
    if value < minimum:
        raise ValueError(f"{name} must be >= {minimum}")
    return value


def _env_bool(name: str, default: bool) -> bool:
    raw = os.getenv(name, "").strip().lower()
    if not raw:
        return default
    return raw in {"1", "true", "yes", "on"}


_GENERATION_RE: Final[re.Pattern[str]] = re.compile(r"^[A-Za-z0-9_-]{1,32}$")


def _durable_generation(raw: str) -> str:
    """Validate, never rewrite: a rewritten value (``a.b`` -> ``a_b``) could reuse another durable."""
    value = raw.strip()
    if not _GENERATION_RE.fullmatch(value):
        raise ValueError("AI_DURABLE_GENERATION must match [A-Za-z0-9_-]{1,32}")
    return value


@dataclass(frozen=True, slots=True)
class WorkerSettings:
    nats_url: str
    health_port: int
    stream: str
    durable_prefix: str
    concurrency: int
    ack_wait_seconds: int
    max_deliver: int
    models_dir: Path
    strict_models: bool
    required_engines: frozenset[str]
    model_retry_seconds: int
    shutdown_grace_seconds: int
    gold_standard_path: Path
    gold_standard_enabled: bool
    ensure_stream: bool
    durable_generation: str
    outbox_dir: Path

    @classmethod
    def from_env(cls) -> WorkerSettings:
        strict = _env_bool("AI_STRICT_MODELS", True)
        required_default = "voice,embedder" if strict else "voice"
        required = frozenset(
            item.strip()
            for item in os.getenv("AI_REQUIRED_ENGINES", required_default).split(",")
            if item.strip()
        )
        unknown = required - {"voice", "ocr", "embedder"}
        if unknown:
            raise ValueError(f"AI_REQUIRED_ENGINES has unknown entries: {sorted(unknown)}")
        models_dir = Path(os.getenv("MODEL_CACHE_DIR", "/models"))
        gold_standard_path = Path(
            os.getenv(
                "AI_GOLD_STANDARD_PATH",
                str(models_dir / "active-learning" / "overrides.jsonl"),
            )
        )
        return cls(
            nats_url=os.getenv("NATS_URL", "nats://nats:4222"),
            health_port=_env_int("AI_HEALTH_PORT", _env_int("HEALTH_PORT", 8090)),
            stream=os.getenv("AI_STREAM", "ACCMIS_EVENTS"),
            durable_prefix=os.getenv("AI_DURABLE_PREFIX", "accmis-ai-worker"),
            concurrency=_env_int("AI_MAX_CONCURRENCY", 2),
            ack_wait_seconds=_env_int("AI_ACK_WAIT_SECONDS", 300),
            max_deliver=_env_int("AI_MAX_DELIVER", 5),
            models_dir=models_dir,
            strict_models=strict,
            required_engines=required,
            model_retry_seconds=_env_int("AI_MODEL_RETRY_SECONDS", 60),
            shutdown_grace_seconds=_env_int("AI_SHUTDOWN_GRACE_SECONDS", 30),
            gold_standard_path=gold_standard_path,
            gold_standard_enabled=_env_bool("AI_GOLD_STANDARD_ENABLED", True),
            ensure_stream=_env_bool("AI_ENSURE_STREAM", True),
            durable_generation=_durable_generation(os.getenv("AI_DURABLE_GENERATION", "1")),
            outbox_dir=Path(os.getenv("AI_OUTBOX_DIR", str(gold_standard_path.parent / "outbox"))),
        )


@dataclass
class HealthState:
    nats_connected: bool = False
    engines_ready: bool = False
    consumer_active: bool = False
    # Pairs of bound durable names and their expected subjects.
    durables: tuple[tuple[str, str], ...] = ()
    connection_generation: int = 0
    loaded_engines: tuple[str, ...] = ()
    last_error: str | None = None
    overrides_recorded: int = 0

    def ready(self) -> bool:
        return self.nats_connected and self.engines_ready and self.consumer_active

    def snapshot(self) -> dict[str, Any]:
        # Read each field once, then derive the status from the same samples, so one response can
        # never report 200 with "degraded" (or 503 with "ok") while the watchdog updates state.
        nats_connected = self.nats_connected
        engines_ready = self.engines_ready
        consumer_active = self.consumer_active
        ready = nats_connected and engines_ready and consumer_active
        return {
            "service": SERVICE_NAME,
            "status": "ok" if ready else "degraded",
            "offline": True,
            "nats_connected": nats_connected,
            "engines_ready": engines_ready,
            "consumer_active": consumer_active,
            "loaded_engines": list(self.loaded_engines),
            "last_error": self.last_error,
            "overrides_recorded": self.overrides_recorded,
        }


def _make_health_handler(state: HealthState) -> type[BaseHTTPRequestHandler]:
    class HealthHandler(BaseHTTPRequestHandler):
        def do_GET(self) -> None:
            if self.path == "/healthz":
                status, body = 200, {"status": "ok", "service": SERVICE_NAME, "offline": True}
            elif self.path == "/readyz":
                body = state.snapshot()
                status = 200 if body["status"] == "ok" else 503
            else:
                status, body = 404, {"status": "not_found"}
            payload = json.dumps(body, separators=(",", ":")).encode("utf-8")
            self.send_response(status)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(payload)))
            self.send_header("Cache-Control", "no-store")
            self.end_headers()
            self.wfile.write(payload)

        def log_message(self, format: str, *args: object) -> None:
            return

    return HealthHandler


def start_health_server(state: HealthState, port: int) -> ThreadingHTTPServer:
    server = ThreadingHTTPServer(("0.0.0.0", port), _make_health_handler(state))
    server.daemon_threads = True
    thread = threading.Thread(target=server.serve_forever, daemon=True, name="ai-healthz")
    thread.start()
    return server


@dataclass
class EngineRegistry:
    settings: WorkerSettings
    voice: VoiceEngine
    ocr: OcrEngine
    embedder: SemanticEmbedder
    classifier: SoppecClassifier
    _loaded: dict[str, bool] = field(default_factory=dict)
    _ready: threading.Event = field(default_factory=threading.Event, repr=False)
    _load_lock: threading.Lock = field(default_factory=threading.Lock, repr=False)
    last_error: str | None = None

    @classmethod
    def build(cls, settings: WorkerSettings) -> EngineRegistry:
        voice = VoiceEngine(VoiceSettings(models_dir=settings.models_dir))
        ocr = OcrEngine(settings.models_dir)
        embedder = SemanticEmbedder(settings.models_dir, allow_fallback=not settings.strict_models)
        return cls(
            settings=settings,
            voice=voice,
            ocr=ocr,
            embedder=embedder,
            classifier=SoppecClassifier(embedder),
        )

    def _available(self, name: str) -> bool:
        if name == "voice":
            return self.voice.loaded
        if name == "ocr":
            return self.ocr.loaded
        return self.embedder.available

    def load_once(self) -> tuple[list[str], list[str]]:
        with self._load_lock:
            loaded: dict[str, bool] = {}
            errors: list[str] = []
            for name, loader in (
                ("voice", self.voice.load),
                ("ocr", self.ocr.load),
                ("embedder", self.embedder.load),
            ):
                if loaded.get(name):
                    continue
                try:
                    loader()
                    loaded[name] = True
                except Exception as exc:
                    loaded[name] = False
                    errors.append(f"{name}:{type(exc).__name__}:{getattr(exc, 'code', '')}".rstrip(":"))

            self._loaded = loaded
            self.last_error = ";".join(errors) or None
            missing = [name for name in self.settings.required_engines if not self._available(name)]
            if missing:
                self._ready.clear()
            else:
                self._ready.set()
            return missing, errors

    async def load_with_retry(self, stop: asyncio.Event) -> None:
        while not stop.is_set():
            missing, _errors = await asyncio.to_thread(self.load_once)
            if not missing:
                return
            log.error("AI engines not ready: %s", ",".join(missing))
            await _sleep_or_stop(stop, self.settings.model_retry_seconds)

    async def wait_ready(self, stop: asyncio.Event) -> bool:
        while not stop.is_set():
            if self._ready.is_set():
                return True
            await asyncio.sleep(0.5)
        return False

    def loaded_names(self) -> tuple[str, ...]:
        return tuple(sorted(name for name, ok in self._loaded.items() if ok))


async def _sleep_or_stop(stop: asyncio.Event, seconds: float) -> None:
    with suppress(asyncio.TimeoutError):
        await asyncio.wait_for(stop.wait(), timeout=seconds)


def _write_all(fd: int, data: bytes) -> None:
    view = memoryview(data)
    while view:
        written = os.write(fd, view)
        if written <= 0:
            raise OSError("short write")
        view = view[written:]


@dataclass
class CompletionOutbox:
    """Durable local outbox for terminal results that could not be published to NATS.

    The worker never acknowledges a job until its result is either in the stream or durably stored
    here (file contents, rename and directory entries all fsynced). A background loop republishes
    with the same ``completion_id``. Delivery is at-least-once: after an outage longer than the
    JetStream duplicate window, core-go deduplicates on ``completion_id``.
    """

    directory: Path
    last_error: str | None = None

    def store(self, envelope: dict[str, Any], dedupe_id: str) -> bool:
        name = hashlib.sha256(dedupe_id.encode("utf-8")).hexdigest() + ".json"
        path = self.directory / name
        tmp: str | None = None
        payload = json.dumps(
            {"dedupe_id": dedupe_id, "envelope": envelope},
            ensure_ascii=False,
            separators=(",", ":"),
        ).encode("utf-8")
        try:
            self.directory.mkdir(parents=True, exist_ok=True)

            fd, tmp = tempfile.mkstemp(suffix=".tmp", dir=self.directory)
            try:
                _write_all(fd, payload)
                os.fsync(fd)
            finally:
                os.close(fd)
            os.replace(tmp, path)
            tmp = None
            fsync_directory(self.directory)
            # An existing directory may have survived a failed sync in another attempt.
            for parent in self.directory.resolve().parents:
                fsync_directory(parent)
            return True
        except OSError as exc:
            self.last_error = f"{type(exc).__name__}:{exc.errno}"
            if tmp is not None:
                with suppress(OSError):
                    os.unlink(tmp)
            return False

    def pending(self) -> list[Path]:
        try:
            return sorted(path for path in self.directory.glob("*.json") if path.is_file())
        except OSError:
            return []

    def discard(self, path: Path) -> None:
        with suppress(OSError):
            path.unlink()


@dataclass
class WorkerContext:
    settings: WorkerSettings
    js: Any
    nc: Any
    registry: EngineRegistry
    recorder: GoldStandardRecorder
    state: HealthState
    slots: asyncio.Semaphore
    outbox: CompletionOutbox
    tasks: set[asyncio.Task[Any]] = field(default_factory=set)


async def _connect_with_retry(
    nats_module: Any,
    settings: WorkerSettings,
    stop: asyncio.Event,
    state: HealthState,
) -> Any:
    async def _mark_down() -> None:
        # nats-py rejects non-coroutine callbacks (InvalidCallbackTypeError) before connecting.
        # Invalidate readiness the instant the socket closes; the watchdog re-enables it only
        # after a bounded JetStream round-trip succeeds. Consumer setup state is kept so a
        # reconnect does not have to re-run pull_subscribe; consumers are not usable while the
        # connection is down, and nats_connected=false already fails readiness.
        state.nats_connected = False
        state.connection_generation += 1

    delay = 1.0
    while not stop.is_set():
        try:
            return await nats_module.connect(
                settings.nats_url,
                name=SERVICE_NAME,
                max_reconnect_attempts=-1,
                reconnect_time_wait=2,
                disconnected_cb=_mark_down,
                closed_cb=_mark_down,
            )
        except Exception as exc:
            log.error("NATS connect failed (%s); retrying in %.0fs", type(exc).__name__, delay)
            await _sleep_or_stop(stop, delay)
            delay = min(30.0, delay * 2)
    return None


async def _connection_watchdog(
    state: HealthState,
    nc: Any,
    js: Any,
    stream: str,
    stop: asyncio.Event,
) -> None:
    """Keep readiness tied to a real JetStream round-trip, not just an open TCP socket.

    A connected socket whose JetStream API calls fail (server restarting, account revoked) is not
    a usable dependency, so it reports ``nats_connected: false`` until the bounded check succeeds.
    Once consumers are bound, every durable must still exist (an operator or a stream reset can
    delete one); ``consumer_active`` stays false until it is restored. ``/healthz`` is unaffected.
    """
    while not stop.is_set():
        await _probe_once(state, nc, js, stream)
        await _sleep_or_stop(stop, 2.0)


async def _probe_once(state: HealthState, nc: Any, js: Any, stream: str) -> None:
    generation = state.connection_generation
    connected = bool(nc.is_connected)
    consumers_ok = True
    durables = state.durables
    if connected:
        try:
            await asyncio.wait_for(js.stream_info(stream), timeout=2.0)
        except asyncio.CancelledError:
            raise
        except Exception:
            connected = False
            state.last_error = "ERR_JETSTREAM_UNREACHABLE"
        else:
            for durable, subject in durables:
                try:
                    info = await asyncio.wait_for(js.consumer_info(stream, durable), timeout=2.0)
                except asyncio.CancelledError:
                    raise
                except Exception:
                    consumers_ok = False
                    state.last_error = "ERR_JETSTREAM_CONSUMER_MISSING"
                    break
                if info.config.filter_subject != subject:
                    consumers_ok = False
                    state.last_error = "ERR_JETSTREAM_CONSUMER_FILTER_MISMATCH"
                    break
    # A disconnect followed by a reconnect can leave the socket connected with stale probe results.
    connected = connected and bool(nc.is_connected) and generation == state.connection_generation
    state.nats_connected = connected
    if durables:
        state.consumer_active = connected and consumers_ok


async def _ensure_stream(js: Any, name: str) -> None:
    from nats.js.api import RetentionPolicy, StreamConfig
    from nats.js.errors import NotFoundError

    try:
        await js.stream_info(name)
        return
    except NotFoundError:
        pass
    try:
        await js.add_stream(
            config=StreamConfig(
                name=name,
                subjects=["accmis.>"],
                retention=RetentionPolicy.LIMITS,
            )
        )
    except Exception:
        # Another service may have created it concurrently.
        try:
            await js.stream_info(name)
        except Exception as exc:
            raise ModelUnavailable("ERR_STREAM_UNAVAILABLE") from exc


async def _object_bytes(value: Any, max_bytes: int, stem: str) -> bytes:
    """Materialise an object payload while enforcing the byte cap during buffering.

    A metadata check alone is racy: the object can be replaced between ``get_info`` and ``get``.
    The cap is therefore re-applied to every chunk as it is collected, before the digest check.
    """

    def check(total: int) -> None:
        if total > max_bytes:
            raise InvalidMedia(f"ERR_{stem}_TOO_LARGE")

    data = getattr(value, "data", value)
    if isinstance(data, (bytes, bytearray, memoryview)):
        check(len(data))
        return bytes(data)
    if hasattr(data, "__aiter__"):
        chunks: list[bytes] = []
        total = 0
        async for chunk in data:
            if not isinstance(chunk, (bytes, bytearray, memoryview)):
                raise InvalidMedia("ERR_INVALID_OBJECT_STREAM")
            part = bytes(chunk)
            total += len(part)
            check(total)
            chunks.append(part)
        return b"".join(chunks)
    if isinstance(data, (list, tuple)):
        chunks = []
        total = 0
        for chunk in data:
            part = bytes(chunk)
            total += len(part)
            check(total)
            chunks.append(part)
        return b"".join(chunks)
    raise InvalidMedia("ERR_INVALID_OBJECT_STREAM")


async def _read_object(ctx: WorkerContext, ref: BlobRef, max_bytes: int, stem: str) -> bytes:
    store = await ctx.js.object_store(ref.bucket)
    try:
        info = await store.get_info(ref.name)
        size = int(getattr(info, "size", 0) or 0)
        if size > max_bytes:
            raise InvalidMedia(f"ERR_{stem}_TOO_LARGE")
    except InvalidMedia:
        raise
    except Exception:
        pass

    obj = await store.get(ref.name)
    data = await _object_bytes(obj, max_bytes, stem)
    if not data:
        raise InvalidMedia(f"ERR_EMPTY_{stem}")
    if not hmac.compare_digest(hashlib.sha256(data).hexdigest(), ref.sha256):
        raise InvalidMedia("ERR_EVIDENCE_DIGEST_MISMATCH")
    return data


async def _resolve_payload(ctx: WorkerContext, payload: Payload, max_bytes: int, stem: str) -> bytes:
    if payload.inline is not None:
        if len(payload.inline) > max_bytes:
            raise InvalidMedia(f"ERR_{stem}_TOO_LARGE")
        return payload.inline
    if payload.ref is None:  # guarded by the contract parser; keeps the type checker honest
        raise InvalidMedia(f"ERR_EMPTY_{stem}")
    return await _read_object(ctx, payload.ref, max_bytes, stem)


async def _finalize(
    ctx: WorkerContext,
    kind: str,
    job_id: str,
    helpform_id: str | None,
    narrative: str,
    *,
    stt: TranscriptionResult | None,
    ocr: ReceiptForensicsResult | None,
    readback: dict[str, Any] | None = None,
    readback_reasons: list[str] | None = None,
    language: str | None = None,
    pre_normalized: bool = False,
) -> dict[str, Any]:
    # `VoiceEngine.transcribe` already applies the Sheng glossary; normalising twice would emit
    # "Wakili (advocate) (advocate)" into the sealed record. OCR text and free narrative are raw.
    normalized = " ".join(narrative.split()) if pre_normalized else normalize_kenyan_lexemes(narrative)
    reasons: list[str] = []

    embedding: list[float] = []
    embedding_model_id = UNAVAILABLE_MODEL_ID
    soppec: SoppecSuggestion | None = None
    if ctx.registry.embedder.available:
        try:
            emb = await run_bounded_inference(ctx.registry.embedder.embed, normalized)
            embedding, embedding_model_id = emb.vector, emb.model_id
            if emb.model_id != BGE_M3_MODEL_ID:
                reasons.append("EMBEDDING_FALLBACK_HASH_PROJECTION")
            if emb.is_zero:
                reasons.append("EMPTY_NARRATIVE_EMBEDDING")
            else:
                soppec = await run_bounded_inference(ctx.registry.classifier.suggest, emb.vector)
                if soppec.requires_review:
                    reasons.append(f"SOPPEC_REQUIRES_REVIEW:{soppec.confidence:.3f}")
        except ModelUnavailable as exc:
            reasons.append(exc.code)
    else:
        reasons.append("EMBEDDING_MODEL_UNAVAILABLE")

    if stt is not None and stt.requires_human_review:
        # The engine's own verdict (low confidence or empty transcript) must survive even when a
        # caller-supplied fallback narrative scores well downstream.
        reasons.append(f"STT_REQUIRES_REVIEW:{stt.confidence:.3f}")
    if ocr is not None:
        reasons.extend(ocr.review_reasons)
    reasons.extend(readback_reasons or [])

    quality = evaluate_ai_extraction_quality(
        stt.confidence if stt else None,
        ocr.ocr_confidence if ocr else None,
        ocr.tamper_risk_score if ocr else 0.0,
        extra_reasons=reasons,
    )

    fields: dict[str, Any] = {
        "language": language or (stt.detected_language if stt else None),
        "normalized_narrative": normalized,
        "embedding_1024": embedding,
        "embedding_model_id": embedding_model_id,
        "ai_suggested_soppec": soppec.suggested_code if soppec else None,
        "ai_soppec_confidence": soppec.confidence if soppec else None,
        "ai_soppec_similarity": soppec.similarity if soppec else None,
        "ai_soppec_margin": soppec.margin if soppec else None,
        "ai_soppec_candidates": soppec.candidates if soppec else [],
        "stt_confidence": stt.confidence if stt else None,
        "stt_duration_seconds": stt.duration_seconds if stt else None,
        "readback_available": False,
        "readback_wav_base64": "",
        "ocr_confidence": ocr.ocr_confidence if ocr else None,
        "ocr_media_type": ocr.media_type if ocr else None,
        "mpesa_tx_codes": ocr.mpesa_tx_codes if ocr else [],
        "extracted_amounts_kes": ocr.extracted_amounts_kes if ocr else [],
        "tamper_risk_score": ocr.tamper_risk_score if ocr else 0.0,
        "tamper_indicators": ocr.tamper_indicators if ocr else [],
        "needs_human_verification": quality.needs_human_verification,
        "review_reasons": quality.review_reasons,
        "suggested_priority": quality.suggested_priority,
        "model_ids": {
            "stt": ctx.registry.voice.model_id if stt else None,
            "ocr": ctx.registry.ocr.model_id if ocr else None,
            "embedding": embedding_model_id,
        },
    }
    fields.update(readback or {})
    return completion_envelope(kind, job_id, helpform_id, status="COMPLETED", **fields)


_OBJECT_KEY_CHARS: Final[frozenset[str]] = frozenset(
    "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._-=/"
)


def _object_key_segment(value: str) -> str:
    """Map a job id onto the object-store key alphabet (no ':' and friends)."""
    cleaned = "".join(ch if ch in _OBJECT_KEY_CHARS else "_" for ch in value)
    return cleaned.strip("/")[:96] or "job"


async def _readback_fields(
    ctx: WorkerContext, job_id: str, wav: bytes | None
) -> tuple[dict[str, Any], list[str]]:
    """Inline short clips; offload long ones so the completion envelope never exceeds NATS' limit."""
    if not wav:
        return {"readback_available": False, "readback_wav_base64": ""}, []
    if len(wav) <= MAX_INLINE_READBACK_BYTES:
        return {
            "readback_available": True,
            "readback_wav_base64": base64.b64encode(wav).decode("ascii"),
        }, []

    digest = hashlib.sha256(wav).hexdigest()
    ref = {
        "bucket": READBACK_BUCKET,
        "name": f"{_object_key_segment(job_id)}/{digest[:16]}.wav",
        "sha256": digest,
    }
    try:
        # Open an existing bucket; only create it on first use so an operator's bucket tuning
        # (max_bytes / replicas / TTL) is never overwritten by a routine read-back upload.
        try:
            store = await ctx.js.object_store(READBACK_BUCKET)
        except Exception:
            create = getattr(ctx.js, "create_object_store", None)
            if create is None:
                raise
            # 24h lifecycle: covers the citizen/clerk confirmation window without retaining a
            # second copy of the voice recording. An existing bucket keeps its operator tuning.
            store = await create(READBACK_BUCKET, ttl=READBACK_TTL_SECONDS)
        await store.put(ref["name"], wav)
    except Exception as exc:
        log.error("read-back upload failed (%s)", type(exc).__name__)
        return {
            "readback_available": False,
            "readback_wav_base64": "",
            "readback_error": "ERR_READBACK_UPLOAD_FAILED",
        }, ["ERR_READBACK_UPLOAD_FAILED"]
    return {
        "readback_available": True,
        "readback_wav_base64": "",
        "readback_object": ref,
    }, []


async def process_voice_job(ctx: WorkerContext, job: Any) -> dict[str, Any]:
    audio = await _resolve_payload(ctx, job.audio, MAX_AUDIO_BYTES, "AUDIO")
    stt: TranscriptionResult = await run_bounded_inference(
        ctx.registry.voice.transcribe, audio, job.language
    )
    narrative = stt.normalized_transcript or job.narrative_text
    readback, readback_reasons = await _readback_fields(ctx, job.job_id, stt.readback_wav_bytes)
    return await _finalize(
        ctx,
        KIND_VOICE,
        job.job_id,
        job.helpform_id,
        narrative,
        stt=stt,
        ocr=None,
        readback=readback,
        readback_reasons=readback_reasons,
        pre_normalized=bool(stt.normalized_transcript),
    )


async def process_ocr_job(ctx: WorkerContext, job: Any) -> dict[str, Any]:
    image = await _resolve_payload(ctx, job.image, MAX_IMAGE_BYTES, "IMAGE")
    ocr: ReceiptForensicsResult = await run_bounded_inference(ctx.registry.ocr.inspect, image)
    # OCR text is forensic evidence; it is whitespace-collapsed but never run through the Sheng
    # glossary, which could rewrite a genuine word on a payment slip.
    return await _finalize(
        ctx,
        KIND_OCR,
        job.job_id,
        job.helpform_id,
        ocr.extracted_text,
        stt=None,
        ocr=ocr,
        pre_normalized=True,
    )


async def _publish(ctx: WorkerContext, envelope: dict[str, Any], dedupe_id: str) -> None:
    payload = json.dumps(envelope, ensure_ascii=False, separators=(",", ":")).encode("utf-8")
    if len(payload) > MAX_ENVELOPE_BYTES:
        # A publish that exceeds max_payload would NAK forever; fail loudly instead.
        raise EnvelopeTooLarge(f"ERR_COMPLETION_TOO_LARGE:{len(payload)}")
    await ctx.js.publish(COMPLETED_SUBJECT, payload, headers={"Nats-Msg-Id": dedupe_id})


def _completion_id(kind: str, job_id: str) -> str:
    """One terminal identity per job, shared by the COMPLETED and FAILED publish."""
    return completion_id(kind, job_id)


async def _reject(
    ctx: WorkerContext,
    msg: Any,
    kind: str,
    raw: bytes,
    code: str,
    *,
    retryable: bool,
    attempts: int = 0,
) -> None:
    job_id, helpform_id = best_effort_ids(raw)
    if job_id is not None:
        envelope = failed_completion(
            kind,
            job_id,
            helpform_id,
            code,
            retryable=retryable,
            attempts=attempts,
        )
        try:
            await _publish(ctx, envelope, _completion_id(kind, job_id))
        except EnvelopeTooLarge:
            # A FAILED envelope is tiny; reaching here means the stream ceiling is misconfigured.
            log.error("failed-completion envelope exceeds the stream ceiling for job %s", job_id)
            await msg.term()
            return
        except Exception as exc:
            log.error("failed-completion publish failed (%s)", type(exc).__name__)
            stored = await asyncio.to_thread(ctx.outbox.store, envelope, _completion_id(kind, job_id))
            if not stored:
                await _nak(msg, 5.0)
                return
            log.warning("failed completion spooled locally for job %s", job_id)
    await msg.term()


async def _flush_outbox(ctx: WorkerContext, stop: asyncio.Event) -> None:
    """Republish spooled terminal results, keeping files until NATS confirms the publish."""
    while not stop.is_set():
        for path in await asyncio.to_thread(ctx.outbox.pending):
            try:
                raw = await asyncio.to_thread(path.read_bytes)
            except OSError as exc:
                # An I/O error says nothing about the entry itself: keep it and retry next tick.
                log.warning("outbox entry %s not readable yet (%s)", path.name, type(exc).__name__)
                continue
            try:
                payload = json.loads(raw)
                dedupe_id = payload["dedupe_id"]
                envelope = payload["envelope"]
                if not isinstance(dedupe_id, str) or not isinstance(envelope, dict):
                    raise ValueError("invalid outbox entry")
            except (ValueError, KeyError, TypeError):
                log.error("discarding invalid outbox entry %s", path.name)
                await asyncio.to_thread(ctx.outbox.discard, path)
                continue
            try:
                await _publish(ctx, envelope, dedupe_id)
            except EnvelopeTooLarge as exc:
                # The stored payload can never fit the stream; retrying would spin forever.
                log.error("discarding oversized outbox entry %s (%s)", path.name, exc.code)
                await asyncio.to_thread(ctx.outbox.discard, path)
                continue
            except Exception as exc:  # NATS still unavailable; retry next tick
                log.debug("outbox flush deferred (%s)", type(exc).__name__)
                break
            await asyncio.to_thread(ctx.outbox.discard, path)
        await _sleep_or_stop(stop, OUTBOX_FLUSH_SECONDS)


async def _nak(msg: Any, delay: float) -> None:
    try:
        await msg.nak(delay=delay)
    except Exception as exc:
        log.warning("NAK failed (%s)", type(exc).__name__)


def _attempts(msg: Any) -> int:
    metadata = getattr(msg, "metadata", None)
    delivered = getattr(metadata, "num_delivered", 1) if metadata is not None else 1
    return max(1, int(delivered or 1))


async def _heartbeat(msg: Any, ack_wait_seconds: int) -> None:
    if not hasattr(msg, "in_progress"):
        return
    # A third of the ACK window keeps heartbeats strictly inside every accepted value, including
    # a deliberately short AI_ACK_WAIT_SECONDS (<5s); the old max(5s, wait/2) missed those.
    interval = max(0.5, ack_wait_seconds / 3.0)
    while True:
        await asyncio.sleep(interval)
        try:
            await msg.in_progress()
        except Exception:
            return


async def _handle_job(ctx: WorkerContext, msg: Any, kind: str) -> None:
    raw: bytes = msg.data
    # Heartbeats must cover inference, completion publication and message settlement, not just
    # inference: a slow NATS publish can otherwise let the ACK deadline expire.
    progress = asyncio.create_task(_heartbeat(msg, ctx.settings.ack_wait_seconds))
    try:
        try:
            job = parse_voice_job(raw) if kind == KIND_VOICE else parse_ocr_job(raw)
        except InvalidJob as exc:
            log.warning("discarding invalid %s envelope (%s)", kind, exc.code)
            await _reject(ctx, msg, kind, raw, exc.code, retryable=False)
            return

        try:
            if kind == KIND_VOICE:
                envelope = await process_voice_job(ctx, job)
            else:
                envelope = await process_ocr_job(ctx, job)
        except (InvalidJob, InvalidMedia) as exc:
            log.warning("discarding undecodable %s job (%s)", kind, exc.code)
            await _reject(ctx, msg, kind, raw, exc.code, retryable=False, attempts=_attempts(msg))
            return
        except ModelUnavailable as exc:
            attempts = _attempts(msg)
            if attempts >= ctx.settings.max_deliver:
                await _reject(ctx, msg, kind, raw, exc.code, retryable=False, attempts=attempts)
            else:
                await _nak(msg, min(30.0, 2.0 ** min(attempts, 5)))
            return
        except asyncio.CancelledError:
            raise
        except Exception as exc:
            attempts = _attempts(msg)
            log.error("job %s failed (%s), attempt %d", job.job_id, type(exc).__name__, attempts)
            if attempts >= ctx.settings.max_deliver:
                await _reject(ctx, msg, kind, raw, "ERR_RETRY_EXHAUSTED", retryable=False, attempts=attempts)
            else:
                await _nak(msg, min(30.0, 2.0 ** min(attempts, 5)))
            return

        completion_id = _completion_id(kind, job.job_id)
        try:
            await _publish(ctx, envelope, completion_id)
        except EnvelopeTooLarge as exc:
            # Permanent: report a small FAILED envelope instead of NAK-looping a huge one.
            log.error("completion envelope too large for job %s", job.job_id)
            await _reject(ctx, msg, kind, raw, exc.code, retryable=False, attempts=_attempts(msg))
            return
        except Exception as exc:
            log.error("completion publish failed (%s); spooling locally", type(exc).__name__)
            stored = await asyncio.to_thread(ctx.outbox.store, envelope, completion_id)
            if not stored:
                await _nak(msg, 5.0)
                return
        await msg.ack()
    finally:
        progress.cancel()
        with suppress(asyncio.CancelledError):
            await progress


async def _handle_override(ctx: WorkerContext, msg: Any) -> None:
    try:
        record = parse_override_event(msg.data)
    except ValueError as exc:
        log.warning("discarding invalid override event (%s)", str(exc)[:80])
        await msg.term()
        return
    ok = await asyncio.to_thread(ctx.recorder.record, record, record.identity)
    if not ok:
        attempts = _attempts(msg)
        log.error("gold-standard append failed (%s), attempt %d", ctx.recorder.last_error, attempts)
        if attempts >= ctx.settings.max_deliver:
            # Prefer dropping the training sample over an infinite poison-message loop.
            await msg.term()
        else:
            await _nak(msg, min(30.0, 10.0 * attempts))
        return
    ctx.state.overrides_recorded += 1
    await msg.ack()


async def _run_and_release(
    ctx: WorkerContext,
    handler: Callable[[WorkerContext, Any], Any],
    msg: Any,
) -> None:
    try:
        await handler(ctx, msg)
    except asyncio.CancelledError:
        raise
    except Exception as exc:
        log.error("message handler crashed (%s)", type(exc).__name__)
    finally:
        ctx.slots.release()


async def _consume(
    ctx: WorkerContext,
    sub: Any,
    handler: Callable[[WorkerContext, Any], Any],
    stop: asyncio.Event,
) -> None:
    while not stop.is_set():
        await ctx.slots.acquire()
        try:
            messages = await sub.fetch(1, timeout=1)
        except asyncio.CancelledError:
            ctx.slots.release()
            raise
        except Exception as exc:
            ctx.slots.release()
            if stop.is_set():
                return
            log.debug("fetch returned no message (%s)", type(exc).__name__)
            await _sleep_or_stop(stop, 0.5)
            continue
        if not messages:
            ctx.slots.release()
            continue
        task = asyncio.create_task(_run_and_release(ctx, handler, messages[0]))
        ctx.tasks.add(task)
        task.add_done_callback(ctx.tasks.discard)


def _durable_name(settings: WorkerSettings, name: str) -> str:
    """Namespaced durable, scoped to the configured contract generation (no replay on upgrade).

    The generation is validated (never rewritten) so two values can never share a durable.
    """
    generation = _durable_generation(settings.durable_generation)
    return f"{settings.durable_prefix}-{name.lower()}-g{generation}"


def _consumer_config(settings: WorkerSettings, *, max_ack_pending: int, ack_wait: int) -> Any:
    from nats.js.api import AckPolicy, ConsumerConfig, DeliverPolicy

    return ConsumerConfig(
        ack_policy=AckPolicy.EXPLICIT,
        ack_wait=ack_wait,
        max_deliver=settings.max_deliver,
        max_ack_pending=max_ack_pending,
        # Retained pre-cutover submissions are never replayed; see the module upgrade policy.
        deliver_policy=DeliverPolicy.NEW,
    )


async def run() -> int:
    _configure_logging()
    settings = WorkerSettings.from_env()
    log.info("starting %s (concurrency=%d, strict_models=%s)", SERVICE_NAME, settings.concurrency, settings.strict_models)

    configure_inference_pool(settings.concurrency)
    state = HealthState()
    health_server = start_health_server(state, settings.health_port)
    registry = EngineRegistry.build(settings)
    recorder = GoldStandardRecorder(
        settings.gold_standard_path,
        enabled=settings.gold_standard_enabled,
    )
    stop = asyncio.Event()
    loop = asyncio.get_running_loop()
    for sig in (signal.SIGINT, signal.SIGTERM):
        with suppress(NotImplementedError, RuntimeError):
            loop.add_signal_handler(sig, stop.set)

    import nats

    nc = await _connect_with_retry(nats, settings, stop, state)
    if nc is None:
        health_server.shutdown()
        health_server.server_close()
        await asyncio.to_thread(shutdown_inference_pool)
        return 0

    state.nats_connected = True
    tasks: list[asyncio.Task[Any]] = []
    subscriptions: list[Any] = []
    load_task: asyncio.Task[Any] | None = None
    context: WorkerContext | None = None
    try:
        js = nc.jetstream()
        if settings.ensure_stream:
            await _ensure_stream(js, settings.stream)

        context = WorkerContext(
            settings=settings,
            js=js,
            nc=nc,
            registry=registry,
            recorder=recorder,
            state=state,
            slots=asyncio.Semaphore(settings.concurrency),
            outbox=CompletionOutbox(settings.outbox_dir),
        )
        tasks.append(asyncio.create_task(_connection_watchdog(state, nc, js, settings.stream, stop)))
        tasks.append(asyncio.create_task(_flush_outbox(context, stop)))
        load_task = asyncio.create_task(registry.load_with_retry(stop))
        if not await registry.wait_ready(stop):
            return 0
        state.engines_ready = True
        state.loaded_engines = registry.loaded_names()
        state.last_error = registry.last_error
        log.info("AI engines ready: %s", ",".join(state.loaded_engines))

        specs = (
            (KIND_VOICE, VOICE_SUBJECT, _handle_job),
            (KIND_OCR, OCR_SUBJECT, _handle_job),
            ("OVERRIDE", OVERRIDE_SUBJECT, _handle_override),
        )
        for name, subject, handler in specs:
            if name == "OVERRIDE":
                config = _consumer_config(settings, max_ack_pending=4, ack_wait=30)
                handler_fn: Callable[[WorkerContext, Any], Any] = handler  # type: ignore[assignment]
            else:
                config = _consumer_config(
                    settings,
                    max_ack_pending=settings.concurrency,
                    ack_wait=settings.ack_wait_seconds,
                )
                handler_fn = partial(_handle_job, kind=name)
            sub = await js.pull_subscribe(
                subject,
                durable=_durable_name(settings, name),
                stream=settings.stream,
                config=config,
            )
            subscriptions.append(sub)
            tasks.append(asyncio.create_task(_consume(context, sub, handler_fn, stop)))

        # The watchdog sets readiness after checking every bound durable and its subject.
        state.durables = tuple((_durable_name(settings, name), subject) for name, subject, _ in specs)
        log.info("consuming %s", ", ".join(spec[1] for spec in specs))
        await stop.wait()
        return 0
    except asyncio.CancelledError:
        return 0
    except Exception as exc:
        state.last_error = type(exc).__name__
        log.exception("fatal worker error")
        return 1
    finally:
        state.consumer_active = False
        state.engines_ready = False
        if load_task is not None:
            load_task.cancel()
            with suppress(asyncio.CancelledError):
                await load_task
        for task in list(tasks):
            task.cancel()
        if tasks:
            await asyncio.gather(*tasks, return_exceptions=True)
        if context is not None and context.tasks:
            _done, pending = await asyncio.wait(
                list(context.tasks), timeout=settings.shutdown_grace_seconds
            )
            for task in pending:
                task.cancel()
            if pending:
                await asyncio.gather(*pending, return_exceptions=True)
        for sub in subscriptions:
            with suppress(Exception):
                await sub.unsubscribe()
        with suppress(Exception):
            await nc.drain()
        health_server.shutdown()
        health_server.server_close()
        await asyncio.to_thread(shutdown_inference_pool)


def main() -> int:
    try:
        return asyncio.run(run())
    except KeyboardInterrupt:
        return 0


if __name__ == "__main__":
    raise SystemExit(main())
