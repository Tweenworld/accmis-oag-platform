from __future__ import annotations

import base64
import json
import sys

import pytest

from contracts import (
    KIND_OCR,
    KIND_VOICE,
    MAX_INLINE_MEDIA_BYTES,
    InvalidJob,
    best_effort_ids,
    failed_completion,
    parse_ocr_job,
    parse_voice_job,
)


def _voice(**overrides):
    payload = {
        "kind": "VOICE",
        "job_id": "job-001",
        "helpform_id": "hf-001",
        "language": "sw",
        "audio_base64": base64.b64encode(b"audio-bytes").decode("ascii"),
    }
    payload.update(overrides)
    return json.dumps(payload).encode()


def _object(stem: str, **ref_overrides):
    ref = {
        "bucket": "accmis-ai-inbox",
        "name": "2026/11/job-001.opus",
        "sha256": "a" * 64,
    }
    ref.update(ref_overrides)
    return {f"{stem}_object": ref}


def test_inline_voice_job_is_parsed() -> None:
    job = parse_voice_job(_voice())
    assert job.job_id == "job-001"
    assert job.helpform_id == "hf-001"
    assert job.language == "sw"
    assert job.audio.inline == b"audio-bytes"
    assert job.audio.ref is None


def test_object_ref_is_parsed_and_bucket_allow_list_is_enforced() -> None:
    job = parse_voice_job(_voice(**{"audio_base64": None}, **_object("audio")))
    assert job.audio.inline is None
    assert job.audio.ref is not None
    assert job.audio.ref.bucket == "accmis-ai-inbox"

    with pytest.raises(InvalidJob) as exc_info:
        parse_voice_job(
            _voice(**{"audio_base64": None}, **_object("audio")),
            allowed_buckets=frozenset({"some-other-bucket"}),
        )
    assert exc_info.value.code == "ERR_AUDIO_BUCKET_NOT_ALLOWED"


@pytest.mark.parametrize(
    "payload, code",
    [
        (b"not json", "ERR_INVALID_ENVELOPE"),
        (b"[]", "ERR_INVALID_ENVELOPE"),
        (_voice(audio_base64=None), "ERR_AUDIO_PAYLOAD_REQUIRED"),
        (_voice(audio_base64="", **_object("audio")), "ERR_AUDIO_PAYLOAD_REQUIRED"),
        (_voice(audio_base64="!!!"), "ERR_INVALID_AUDIO_ENCODING"),
        (_voice(language="sw-KE"), "ERR_INVALID_LANGUAGE"),
        (_voice(kind="OCR"), "ERR_KIND_MISMATCH"),
        (_voice(**{"audio_base64": None}, **_object("audio", name="../../etc/passwd")),
         "ERR_INVALID_AUDIO_OBJECT"),
        (_voice(**{"audio_base64": None}, **_object("audio", sha256="nothex")),
         "ERR_INVALID_AUDIO_OBJECT"),
    ],
)
def test_invalid_voice_envelopes_are_permanent(payload: bytes, code: str) -> None:
    with pytest.raises(InvalidJob) as exc_info:
        parse_voice_job(payload)
    assert exc_info.value.code == code


def test_oversized_inline_media_is_rejected_before_decoding() -> None:
    oversized = "A" * (((MAX_INLINE_MEDIA_BYTES + 2) // 3) * 4 + 4)
    with pytest.raises(InvalidJob) as exc_info:
        parse_voice_job(_voice(audio_base64=oversized))
    assert exc_info.value.code == "ERR_INLINE_AUDIO_TOO_LARGE"


def test_ocr_job_has_no_caller_supplied_text_channel() -> None:
    payload = json.dumps(
        {
            "job_id": "job-002",
            "image_base64": base64.b64encode(b"image").decode("ascii"),
            "ocr_fallback_text": "QK89X2M1LP Ksh150,000.00",
        }
    ).encode()
    job = parse_ocr_job(payload)
    assert job.image.inline == b"image"
    assert not hasattr(job, "fallback_text")


def test_oversized_json_integer_is_rejected_as_an_invalid_envelope() -> None:
    if not getattr(sys.int_info, "default_max_str_digits", 0):
        pytest.skip("this CPython has no integer-string limit")
    payload = ('{"job_id":"job-001","ignored":' + "9" * 5_000 + "}").encode()
    with pytest.raises(InvalidJob) as exc_info:
        parse_voice_job(payload)
    assert exc_info.value.code == "ERR_INVALID_ENVELOPE"


def test_best_effort_ids_never_raises() -> None:
    assert best_effort_ids(b"not json") == (None, None)
    assert best_effort_ids(b"[]") == (None, None)
    assert best_effort_ids(json.dumps({"job_id": "job-1", "helpform_id": "bad id"}).encode()) == ("job-1", None)


def test_failed_completion_uses_the_canonical_envelope() -> None:
    envelope = failed_completion(KIND_VOICE, "job-1", None, "ERR_INVALID_AUDIO")
    assert envelope["schema"] == "accmis.ai.v1"
    assert envelope["kind"] == KIND_VOICE
    assert envelope["status"] == "FAILED"
    assert envelope["needs_human_verification"] is True
    assert envelope["review_reasons"] == ["ERR_INVALID_AUDIO"]
    assert envelope["retryable"] is False


def test_ocr_kind_is_independent_of_voice() -> None:
    assert KIND_OCR != KIND_VOICE
