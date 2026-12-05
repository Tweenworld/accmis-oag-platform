#!/usr/bin/env python3
"""
ACCMIS Synthetic Kenyan M-Pesa & Legal Fee Receipt Forensics Generator (KDPA 2019 Safe)
Generates deterministic, zero-PII forensic fixtures and validates them directly against
services/ai-voice-python/ocr_forensics.py.
"""
from __future__ import annotations

import hashlib
import json
import os
import random
import sys
from dataclasses import asdict, dataclass
from pathlib import Path
from typing import Final

from PIL import Image, ImageDraw, ImageFont

REPO_ROOT: Final[Path] = Path(__file__).resolve().parents[1]
FIXTURES_DIR: Final[Path] = Path(__file__).resolve().parent / "fixtures"
AI_SERVICE_DIR: Final[Path] = REPO_ROOT / "services" / "ai-voice-python"
RNG_SEED: Final[int] = 20261211


@dataclass(frozen=True, slots=True)
class FixtureSpec:
    filename: str
    mime_type: str
    expected_tx_codes: list[str]
    expected_amounts_kes: list[str]
    expected_tampered: bool
    description: str
    sha256: str = ""
    byte_size: int = 0


def _load_font(size: int) -> ImageFont.FreeTypeFont | ImageFont.ImageFont:
    for candidate in (
        "/usr/share/fonts/truetype/dejavu/DejaVuSansMono.ttf",
        "C:/Windows/Fonts/consola.ttf",
        "DejaVuSans.ttf",
    ):
        try:
            return ImageFont.truetype(candidate, size=size)
        except OSError:
            continue
    return ImageFont.load_default()


def _render_mpesa_jpeg(
    out_path: Path,
    lines: list[str],
    software_tag: str | None = None,
    inject_splice_patch: bool = False,
) -> None:
    rng = random.Random(RNG_SEED)
    width, height = 760, 380
    img = Image.new("RGB", (width, height), color=(248, 249, 246))
    pixels = img.load()
    for y in range(height):
        for x in range(width):
            delta = rng.randint(-2, 2)
            pixels[x, y] = (248 + delta, 249 + delta, 246 + delta)

    draw = ImageDraw.Draw(img)
    draw.rectangle([(0, 0), (width, 48)], fill=(22, 128, 61))
    header_font = _load_font(18)
    body_font = _load_font(16)
    draw.text(
        (24, 14),
        "M-PESA TRANSACTION CONFIRMATION (SYNTHETIC DEMO)",
        fill=(255, 255, 255),
        font=header_font,
    )

    y = 74
    for line in lines:
        draw.text((24, y), line, fill=(24, 24, 27), font=body_font)
        y += 42

    if inject_splice_patch:
        patch = Image.new("RGB", (220, 36), color=(255, 255, 255))
        pdraw = ImageDraw.Draw(patch)
        pdraw.text((4, 6), "Ksh950,000.00", fill=(0, 0, 0), font=body_font)
        img.paste(patch, (20, 114))

    exif = img.getexif()
    if software_tag:
        exif[305] = software_tag

    img.save(out_path, format="JPEG", quality=92, exif=exif)


def _render_minimal_pdf(
    out_path: Path,
    text_lines: list[str],
    creator: str,
    producer: str,
) -> None:
    escaped_ops: list[str] = ["BT", "/F1 11 Tf", "50 760 Td"]
    for idx, line in enumerate(text_lines):
        safe = line.replace("\\", "\\\\").replace("(", "\\(").replace(")", "\\)")
        if idx > 0:
            escaped_ops.append("0 -18 Td")
        escaped_ops.append(f"({safe}) Tj")
    escaped_ops.append("ET")
    stream_bytes = "\n".join(escaped_ops).encode("latin-1")

    objects: list[bytes] = [
        b"1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n",
        b"2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n",
        (
            b"3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] "
            b"/Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>\nendobj\n"
        ),
        (
            f"4 0 obj\n<< /Length {len(stream_bytes)} >>\nstream\n".encode("latin-1")
            + stream_bytes
            + b"\nendstream\nendobj\n"
        ),
        b"5 0 obj\n<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>\nendobj\n",
        (
            f"6 0 obj\n<< /Title (ACCMIS Legal Fee Receipt) /Creator ({creator}) "
            f"/Producer ({producer}) /CreationDate (D:20261115103000+03'00') >>\nendobj\n"
        ).encode("latin-1"),
    ]

    buf = bytearray(b"%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")
    offsets = [0]
    for obj in objects:
        offsets.append(len(buf))
        buf.extend(obj)

    xref_pos = len(buf)
    buf.extend(f"xref\n0 {len(objects) + 1}\n".encode("latin-1"))
    buf.extend(b"0000000000 65535 f \n")
    for off in offsets[1:]:
        buf.extend(f"{off:010d} 00000 n \n".encode("latin-1"))

    buf.extend(
        (
            f"trailer\n<< /Size {len(objects) + 1} /Root 1 0 R /Info 6 0 R >>\n"
            f"startxref\n{xref_pos}\n%%EOF\n"
        ).encode("latin-1")
    )
    out_path.write_bytes(bytes(buf))


