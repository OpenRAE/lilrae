"""Set a required permission mode on a file or directory and verify it.

POSIX modes are part of several artifact contracts, for example an owner-only
directory or a bind-mounted file that a container user must read. A ``chmod``
that fails, or that the filesystem silently ignores, must fail the caller.
Off POSIX, modes are advisory, so this module applies them on a best-effort
basis and does not verify them.
"""

import os
from pathlib import Path

from aptl.utils.logging import get_logger

log = get_logger("file_modes")

#: The bits that a verification compares. The callers set no special bits, and
#: a directory can inherit set-group-ID from its parent.
_PERMISSION_BITS = 0o777


class FileModeError(RuntimeError):
    """A required mode could not be set, or the filesystem did not keep it.

    ``effective`` is ``None`` when the ``chmod`` call itself failed; the
    ``OSError`` is then the ``__cause__``. Callers translate this error into
    their own domain error.
    """

    def __init__(self, path: Path, required: int, effective: int | None) -> None:
        self.path = path
        self.required = required
        self.effective = effective
        if effective is None:
            message = f"Could not set required mode {oct(required)} on {path}"
        else:
            message = (
                f"{path} retained mode {oct(effective)}, required {oct(required)}"
            )
        super().__init__(message)


def enforce_mode(path: Path, mode: int) -> None:
    """Set ``mode`` on ``path`` and, on POSIX, verify that it stuck.

    ``Path.chmod`` follows symlinks, so the caller must have checked that
    ``path`` is the object that it intends to change.

    Raises:
        FileModeError: on POSIX, if the ``chmod`` failed or the effective
            mode differs from ``mode``.
    """
    try:
        path.chmod(mode)
    except (OSError, NotImplementedError) as exc:
        if os.name != "posix":
            log.debug("chmod %s on %s not honoured on this platform: %s", oct(mode), path, exc)
            return
        raise FileModeError(path, mode, None) from exc
    if os.name != "posix":
        return
    _verify(path, mode, path.stat().st_mode & _PERMISSION_BITS)


def set_open_mode(fd: int, mode: int) -> None:
    """Set ``mode`` on the open file ``fd`` without verification.

    Off POSIX, ``os.fchmod`` only sets the read-only flag, and a failure is
    ignored.

    Raises:
        OSError: on POSIX, if the ``fchmod`` failed.
    """
    try:
        os.fchmod(fd, mode)
    except OSError as exc:
        if os.name == "posix":
            raise
        log.debug("fchmod %s not honoured on this platform: %s", oct(mode), exc)


def enforce_open_mode(fd: int, mode: int, path: Path) -> None:
    """Set ``mode`` on the open file ``fd`` and, on POSIX, verify that it stuck.

    ``path`` names the file in a raised error.

    Raises:
        FileModeError: on POSIX, if the ``fchmod`` failed or the effective
            mode differs from ``mode``.
    """
    try:
        set_open_mode(fd, mode)
    except OSError as exc:
        raise FileModeError(path, mode, None) from exc
    if os.name == "posix":
        _verify(path, mode, os.fstat(fd).st_mode & _PERMISSION_BITS)


def _verify(path: Path, required: int, effective: int) -> None:
    """Raise :class:`FileModeError` when ``effective`` is not ``required``."""

    if effective != required:
        raise FileModeError(path, required, effective)
