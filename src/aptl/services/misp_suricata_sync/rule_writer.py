"""Atomic, idempotent writer for the generated Suricata rule file."""

from __future__ import annotations

from pathlib import Path

from aptl.utils.atomic_write import write_file_atomic


def write_if_changed(target: Path, content: str) -> bool:
    """Write *content* to *target* atomically; no-op if already current.

    Atomicity: write a staged file beside *target*, then rename it over
    *target* (see :mod:`aptl.utils.atomic_write`). Idempotency:
    compare the would-be content against any existing file before
    touching disk so the same content twice is two reads and zero
    writes (the loop relies on this to avoid spurious Suricata
    reloads).

    Returns ``True`` when the file was rewritten, ``False`` when the
    content already matched. Raises ``TypeError`` if *content* is not a
    string — the existing file is left intact in that case.
    """
    if not isinstance(content, str):
        raise TypeError("content must be str")

    try:
        existing: str | None = target.read_text()
    except FileNotFoundError:
        existing = None

    if existing == content:
        return False

    # The default creation mode keeps the rules readable through the shared
    # volume under the service's own UID and umask.
    write_file_atomic(target, content.encode("utf-8"), mode=None, make_parents=True)
    return True
