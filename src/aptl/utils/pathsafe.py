"""Shared descriptor-relative, no-follow path containment.

ADR-047 "Authorized artifact resolution": resolving a path and checking its
prefix (``Path.resolve()`` + ``is_relative_to()``) is not enough, because a
symlink can be swapped in between that check and a later open — the classic
TOCTOU race. This module walks an untrusted relative path component-by-
component with ``os.open(..., os.O_NOFOLLOW, dir_fd=<parent fd>)``
(openat-style), so:

- every intermediate directory component, AND the leaf, are opened
  no-follow. A symlinked component anywhere in the path (including the
  leaf) raises :class:`PathContainmentError` (``ELOOP`` under
  ``O_NOFOLLOW``) instead of being silently followed.
- the target is opened exactly ONCE. Callers hash/read/write bytes through
  the same handle that was opened, so nothing can swap the underlying file
  between a "check" and a later independent re-open by path.

``base_dir`` is the trusted starting point (an already-established
project/store root, e.g. from ``AptlConfig`` or a caller-resolved project
directory) — only ``relative_path``, the untrusted part, is walked
no-follow. Absolute paths, and ``..``/``.``/empty path components, and NUL
bytes are rejected before any syscall runs.

This is the ONE shared containment helper (ADR-047 "Scenario containment
precedent" / "Persistence" security layers): ``scenario_catalog`` and the
run store's create-once persistence both reuse it rather than each
maintaining their own lexical path checker.

The implementation is split across three modules to stay within the
per-file size budget while keeping one public import surface: the shared
validation/walk primitives live in :mod:`aptl.utils._pathsafe_core`, the
read/list operations in :mod:`aptl.utils._pathsafe_read`, and the
create-once and private-replace write paths below. All public names are
re-exported here — always import from ``aptl.utils.pathsafe``, never from the
private sibling modules.
"""

from __future__ import annotations

import os
import shutil
import stat
from pathlib import Path

from aptl.utils._pathsafe_core import (
    REASON_BASE_DIR_UNAVAILABLE,
    REASON_DOT_COMPONENT,
    REASON_EMPTY_COMPONENT,
    REASON_NOT_FOUND,
    REASON_NOT_PRIVATE,
    REASON_NOT_REGULAR_FILE,
    REASON_NOT_RELATIVE,
    REASON_NUL_BYTE,
    REASON_OPEN_FAILED,
    REASON_SYMLINK,
    REASON_TRAVERSAL,
    PathContainmentError,
    open_base_fd,
    open_dir_nofollow,
    open_dir_nofollow_or_create,
    split_components,
    walk_to_parent,
)
from aptl.utils.atomic_write import StagedFile, open_staged_file, write_all
from aptl.utils._pathsafe_read import (
    listdir_contained_nofollow,
    open_contained_nofollow,
    open_dir_contained_nofollow,
    read_contained_nofollow,
)

__all__ = [
    "REASON_BASE_DIR_UNAVAILABLE",
    "REASON_DOT_COMPONENT",
    "REASON_EMPTY_COMPONENT",
    "REASON_NOT_FOUND",
    "REASON_NOT_PRIVATE",
    "REASON_NOT_REGULAR_FILE",
    "REASON_NOT_RELATIVE",
    "REASON_NUL_BYTE",
    "REASON_OPEN_FAILED",
    "REASON_SYMLINK",
    "REASON_TRAVERSAL",
    "PathContainmentError",
    "create_exclusive_nofollow",
    "listdir_contained_nofollow",
    "open_contained_nofollow",
    "open_dir_contained_nofollow",
    "read_contained_nofollow",
    "remove_contained_nofollow",
    "replace_private_nofollow",
    "stage_nofollow",
    "write_all",
    "validate_relative_path",
    "remove_tree_contained_nofollow",
    "open_private_dir_contained_nofollow",
]


def validate_relative_path(value: str) -> str:
    """Validate a locator before pathlib can normalize ambiguous components."""
    split_components(value)
    return value


def remove_tree_contained_nofollow(base_dir: Path, relative_path: Path) -> None:
    """Remove a tree through its checked parent; never follow ancestor links."""
    components = split_components(relative_path)
    base_fd = open_base_fd(base_dir)
    parent_fd = base_fd
    try:
        parent_fd = walk_to_parent(
            components[:-1], base_fd, open_dir=open_dir_nofollow,
        )
        shutil.rmtree(components[-1], dir_fd=parent_fd)
    finally:
        if parent_fd != base_fd:
            os.close(parent_fd)
        os.close(base_fd)


def open_private_dir_contained_nofollow(base_dir: Path, relative_path: Path) -> int:
    """Create/open private state with non-writable ancestors beneath a trusted root."""
    components = split_components(relative_path)
    base_fd = open_base_fd(base_dir)
    result_fd = base_fd
    try:
        result_fd = walk_to_parent(
            components,
            base_fd,
            open_dir=lambda component, parent: _open_restricted_dir(
                component, parent, owned=True
            ),
        )
        _restrict_directory(result_fd, _GROUP_OR_OTHER_ACCESS, owned=True)
        return result_fd
    except BaseException:
        if result_fd != base_fd:
            os.close(result_fd)
        raise
    finally:
        os.close(base_fd)


