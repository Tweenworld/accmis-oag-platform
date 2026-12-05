from __future__ import annotations

import asyncio
import base64
import hashlib
import json
import tempfile
import unittest
from dataclasses import replace
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import AsyncMock, patch

import worker_main as worker
from contracts import (
    COMPLETED_SUBJECT,
    KIND_OCR,
    KIND_VOICE,
    READBACK_BUCKET,
    InvalidMedia,
)
from ocr_forensics import ReceiptForensicsResult
from semantic_embedder import BGE_M3_DIM, BGE_M3_MODEL_ID, Embedding
from soppec_classifier import SoppecSuggestion
from stt_tts_pipeline import TranscriptionResult


def _settings(**overrides):
    defaults = {
        "nats_url": "nats://test:4222",
        "health_port": 8090,
        "stream": "ACCMIS_EVENTS",
        "durable_prefix": "test-worker",
        "concurrency": 2,
        "ack_wait_seconds": 300,
        "max_deliver": 3,
        "models_dir": Path("/models"),
        "strict_models": True,
        "required_engines": frozenset({"voice", "embedder"}),
        "model_retry_seconds": 1,
        "shutdown_grace_seconds": 1,
        "gold_standard_path": Path("/tmp/overrides.jsonl"),
        "gold_standard_enabled": False,
        "ensure_stream": False,
        "durable_generation": "1",
        "outbox_dir": Path(tempfile.gettempdir()) / "accmis-ai-worker-tests-outbox",
    }
    defaults.update(overrides)
    return worker.WorkerSettings(**defaults)


def _transcription() -> TranscriptionResult:
    return TranscriptionResult(
        raw_transcript="Wakili alikula mbesha",
        normalized_transcript="Wakili (advocate) alikula (misappropriated) mbesha (money)",
        detected_language="sw",
        confidence=0.91,
        duration_seconds=1.0,
        requires_human_review=False,
        readback_wav_bytes=b"RIFF",
    )


def _receipt() -> ReceiptForensicsResult:
    return ReceiptForensicsResult(
        media_type="image/jpeg",
        extracted_text="QK89X2M1LP Confirmed. Ksh150,000.00",
        mpesa_tx_codes=["QK89X2M1LP"],
        extracted_amounts_kes=["150000.00"],
        tamper_risk_score=0.60,
        tamper_indicators=["EXIF_EDITING_SOFTWARE:PHOTOSHOP"],
        ocr_confidence=0.94,
    )


def _suggestion() -> SoppecSuggestion:
    return SoppecSuggestion(
        suggested_code="WITHHOLDING_FUNDS",
        confidence=0.93,
        similarity=0.81,
        margin=0.22,
        candidates=[{"code": "WITHHOLDING_FUNDS", "confidence": 0.93, "similarity": 0.81}],
        requires_review=False,
    )


def _outbox(store=None):
    return SimpleNamespace(
        store=store or (lambda envelope, dedupe_id: True),
        pending=lambda: [],
        discard=lambda path: None,
    )


def _context(*, transcribe=None, inspect=None, embed=None, suggest=None, publish=None, recorder=None, outbox=None):
    voice = SimpleNamespace(
        transcribe=transcribe or (lambda audio, language: _transcription()),
        model_id="faster-whisper/test/int8",
        loaded=True,
    )
    ocr = SimpleNamespace(
        inspect=inspect or (lambda data: _receipt()),
        model_id="paddleocr-2/en",
        loaded=True,
    )
    embedder = SimpleNamespace(
        available=True,
        embed=embed or (lambda text: Embedding([1.0] + [0.0] * (BGE_M3_DIM - 1), BGE_M3_MODEL_ID)),
        model_id=BGE_M3_MODEL_ID,
    )
    classifier = SimpleNamespace(suggest=suggest or (lambda vector: _suggestion()))
    registry = SimpleNamespace(voice=voice, ocr=ocr, embedder=embedder, classifier=classifier)
    js = SimpleNamespace(
        publish=AsyncMock(side_effect=publish) if publish else AsyncMock(),
        object_store=AsyncMock(),
    )
    return worker.WorkerContext(
        settings=_settings(),
        js=js,
        nc=SimpleNamespace(is_connected=True),
        registry=registry,
        recorder=recorder or SimpleNamespace(record=lambda record, identity=None: True, last_error=None),
        state=worker.HealthState(nats_connected=True, engines_ready=True, consumer_active=True),
        slots=asyncio.Semaphore(2),
        outbox=outbox or _outbox(),
    )


