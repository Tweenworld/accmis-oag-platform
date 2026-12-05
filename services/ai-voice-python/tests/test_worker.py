from __future__ import annotations

import asyncio
import base64
import hashlib
import json
import tempfile
import threading
import unittest
from concurrent.futures import ThreadPoolExecutor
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
    VOICE_SUBJECT,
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
        # At-least-once contract: the envelope carries the same identity as the Nats-Msg-Id.
        self.assertEqual(envelope["completion_id"], "ai-voice-job-001")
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


class DurableGenerationTests(unittest.TestCase):
    def test_invalid_generation_is_rejected_not_rewritten(self) -> None:
        for raw in ("a.b", "", "x" * 33, "g 1", "\u00e9"):
            with self.assertRaises(ValueError):
                worker._durable_generation(raw)

    def test_generation_bump_produces_a_new_durable(self) -> None:
        first = worker._durable_name(_settings(durable_generation="1"), "VOICE")
        second = worker._durable_name(_settings(durable_generation="2"), "VOICE")
        self.assertEqual(first, "test-worker-voice-g1")
        self.assertNotEqual(first, second)

    def test_from_env_refuses_an_invalid_generation(self) -> None:
        with patch.dict("os.environ", {"AI_DURABLE_GENERATION": "a.b"}), self.assertRaises(ValueError):
            worker.WorkerSettings.from_env()


class CompletionOutboxTests(unittest.TestCase):
    def setUp(self) -> None:
        self._tmp = tempfile.TemporaryDirectory()
        self.directory = Path(self._tmp.name) / "nested" / "outbox"

    def tearDown(self) -> None:
        self._tmp.cleanup()

    def test_partial_writes_are_completed(self) -> None:
        real_write = worker.os.write

        def three_bytes_at_a_time(fd: int, data) -> int:
            return real_write(fd, bytes(data[:3]))

        outbox = worker.CompletionOutbox(self.directory)
        envelope = {"status": "COMPLETED", "job_id": "job-9", "pad": "x" * 100}
        with patch.object(worker.os, "write", three_bytes_at_a_time):
            self.assertTrue(outbox.store(envelope, "ai-voice-job-9"))

        [entry] = outbox.pending()
        self.assertEqual(json.loads(entry.read_bytes())["envelope"], envelope)

    def test_zero_byte_write_fails_the_store_and_leaves_no_entry(self) -> None:
        outbox = worker.CompletionOutbox(self.directory)
        with patch.object(worker.os, "write", lambda fd, data: 0):
            self.assertFalse(outbox.store({"job_id": "job-9"}, "ai-voice-job-9"))
        self.assertEqual(outbox.pending(), [])
        self.assertEqual(list(self.directory.glob("*.tmp")), [])

    def test_directory_entries_are_synced_after_rename(self) -> None:
        synced: list[Path] = []
        outbox = worker.CompletionOutbox(self.directory)
        with patch.object(worker, "fsync_directory", lambda path: synced.append(Path(path))):
            self.assertTrue(outbox.store({"job_id": "job-9"}, "ai-voice-job-9"))
        # The outbox itself (for the rename) plus the parent of every directory it created.
        self.assertEqual(synced[0], self.directory)
        self.assertIn(self.directory.parent, synced)
        self.assertIn(self.directory.parent.parent, synced)

    def test_existing_directory_still_requires_ancestor_sync_after_a_failure(self) -> None:
        outbox = worker.CompletionOutbox(self.directory)
        blocked_parent = self.directory.parent.parent
        real_sync = worker.fsync_directory

        def fsync_dir(path):
            if path == blocked_parent:
                raise OSError(5, "sync failed")
            real_sync(path)

        with patch.object(worker, "fsync_directory", fsync_dir):
            for _ in range(2):
                self.assertFalse(outbox.store({"job_id": "job-9"}, "ai-voice-job-9"))
                self.assertTrue(self.directory.is_dir())
        self.assertTrue(outbox.store({"job_id": "job-9"}, "ai-voice-job-9"))

    def test_failed_concurrent_store_cannot_corrupt_the_other_attempt(self) -> None:
        outbox = worker.CompletionOutbox(self.directory)
        first_started = threading.Event()
        second_finished = threading.Event()
        real_write_all = worker._write_all

        def write_all(fd, payload):
            if json.loads(payload)["envelope"]["attempt"] == "first":
                first_started.set()
                if not second_finished.wait(timeout=5):
                    raise TimeoutError("second store did not finish")
                real_write_all(fd, payload)
                raise OSError(5, "write failed")
            real_write_all(fd, payload)

        with patch.object(worker, "_write_all", write_all), ThreadPoolExecutor(max_workers=1) as pool:
            first = pool.submit(outbox.store, {"attempt": "first"}, "same-completion")
            try:
                self.assertTrue(first_started.wait(timeout=5))
                self.assertTrue(outbox.store({"attempt": "second"}, "same-completion"))
            finally:
                second_finished.set()
            self.assertFalse(first.result(timeout=5))

        [entry] = outbox.pending()
        self.assertEqual(json.loads(entry.read_bytes())["envelope"], {"attempt": "second"})
        self.assertEqual(list(self.directory.glob("*.tmp")), [])


