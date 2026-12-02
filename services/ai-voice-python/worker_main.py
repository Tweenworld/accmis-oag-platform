"""Offline transcription worker.

Voice jobs are JSON objects with a unique job_id and audio_base64 (audio bytes
encoded as base64, within the NATS payload limit). The completion event carries
the job_id, transcript, and detected language.
"""

import asyncio
import base64
import io
import json
import logging
import os
import signal

import nats
from aiohttp import web
from av.error import FFmpegError
from faster_whisper import WhisperModel
from nats.errors import Error as NatsError
from nats.js.api import ConsumerConfig
from nats.js.errors import NotFoundError

STREAM = "ACCMIS_EVENTS"
VOICE_SUBJECT = "accmis.intake.voice_submitted"
COMPLETED_SUBJECT = "accmis.intake.ai_completed"
DURABLE = "accmis-ai-voice"
LOG = logging.getLogger(__name__)


def transcribe(model, audio):
    segments, info = model.transcribe(io.BytesIO(audio))
    return {
        "transcript": "".join(segment.text for segment in segments).strip(),
        "language": info.language,
    }


async def handle_job(msg, model, jetstream):
    try:
        job = json.loads(msg.data)
        job_id = job["job_id"]
        if not isinstance(job_id, str) or not 0 < len(job_id) <= 128 or not job_id.isprintable():
            raise ValueError("invalid job ID")
        audio = base64.b64decode(job["audio_base64"], validate=True)
        if not audio:
            raise ValueError("empty audio")
    except (ValueError, KeyError, TypeError):
        LOG.warning("Discarding malformed voice job")
        await msg.term()
        return

    try:
        result = await asyncio.to_thread(transcribe, model, audio)
    except FFmpegError:
        LOG.warning("Discarding undecodable voice job")
        await msg.term()
        return
    except (RuntimeError, ValueError) as exc:
        LOG.error("Voice transcription failed (%s)", type(exc).__name__)
        await msg.nak(delay=30)
        return

    try:
        await jetstream.publish(
            COMPLETED_SUBJECT,
            json.dumps({"job_id": job_id, **result}).encode(),
            headers={"Nats-Msg-Id": f"voice-completed:{job_id}"},
        )
    except (NatsError, TimeoutError) as exc:
        LOG.error("Voice result publication failed (%s)", type(exc).__name__)
        await msg.nak(delay=30)
        return
    await msg.ack()


async def main():
    model = WhisperModel(
        os.getenv("WHISPER_MODEL_SIZE", "large-v3-turbo"),
        device="cpu",
        compute_type=os.getenv("WHISPER_COMPUTE_TYPE", "int8"),
        download_root=os.getenv("MODEL_CACHE_DIR", "/models"),
        local_files_only=True,
    )
    nc = await nats.connect(os.getenv("NATS_URL", "nats://nats:4222"))
    jetstream = nc.jetstream()
    stop = asyncio.Event()
    for sig in (signal.SIGINT, signal.SIGTERM):
        asyncio.get_running_loop().add_signal_handler(sig, stop.set)

    async def on_voice(msg):
        await handle_job(msg, model, jetstream)

    async def health(_request):
        return web.Response(text="ok")

    async def readiness(_request):
        if stop.is_set() or not nc.is_connected:
            return web.Response(status=503, text="unavailable")
        return web.Response(text="ok")

    app = web.Application()
    app.router.add_get("/healthz", health)
    app.router.add_get("/readyz", readiness)
    runner = web.AppRunner(app)
    try:
        try:
            await jetstream.stream_info(STREAM)
        except NotFoundError:
            await jetstream.add_stream(name=STREAM, subjects=["accmis.>"])
        await jetstream.subscribe(
            VOICE_SUBJECT,
            stream=STREAM,
            durable=DURABLE,
            queue=DURABLE,
            cb=on_voice,
            manual_ack=True,
            config=ConsumerConfig(ack_wait=300, max_ack_pending=1),
        )
        await runner.setup()
        await web.TCPSite(runner, "0.0.0.0", 8080).start()
        LOG.info("Voice worker subscribed to %s", VOICE_SUBJECT)
        await stop.wait()
        await nc.drain()
    finally:
        await runner.cleanup()
        await nc.close()


if __name__ == "__main__":
    logging.basicConfig(level=logging.INFO)
    asyncio.run(main())
