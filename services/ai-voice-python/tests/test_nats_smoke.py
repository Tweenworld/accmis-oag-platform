"""Opt-in JetStream smoke test for the worker (V-28).

Unit tests use hand-written mocks, which cannot catch a client API mismatch such as
``ObjectStore.info`` versus ``ObjectStore.get_info``. This test drives the real worker handler
against a live NATS server, including a voice job whose audio arrives through the Object Store.

Run it explicitly:

    docker compose up -d nats
    NATS_TEST_URL=nats://localhost:4222 pytest -m integration
"""

from __future__ import annotations

import asyncio
import hashlib
import json
import os
import tempfile
import uuid
from contextlib import suppress
from pathlib import Path
from types import SimpleNamespace

import pytest

from contracts import COMPLETED_SUBJECT, KIND_VOICE, VOICE_SUBJECT
from semantic_embedder import BGE_M3_DIM, BGE_M3_MODEL_ID, Embedding
from soppec_classifier import SoppecSuggestion
from stt_tts_pipeline import TranscriptionResult

NATS_URL = os.getenv("NATS_TEST_URL", "").strip()


@pytest.mark.integration
@pytest.mark.skipif(not NATS_URL, reason="set NATS_TEST_URL to run the live JetStream smoke test")
def test_worker_round_trip_over_object_store() -> None:
    asyncio.run(_round_trip(NATS_URL))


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


def _context(js, nc, stream: str, suffix: str):
    import worker_main as worker

    voice = SimpleNamespace(
        transcribe=lambda audio, language: _transcription(),
        model_id="faster-whisper/smoke/int8",
        loaded=True,
    )
    ocr = SimpleNamespace(inspect=lambda data: None, model_id="paddleocr-smoke", loaded=False)
    embedder = SimpleNamespace(
        available=True,
        embed=lambda text: Embedding([1.0] + [0.0] * (BGE_M3_DIM - 1), BGE_M3_MODEL_ID),
        model_id=BGE_M3_MODEL_ID,
    )
    classifier = SimpleNamespace(
        suggest=lambda vector: SoppecSuggestion(
            suggested_code="WITHHOLDING_FUNDS",
            confidence=0.93,
            similarity=0.81,
            margin=0.22,
            candidates=[{"code": "WITHHOLDING_FUNDS", "confidence": 0.93, "similarity": 0.81}],
            requires_review=False,
        )
    )
    settings = worker.WorkerSettings(
        nats_url=NATS_URL,
        health_port=0,
        stream=stream,
        durable_prefix=f"smoke-{suffix}",
        concurrency=1,
        ack_wait_seconds=30,
        max_deliver=2,
        models_dir=Path("/models"),
        strict_models=False,
        required_engines=frozenset(),
        model_retry_seconds=1,
        shutdown_grace_seconds=1,
        gold_standard_path=Path(tempfile.gettempdir()) / f"accmis-ai-smoke-{suffix}.jsonl",
        gold_standard_enabled=False,
        ensure_stream=False,
        durable_generation=suffix,
        outbox_dir=Path(tempfile.gettempdir()) / f"accmis-ai-smoke-outbox-{suffix}",
    )
    return worker.WorkerContext(
        settings=settings,
        js=js,
        nc=nc,
        registry=SimpleNamespace(voice=voice, ocr=ocr, embedder=embedder, classifier=classifier),
        recorder=SimpleNamespace(record=lambda record, identity=None: True, last_error=None),
        state=worker.HealthState(nats_connected=True, engines_ready=True, consumer_active=True),
        slots=asyncio.Semaphore(1),
        outbox=worker.CompletionOutbox(settings.outbox_dir),
    )


async def _round_trip(url: str) -> None:
    import nats
    from nats.js.api import ConsumerConfig, DeliverPolicy, StreamConfig

    import worker_main as worker

    suffix = uuid.uuid4().hex[:10]
    stream = f"ACCMIS_SMOKE_{suffix.upper()}"
    bucket = f"accmis-ai-smoke-{suffix}"
    job_id = f"smoke-{suffix}"
    audio = b"sealed-smoke-audio-" + suffix.encode("ascii")

    nc = await nats.connect(url, name=f"accmis-ai-smoke-{suffix}")
    js = nc.jetstream()
    try:
        await js.add_stream(config=StreamConfig(name=stream, subjects=["accmis.>"]))
        store = await js.create_object_store(bucket, ttl=60)
        await store.put(f"{job_id}/audio.opus", audio)

        voice_sub = await js.pull_subscribe(
            VOICE_SUBJECT,
            durable=f"smoke-voice-{suffix}",
            stream=stream,
            config=ConsumerConfig(deliver_policy=DeliverPolicy.NEW),
        )
        completion_sub = await js.pull_subscribe(
            COMPLETED_SUBJECT,
            durable=f"smoke-complete-{suffix}",
            stream=stream,
            config=ConsumerConfig(deliver_policy=DeliverPolicy.NEW),
        )

        ctx = _context(js, nc, stream, suffix)
        job = {
            "kind": KIND_VOICE,
            "job_id": job_id,
            "helpform_id": "hf-smoke",
            "language": "sw",
            "audio_object": {
                "bucket": bucket,
                "name": f"{job_id}/audio.opus",
                "sha256": hashlib.sha256(audio).hexdigest(),
            },
        }
        await js.publish(
            VOICE_SUBJECT,
            json.dumps(job).encode("utf-8"),
            headers={"Nats-Msg-Id": f"job-{suffix}"},
        )

        [msg] = await voice_sub.fetch(1, timeout=10)
        await asyncio.wait_for(worker._handle_job(ctx, msg, KIND_VOICE), timeout=20)

        [completed] = await completion_sub.fetch(1, timeout=10)
        envelope = json.loads(completed.data)
        assert envelope["status"] == "COMPLETED"
        assert envelope["job_id"] == job_id
        assert envelope["embedding_model_id"] == BGE_M3_MODEL_ID
        await completed.ack()
    finally:
        with suppress(Exception):
            await js.delete_object_store(bucket)
        with suppress(Exception):
            await js.delete_stream(stream)
        await nc.drain()
