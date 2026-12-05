# syntax=docker/dockerfile:1.7
FROM python:3.12-slim AS runtime

ENV PYTHONDONTWRITEBYTECODE=1 \
    PYTHONUNBUFFERED=1 \
    PIP_NO_CACHE_DIR=1 \
    PIP_DISABLE_PIP_VERSION_CHECK=1 \
    HF_HUB_OFFLINE=1 \
    TRANSFORMERS_OFFLINE=1 \
    HF_DATASETS_OFFLINE=1 \
    TOKENIZERS_PARALLELISM=false \
    MODEL_CACHE_DIR=/models \
    AI_HEALTH_PORT=8090

WORKDIR /app

# libgomp1 for CTranslate2, libgl1/libglib2.0 for PaddleOCR's OpenCV wheels, tini for PID 1 signals.
RUN apt-get update \
    && apt-get install -y --no-install-recommends libgomp1 libgl1 libglib2.0-0 tini \
    && rm -rf /var/lib/apt/lists/*

COPY pyproject.toml ./
COPY *.py ./
RUN pip install --no-cache-dir ".[embeddings,tts,ocr]"

RUN useradd --create-home --uid 10001 --shell /usr/sbin/nologin accmis \
    && mkdir -p /models /var/lib/accmis-ai \
    && chown -R accmis:accmis /app /models /var/lib/accmis-ai

USER accmis:accmis

EXPOSE 8090

# /readyz is 503 until NATS is connected and the required offline weights are loaded.
HEALTHCHECK --interval=30s --timeout=5s --start-period=300s --retries=3 \
    CMD ["python", "-c", "import sys,urllib.request; sys.exit(0 if urllib.request.urlopen('http://127.0.0.1:8090/readyz', timeout=4).status == 200 else 1)"]

ENTRYPOINT ["/usr/bin/tini", "--"]
CMD ["python", "-u", "worker_main.py"]