def generate_all_fixtures() -> list[FixtureSpec]:
    FIXTURES_DIR.mkdir(parents=True, exist_ok=True)

    specs: list[FixtureSpec] = [
        FixtureSpec(
            filename="mpesa_authentic_qk89x2m1lp.jpg",
            mime_type="image/jpeg",
            expected_tx_codes=["QK89X2M1LP"],
            expected_amounts_kes=["150000.00"],
            expected_tampered=False,
            description="Authentic Safaricom M-Pesa transfer receipt to advocate client account",
        ),
        FixtureSpec(
            filename="mpesa_tampered_exif_splice.jpg",
            mime_type="image/jpeg",
            expected_tx_codes=["SBL49T8W2A"],
            expected_amounts_kes=["950000.00"],
            expected_tampered=True,
            description="Tampered M-Pesa receipt edited in Adobe Photoshop with localized ELA splice box",
        ),
        FixtureSpec(
            filename="advocate_fee_note_clean.pdf",
            mime_type="application/pdf",
            expected_tx_codes=["RTG88K1M9P"],
            expected_amounts_kes=["275000.00"],
            expected_tampered=False,
            description="Authentic law firm deposit receipt PDF generated by accounting system",
        ),
        FixtureSpec(
            filename="advocate_fee_note_tampered.pdf",
            mime_type="application/pdf",
            expected_tx_codes=["ZKM71P4Q2W"],
            expected_amounts_kes=["1450000.00"],
            expected_tampered=True,
            description="Altered PDF fee receipt bearing consumer graphics editor /Producer metadata",
        ),
    ]

    _render_mpesa_jpeg(
        FIXTURES_DIR / specs[0].filename,
        [
            "QK89X2M1LP Confirmed.",
            "Ksh150,000.00 sent to KAMAU & WANYAMA ADVOCATES",
            "Paybill 522522 Account 1109283746 on 12/11/26 at 10:14 AM.",
            "New M-PESA balance is Ksh14,320.00. Transaction cost Ksh108.00.",
        ],
    )

    _render_mpesa_jpeg(
        FIXTURES_DIR / specs[1].filename,
        [
            "SBL49T8W2A Confirmed.",
            "Ksh950,000.00 sent to OMONDI LEGAL CHAMBERS",
            "Paybill 400200 Account 0091827364 on 18/11/26 at 2:45 PM.",
            "New M-PESA balance is Ksh2,100.00.",
        ],
        software_tag="Adobe Photoshop 2026 (Windows)",
        inject_splice_patch=True,
    )

    _render_minimal_pdf(
        FIXTURES_DIR / specs[2].filename,
        [
            "KAMAU & WANYAMA ADVOCATES - CLIENT TRUST DEPOSIT RECEIPT",
            "Receipt Ref: RTG88K1M9P | Matter: Conveyancing LR No. 209/14820",
            "Amount Received: KES 275,000.00 (Two Hundred Seventy-Five Thousand Shillings)",
            "Date: 15 November 2026 | Nairobi, Kenya",
        ],
        creator="LawFirm Accounting ERP v4.2",
        producer="ReportLab PDF Library",
    )

    _render_minimal_pdf(
        FIXTURES_DIR / specs[3].filename,
        [
            "OMONDI LEGAL CHAMBERS - AMENDED CLIENT DEPOSIT RECEIPT",
            "Receipt Ref: ZKM71P4Q2W | Matter: Succession Cause No. E412/2026",
            "Amount Received: KES 1,450,000.00",
            "Date: 19 November 2026 | Nairobi, Kenya",
        ],
        creator="Canva Web Editor",
        producer="iLovePDF / Canva Modified PDF",
    )

    finalized: list[FixtureSpec] = []
    for spec in specs:
        fpath = FIXTURES_DIR / spec.filename
        raw = fpath.read_bytes()
        digest = hashlib.sha256(raw).hexdigest()
        finalized.append(
            FixtureSpec(
                filename=spec.filename,
                mime_type=spec.mime_type,
                expected_tx_codes=spec.expected_tx_codes,
                expected_amounts_kes=spec.expected_amounts_kes,
                expected_tampered=spec.expected_tampered,
                description=spec.description,
                sha256=digest,
                byte_size=len(raw),
            )
        )

    manifest_path = FIXTURES_DIR / "fixtures_manifest.json"
    manifest_payload = {
        "schema_version": "accmis.fixtures.v1",
        "kdpa_compliant_synthetic": True,
        "fixtures": [asdict(f) for f in finalized],
    }
    manifest_path.write_text(json.dumps(manifest_payload, indent=2) + "\n", encoding="utf-8")
    return finalized


