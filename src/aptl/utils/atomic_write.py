"""Publish a file atomically through a staged temporary file.

A reader of the destination sees the old content or the complete new content,
never a partial write. The staged file has an unpredictable name in the
destination directory and is created with ``O_CREAT | O_EXCL | O_NOFOLLOW``, so
a planted file or symlink cannot redirect the bytes. Publication sets the final
mode on the open file, syncs the file, then renames it over the destination or,
for a create-once publication, links it into place without replacement.

A directory can be a path or an open directory descriptor. With a descriptor,
every operation is relative to it, and publication also syncs the directory.
The caller owns the destination policy: containment, final mode, encoding, and
error translation.
"""

import errno
import io
import os
import re
import secrets
from collections.abc import Buffer
from pathlib import Path
from types import TracebackType
from typing import BinaryIO, Self

from aptl.utils.file_modes import enforce_open_mode, set_open_mode

_CREATE_FLAGS = (
    os.O_WRONLY
    | os.O_CREAT
    | os.O_EXCL
    | getattr(os, "O_CLOEXEC", 0)
    | getattr(os, "O_NOFOLLOW", 0)
    | getattr(os, "O_BINARY", 0)
)
#: A staged file that gets an explicit final mode starts owner-only.
_STAGING_MODE = 0o600
#: A staged file without an explicit final mode keeps the umask default.
_UMASK_DEFAULT_MODE = 0o666
#: The random part of a staged name: 8 bytes as lowercase hexadecimal.
_TOKEN_BYTES = 8
_TOKEN_PATTERN = rf"[0-9a-f]{{{_TOKEN_BYTES * 2}}}"


def staged_name_pattern(hint_pattern: str) -> re.Pattern[str]:
    """Return a pattern that matches the staged names for a hint pattern.

    A reader that lists a publication directory uses it to skip a staged file
    that another process has not published yet.
    """
    return re.compile(rf"\.(?:{hint_pattern})\.{_TOKEN_PATTERN}\.tmp", flags=re.ASCII)


def write_all(fd: int, data: Buffer) -> None:
    """Write every byte of ``data`` to ``fd``, looping over short writes.

    ``os.write`` can accept fewer bytes than offered (POSIX). A refusal to make
    progress (``0`` bytes on a non-empty buffer) raises ``EIO`` instead of a
    silent partial write.
    """
    view = memoryview(data).cast("B")
    total = 0
    length = len(view)
    while total < length:
        written = os.write(fd, view[total:])
        if written <= 0:
            raise OSError(errno.EIO, "short write while sealing archive file")
        total += written


class _CheckedFile(io.RawIOBase):
    """A raw file whose ``write`` writes every byte or raises."""

    def __init__(self, fd: int, name: str) -> None:
        super().__init__()
        self._fd = fd
        self.name = name

    def writable(self) -> bool:
        return True

    def seekable(self) -> bool:
        return True

    def seek(self, offset: int, whence: int = os.SEEK_SET) -> int:
        return os.lseek(self._fd, offset, whence)

    def fileno(self) -> int:
        return self._fd

    def write(self, data: Buffer) -> int:
        view = memoryview(data).cast("B")
        write_all(self._fd, view)
        return len(view)

    def close(self) -> None:
        if self.closed:
            return
        try:
            super().close()
        finally:
            os.close(self._fd)


