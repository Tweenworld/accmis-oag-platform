"""R18 receipt forensics: offline OCR of M-Pesa / bank slips plus tamper indicators.

The output is *evidence for a human examiner*, never a verdict: every indicator is named so a
State Counsel can see why a slip was flagged. Duplicate-slip detection itself is enforced by
the global UNIQUE constraint on `external_tx_ref` in PostgreSQL (core-go), not here.

Hardening relative to the previous revision
* No caller-supplied "fallback text": OCR text comes only from the image, otherwise a
  submitter could dictate the M-Pesa code and amount that get extracted from their own receipt.
* Decompression-bomb guard on pixel count, before any pixel is decoded.
* The image is decoded once and shared by the tamper analysis and the OCR.
* M-Pesa codes must contain a digit (ordinary 10-letter words such as WITHDRAWAL used to match).
* PDF slips get incremental-save / producer / modification-date forensics.
* PaddleOCR is not thread-safe, so calls are serialized behind a lock.
"""

from __future__ import annotations

import io
import re
import threading
from dataclasses import dataclass, field
from decimal import Decimal, InvalidOperation
from pathlib import Path
from typing import Any, Final

from contracts import InvalidMedia, ModelUnavailable

MAX_IMAGE_PIXELS: Final[int] = 40_000_000  # ~ 8K x 5K; phone screenshots are < 4 MP
MAX_AMOUNT_KES: Final[Decimal] = Decimal("999999999999.99")

_MPESA_CODE_RE: Final[re.Pattern[str]] = re.compile(r"\b(?=[A-Z0-9]*\d)[A-Z][A-Z0-9]{9}\b")
_KES_AMOUNT_RE: Final[re.Pattern[str]] = re.compile(
    r"\b(?:KSH|KES)\.?\s*((?:\d{1,3}(?:,\d{3})+|\d{1,12})(?:\.\d{1,2})?)(?![\d,])",
    re.IGNORECASE,
)
_EDITOR_RE: Final[re.Pattern[str]] = re.compile(
    r"(photoshop|gimp|canva|pixlr|snapseed|picsart|illustrator|corel|affinity|inkscape|ilovepdf|smallpdf|"
    r"pdf-?xchange|foxit phantom|sejda|pdfescape|acrobat pro)",
    re.IGNORECASE,
)
_PDF_INFO_RE: Final[re.Pattern[bytes]] = re.compile(rb"/(Producer|Creator|CreationDate|ModDate)\s*\(([^)]{0,200})\)")


@dataclass(frozen=True, slots=True)
class ReceiptForensicsResult:
    media_type: str
    extracted_text: str
    mpesa_tx_codes: list[str]
    extracted_amounts_kes: list[str]
    tamper_risk_score: float
    tamper_indicators: list[str]
    ocr_confidence: float | None
    review_reasons: list[str] = field(default_factory=list)


def extract_payment_facts(text: str) -> tuple[list[str], list[str]]:
    """Returns (sorted unique M-Pesa codes, KES amounts as exact 2dp decimal strings in order)."""
    codes = sorted(set(_MPESA_CODE_RE.findall(text.upper())))
    amounts: list[str] = []
    for raw in _KES_AMOUNT_RE.findall(text):
        try:
            value = Decimal(raw.replace(",", "")).quantize(Decimal("0.01"))
        except InvalidOperation:
            continue
        if Decimal("0") < value <= MAX_AMOUNT_KES:
            amounts.append(f"{value:.2f}")
    return codes, amounts


def _editor_indicator(prefix: str, raw: str) -> str | None:
    # Only the matched editor name is reported, never the raw (attacker-controlled) tag text.
    match = _EDITOR_RE.search(raw)
    return f"{prefix}:{match.group(1).upper().replace(' ', '_')}" if match else None


def _pdf_forensics(data: bytes) -> tuple[float, list[str]]:
    risk, flags = 0.0, []
    eof_markers = data.count(b"%%EOF")
    linearized = b"/Linearized" in data[:2048]
    # A linearized PDF legitimately carries two %%EOF markers; anything beyond is an incremental save.
    allowed = 2 if linearized else 1
    if eof_markers > allowed:
        flags.append(f"PDF_INCREMENTAL_SAVES:{eof_markers - allowed}")
        risk += 0.30
    info: dict[str, str] = {}
    # Scan the whole (contract-capped, <= 16 MiB) document. The old head/tail window missed an
    # /Info dictionary emitted by a re-saving editor when it landed in the middle of the file.
    for key, value in _PDF_INFO_RE.findall(data):
        info.setdefault(key.decode(), value.decode("latin-1"))
    for key in ("Producer", "Creator"):
        if flag := _editor_indicator(f"PDF_{key.upper()}_EDITOR", info.get(key, "")):
            flags.append(flag)
            risk += 0.55
            break
    created, modified = info.get("CreationDate", "")[:16], info.get("ModDate", "")[:16]
    if created and modified and created != modified:
        flags.append("PDF_MODIFIED_AFTER_CREATION")
        risk += 0.15
    return min(1.0, risk), flags