#: Mode bits that let anyone but the owner reach a directory, and the bits that
#: let them rename entries in it. :func:`replace_private_nofollow` clears the
#: first on the leaf's parent and the second on every directory above it.
_GROUP_OR_OTHER_ACCESS = 0o077
_GROUP_OR_OTHER_WRITE = 0o022


def create_exclusive_nofollow(
    base_dir: Path | str, relative_path: str | Path, data: bytes
) -> None:
    """Create ``relative_path`` under ``base_dir`` and write ``data`` once.

    Intermediate directory components are created if missing (still walked
    no-follow — an existing symlinked intermediate is rejected, never
    followed or replaced). The leaf is opened with
    ``O_CREAT | O_EXCL | O_NOFOLLOW`` under its parent directory's
    descriptor, so a pre-existing symlink anywhere on the path — including
    right at the leaf — cannot redirect the write outside ``base_dir``, and
    two processes racing to create the same path cannot silently clobber
    one another.

    The final name becomes visible only when it is complete: ``data`` is written
    in full (short writes are looped over) and ``fsync``-ed to a temporary inode,
    which is then atomically linked into place with no-replace semantics, and the
    parent directory is ``fsync``-ed so the new entry survives a crash. A partial
    write or crash therefore never publishes a half-written final file or a false
    "exists" state (ADR-050 "A seal marker is never observable partially"); the
    temporary inode is always cleaned up.

    Raises :class:`PathContainmentError` for the same structural/symlink
    reasons as :func:`open_contained_nofollow`. Raises ``FileExistsError``
    (unwrapped) when the leaf already exists — the create-once caller
    decides the idempotency policy (e.g. compare-then-accept on a byte
    match via :func:`read_contained_nofollow`).
    """
    components = split_components(relative_path)
    dir_components = components[:-1]
    leaf_component = components[-1]
    base_fd = open_base_fd(base_dir)
    parent_fd = base_fd
    try:
        parent_fd = walk_to_parent(
            dir_components, base_fd, open_dir=open_dir_nofollow_or_create
        )
        _publish(parent_fd, leaf_component, data, create_once=True)
    finally:
        if parent_fd != base_fd:
            os.close(parent_fd)
        os.close(base_fd)


def replace_private_nofollow(
    base_dir: Path | str, relative_path: str | Path, data: bytes
) -> None:
    """Atomically create or replace one owner-only file under ``base_dir``.

    The rewrite counterpart of :func:`create_exclusive_nofollow`, for host
    transport state that is regenerated on every run, such as a generated
    environment file. Directory components are walked, and created ``0o700``
    when missing, exactly as that function does, so a symlinked component is
    refused (``REASON_SYMLINK``) and never followed. Then:

    - Docker and Compose read the file again by path, so no directory between
      ``base_dir`` and the leaf may let anyone but its owner rename entries.
      A group- or world-writable component loses those write bits through its
      descriptor; one that someone else owns is refused
      (``REASON_NOT_PRIVATE``).
    - the leaf's parent must belong to the caller. A group- or world-accessible
      mode is tightened to owner-only; a parent owned by someone else, or one
      whose mode will not stay private, is refused (``REASON_NOT_PRIVATE``).
    - ``base_dir`` itself is trusted and never re-moded, so a leaf directly
      inside it gets no such treatment, and a writable ``base_dir`` is outside
      this boundary.
    - an existing leaf must be a regular file. A symlink (``REASON_SYMLINK``)
      or any other file type (``REASON_NOT_REGULAR_FILE``) is refused and left
      in place.
    - ``data`` is written in full and ``fsync``-ed to a fresh ``0o600``
      temporary inode, which is renamed over the leaf relative to the same
      parent descriptor. ``rename`` replaces a directory entry and never
      follows it, so a leaf swapped in after the check is replaced rather than
      written through, and the old file's mode, owner and other hard links
      never carry over to the new content.

    A failed or interrupted write removes the temporary inode and leaves the
    previous file, if any, unchanged.
    """
    components = split_components(relative_path)
    leaf_component = components[-1]
    base_fd = open_base_fd(base_dir)
    parent_fd = base_fd
    try:
        parent_fd = walk_to_parent(
            components[:-1], base_fd, open_dir=_open_restricted_dir
        )
        if parent_fd != base_fd:
            _restrict_directory(parent_fd, _GROUP_OR_OTHER_ACCESS, owned=True)
        _existing_regular_leaf(parent_fd, leaf_component, "replace")
        _publish(parent_fd, leaf_component, data, create_once=False)
    finally:
        if parent_fd != base_fd:
            os.close(parent_fd)
        os.close(base_fd)


