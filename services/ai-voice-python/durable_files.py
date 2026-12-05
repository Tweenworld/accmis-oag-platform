"""Filesystem helpers for durable local records."""

import os
from pathlib import Path


def fsync_directory(path: Path) -> None:
    """Persist directory entries (a rename or a new subdirectory) across power loss.

    POSIX only: Windows cannot open a directory for fsync, and the worker runs on Linux.
    """
    if os.name == "nt":
        return
    fd = os.open(path, os.O_RDONLY)
    try:
        os.fsync(fd)
    finally:
        os.close(fd)
