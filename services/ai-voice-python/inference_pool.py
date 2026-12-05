"""Bounded CPU inference pool shared by STT, OCR, embeddings and SOPPEC classification.

All four engines are CPU-bound native libraries. Running them directly on the event loop would
stop NATS heartbeats and ack renewals; running them on the default executor would let an
unbounded number of jobs contend for every core. This module keeps a single, deliberately small
pool so peak RSS stays predictable in a 2 vCPU sovereign node.

``run_bounded_inference`` is the only entry point. The pool is created lazily so importing the
worker in a test process does not spawn threads that outlive the test.
"""

from __future__ import annotations

import asyncio
import os
import threading
from collections.abc import Callable
from concurrent.futures import ThreadPoolExecutor
from functools import partial
from typing import Final, TypeVar

T = TypeVar("T")

DEFAULT_MAX_WORKERS: Final[int] = 2
_MAX_WORKERS_ENV: Final[str] = "AI_MAX_CONCURRENCY"

_lock = threading.Lock()
_executor: ThreadPoolExecutor | None = None
_executor_workers: int | None = None
_shutdown = False


def _configured_workers() -> int:
    raw = os.getenv(_MAX_WORKERS_ENV, str(DEFAULT_MAX_WORKERS)).strip()
    try:
        value = int(raw)
    except ValueError as exc:  # pragma: no cover - defensive
        raise ValueError(f"{_MAX_WORKERS_ENV} must be an integer") from exc
    if value < 1:
        raise ValueError(f"{_MAX_WORKERS_ENV} must be >= 1")
    return value


def _get_executor() -> ThreadPoolExecutor:
    global _executor, _executor_workers
    if _shutdown:
        raise RuntimeError("ERR_INFERENCE_POOL_SHUTDOWN")
    with _lock:
        if _executor is None:
            _executor_workers = _configured_workers()
            _executor = ThreadPoolExecutor(
                max_workers=_executor_workers,
                thread_name_prefix="accmis-ai-infer",
            )
        return _executor


def configure_inference_pool(max_workers: int | None = None) -> int:
    """Creates the pool once and returns its size. Must run before the first job."""
    global _executor, _executor_workers
    if _shutdown:
        raise RuntimeError("ERR_INFERENCE_POOL_SHUTDOWN")
    with _lock:
        if _executor is not None:
            return _executor_workers or max_workers or _configured_workers()
        _executor_workers = max_workers or _configured_workers()
        _executor = ThreadPoolExecutor(
            max_workers=_executor_workers,
            thread_name_prefix="accmis-ai-infer",
        )
        return _executor_workers


async def run_bounded_inference(fn: Callable[..., T], *args: object, **kwargs: object) -> T:  # noqa: UP047 - host test runtime is Python 3.10
    """Runs one blocking inference call on the bounded pool."""
    loop = asyncio.get_running_loop()
    bound = partial(fn, *args, **kwargs)
    return await loop.run_in_executor(_get_executor(), bound)


def shutdown_inference_pool() -> None:
    """Drains the pool once. Safe to call from a signal handler or test teardown."""
    global _executor, _executor_workers, _shutdown
    with _lock:
        _shutdown = True
        executor = _executor
        _executor = None
        _executor_workers = None
    if executor is not None:
        # Wait for the in-flight transcription/OCR call so evidence is never abandoned mid-write.
        executor.shutdown(wait=True, cancel_futures=True)