def _msg(data: bytes, *, delivered: int = 1):
    return SimpleNamespace(
        data=data,
        metadata=SimpleNamespace(num_delivered=delivered),
        ack=AsyncMock(),
        nak=AsyncMock(),
        term=AsyncMock(),
        in_progress=AsyncMock(),
    )


def _voice_job(**overrides) -> bytes:
    payload = {
        "kind": KIND_VOICE,
        "job_id": "job-001",
        "helpform_id": "hf-001",
        "language": "sw",
        "audio_base64": base64.b64encode(b"audio").decode("ascii"),
    }
    payload.update(overrides)
    return json.dumps(payload).encode()


def _ocr_job(**overrides) -> bytes:
    payload = {
        "kind": KIND_OCR,
        "job_id": "job-002",
        "helpform_id": "hf-002",
        "image_base64": base64.b64encode(b"image").decode("ascii"),
    }
    payload.update(overrides)
    return json.dumps(payload).encode()


class HandlerTests(unittest.IsolatedAsyncioTestCase):
    async def test_voice_job_publishes_before_ack(self) -> None:
        release = asyncio.Event()
        published = asyncio.Event()

        async def blocked_publish(*args, **kwargs) -> None:
            published.set()
            await release.wait()

        ctx = _context(publish=blocked_publish)
        msg = _msg(_voice_job())

        task = asyncio.create_task(worker._handle_job(ctx, msg, KIND_VOICE))
        await asyncio.wait_for(published.wait(), timeout=2)
        # ACK must not be settled while the terminal publish is still in flight.
        msg.ack.assert_not_awaited()
        release.set()
        await asyncio.wait_for(task, timeout=2)

        args, kwargs = ctx.js.publish.call_args
        envelope = json.loads(args[1])
        self.assertEqual(args[0], COMPLETED_SUBJECT)
        self.assertEqual(envelope["status"], "COMPLETED")
        self.assertEqual(envelope["kind"], KIND_VOICE)
        self.assertEqual(envelope["job_id"], "job-001")
        self.assertIn("advocate", envelope["normalized_narrative"])
        self.assertEqual(envelope["embedding_model_id"], BGE_M3_MODEL_ID)
        self.assertEqual(envelope["ai_suggested_soppec"], "WITHHOLDING_FUNDS")
        self.assertTrue(envelope["readback_available"])
        self.assertEqual(kwargs["headers"]["Nats-Msg-Id"], "ai-voice-job-001")
        msg.ack.assert_awaited_once()
        msg.nak.assert_not_awaited()
        msg.term.assert_not_awaited()

    async def test_malformed_envelope_without_ids_is_terminated(self) -> None:
        ctx = _context()
        msg = _msg(b"not json")

        await worker._handle_job(ctx, msg, KIND_VOICE)

        msg.term.assert_awaited_once()
        ctx.js.publish.assert_not_awaited()

    async def test_malformed_envelope_with_ids_reports_failure(self) -> None:
        ctx = _context()
        msg = _msg(json.dumps({"job_id": "job-003"}).encode())

        await worker._handle_job(ctx, msg, KIND_VOICE)

        envelope = json.loads(ctx.js.publish.call_args.args[1])
        self.assertEqual(envelope["status"], "FAILED")
        self.assertEqual(envelope["error_code"], "ERR_AUDIO_PAYLOAD_REQUIRED")
        msg.term.assert_awaited_once()

    async def test_undecodable_media_is_terminal_and_reported(self) -> None:
        def bad_transcribe(audio, language):
            raise InvalidMedia("ERR_INVALID_AUDIO")

        ctx = _context(transcribe=bad_transcribe)
        msg = _msg(_voice_job())

        await worker._handle_job(ctx, msg, KIND_VOICE)

        envelope = json.loads(ctx.js.publish.call_args.args[1])
        self.assertEqual(envelope["error_code"], "ERR_INVALID_AUDIO")
        self.assertFalse(envelope["retryable"])
        msg.term.assert_awaited_once()

    async def test_transient_failure_is_naked_with_backoff(self) -> None:
        def flaky(audio, language):
            raise RuntimeError("model crashed")

        ctx = _context(transcribe=flaky)
        msg = _msg(_voice_job(), delivered=1)

        await worker._handle_job(ctx, msg, KIND_VOICE)

        msg.nak.assert_awaited_once_with(delay=2.0)
        msg.ack.assert_not_awaited()
        msg.term.assert_not_awaited()

    async def test_retry_exhaustion_is_reported_then_terminated(self) -> None:
        def flaky(audio, language):
            raise RuntimeError("model crashed")

        ctx = _context(transcribe=flaky)
        msg = _msg(_voice_job(), delivered=3)

        await worker._handle_job(ctx, msg, KIND_VOICE)

        envelope = json.loads(ctx.js.publish.call_args.args[1])
        self.assertEqual(envelope["error_code"], "ERR_RETRY_EXHAUSTED")
        msg.term.assert_awaited_once()

    async def test_publish_failure_spools_then_acknowledges(self) -> None:
        stored: list[tuple[dict, str]] = []

        def store(envelope: dict, dedupe_id: str) -> bool:
            stored.append((envelope, dedupe_id))
            return True

        ctx = _context(publish=RuntimeError("nats is gone"), outbox=_outbox(store=store))
        msg = _msg(_voice_job())

        await worker._handle_job(ctx, msg, KIND_VOICE)

        self.assertEqual(stored[0][1], "ai-voice-job-001")
        self.assertEqual(stored[0][0]["status"], "COMPLETED")
        msg.ack.assert_awaited_once()
        msg.nak.assert_not_awaited()

    async def test_publish_and_outbox_failure_never_acknowledges(self) -> None:
        ctx = _context(
            publish=RuntimeError("nats is gone"),
            outbox=_outbox(store=lambda envelope, dedupe_id: False),
        )
        msg = _msg(_voice_job())

        await worker._handle_job(ctx, msg, KIND_VOICE)

        msg.ack.assert_not_awaited()
        msg.nak.assert_awaited_once_with(delay=5.0)

    async def test_oversized_completion_is_never_published(self) -> None:
        ctx = _context()
        with patch.object(worker, "MAX_ENVELOPE_BYTES", 10), self.assertRaises(worker.EnvelopeTooLarge):
            await worker._publish(ctx, {"job": "x" * 64}, "dedupe")
        ctx.js.publish.assert_not_awaited()

    async def test_oversized_completion_reports_a_failed_envelope(self) -> None:
        ctx = _context()
        msg = _msg(_voice_job())
        with (
            patch.object(worker, "_publish", AsyncMock(side_effect=worker.EnvelopeTooLarge("too big"))),
            patch.object(worker, "_reject", AsyncMock()) as reject,
        ):
            await worker._handle_job(ctx, msg, KIND_VOICE)

        reject.assert_awaited_once()
        self.assertFalse(reject.call_args.kwargs["retryable"])

    async def test_ocr_job_uses_only_the_image_and_escalates_tamper(self) -> None:
        seen: list[bytes] = []

        def inspect(data):
            seen.append(data)
            return _receipt()

        ctx = _context(inspect=inspect)
        msg = _msg(_ocr_job(ocr_fallback_text="QK89X2M1LP Ksh999,999.00"))

        await worker._handle_job(ctx, msg, KIND_OCR)

        self.assertEqual(seen, [b"image"])
        envelope = json.loads(ctx.js.publish.call_args.args[1])
        self.assertEqual(envelope["kind"], KIND_OCR)
        self.assertEqual(envelope["suggested_priority"], "P0_FORENSIC_REVIEW")
        self.assertIn("HIGH_RECEIPT_TAMPER_RISK:0.60", envelope["review_reasons"])
        self.assertTrue(envelope["needs_human_verification"])

    async def test_object_ref_with_matching_digest_is_processed(self) -> None:
        payload = b"sealed-audio-bytes"
        store = SimpleNamespace(
            get_info=AsyncMock(return_value=SimpleNamespace(size=len(payload))),
            get=AsyncMock(return_value=SimpleNamespace(data=payload)),
        )
        seen: list[bytes] = []

        def transcribe(audio, language):
            seen.append(audio)
            return _transcription()

        ctx = _context(transcribe=transcribe)
        ctx.js.object_store = AsyncMock(return_value=store)
        msg = _msg(
            _voice_job(
                audio_base64=None,
                audio_object={
                    "bucket": "accmis-ai-inbox",
                    "name": "2026/11/a.opus",
                    "sha256": hashlib.sha256(payload).hexdigest(),
                },
            )
        )

        await worker._handle_job(ctx, msg, KIND_VOICE)

        self.assertEqual(seen, [payload])
        msg.ack.assert_awaited_once()

    async def test_large_readback_is_offloaded_to_the_object_store(self) -> None:
        wav = b"RIFF" + b"\x00" * 4
        store = SimpleNamespace(put=AsyncMock())
        ctx = _context(transcribe=lambda audio, language: replace(_transcription(), readback_wav_bytes=wav))
        ctx.js.object_store = AsyncMock(side_effect=RuntimeError("bucket does not exist"))
        ctx.js.create_object_store = AsyncMock(return_value=store)

        with patch.object(worker, "MAX_INLINE_READBACK_BYTES", 2):
            await worker._handle_job(ctx, _msg(_voice_job()), KIND_VOICE)

        envelope = json.loads(ctx.js.publish.call_args.args[1])
        self.assertEqual(envelope["readback_wav_base64"], "")
        self.assertTrue(envelope["readback_available"])
        ref = envelope["readback_object"]
        self.assertEqual(ref["bucket"], READBACK_BUCKET)
        self.assertEqual(ref["sha256"], hashlib.sha256(wav).hexdigest())
        self.assertEqual(ref["name"], f"job-001/{ref['sha256'][:16]}.wav")
        store.put.assert_awaited_once_with(ref["name"], wav)
        ctx.js.publish.assert_awaited_once()

    async def test_readback_upload_failure_degrades_honestly(self) -> None:
        ctx = _context()
        ctx.js.object_store = AsyncMock(side_effect=RuntimeError("bucket does not exist"))
        ctx.js.create_object_store = AsyncMock(side_effect=RuntimeError("no bucket"))
        msg = _msg(_voice_job())

        with patch.object(worker, "MAX_INLINE_READBACK_BYTES", 2):
            await worker._handle_job(ctx, msg, KIND_VOICE)

        envelope = json.loads(ctx.js.publish.call_args.args[1])
        self.assertFalse(envelope["readback_available"])
        self.assertEqual(envelope["readback_error"], "ERR_READBACK_UPLOAD_FAILED")
        self.assertIn("ERR_READBACK_UPLOAD_FAILED", envelope["review_reasons"])
        msg.ack.assert_awaited_once()

    async def test_ocr_text_is_preserved_verbatim_not_sheng_rewritten(self) -> None:
        # "Wakili" is a glossary term: the voice path would append "(advocate)"; OCR must not.
        text = "QK89X2M1LP Confirmed. Ksh150,000.00 paid to Wakili Chambers"
        ctx = _context(inspect=lambda data: replace(_receipt(), extracted_text=text))
        msg = _msg(_ocr_job(image_base64=base64.b64encode(b"image").decode("ascii")))

        await worker._handle_job(ctx, msg, KIND_OCR)

        envelope = json.loads(ctx.js.publish.call_args.args[1])
        self.assertEqual(envelope["normalized_narrative"], text)
        self.assertNotIn("(advocate)", envelope["normalized_narrative"])

    async def test_voice_engine_review_flag_survives_a_confident_fallback(self) -> None:
        low = replace(_transcription(), raw_transcript="", normalized_transcript="", confidence=0.95, requires_human_review=True)
        ctx = _context(transcribe=lambda audio, language: low)
        msg = _msg(_voice_job(narrative_text="Wakili withheld my settlement money"))

        await worker._handle_job(ctx, msg, KIND_VOICE)

        envelope = json.loads(ctx.js.publish.call_args.args[1])
        self.assertTrue(envelope["needs_human_verification"])
        self.assertNotEqual(envelope["suggested_priority"], "AUTO_ACCEPTED")
        self.assertTrue(any(r.startswith("STT_REQUIRES_REVIEW") for r in envelope["review_reasons"]))
        self.assertIn("settlement", envelope["normalized_narrative"])

    async def test_object_ref_digest_mismatch_is_terminal(self) -> None:
        store = SimpleNamespace(
            get_info=AsyncMock(return_value=SimpleNamespace(size=5)),
            get=AsyncMock(return_value=SimpleNamespace(data=b"audio")),
        )
        ctx = _context()
        ctx.js.object_store = AsyncMock(return_value=store)
        msg = _msg(
            _voice_job(
                audio_base64=None,
                audio_object={
                    "bucket": "accmis-ai-inbox",
                    "name": "2026/11/a.opus",
                    "sha256": "0" * 64,
                },
            )
        )

        await worker._handle_job(ctx, msg, KIND_VOICE)

        envelope = json.loads(ctx.js.publish.call_args.args[1])
        self.assertEqual(envelope["error_code"], "ERR_EVIDENCE_DIGEST_MISMATCH")
        msg.term.assert_awaited_once()

    async def test_override_event_is_recorded_and_acknowledged(self) -> None:
        recorded: list[object] = []
        identities: list[str | None] = []

        def record(entry: object, identity: str | None = None) -> bool:
            recorded.append(entry)
            identities.append(identity)
            return True

        ctx = _context(recorder=SimpleNamespace(record=record, last_error=None))
        msg = _msg(
            json.dumps(
                {
                    "job_id": "job-004",
                    "final_code": "WITHHOLDING_FUNDS",
                    "predicted_code": "FAILURE_TO_ACCOUNT",
                }
            ).encode()
        )

        await worker._handle_override(ctx, msg)

        self.assertEqual(len(recorded), 1)
        self.assertIsNotNone(identities[0])
        self.assertEqual(len(identities[0]), 64)
        self.assertEqual(ctx.state.overrides_recorded, 1)
        msg.ack.assert_awaited_once()

    async def test_invalid_override_event_is_terminated(self) -> None:
        ctx = _context()
        msg = _msg(b'{"job_id":"job-005","final_code":"NOT_A_CODE"}')

        await worker._handle_override(ctx, msg)

        msg.term.assert_awaited_once()
        msg.ack.assert_not_awaited()


class ReadinessTests(unittest.TestCase):
    def test_readyz_requires_nats_engines_and_active_consumers(self) -> None:
        state = worker.HealthState()
        self.assertFalse(state.ready())
        state.nats_connected = True
        self.assertFalse(state.ready())
        state.engines_ready = True
        self.assertFalse(state.ready())
        state.consumer_active = True
        self.assertTrue(state.ready())
        self.assertEqual(state.snapshot()["status"], "ok")
        self.assertEqual(state.snapshot()["consumer_active"], True)

    def test_snapshot_uses_one_sample_for_status_and_fields(self) -> None:
        state = worker.HealthState(nats_connected=True, engines_ready=True, consumer_active=True)
        body = state.snapshot()
        self.assertEqual(body["status"], "ok")
        self.assertTrue(body["nats_connected"])
        self.assertTrue(body["engines_ready"])
        self.assertTrue(body["consumer_active"])