class OutboxFlushTests(unittest.IsolatedAsyncioTestCase):
    async def asyncSetUp(self) -> None:
        self._tmp = tempfile.TemporaryDirectory()
        self.outbox = worker.CompletionOutbox(Path(self._tmp.name))

    async def asyncTearDown(self) -> None:
        self._tmp.cleanup()

    async def _flush_once(self, ctx) -> None:
        stop = asyncio.Event()

        async def stop_after_first_pass(*_args) -> None:
            stop.set()

        with patch.object(worker, "_sleep_or_stop", stop_after_first_pass):
            await worker._flush_outbox(ctx, stop)

    async def test_read_errors_keep_the_entry_for_retry(self) -> None:
        self.assertTrue(self.outbox.store({"job_id": "job-9"}, "ai-voice-job-9"))
        ctx = _context(outbox=self.outbox)
        with patch.object(Path, "read_bytes", side_effect=PermissionError(13, "denied")):
            await self._flush_once(ctx)
        self.assertEqual(len(self.outbox.pending()), 1)
        ctx.js.publish.assert_not_awaited()

    async def test_invalid_entries_are_discarded(self) -> None:
        bad = Path(self._tmp.name) / "bad.json"
        bad.write_bytes(b"{not json")
        ctx = _context(outbox=self.outbox)
        await self._flush_once(ctx)
        self.assertFalse(bad.exists())

    async def test_published_entries_are_removed(self) -> None:
        self.assertTrue(self.outbox.store({"job_id": "job-9"}, "ai-voice-job-9"))
        ctx = _context(outbox=self.outbox)
        await self._flush_once(ctx)
        self.assertEqual(self.outbox.pending(), [])
        self.assertEqual(ctx.js.publish.call_args.kwargs["headers"]["Nats-Msg-Id"], "ai-voice-job-9")


class ConnectionTests(unittest.IsolatedAsyncioTestCase):
    async def test_connection_callbacks_are_coroutines(self) -> None:
        seen: dict[str, object] = {}

        async def connect(url, **kwargs):
            seen.update(kwargs)
            return SimpleNamespace(is_connected=True)

        state = worker.HealthState(nats_connected=True)
        nc = await asyncio.wait_for(
            worker._connect_with_retry(SimpleNamespace(connect=connect), _settings(), asyncio.Event(), state),
            timeout=1,
        )
        self.assertIsNotNone(nc)
        for key in ("disconnected_cb", "closed_cb"):
            self.assertTrue(asyncio.iscoroutinefunction(seen[key]), key)
        await seen["disconnected_cb"]()
        self.assertFalse(state.nats_connected)

    async def test_durable_must_exist_with_the_expected_subject(self) -> None:
        state = worker.HealthState(nats_connected=True, engines_ready=True, consumer_active=True)
        state.durables = (("test-worker-voice-g1", VOICE_SUBJECT),)
        js = SimpleNamespace(
            stream_info=AsyncMock(),
            consumer_info=AsyncMock(side_effect=RuntimeError("consumer not found")),
        )
        await worker._probe_once(state, SimpleNamespace(is_connected=True), js, "ACCMIS_EVENTS")
        self.assertTrue(state.nats_connected)
        self.assertFalse(state.consumer_active)
        self.assertEqual(state.snapshot()["status"], "degraded")

        js.consumer_info = AsyncMock(
            return_value=SimpleNamespace(config=SimpleNamespace(filter_subject=worker.OCR_SUBJECT))
        )
        await worker._probe_once(state, SimpleNamespace(is_connected=True), js, "ACCMIS_EVENTS")
        self.assertTrue(state.nats_connected)
        self.assertFalse(state.consumer_active)
        self.assertFalse(state.ready())

        js.consumer_info.return_value.config.filter_subject = VOICE_SUBJECT
        await worker._probe_once(state, SimpleNamespace(is_connected=True), js, "ACCMIS_EVENTS")
        self.assertTrue(state.consumer_active)
        self.assertEqual(state.snapshot()["status"], "ok")

    async def test_disconnect_during_probe_is_not_overwritten(self) -> None:
        state = worker.HealthState(nats_connected=True)
        nc = SimpleNamespace(is_connected=True)

        async def stream_info(stream):
            # The connection drops while the (successful) probe is in flight.
            nc.is_connected = False
            state.nats_connected = False

        js = SimpleNamespace(stream_info=stream_info, consumer_info=AsyncMock())
        await worker._probe_once(state, nc, js, "ACCMIS_EVENTS")
        self.assertFalse(state.nats_connected)

    async def test_reconnect_during_consumer_probe_requires_a_fresh_probe(self) -> None:
        callbacks = {}

        async def connect(url, **kwargs):
            callbacks.update(kwargs)
            return SimpleNamespace(is_connected=True)

        state = worker.HealthState(nats_connected=True, engines_ready=True, consumer_active=True)
        state.durables = (("test-worker-voice-g1", VOICE_SUBJECT),)
        nc = await asyncio.wait_for(
            worker._connect_with_retry(SimpleNamespace(connect=connect), _settings(), asyncio.Event(), state),
            timeout=1,
        )
        info = SimpleNamespace(config=SimpleNamespace(filter_subject=VOICE_SUBJECT))

        async def consumer_info(stream, durable):
            nc.is_connected = False
            await callbacks["disconnected_cb"]()
            nc.is_connected = True
            return info

        js = SimpleNamespace(stream_info=AsyncMock(), consumer_info=consumer_info)
        await worker._probe_once(state, nc, js, "ACCMIS_EVENTS")
        self.assertFalse(state.consumer_active)
        self.assertFalse(state.ready())

        js.consumer_info = AsyncMock(return_value=info)
        await worker._probe_once(state, nc, js, "ACCMIS_EVENTS")
        self.assertTrue(state.ready())
