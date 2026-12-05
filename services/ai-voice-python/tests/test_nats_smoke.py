"""Opt-in JetStream smoke test for the worker (V-28).

Unit tests use hand-written mocks, which cannot catch a client API mismatch such as
``ObjectStore.info`` versus ``ObjectStore.get_info``. This test drives the real worker handler
against a live NATS server, including a voice job whose audio arrives through the Object Store.

Run it against a dedicated, throwaway JetStream broker, never the compose ``nats`` service: that
service is on an internal network the host cannot reach, and its ``ACCMIS_EVENTS`` stream already
owns ``accmis.>``. The port is published on the host loopback interface only:

    docker run -d --rm --name accmis-nats-smoke -p 127.0.0.1:4222:4222 nats:2.11.1 -js
    NATS_TEST_URL=nats://127.0.0.1:4222 pytest -m integration
    docker stop accmis-nats-smoke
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


class _ObjectStoreSpy:
    """Forwards to the real nats-py ObjectStore and records each successful ``get_info`` call.

    ``_read_object`` deliberately tolerates a failing metadata lookup (the read is capped anyway), so
    without this spy a call to a non-existent method such as ``ObjectStore.info()`` would pass.
    """

    def __init__(self, inner: object, sizes: list[int]) -> None:
        self._inner = inner
        self._sizes = sizes

    async def get_info(self, name: str):
        info = await self._inner.get_info(name)
        self._sizes.append(int(info.size))
        return info

    def __getattr__(self, name: str):
        return getattr(self._inner, name)


async def _round_trip(url: str) -> None:
    import nats
    from nats.js.api import ConsumerConfig, DeliverPolicy, StreamConfig
    from nats.js.errors import NotFoundError

    import worker_main as worker

    suffix = uuid.uuid4().hex[:10]
    stream = f"ACCMIS_SMOKE_{suffix.upper()}"
    bucket = f"accmis-ai-smoke-{suffix}"
    job_id = f"smoke-{suffix}"
    audio = b"sealed-smoke-audio-" + suffix.encode("ascii")

    nc = await nats.connect(url, name=f"accmis-ai-smoke-{suffix}")
    js = nc.jetstream()
    try:
        # The worker's subjects are fixed constants, so a second stream cannot capture them while
        # ACCMIS_EVENTS (or any other stream) already does. Fail with a clear instruction instead
        # of an opaque "subjects overlap" API error.
        for subject in (VOICE_SUBJECT, COMPLETED_SUBJECT):
            try:
                owner = await js.find_stream_name_by_subject(subject)
            except NotFoundError:
                continue
            pytest.fail(
                f"stream {owner!r} already captures {subject}; run this test against a dedicated "
                "broker (see the module docstring)"
            )
        await js.add_stream(config=StreamConfig(name=stream, subjects=[VOICE_SUBJECT, COMPLETED_SUBJECT]))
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
        ctx.state.durables = ((f"smoke-complete-{suffix}", VOICE_SUBJECT),)
        await worker._probe_once(ctx.state, nc, js, stream)
        assert not ctx.state.ready()
        assert ctx.state.nats_connected

        ctx.state.durables = ((f"smoke-voice-{suffix}", VOICE_SUBJECT),)
        await worker._probe_once(ctx.state, nc, js, stream)
        assert ctx.state.ready()

        info_sizes: list[int] = []
        real_object_store = js.object_store

        async def spied_object_store(name: str):
            return _ObjectStoreSpy(await real_object_store(name), info_sizes)

        ctx.js = SimpleNamespace(
            publish=js.publish,
            object_store=spied_object_store,
            create_object_store=js.create_object_store,
        )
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

        # The live client's metadata lookup must have succeeded with the real object size.
        assert info_sizes == [len(audio)]

        [completed] = await completion_sub.fetch(1, timeout=10)
        envelope = json.loads(completed.data)
        assert envelope["status"] == "COMPLETED"
        assert envelope["job_id"] == job_id
        assert envelope["completion_id"] == f"ai-voice-{job_id}"
        assert envelope["embedding_model_id"] == BGE_M3_MODEL_ID
        await completed.ack()
        await js.delete_consumer(stream, f"smoke-voice-{suffix}")
        await worker._probe_once(ctx.state, nc, js, stream)
        assert not ctx.state.ready()
    finally:
        with suppress(Exception):
            await js.delete_object_store(bucket)
        with suppress(Exception):
            await js.delete_stream(stream)
        await nc.drain()