class StagedFile:
    """One temporary file in a destination directory, published at most once.

    Use it as a context manager. On exit, the temporary name is removed unless
    a replacing publication consumed it.
    """

    def __init__(
        self,
        directory: Path | int,
        name: str,
        handle: BinaryIO,
        *,
        mode: int | None,
        verify_mode: bool,
    ) -> None:
        self._directory = directory
        self._name = name
        self._mode = mode
        self._verify_mode = verify_mode
        self._consumed = False
        self._published = False
        self.handle = handle

    @property
    def temporary_path(self) -> Path:
        """Return the temporary path, relative to the descriptor if one is used."""

        return self._path_of(self._name)

    def publish(self, name: str, *, create_once: bool = False) -> None:
        """Set the final mode, sync, and publish the file as ``name``.

        ``name`` is a leaf in the staging directory. A create-once publication
        raises ``FileExistsError`` when ``name`` exists. A failed directory sync
        is raised after the new name is already visible.

        Raises:
            FileModeError: if the mode is verified and does not stick.
        """
        if self._published:
            raise ValueError("a staged file is published at most once")
        self._published = True
        self.handle.flush()
        descriptor = self.handle.fileno()
        if self._mode is not None:
            if self._verify_mode:
                enforce_open_mode(descriptor, self._mode, self._path_of(name))
            else:
                set_open_mode(descriptor, self._mode)
        os.fsync(descriptor)
        self.handle.close()
        source, destination = self._argument(self._name), self._argument(name)
        dir_fd = self._dir_fd
        if create_once:
            os.link(
                source,
                destination,
                src_dir_fd=dir_fd,
                dst_dir_fd=dir_fd,
                follow_symlinks=False,
            )
            # Remove the staged name before the directory sync, so a crash
            # cannot recover a second name for the published bytes.
            os.unlink(source, dir_fd=dir_fd)
        else:
            os.replace(source, destination, src_dir_fd=dir_fd, dst_dir_fd=dir_fd)
        self._consumed = True
        if dir_fd is not None:
            os.fsync(dir_fd)

    def discard(self) -> None:
        """Close the handle and remove the staged name unless it is published."""

        self._close(suppress=False)
        self._remove()

    def __enter__(self) -> Self:
        return self

    def __exit__(
        self,
        exc_type: type[BaseException] | None,
        exc: BaseException | None,
        traceback: TracebackType | None,
    ) -> None:
        try:
            self._close(suppress=exc is not None)
        finally:
            self._remove()

    def _remove(self) -> None:
        if self._consumed:
            return
        try:
            os.unlink(self._argument(self._name), dir_fd=self._dir_fd)
        except FileNotFoundError:
            pass
        self._consumed = True

    def _close(self, *, suppress: bool) -> None:
        """Close the handle; with ``suppress``, keep the caller's exception."""

        try:
            self.handle.close()
        except OSError:
            if not suppress:
                raise

    @property
    def _dir_fd(self) -> int | None:
        return self._directory if isinstance(self._directory, int) else None

    def _argument(self, name: str) -> str:
        """Return the ``os`` path argument for a leaf in the staging directory."""

        return name if isinstance(self._directory, int) else str(self._directory / name)

    def _path_of(self, name: str) -> Path:
        return Path(self._argument(name))


def open_staged_file(
    directory: Path | int,
    *,
    hint: str = "",
    mode: int | None = 0o600,
    verify_mode: bool = False,
) -> StagedFile:
    """Create a staged file in ``directory`` for a later publication.

    ``hint`` goes into the temporary name for diagnosis. ``mode`` is the final
    mode that publication sets; ``None`` keeps the default creation mode less
    the umask. With ``verify_mode``, publication verifies the mode on POSIX.

    Raises:
        OSError: if the temporary file cannot be created.
    """
    if verify_mode and mode is None:
        raise ValueError("verify_mode requires a mode")
    token = secrets.token_hex(_TOKEN_BYTES)
    name = f".{hint}.{token}.tmp" if hint else f".{token}.tmp"
    dir_fd = directory if isinstance(directory, int) else None
    argument = name if dir_fd is not None else str(Path(directory) / name)
    creation_mode = _UMASK_DEFAULT_MODE if mode is None else _STAGING_MODE

    fd = os.open(argument, _CREATE_FLAGS, creation_mode, dir_fd=dir_fd)
    handle = io.BufferedWriter(_CheckedFile(fd, argument))
    return StagedFile(directory, name, handle, mode=mode, verify_mode=verify_mode)


def write_file_atomic(
    path: Path | str,
    data: bytes,
    *,
    dir_fd: int | None = None,
    mode: int | None = 0o600,
    verify_mode: bool = False,
    create_once: bool = False,
    make_parents: bool = False,
) -> None:
    """Write ``data`` to ``path`` atomically.

    With ``dir_fd``, ``path`` is one name in that directory. ``make_parents``
    creates missing parent directories with the default mode. See
    :func:`open_staged_file` for ``mode`` and ``verify_mode`` and
    :meth:`StagedFile.publish` for ``create_once``.
    """
    target = Path(path)
    directory: Path | int
    if dir_fd is None:
        directory = target.parent
        if make_parents:
            directory.mkdir(parents=True, exist_ok=True)
    else:
        if make_parents or target.name != str(path):
            raise ValueError("with dir_fd, path must be one name in that directory")
        directory = dir_fd
    with open_staged_file(
        directory, hint=target.name, mode=mode, verify_mode=verify_mode
    ) as staged:
        staged.handle.write(data)
        staged.publish(target.name, create_once=create_once)