def _open_restricted_dir(component: str, parent_fd: int, *, owned: bool = False) -> int:
    """Open or create one directory component that only its owner can rename in."""

    fd = open_dir_nofollow_or_create(component, parent_fd)
    try:
        _restrict_directory(fd, _GROUP_OR_OTHER_WRITE, owned=owned)
    except BaseException:
        os.close(fd)
        raise
    return fd


def _restrict_directory(dir_fd: int, forbidden: int, *, owned: bool) -> None:
    """Clear ``forbidden`` mode bits on an opened directory, or refuse it.

    Clearing bits needs ownership. ``owned`` also demands ownership when no
    bit needs clearing, as it does for the leaf's parent.
    """

    status = os.fstat(dir_fd)
    mode = stat.S_IMODE(status.st_mode)
    if (owned or mode & forbidden) and status.st_uid != os.geteuid():
        raise PathContainmentError(
            REASON_NOT_PRIVATE, "directory is not owned by the current user"
        )
    if mode & forbidden:
        os.fchmod(dir_fd, mode & ~forbidden)
        if stat.S_IMODE(os.fstat(dir_fd).st_mode) & forbidden:
            raise PathContainmentError(
                REASON_NOT_PRIVATE, "directory mode cannot be restricted"
            )


def remove_contained_nofollow(base_dir: Path | str, relative_path: str | Path) -> bool:
    """Durably remove one regular file under ``base_dir``, walked no-follow.

    Every directory component is opened ``O_DIRECTORY | O_NOFOLLOW`` under its
    parent's descriptor and the leaf is inspected and unlinked relative to that
    same descriptor, so a symlink swapped in anywhere on the path can never
    redirect the removal. Returns ``True`` when a file was removed and ``False``
    when the leaf or any parent is already absent, which an idempotent cleanup
    treats as complete. The parent directory is ``fsync``-ed after a removal so
    the change survives a crash before the caller records completion.

    Raises :class:`PathContainmentError` for a structurally invalid path, a
    symlinked component or leaf (``REASON_SYMLINK``), or a leaf that is not a
    regular file (``REASON_NOT_REGULAR_FILE``); nothing is removed then.
    """
    components = split_components(relative_path)
    leaf_component = components[-1]
    base_fd = open_base_fd(base_dir)
    parent_fd = base_fd
    try:
        try:
            parent_fd = walk_to_parent(
                components[:-1], base_fd, open_dir=open_dir_nofollow
            )
        except PathContainmentError as exc:
            if exc.reason == REASON_NOT_FOUND:
                return False
            raise
        return _unlink_regular_leaf(parent_fd, leaf_component)
    finally:
        if parent_fd != base_fd:
            os.close(parent_fd)
        os.close(base_fd)


def _unlink_regular_leaf(parent_fd: int, leaf_component: str) -> bool:
    """Unlink a regular leaf relative to ``parent_fd``; absent is ``False``."""

    if not _existing_regular_leaf(parent_fd, leaf_component, "remove"):
        return False
    try:
        os.unlink(leaf_component, dir_fd=parent_fd)
    except FileNotFoundError:
        return False
    os.fsync(parent_fd)
    return True


def _existing_regular_leaf(parent_fd: int, leaf_component: str, action: str) -> bool:
    """Return whether a regular leaf exists; refuse a symlink or other type."""

    try:
        status = os.stat(leaf_component, dir_fd=parent_fd, follow_symlinks=False)
    except FileNotFoundError:
        return False
    if stat.S_ISLNK(status.st_mode):
        raise PathContainmentError(
            REASON_SYMLINK, f"refusing to {action} symlinked leaf {leaf_component!r}"
        )
    if not stat.S_ISREG(status.st_mode):
        raise PathContainmentError(
            REASON_NOT_REGULAR_FILE,
            f"refusing to {action} non-regular leaf {leaf_component!r}",
        )
    return True


def stage_nofollow(parent_fd: int, hint: str) -> StagedFile:
    """Open an owner-only staged file under ``parent_fd`` for a later publication.

    Raises :class:`PathContainmentError` (``REASON_OPEN_FAILED``) when the
    staged file cannot be created.
    """
    try:
        return open_staged_file(parent_fd, hint=hint)
    except OSError as exc:
        raise PathContainmentError(
            REASON_OPEN_FAILED, f"cannot create temporary publish inode: {exc}"
        ) from exc


def _publish(
    parent_fd: int, leaf_component: str, data: bytes, *, create_once: bool
) -> None:
    """Publish ``data`` as ``leaf_component`` relative to ``parent_fd``.

    The staged file and the directory are synced. A create-once conflict
    raises ``FileExistsError`` unwrapped for the caller's idempotency policy.
    """
    with stage_nofollow(parent_fd, leaf_component) as staged:
        staged.handle.write(data)
        staged.publish(leaf_component, create_once=create_once)
