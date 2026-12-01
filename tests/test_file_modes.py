"""Tests for the shared mode enforcement in ``aptl.utils.file_modes``."""

import os
import stat
from pathlib import Path

import pytest

from aptl.utils.file_modes import (
    FileModeError,
    enforce_mode,
    enforce_open_mode,
    set_open_mode,
)

pytestmark = pytest.mark.skipif(os.name != "posix", reason="POSIX modes only")


@pytest.mark.parametrize("kind", ["file", "directory"])
def test_enforce_mode_sets_the_mode(tmp_path, kind):
    path = tmp_path / kind
    if kind == "file":
        path.write_bytes(b"x")
    else:
        path.mkdir()

    enforce_mode(path, 0o700)

    assert stat.S_IMODE(path.stat().st_mode) == 0o700


def test_a_failed_chmod_names_the_path_and_keeps_the_cause(tmp_path, monkeypatch):
    path = tmp_path / "file"
    path.write_bytes(b"x")

    def deny(*_args, **_kwargs):
        raise PermissionError("chmod denied")

    monkeypatch.setattr(Path, "chmod", deny)

    with pytest.raises(FileModeError, match="Could not set required mode 0o644") as raised:
        enforce_mode(path, 0o644)

    assert raised.value.effective is None
    assert isinstance(raised.value.__cause__, PermissionError)


def test_a_mode_that_does_not_stick_reports_the_effective_mode(tmp_path, monkeypatch):
    path = tmp_path / "file"
    path.write_bytes(b"x")
    path.chmod(0o600)
    monkeypatch.setattr(Path, "chmod", lambda *_args, **_kwargs: None)

    with pytest.raises(FileModeError, match="retained mode 0o600, required 0o644") as raised:
        enforce_mode(path, 0o644)

    assert (raised.value.path, raised.value.required, raised.value.effective) == (
        path,
        0o644,
        0o600,
    )


def test_enforce_open_mode_sets_and_verifies(tmp_path):
    path = tmp_path / "file"
    fd = os.open(path, os.O_WRONLY | os.O_CREAT, 0o600)
    try:
        enforce_open_mode(fd, 0o640, path)
        assert stat.S_IMODE(os.fstat(fd).st_mode) == 0o640
    finally:
        os.close(fd)


def test_enforce_open_mode_wraps_a_failed_fchmod(tmp_path, monkeypatch):
    path = tmp_path / "file"
    fd = os.open(path, os.O_WRONLY | os.O_CREAT, 0o600)

    def deny(_fd, _mode):
        raise PermissionError("denied")

    monkeypatch.setattr(os, "fchmod", deny)
    try:
        with pytest.raises(FileModeError) as raised:
            enforce_open_mode(fd, 0o640, path)
        assert raised.value.effective is None
        with pytest.raises(PermissionError):
            set_open_mode(fd, 0o640)
    finally:
        os.close(fd)
