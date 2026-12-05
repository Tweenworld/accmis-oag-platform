#!/usr/bin/env bash
# ==============================================================================
# ACCMIS Sovereign Air-Gapped AI Model Bootstrapper (KDPA 2019 Compliant)
# Usage:
#   ./scripts/bootstrap_models.sh               # Download & verify all offline models
#   ./scripts/bootstrap_models.sh --verify-only # Offline SHA-256 & readiness audit only
# ==============================================================================
set -euo pipefail
IFS=$'\n\t'

VERIFY_ONLY=false
if [[ "${1:-}" == "--verify-only" ]]; then
  VERIFY_ONLY=true
fi

MODELS_DIR="${MODEL_CACHE_DIR:-./models}"
STAGING_DIR="${MODELS_DIR}/.staging"
HF_BASE="https://huggingface.co"
# Keep in lock-step with services/ai-voice-python/stt_tts_pipeline.py (WHISPER_MODEL_PATH) and
# docker-compose.yml. large-v3-turbo is the CTranslate2 repo faster-whisper maps "large-v3-turbo"
# to; it ships vocabulary.json (not vocabulary.txt) plus preprocessor_config.json.
WHISPER_DIR_NAME="faster-whisper-large-v3-turbo"
WHISPER_REPO="dropbox-dash/faster-whisper-large-v3-turbo"

cleanup() {
  rm -rf "${STAGING_DIR}"
}
trap cleanup EXIT

mkdir -p "${MODELS_DIR}/${WHISPER_DIR_NAME}" \
         "${MODELS_DIR}/piper" \
         "${MODELS_DIR}/bge-m3/1_Pooling" \
         "${MODELS_DIR}/paddleocr" \
         "${STAGING_DIR}"

fetch_atomic() {
  local url="$1"
  local dest="$2"
  local label="$3"

  if [[ -s "${dest}" ]]; then
    echo "[SKIP] ${label}"
    return 0
  fi

  if [[ "${VERIFY_ONLY}" == "true" ]]; then
    # Keep auditing: the manifest step below reports every missing artifact in one shot.
    echo "[MISSING] ${label} (${dest})" >&2
    return 0
  fi

  local tmp_file
  tmp_file="$(mktemp "${STAGING_DIR}/artifact.XXXXXX")"
  echo "[FETCH] ${label}..."
  curl -fL --retry 4 --retry-delay 2 --connect-timeout 15 --max-time 3600 \
    -sS -o "${tmp_file}" "${url}"

  if [[ ! -s "${tmp_file}" ]]; then
    echo "[ERROR] Empty payload from ${url}" >&2
    return 1
  fi

  mkdir -p "$(dirname "${dest}")"
  mv -f "${tmp_file}" "${dest}"
  echo "[OK] ${label}"
}

export -f fetch_atomic
export MODELS_DIR STAGING_DIR HF_BASE VERIFY_ONLY

echo "=== [1/4] Piper TTS Voices (en_GB-alan-medium & sw_CD-lanfrica-medium) ==="
PIPER_EN="${HF_BASE}/rhasspy/piper-voices/resolve/main/en/en_GB/alan/medium"
PIPER_SW="${HF_BASE}/rhasspy/piper-voices/resolve/main/sw/sw_CD/lanfrica/medium"

fetch_atomic "${PIPER_EN}/en_GB-alan-medium.onnx"      "${MODELS_DIR}/piper/en_GB-alan-medium.onnx"      "Piper EN ONNX"
fetch_atomic "${PIPER_EN}/en_GB-alan-medium.onnx.json" "${MODELS_DIR}/piper/en_GB-alan-medium.onnx.json" "Piper EN JSON"
fetch_atomic "${PIPER_SW}/sw_CD-lanfrica-medium.onnx"      "${MODELS_DIR}/piper/sw_CD-lanfrica-medium.onnx"      "Piper SW ONNX"
fetch_atomic "${PIPER_SW}/sw_CD-lanfrica-medium.onnx.json" "${MODELS_DIR}/piper/sw_CD-lanfrica-medium.onnx.json" "Piper SW JSON"

echo "=== [2/4] Faster-Whisper Large-v3-Turbo INT8 (English / Kiswahili / Sheng STT) ==="
WHISPER_HF="${HF_BASE}/${WHISPER_REPO}/resolve/main"
for file in config.json preprocessor_config.json model.bin tokenizer.json vocabulary.json; do
  fetch_atomic "${WHISPER_HF}/${file}" "${MODELS_DIR}/${WHISPER_DIR_NAME}/${file}" "Whisper ${file}"
done

