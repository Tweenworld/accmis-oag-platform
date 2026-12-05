"""R11 sovereign voice intake: Faster-Whisper INT8 STT (EN/SW/Sheng) + Piper TTS read-back.

Design notes
* Models load eagerly through `VoiceEngine.load()` at worker start, so `/readyz` only turns
  green once inference can actually run (a lazy first-job load of large-v3-turbo on CPU
  outlives the JetStream ack window and causes redelivery storms).
* Audio is decoded by a *bounded* PyAV decoder: decoding stops as soon as the configured
  duration cap is exceeded, so a 20 KiB file that expands to hours of PCM cannot exhaust RAM.
* One WhisperModel instance serves concurrent jobs: CTranslate2 runs `num_workers`
  translations in parallel and releases the GIL, so threads (not processes) are sufficient.
* Read-back is honest: when no Piper voice is installed the result says so
  (`readback_wav_bytes is None`) instead of returning silence the citizen would "confirm".
"""

from __future__ import annotations

import io
import math
import os
import re
import threading
import wave
from dataclasses import dataclass, field
from pathlib import Path
from typing import Any, Final

from contracts import InvalidMedia, ModelUnavailable

SAMPLE_RATE: Final[int] = 16_000
MIN_CONFIDENCE_THRESHOLD: Final[float] = 0.78
READBACK_MAX_CHARS: Final[int] = 600
WHISPER_PROMPT: Final[str] = "Malalamishi kwa Ofisi ya Mwanasheria Mkuu, Wakili, M-Pesa, shamba, KES."

# Kenyan Sheng / legal code-switching glossary: the original word is kept and a gloss appended,
# so the citizen's words are preserved verbatim for the record while BGE-M3 sees the meaning.
_SHENG_NORMALIZATION_MAP: Final[dict[str, str]] = {
    "ploti": "plot of land",
    "shamba": "land parcel",
    "alikula": "misappropriated",
    "amekula": "misappropriated",
    "amehepa": "absconded",
    "amepotea": "disappeared",
    "wakili": "advocate",
    "mbesha": "money",
    "ganji": "money",
    "doh": "money",
    "chums": "money",
    "kortini": "in court",
    "karau": "police",
    "docketi": "court file",
}
# The outer \b stays Unicode-aware so a glossary key never matches inside a longer word such as
# "Dohány". Only the alternatives use ASCII case-insensitivity: under Unicode IGNORECASE a long-s
# (U+017F) spelling matches "shamba" but .lower() keeps the long s, so the lookup would KeyError.
_LEXEME_RE: Final[re.Pattern[str]] = re.compile(
    r"\b((?ai:"
    + "|".join(re.escape(k) for k in sorted(_SHENG_NORMALIZATION_MAP, key=len, reverse=True))
    + r"))\b"
)


def normalize_kenyan_lexemes(text: str) -> str:
    clean = " ".join(text.split())
    return _LEXEME_RE.sub(lambda m: f"{m.group(0)} ({_SHENG_NORMALIZATION_MAP[m.group(0).lower()]})", clean)


def _env_int(name: str, default: int, minimum: int = 1) -> int:
    raw = os.getenv(name)
    if raw is None or not raw.strip():
        return default
    value = int(raw)
    if value < minimum:
        raise ValueError(f"{name} must be >= {minimum}")
    return value


@dataclass(frozen=True, slots=True)
class VoiceSettings:
    models_dir: Path = field(default_factory=lambda: Path(os.getenv("MODEL_CACHE_DIR", "/models")))
    # An explicit directory (as produced by scripts/bootstrap_models.sh) is loaded directly by
    # faster-whisper; otherwise the size name is resolved from its offline HF cache.
    whisper_model: str = field(
        default_factory=lambda: os.getenv("WHISPER_MODEL_PATH")
        or os.getenv("WHISPER_MODEL_SIZE", "large-v3-turbo")
    )
    compute_type: str = field(default_factory=lambda: os.getenv("WHISPER_COMPUTE_TYPE", "int8"))
    beam_size: int = field(default_factory=lambda: _env_int("WHISPER_BEAM_SIZE", 3))
    max_audio_seconds: int = field(default_factory=lambda: _env_int("AI_MAX_AUDIO_SECONDS", 900))
    concurrency: int = field(default_factory=lambda: _env_int("AI_MAX_CONCURRENCY", 2))
    piper_voice_en: str = field(default_factory=lambda: os.getenv("PIPER_VOICE_EN", "en_GB-alan-medium"))
    piper_voice_sw: str = field(default_factory=lambda: os.getenv("PIPER_VOICE_SW", "sw_CD-lanfrica-medium"))


@dataclass(frozen=True, slots=True)
class TranscriptionResult:
    raw_transcript: str
    normalized_transcript: str
    detected_language: str
    confidence: float
    duration_seconds: float
    requires_human_review: bool
    readback_wav_bytes: bytes | None