def _image_forensics(img: Any, source_format: str) -> tuple[float, list[str]]:
    from PIL import Image, ImageChops, ImageStat

    risk, flags = 0.0, []
    software = str(img.getexif().get(305, "")) + " " + str(img.info.get("Software", ""))
    if flag := _editor_indicator("EXIF_EDITING_SOFTWARE", software):
        flags.append(flag)
        risk += 0.55

    if source_format == "JPEG":
        # Error Level Analysis is only meaningful for JPEG sources: re-encoding a lossless
        # screenshot differs everywhere and would flag every genuine PNG slip.
        rgb = img.convert("RGB")
        buf = io.BytesIO()
        rgb.save(buf, format="JPEG", quality=90)
        buf.seek(0)
        with Image.open(buf) as resaved:
            stat = ImageStat.Stat(ImageChops.difference(rgb, resaved))
        max_delta = max(hi for _lo, hi in stat.extrema)
        mean_delta = sum(stat.mean) / 3.0
        if max_delta > 95 and mean_delta < 4.5:
            flags.append(f"ELA_LOCALIZED_SPLICE_ANOMALY:max={max_delta},mean={mean_delta:.2f}")
            risk += 0.35
    else:
        flags.append("ELA_NOT_APPLICABLE_LOSSLESS")
    return min(1.0, risk), flags


class OcrEngine:
    """Serialized PaddleOCR (2.x API). Model files live under $PADDLE_OCR_BASE_DIR (offline)."""

    def __init__(self, models_dir: Path | None = None) -> None:
        self.models_dir = models_dir
        self._ocr: Any = None
        self._lock = threading.Lock()

    @property
    def loaded(self) -> bool:
        return self._ocr is not None

    @property
    def model_id(self) -> str:
        return "paddleocr-2/en" if self._ocr is not None else "none"

    def load(self) -> None:
        try:
            from paddleocr import PaddleOCR
        except Exception as exc:  # noqa: BLE001 - OCR is optional; voice must keep working
            raise ModelUnavailable("ERR_OCR_ENGINE_UNAVAILABLE") from exc

        kwargs: dict[str, Any] = {
            "use_angle_cls": True,
            "lang": "en",
            "show_log": False,
            "use_gpu": False,
        }
        if self.models_dir is not None:
            base = self.models_dir / "paddleocr"
            det, rec, cls = base / "det", base / "rec", base / "cls"
            if not (det.is_dir() and rec.is_dir()):
                raise ModelUnavailable("ERR_OCR_MODELS_MISSING")
            kwargs["det_model_dir"] = str(det)
            kwargs["rec_model_dir"] = str(rec)
            if cls.is_dir():
                kwargs["cls_model_dir"] = str(cls)
        try:
            self._ocr = PaddleOCR(**kwargs)
        except Exception as exc:  # noqa: BLE001 - fail readiness, never download at runtime
            raise ModelUnavailable("ERR_OCR_ENGINE_UNAVAILABLE") from exc

    def read(self, rgb_array: Any) -> tuple[list[str], list[float]]:
        if self._ocr is None:
            raise ModelUnavailable("ERR_OCR_ENGINE_UNAVAILABLE")
        lines: list[str] = []
        scores: list[float] = []
        with self._lock:
            pages = self._ocr.ocr(rgb_array, cls=True)
        for page in pages or []:
            for entry in page or []:
                if len(entry) >= 2 and isinstance(entry[1], (list, tuple)) and len(entry[1]) >= 2:
                    lines.append(str(entry[1][0]))
                    scores.append(float(entry[1][1]))
        return lines, scores

    def inspect(self, data: bytes) -> ReceiptForensicsResult:
        if not data:
            raise InvalidMedia("ERR_EMPTY_IMAGE")
        if data[:5] == b"%PDF-":
            risk, flags = _pdf_forensics(data)
            return ReceiptForensicsResult(
                media_type="application/pdf", extracted_text="", mpesa_tx_codes=[], extracted_amounts_kes=[],
                tamper_risk_score=round(risk, 3), tamper_indicators=flags, ocr_confidence=None,
                review_reasons=["PDF_TEXT_EXTRACTION_REQUIRES_EXAMINER"],
            )

        from PIL import Image, UnidentifiedImageError

        try:
            with Image.open(io.BytesIO(data)) as img:
                fmt = img.format or "UNKNOWN"
                if fmt not in {"JPEG", "PNG", "WEBP"}:
                    raise InvalidMedia("ERR_UNSUPPORTED_IMAGE_FORMAT")
                width, height = img.size
                if width * height > MAX_IMAGE_PIXELS:
                    raise InvalidMedia("ERR_IMAGE_TOO_MANY_PIXELS")
                img.load()
                risk, flags = _image_forensics(img, fmt)
                rgb = img.convert("RGB")
        except (UnidentifiedImageError, OSError, Image.DecompressionBombError) as exc:
            raise InvalidMedia("ERR_INVALID_IMAGE") from exc

        reasons: list[str] = []
        lines: list[str] = []
        scores: list[float] = []
        if self._ocr is not None:
            import numpy as np

            lines, scores = self.read(np.asarray(rgb))
        else:
            reasons.append("OCR_ENGINE_UNAVAILABLE")

        text = "\n".join(lines).strip()
        codes, amounts = extract_payment_facts(text)
        return ReceiptForensicsResult(
            media_type=f"image/{fmt.lower()}",
            extracted_text=text,
            mpesa_tx_codes=codes,
            extracted_amounts_kes=amounts,
            tamper_risk_score=round(risk, 3),
            tamper_indicators=flags,
            ocr_confidence=round(sum(scores) / len(scores), 4) if scores else None,
            review_reasons=reasons,
        )
