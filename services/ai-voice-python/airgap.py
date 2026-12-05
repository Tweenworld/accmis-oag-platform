"""KDPA 2019 s.48 air-gap and zero-database guards (AGENTS.md invariants 1 and 5).

`enforce()` must run before any ML runtime is imported:

* forces every Hugging Face / Transformers resolver offline and disables telemetry, so a
  missing model fails loudly instead of silently reaching the internet;
* installs a `sys.meta_path` finder that refuses to import any database driver for the whole
  life of the process. The previous `sys.modules` check ran before anything could have been
  imported, so it could never fire; a meta-path hook also catches drivers pulled in
  transitively by third-party packages.
"""

from __future__ import annotations

import importlib.abc
import os
import sys
from typing import Final

OFFLINE_ENV: Final[dict[str, str]] = {
    "HF_HUB_OFFLINE": "1",
    "TRANSFORMERS_OFFLINE": "1",
    "HF_DATASETS_OFFLINE": "1",
    "HF_HUB_DISABLE_TELEMETRY": "1",
    "HF_HUB_DISABLE_IMPLICIT_TOKEN": "1",
    "DO_NOT_TRACK": "1",
    "TOKENIZERS_PARALLELISM": "false",
    "DISABLE_MODEL_SOURCE_CHECK": "True",  # PaddleX/PaddleOCR connectivity probe
    "PADDLE_PDX_DISABLE_MODEL_SOURCE_CHECK": "True",
}

FORBIDDEN_DB_MODULES: Final[frozenset[str]] = frozenset(
    {"psycopg", "psycopg2", "psycopg2cffi", "asyncpg", "pg8000", "sqlalchemy", "pgvector", "databases"}
)


class ZeroDBViolation(ImportError):
    pass


class _DatabaseDriverBlocker(importlib.abc.MetaPathFinder):
    def find_spec(self, fullname, path=None, target=None):  # noqa: ANN001, ARG002
        if fullname.partition(".")[0] in FORBIDDEN_DB_MODULES:
            raise ZeroDBViolation(f"ERR_KDPA_ZERO_DB_VIOLATION: import of {fullname!r} is forbidden in the AI worker")
        return None


def enforce() -> None:
    os.environ.update(OFFLINE_ENV)
    loaded = sorted(m for m in sys.modules if m.partition(".")[0] in FORBIDDEN_DB_MODULES)
    if loaded:
        raise ZeroDBViolation(f"ERR_KDPA_ZERO_DB_VIOLATION: database driver(s) already loaded: {loaded}")
    if not any(isinstance(f, _DatabaseDriverBlocker) for f in sys.meta_path):
        sys.meta_path.insert(0, _DatabaseDriverBlocker())
