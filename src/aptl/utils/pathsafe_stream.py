"""Stream content-addressed files under a base directory in constant memory.

The final name of a content-addressed file is its SHA-256 digest, which is
known only after the last byte arrives. Chunks are therefore written to a
fresh temporary inode while the digest accumulates, the inode is synced, and
then it is linked to its digest name with no-replace semantics. The same
no-follow directory walk as :mod:`aptl.utils.pathsafe` applies.

Disk exhaustion is never handled by cutting content. The caller supplies a
free-space reserve. When writing would leave less than that fraction of the
filesystem free, the write fails with :class:`FreeSpaceReserveError` and the
temporary inode is removed.
"""

from __future__ import annotations

import errno
import hashlib
import os
from collections.abc import Iterable
from pathlib import Path

from aptl.utils._pathsafe_core import (
    open_base_fd,
    open_dir_nofollow_or_create,
    split_components,
    walk_to_parent,
)
from aptl.utils.atomic_write import StagedFile
from aptl.utils.pathsafe import stage_nofollow

#: Bytes written between two free-space checks.
_RESERVE_CHECK_INTERVAL = 64 * 1024 * 1024
_READ_CHUNK = 1024 * 1024


class FreeSpaceReserveError(OSError):
    """A write would leave less free space than the configured reserve."""

    def __init__(self) -> None:
        super().__init__(errno.ENOSPC, "run store free-space reserve reached")


def require_free_space(fd: int, reserve_fraction: float) -> None:
    """Raise when the filesystem of ``fd`` has less than the reserve free."""
    info = os.fstatvfs(fd)
    if info.f_bavail < info.f_blocks * reserve_fraction:
        raise FreeSpaceReserveError()


def _digest_of(parent_fd: int, name: str) -> tuple[str, int]:
    """Return the SHA-256 hex digest and size of one existing regular leaf."""
    flags = os.O_RDONLY | os.O_NOFOLLOW | os.O_CLOEXEC
    fd = os.open(name, flags, dir_fd=parent_fd)
    hasher = hashlib.sha256()
    size = 0
    with os.fdopen(fd, "rb") as handle:
        while chunk := handle.read(_READ_CHUNK):
            hasher.update(chunk)
            size += len(chunk)
    return hasher.hexdigest(), size


def _stream_to(
    staged: StagedFile, chunks: Iterable[bytes], reserve_fraction: float
) -> tuple[str, int]:
    """Write ``chunks`` to ``staged``; return their SHA-256 digest and size."""
    hasher = hashlib.sha256()
    size = 0
    next_check = 0
    for chunk in chunks:
        if size >= next_check:
            staged.handle.flush()
            require_free_space(staged.handle.fileno(), reserve_fraction)
            next_check = size + _RESERVE_CHECK_INTERVAL
        hasher.update(chunk)
        staged.handle.write(chunk)
        size += len(chunk)
    return hasher.hexdigest(), size


def _publish_verified(
    staged: StagedFile, parent_fd: int, name: str, expected: tuple[str, int]
) -> None:
    """Link ``staged`` as ``name``; accept an existing file with the same digest."""
    try:
        staged.publish(name, create_once=True)
    except FileExistsError:
        if _digest_of(parent_fd, name) != expected:
            raise
        staged.discard()
        os.fsync(parent_fd)


def create_exclusive_stream_nofollow(
    base_dir: Path | str,
    relative_path: str | Path,
    chunks: Iterable[bytes],
    *,
    reserve_fraction: float,
) -> tuple[str, int]:
    """Stream ``chunks`` to a new file; return its SHA-256 digest and size.

    An existing file is accepted only when its digest and size agree; any
    other existing content raises ``FileExistsError``.
    """
    components = split_components(relative_path)
    base_fd = open_base_fd(base_dir)
    parent_fd = base_fd
    try:
        parent_fd = walk_to_parent(
            components[:-1], base_fd, open_dir=open_dir_nofollow_or_create
        )
        with stage_nofollow(parent_fd, "content") as staged:
            digest, size = _stream_to(staged, chunks, reserve_fraction)
            _publish_verified(staged, parent_fd, components[-1], (digest, size))
        return digest, size
    finally:
        if parent_fd != base_fd:
            os.close(parent_fd)
        os.close(base_fd)


def create_content_addressed_nofollow(
    base_dir: Path | str,
    directory: str | Path,
    chunks: Iterable[bytes],
    *,
    reserve_fraction: float,
) -> tuple[str, int]:
    """Stream ``chunks`` to ``<directory>/<sha256-hex>``; return digest and size.

    A file that already has the digest name is accepted only when its own
    digest and size agree. Any other existing content raises
    ``FileExistsError``.
    """
    components = split_components(directory)
    base_fd = open_base_fd(base_dir)
    parent_fd = base_fd
    try:
        parent_fd = walk_to_parent(
            components, base_fd, open_dir=open_dir_nofollow_or_create
        )
        with stage_nofollow(parent_fd, "content") as staged:
            digest, size = _stream_to(staged, chunks, reserve_fraction)
            _publish_verified(staged, parent_fd, digest, (digest, size))
        if _digest_of(parent_fd, digest) != (digest, size):
            raise OSError(errno.EIO, "content-addressed post-write verification failed")
        return digest, size
    finally:
        if parent_fd != base_fd:
            os.close(parent_fd)
        os.close(base_fd)