def decode_audio_bounded(data: bytes, max_seconds: int, sampling_rate: int = SAMPLE_RATE) -> Any:
    """Decodes any FFmpeg-readable container to mono float32 PCM, aborting past `max_seconds`."""
    import av
    import numpy as np

    max_samples = max_seconds * sampling_rate
    chunks: list[Any] = []
    total = 0

    def take(frames: list[Any]) -> None:
        nonlocal total
        for frame in frames:
            pcm = frame.to_ndarray().reshape(-1)
            total += pcm.size
            if total > max_samples:
                raise InvalidMedia("ERR_AUDIO_TOO_LONG")
            chunks.append(pcm)

    try:
        with av.open(io.BytesIO(data), mode="r", metadata_errors="ignore") as container:
            if not container.streams.audio:
                raise InvalidMedia("ERR_NO_AUDIO_STREAM")
            resampler = av.AudioResampler(format="s16", layout="mono", rate=sampling_rate)
            for frame in container.decode(container.streams.audio[0]):
                take(resampler.resample(frame))
            if tail := resampler.resample(None):
                take(tail)
    except av.error.FFmpegError as exc:
        raise InvalidMedia("ERR_INVALID_AUDIO") from exc
    if total == 0:
        raise InvalidMedia("ERR_EMPTY_AUDIO")
    return np.concatenate(chunks).astype(np.float32) / 32768.0


def _truncate_words(text: str, limit: int) -> str:
    if len(text) <= limit:
        return text
    cut = text[:limit].rsplit(" ", 1)[0]
    return f"{cut} …"


class VoiceEngine:
    def __init__(self, settings: VoiceSettings | None = None) -> None:
        self.settings = settings or VoiceSettings()
        self._whisper: Any = None
        self._voices: dict[str, Any] = {}
        self._load_lock = threading.Lock()
        self._tts_lock = threading.Lock()  # ONNX sessions are shared; Piper's phonemizer is not re-entrant

    @property
    def model_id(self) -> str:
        return f"faster-whisper/{Path(self.settings.whisper_model).name}/{self.settings.compute_type}"

    @property
    def loaded(self) -> bool:
        return self._whisper is not None

    @property
    def readback_languages(self) -> list[str]:
        return sorted(self._voices)

    def load(self) -> None:
        with self._load_lock:
            if self._whisper is not None:
                return
            try:
                from faster_whisper import WhisperModel
            except Exception as exc:
                raise ModelUnavailable("ERR_STT_ENGINE_UNAVAILABLE") from exc

            s = self.settings
            cpu = os.cpu_count() or 2
            try:
                self._whisper = WhisperModel(
                    s.whisper_model,
                    device="cpu",
                    compute_type=s.compute_type,
                    cpu_threads=max(1, cpu // s.concurrency),
                    num_workers=s.concurrency,
                    download_root=str(s.models_dir),
                    local_files_only=True,
                )
            except Exception as exc:
                raise ModelUnavailable("ERR_STT_MODEL_UNAVAILABLE") from exc

            for lang, voice in (("en", s.piper_voice_en), ("sw", s.piper_voice_sw)):
                path = s.models_dir / "piper" / f"{voice}.onnx"
                if path.exists() and path.with_suffix(".onnx.json").exists():
                    try:
                        from piper.voice import PiperVoice

                        self._voices[lang] = PiperVoice.load(str(path))
                    except Exception:
                        continue

    def synthesize_readback(self, text: str, lang: str) -> bytes | None:
        is_sw = lang.lower().startswith("sw")
        voice = self._voices.get("sw" if is_sw else "en")
        if voice is None:
            return None
        prefix = "Tafadhali thibitisha malalamishi yako: " if is_sw else "Please confirm your complaint summary: "
        spoken = prefix + _truncate_words(text or ("Hakuna sauti iliyosikika." if is_sw else "No speech was heard."),
                                          READBACK_MAX_CHARS)
        buf = io.BytesIO()
        with self._tts_lock, wave.open(buf, "wb") as wav_file:
            # piper-tts >= 1.3 exposes synthesize_wav(); 1.2 used synthesize(text, wav_file).
            # Both set channels / width / the voice's native sample rate themselves.
            synth = getattr(voice, "synthesize_wav", None) or voice.synthesize
            synth(spoken, wav_file)
        return buf.getvalue()

    def transcribe(self, audio_bytes: bytes, language: str | None) -> TranscriptionResult:
        if self._whisper is None:
            raise ModelUnavailable("ERR_STT_MODEL_UNAVAILABLE")
        pcm = decode_audio_bounded(audio_bytes, self.settings.max_audio_seconds)
        segments, info = self._whisper.transcribe(
            pcm,
            language=language,
            beam_size=self.settings.beam_size,
            vad_filter=True,
            condition_on_previous_text=False,  # suppresses Whisper repetition loops on long audio
            initial_prompt=WHISPER_PROMPT,
        )

        texts: list[str] = []
        weighted, weight = 0.0, 0.0
        for seg in segments:
            if piece := seg.text.strip():
                texts.append(piece)
            span = max(float(seg.end) - float(seg.start), 1e-3)
            # exp(mean token log-prob) is the geometric-mean token probability, in [0, 1].
            weighted += math.exp(float(seg.avg_logprob)) * (1.0 - float(getattr(seg, "no_speech_prob", 0.0))) * span
            weight += span

        raw_text = " ".join(texts)
        detected = getattr(info, "language", None) or language or "sw"
        confidence = round(weighted / weight, 4) if weight else 0.0
        # Read-back is a convenience, never a reason to lose a successful transcript. A per-job
        # Piper failure (bad phoneme, engine crash) degrades to "no read-back", not a NAK loop.
        try:
            readback = self.synthesize_readback(raw_text, detected)
        except Exception:
            readback = None
        return TranscriptionResult(
            raw_transcript=raw_text,
            normalized_transcript=normalize_kenyan_lexemes(raw_text),
            detected_language=detected,
            confidence=confidence,
            duration_seconds=round(len(pcm) / SAMPLE_RATE, 2),
            requires_human_review=confidence < MIN_CONFIDENCE_THRESHOLD or not raw_text,
            readback_wav_bytes=readback,
        )