def verify_against_ocr_engine(specs: list[FixtureSpec], *, forensics_only: bool = False) -> None:
    """Runs live verification against services/ai-voice-python/ocr_forensics.py.

    By default the local PaddleOCR weights are loaded (``$MODEL_CACHE_DIR``, else ``./models``)
    and every image fixture must yield its canonical M-Pesa code and KES amount. A host without
    weights must opt out explicitly with ``--forensics-only``; it never passes silently.
    """
    if str(AI_SERVICE_DIR) not in sys.path:
        sys.path.insert(0, str(AI_SERVICE_DIR))

    from ocr_forensics import OcrEngine  # type: ignore[import-not-found]

    models_dir = Path(os.environ.get("MODEL_CACHE_DIR", str(REPO_ROOT / "models")))
    engine = OcrEngine(models_dir)
    if not forensics_only:
        # Raises ModelUnavailable (ERR_OCR_MODELS_MISSING) instead of skipping extraction checks.
        engine.load()

    for spec in specs:
        raw = (FIXTURES_DIR / spec.filename).read_bytes()
        # OcrEngine.inspect sniffs the container from the bytes; there is no mime_type argument.
        result = engine.inspect(raw)
        is_flagged = result.tamper_risk_score >= 0.30 or bool(result.tamper_indicators)
        if spec.expected_tampered and not is_flagged:
            raise AssertionError(
                f"Expected tamper alert on {spec.filename}, got risk={result.tamper_risk_score}"
            )
        if not spec.expected_tampered and is_flagged:
            raise AssertionError(
                f"False positive tamper alert on {spec.filename}: {result.tamper_indicators}"
            )
        if forensics_only or result.media_type == "application/pdf":
            # PDF slips are forensic-only by design: inspect() never extracts PDF text.
            continue
        if not result.extracted_text:
            raise AssertionError(f"{spec.filename}: OCR returned no text with weights loaded")
        missing_codes = set(spec.expected_tx_codes) - set(result.mpesa_tx_codes)
        missing_amounts = set(spec.expected_amounts_kes) - set(result.extracted_amounts_kes)
        if missing_codes or missing_amounts:
            raise AssertionError(
                f"{spec.filename}: missing codes={sorted(missing_codes)} "
                f"amounts={sorted(missing_amounts)} from OCR text"
            )


if __name__ == "__main__":
    generated = generate_all_fixtures()
    if "--self-test" in sys.argv:
        forensics_only = "--forensics-only" in sys.argv
        verify_against_ocr_engine(generated, forensics_only=forensics_only)
        scope = "tamper forensics only (OCR extraction NOT verified)" if forensics_only else "OCR extraction + forensics"
        print(f"SELF-TEST PASSED: All {len(generated)} fixtures verified against OcrEngine ({scope}).")
    else:
        print(f"Generated {len(generated)} synthetic forensic fixtures in {FIXTURES_DIR}:")
        for item in generated:
            print(f"  - {item.filename} ({item.byte_size} bytes, sha256={item.sha256[:16]}...)")
