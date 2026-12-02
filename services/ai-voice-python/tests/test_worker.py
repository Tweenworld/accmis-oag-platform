import asyncio
import base64
import io
import json
import os
import signal
import sys
import tempfile
import unittest
import wave
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import AsyncMock

import aiohttp
import nats
from faster_whisper.audio import decode_audio
from nats.js.api import ConsumerConfig, DeliverPolicy

import worker_main as worker


def job_bytes():
    return json.dumps({"job_id": "test-job", "audio_base64": base64.b64encode(b"audio").decode(),
                       "language": "sw"}).encode()


class DecoderTests(unittest.TestCase):
    def test_whisper_decodes_audio_with_installed_pyav(self):
        buffer = io.BytesIO()
        with wave.open(buffer, "wb") as audio:
            audio.setnchannels(1)
            audio.setsampwidth(2)
            audio.setframerate(16000)
            audio.writeframes(b"\0\0" * 1600)
        buffer.seek(0)
        self.assertEqual(len(decode_audio(buffer)), 1600)


class HandlerTests(unittest.IsolatedAsyncioTestCase):
    async def test_transcribes_and_publishes_before_acknowledgment(self):
        msg = SimpleNamespace(data=job_bytes(), metadata=SimpleNamespace(
            sequence=SimpleNamespace(stream=42)), ack=AsyncMock(), nak=AsyncMock(),
            term=AsyncMock(), in_progress=AsyncMock())
        js = SimpleNamespace(publish=AsyncMock())
        model = SimpleNamespace(transcribe=lambda audio, language: (
            iter([SimpleNamespace(text=" Habari "), SimpleNamespace(text=" dunia")]),
            SimpleNamespace(language=language)))
        await worker.handle_message(msg, js, model)
        args, kwargs = js.publish.call_args
        self.assertEqual(args[0], worker.COMPLETED_SUBJECT)
        self.assertEqual(json.loads(args[1]), {"job_id": "test-job", "text": "Habari dunia",
                                               "language": "sw"})
        self.assertEqual(kwargs["headers"]["Nats-Msg-Id"], "voice-42")
        msg.ack.assert_awaited_once()
        msg.nak.assert_not_awaited()

    async def test_malformed_job_terminates_without_processing(self):
        for payload in (b"not json", b"[]", b'{"job_id":"a","audio_base64":"!!!"}'):
            msg = SimpleNamespace(data=payload, term=AsyncMock())
            js = SimpleNamespace(publish=AsyncMock())
            await worker.handle_message(msg, js, None)
            msg.term.assert_awaited_once()
            js.publish.assert_not_awaited()

    async def test_invalid_audio_is_terminated(self):
        msg = SimpleNamespace(data=job_bytes(), ack=AsyncMock(), nak=AsyncMock(),
                              term=AsyncMock(), in_progress=AsyncMock())
        model = SimpleNamespace(transcribe=lambda *_args, **_kwargs: decode_audio(io.BytesIO(b"invalid")))
        await worker.handle_message(msg, SimpleNamespace(publish=AsyncMock()), model)
        msg.term.assert_awaited_once()
        msg.ack.assert_not_awaited()
        msg.nak.assert_not_awaited()

    async def test_publication_failure_retries_without_acknowledgment(self):
        msg = SimpleNamespace(data=job_bytes(), metadata=SimpleNamespace(
            sequence=SimpleNamespace(stream=42)), ack=AsyncMock(), nak=AsyncMock(),
            term=AsyncMock(), in_progress=AsyncMock())
        js = SimpleNamespace(publish=AsyncMock(side_effect=RuntimeError("private data")))
        model = SimpleNamespace(transcribe=lambda audio, language: (
            iter([SimpleNamespace(text="hello")]), SimpleNamespace(language=language)))
        await worker.handle_message(msg, js, model)
        msg.ack.assert_not_awaited()
        msg.nak.assert_awaited_once_with(delay=30)


@unittest.skipUnless(os.getenv("NATS_TEST_URL"), "requires a disposable JetStream server")
class JetStreamIntegrationTests(unittest.IsolatedAsyncioTestCase):
    async def test_worker_entrypoint_delivers_voice_completion(self):
        # Use a synthetic model to exercise the real entry point and NATS protocol
        # without downloading model weights or sending real audio.
        with tempfile.TemporaryDirectory() as temp_dir:
            Path(temp_dir, "faster_whisper.py").write_text(
                "from types import SimpleNamespace\n"
                "class WhisperModel:\n"
                " def __init__(self, *args, **kwargs):\n"
                "  assert kwargs['local_files_only'] is True\n"
                " def transcribe(self, audio, language=None):\n"
                "  assert audio.read() == b'audio'\n"
                "  return iter([SimpleNamespace(text=' Habari ')]), SimpleNamespace(language=language)\n"
            )
            env = os.environ.copy()
            env.update(NATS_URL=os.environ["NATS_TEST_URL"], HEALTH_PORT="18089",
                       PYTHONPATH=temp_dir)
            script = Path(worker.__file__).resolve()
            # -c gives the synthetic module priority over the script's directory.
            process = await asyncio.create_subprocess_exec(
                sys.executable, "-c", f"import runpy; runpy.run_path({str(script)!r}, run_name='__main__')",
                env=env, stdout=asyncio.subprocess.DEVNULL, stderr=asyncio.subprocess.DEVNULL)
            nc = None
            try:
                for _ in range(100):
                    if process.returncode is not None:
                        self.fail(f"worker exited with {process.returncode}")
                    try:
                        async with (aiohttp.ClientSession() as session,
                                    session.get("http://127.0.0.1:18089/readyz", timeout=1) as response):
                            if response.status == 200:
                                break
                    except (OSError, TimeoutError):
                        await asyncio.sleep(0.1)
                else:
                    self.fail("worker did not become ready")
                nc = await nats.connect(os.environ["NATS_TEST_URL"])
                js = nc.jetstream()
                sub = await js.pull_subscribe(worker.COMPLETED_SUBJECT, stream=worker.STREAM,
                                              config=ConsumerConfig(deliver_policy=DeliverPolicy.NEW))
                await js.publish(worker.VOICE_SUBJECT, job_bytes())
                messages = await sub.fetch(1, timeout=5)
                self.assertEqual(json.loads(messages[0].data),
                                 {"job_id": "test-job", "text": "Habari", "language": "sw"})
                await messages[0].ack()
            finally:
                if nc:
                    await nc.close()
                process.send_signal(signal.SIGTERM)
                try:
                    await asyncio.wait_for(process.wait(), 5)
                except TimeoutError:
                    process.kill()
                    await process.wait()
                self.assertEqual(process.returncode, 0)
