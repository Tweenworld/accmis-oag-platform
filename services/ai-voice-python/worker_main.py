"""Offline voice transcription worker.

Voice jobs on accmis.intake.voice_submitted are JSON objects with a nonempty
job_id, base64-encoded audio in audio_base64, and an optional Whisper language
code in language. Completions on accmis.intake.ai_completed contain job_id,
text, and the detected language. Both subjects belong to ACCMIS_EVENTS.
"""

import asyncio
import base64
import binascii
import io
import json
import logging
import os
import signal
from contextlib import suppress

# Do not allow model resolution to reach an external service.
os.environ["HF_HUB_OFFLINE"] = "1"
os.environ["TRANSFORMERS_OFFLINE"] = "1"

import av
import nats
from aiohttp import web
from faster_whisper import WhisperModel
from nats.js.api import ConsumerConfig, RetentionPolicy, StreamConfig
from nats.js.errors import APIError, NotFoundError

VOICE_SUBJECT = "accmis.intake.voice_submitted"
COMPLETED_SUBJECT = "accmis.intake.ai_completed"
STREAM = "ACCMIS_EVENTS"
DURABLE = "ai-voice-worker"
LOG = logging.getLogger("ai_voice_worker")


class InvalidJob(ValueError):
    pass


def parse_job(data):
    try:
        job = json.loads(data)
        if not isinstance(job, dict):
            raise InvalidJob("job must be an object")
        job_id = job.get("job_id")
        audio = job.get("audio_base64")
        language = job.get("language")
        if not isinstance(job_id, str) or not job_id.strip():
            raise InvalidJob("job_id is required")
        if not isinstance(audio, str) or not audio:
            raise InvalidJob("audio_base64 is required")
        if language is not None and (not isinstance(language, str) or not language.strip()):
            raise InvalidJob("language must be a nonempty string")
        audio_bytes = base64.b64decode(audio, validate=True)
        if not audio_bytes:
            raise InvalidJob("audio must not be empty")
        return job_id, audio_bytes, language
    except (UnicodeDecodeError, json.JSONDecodeError, binascii.Error) as exc:
        raise InvalidJob("invalid job encoding") from exc


def transcribe(model, audio, language):
    segments, info = model.transcribe(io.BytesIO(audio), language=language)
    return {"text": " ".join(segment.text.strip() for segment in segments).strip(),
            "language": info.language}


async def keep_alive(msg):
    while True:
        await asyncio.sleep(30)
        try:
            await msg.in_progress()
        except nats.errors.Error:
            LOG.warning("Could not renew voice job acknowledgment")


async def handle_message(msg, js, model):
    try:
        job_id, audio, language = parse_job(msg.data)
    except InvalidJob:
        LOG.warning("Discarding malformed voice job")
        await msg.term()
        return

    progress = asyncio.create_task(keep_alive(msg))
    try:
        result = await asyncio.to_thread(transcribe, model, audio, language)
        result["job_id"] = job_id
        # The stream deduplicates redelivery within its configured duplicate window.
        sequence = msg.metadata.sequence.stream
        await js.publish(COMPLETED_SUBJECT, json.dumps(result).encode(),
                         headers={"Nats-Msg-Id": f"voice-{sequence}"})
        await msg.ack()
    except av.error.InvalidDataError:
        LOG.warning("Discarding voice job with invalid audio")
        await msg.term()
    except Exception as exc:  # noqa: BLE001 - retry any processing or delivery failure
        # Do not log provider exceptions, message contents, or transcripts: they may contain PII.
        LOG.error("Voice job failed (%s); retrying", type(exc).__name__)
        await msg.nak(delay=30)
    finally:
        progress.cancel()
        with suppress(asyncio.CancelledError):
            await progress


async def ensure_stream(js):
    try:
        await js.stream_info(STREAM)
    except NotFoundError:
        # Another service may create the shared stream concurrently.
        try:
            await js.add_stream(config=StreamConfig(
                name=STREAM, subjects=["accmis.>"], retention=RetentionPolicy.LIMITS
            ))
        except APIError:
            await js.stream_info(STREAM)


async def run():
    state = {"ready": False, "connection": None}

    async def health(_request):
        return web.Response(text="ok")

    async def ready(_request):
        connection = state["connection"]
        available = state["ready"] and connection is not None and connection.is_connected
        return web.Response(status=200 if available else 503,
                            text="ready" if available else "not ready")

    app = web.Application()
    app.router.add_get("/healthz", health)
    app.router.add_get("/readyz", ready)
    runner = web.AppRunner(app)
    await runner.setup()
    await web.TCPSite(runner, "0.0.0.0", int(os.getenv("HEALTH_PORT", "8080"))).start()
    connection = None
    try:
        model = await asyncio.to_thread(
            WhisperModel,
            os.getenv("WHISPER_MODEL_SIZE", "large-v3-turbo"),
            device="cpu",
            compute_type=os.getenv("WHISPER_COMPUTE_TYPE", "int8"),
            download_root=os.getenv("MODEL_CACHE_DIR", "/models"),
            local_files_only=True,
        )
        connection = await nats.connect(os.getenv("NATS_URL", "nats://nats:4222"),
                                        max_reconnect_attempts=-1)
        state["connection"] = connection
        js = connection.jetstream()
        await ensure_stream(js)

        subscription = await js.pull_subscribe(
            VOICE_SUBJECT, durable=DURABLE, stream=STREAM,
            config=ConsumerConfig(ack_wait=120, max_ack_pending=100),
        )
        state["ready"] = True
        stop = asyncio.Event()
        loop = asyncio.get_running_loop()
        for sig in (signal.SIGINT, signal.SIGTERM):
            loop.add_signal_handler(sig, stop.set)
        while not stop.is_set():
            try:
                messages = await subscription.fetch(1, timeout=1)
            except nats.errors.TimeoutError:
                continue
            await handle_message(messages[0], js, model)
    finally:
        state["ready"] = False
        if connection is not None:
            try:
                if connection.is_connected:
                    await connection.flush()
            finally:
                await connection.close()
        await runner.cleanup()


if __name__ == "__main__":
    logging.basicConfig(level=logging.INFO)
    asyncio.run(run())
