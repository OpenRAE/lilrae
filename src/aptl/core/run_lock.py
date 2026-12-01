"""The per-run finalization lock of the local run store.

The lock is reentrant within one thread. It excludes every other thread of the
process through an in-process mutex, on every platform. Where POSIX ``flock`` is
available, it also excludes other processes through a lock file.
"""

import os
import threading
from collections.abc import Callable, Iterator
from contextlib import contextmanager
from dataclasses import dataclass, field
from pathlib import Path

try:
    import fcntl
except ModuleNotFoundError:
    # Windows has no POSIX flock; the lock then excludes threads of this process only.
    fcntl = None


@dataclass
class _RunMutex:
    """The in-process exclusion for one run and the number of threads that use it."""

    lock: threading.Lock = field(default_factory=threading.Lock)
    users: int = 0


@dataclass
class _Holding:
    """One thread's hold on a run lock: its lock file descriptor and nesting depth."""

    mutex: _RunMutex
    fd: int | None
    depth: int = 1


_GUARD = threading.Lock()
_MUTEXES: dict[tuple[str, str], _RunMutex] = {}
_HOLDINGS: dict[tuple[str, str, int], _Holding] = {}


@contextmanager
def hold_run_lock(
    base_dir: Path, run_id: str, open_lock_file: Callable[[], int]
) -> Iterator[None]:
    """Hold the exclusive lock of ``run_id`` in the store at ``base_dir``.

    A nested call in the same thread reuses the hold. ``open_lock_file`` opens
    the run's lock file; it is called only where ``flock`` is available.
    """
    run_key = (str(base_dir), run_id)
    holding_key = (*run_key, threading.get_ident())
    with _GUARD:
        holding = _HOLDINGS.get(holding_key)
        if holding is not None:
            holding.depth += 1
    if holding is None:
        holding = _acquire(run_key, open_lock_file)
        with _GUARD:
            _HOLDINGS[holding_key] = holding
    try:
        yield
    finally:
        with _GUARD:
            holding.depth -= 1
            released = holding.depth == 0
            if released:
                del _HOLDINGS[holding_key]
        if released:
            _release(run_key, holding)


def _acquire(run_key: tuple[str, str], open_lock_file: Callable[[], int]) -> _Holding:
    """Take the in-process mutex, then the lock file where ``flock`` exists."""

    with _GUARD:
        mutex = _MUTEXES.setdefault(run_key, _RunMutex())
        mutex.users += 1
    mutex.lock.acquire()
    fd: int | None = None
    try:
        if fcntl is not None:
            fd = open_lock_file()
            try:
                fcntl.flock(fd, fcntl.LOCK_EX)
            except BaseException:
                os.close(fd)
                raise
    except BaseException:
        _release_mutex(run_key, mutex)
        raise
    return _Holding(mutex=mutex, fd=fd)


def _release(run_key: tuple[str, str], holding: _Holding) -> None:
    """Release the lock file, then the in-process mutex."""

    try:
        if holding.fd is not None and fcntl is not None:
            try:
                fcntl.flock(holding.fd, fcntl.LOCK_UN)
            finally:
                os.close(holding.fd)
    finally:
        _release_mutex(run_key, holding.mutex)


def _release_mutex(run_key: tuple[str, str], mutex: _RunMutex) -> None:
    """Release ``mutex`` and forget it when no thread uses it."""

    mutex.lock.release()
    with _GUARD:
        mutex.users -= 1
        if mutex.users == 0:
            del _MUTEXES[run_key]