echo "=== [3/4] BAAI/BGE-M3 (1024-Dim Multilingual pgvector Embedder) ==="
BGE_HF="${HF_BASE}/BAAI/bge-m3/resolve/main"
for file in config.json tokenizer.json tokenizer_config.json special_tokens_map.json sentencepiece.bpe.model modules.json config_sentence_transformers.json 1_Pooling/config.json pytorch_model.bin; do
  fetch_atomic "${BGE_HF}/${file}" "${MODELS_DIR}/bge-m3/${file}" "BGE-M3 ${file}"
done

echo "=== [4/4] Cryptographic Manifest & JSON Sidecar Integrity Audit ==="
echo "[NOTE] OCR (${MODELS_DIR}/paddleocr/{det,rec,cls}) is optional; provision PaddleOCR weights separately to enable receipt OCR."
echo "[NOTE] Runtime expects WHISPER_MODEL_PATH=${MODELS_DIR}/${WHISPER_DIR_NAME} and MODEL_CACHE_DIR=${MODELS_DIR}."
echo "[NOTE] With docker compose, run 'make bootstrap-models' to sync ${MODELS_DIR} into the ai_models_cache volume."
python3 - <<PY
import datetime, hashlib, json, pathlib

root = pathlib.Path("${MODELS_DIR}").resolve()
verify_only = "${VERIFY_ONLY}" == "true"

required = [
    "piper/en_GB-alan-medium.onnx",
    "piper/en_GB-alan-medium.onnx.json",
    "piper/sw_CD-lanfrica-medium.onnx",
    "piper/sw_CD-lanfrica-medium.onnx.json",
    "${WHISPER_DIR_NAME}/config.json",
    "${WHISPER_DIR_NAME}/preprocessor_config.json",
    "${WHISPER_DIR_NAME}/model.bin",
    "${WHISPER_DIR_NAME}/tokenizer.json",
    "${WHISPER_DIR_NAME}/vocabulary.json",
    "bge-m3/config.json",
    "bge-m3/tokenizer.json",
    "bge-m3/tokenizer_config.json",
    "bge-m3/special_tokens_map.json",
    "bge-m3/sentencepiece.bpe.model",
    "bge-m3/modules.json",
    "bge-m3/1_Pooling/config.json",
    "bge-m3/pytorch_model.bin",
]

# Presence first, so a missing weight reports every gap instead of a JSON parse traceback.
missing = [rel for rel in required if not (root / rel).is_file() or (root / rel).stat().st_size == 0]
if missing:
    raise SystemExit("FATAL: Missing required offline artifacts:\n  " + "\n  ".join(missing))

for json_rel in ("piper/en_GB-alan-medium.onnx.json", "piper/sw_CD-lanfrica-medium.onnx.json", "${WHISPER_DIR_NAME}/config.json", "${WHISPER_DIR_NAME}/preprocessor_config.json", "bge-m3/config.json", "bge-m3/modules.json", "bge-m3/1_Pooling/config.json"):
    p = root / json_rel
    # utf-8-sig tolerates a BOM from vendors/exports without changing BOM-less payloads.
    parsed = json.loads(p.read_text(encoding="utf-8-sig"))
    if not isinstance(parsed, dict) or not parsed:
        raise SystemExit(f"FATAL: Corrupt JSON model config: {p}")

manifest_path = root / "OFFLINE_MANIFEST.json"
if verify_only and not manifest_path.is_file():
    raise SystemExit(f"FATAL: {manifest_path} is missing; run the bootstrapper online once to create it")
existing = json.loads(manifest_path.read_text(encoding="utf-8-sig")) if manifest_path.is_file() else {}
if existing and (existing.get("schema") != "accmis.offline-models.v1" or existing.get("airgap_ready") is not True):
    raise SystemExit(f"FATAL: Unrecognised or non-airgap manifest: {manifest_path}")
artifacts = {}

for rel in required:
    p = root / rel
    h = hashlib.sha256()
    with p.open("rb") as fh:
        for chunk in iter(lambda: fh.read(1024 * 1024), b""):
            h.update(chunk)
    digest = h.hexdigest()
    if verify_only and rel in existing.get("artifacts", {}):
        expected = existing["artifacts"][rel]["sha256"]
        if digest != expected:
            raise SystemExit(f"FATAL: SHA-256 drift on {rel}: got {digest}, expected {expected}")
    artifacts[rel] = {"bytes": p.stat().st_size, "sha256": digest}

if not verify_only:
    manifest = {
        "schema": "accmis.offline-models.v1",
        "generated_at_utc": datetime.datetime.now(datetime.timezone.utc).isoformat(),
        "airgap_ready": True,
        "artifacts": artifacts,
    }
    manifest_path.write_text(json.dumps(manifest, indent=2) + "\n", encoding="utf-8")

print(f"VERIFIED: {len(required)} sovereign air-gapped artifacts passed integrity checks at {root}")
PY

