FROM python:3.12-slim
WORKDIR /app
ENV HF_HUB_OFFLINE=1 TRANSFORMERS_OFFLINE=1 PYTHONUNBUFFERED=1
COPY pyproject.toml worker_main.py ./
RUN pip install --no-cache-dir .
COPY *.py ./
CMD ["python", "worker_main.py"]
