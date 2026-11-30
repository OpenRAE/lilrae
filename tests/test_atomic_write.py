"""Tests for the shared atomic file publication in ``aptl.utils.atomic_write``."""

import errno
import os
import stat
from pathlib import Path

import pytest

from aptl.utils.atomic_write import (
    open_staged_file,
    staged_name_pattern,
    write_file_atomic,
)
from aptl.utils.file_modes import FileModeError

posix_only = pytest.mark.skipif(os.name != "posix", reason="POSIX modes only")


@pytest.fixture
def permissive_umask():
    """Run under a 022 umask, which leaves group and other read bits."""
    previous = os.umask(0o022)
    try:
        yield
    finally:
        os.umask(previous)


def _leftovers(directory: Path, name: str) -> list[Path]:
    return sorted(directory.glob(f".{name}.*"))


class TestReplace:
    def test_replaces_content_and_leaves_no_staged_file(self, tmp_path):
        target = tmp_path / "state.json"
        target.write_bytes(b"old")

        write_file_atomic(target, b"new")

        assert target.read_bytes() == b"new"
        assert _leftovers(tmp_path, "state.json") == []

    @posix_only
    @pytest.mark.usefixtures("permissive_umask")
    @pytest.mark.parametrize("mode", [0o600, 0o644, 0o400])
    def test_sets_the_exact_mode_regardless_of_umask(self, tmp_path, mode):
        target = tmp_path / "file"

        write_file_atomic(target, b"x", mode=mode, verify_mode=True)

        assert stat.S_IMODE(target.stat().st_mode) == mode

    @posix_only
    @pytest.mark.usefixtures("permissive_umask")
    def test_no_mode_keeps_the_umask_default(self, tmp_path):
        target = tmp_path / "rules"

        write_file_atomic(target, b"x", mode=None)

        assert stat.S_IMODE(target.stat().st_mode) == 0o644

    @posix_only
    def test_a_symlink_at_the_target_is_replaced_not_followed(self, tmp_path):
        outside = tmp_path / "outside"
        outside.write_bytes(b"keep")
        target = tmp_path / "target"
        target.symlink_to(outside)

        write_file_atomic(target, b"new")

        assert outside.read_bytes() == b"keep"
        assert not target.is_symlink()
        assert target.read_bytes() == b"new"

    def test_make_parents_creates_missing_directories(self, tmp_path):
        target = tmp_path / "a" / "b" / "file"

        write_file_atomic(target, b"x", make_parents=True)

        assert target.read_bytes() == b"x"

    def test_a_missing_parent_fails_without_make_parents(self, tmp_path):
        with pytest.raises(FileNotFoundError):
            write_file_atomic(tmp_path / "missing" / "file", b"x")

    def test_a_failed_sync_keeps_the_previous_file(self, tmp_path, monkeypatch):
        target = tmp_path / "state.json"
        target.write_bytes(b"old")

        def fail(_fd):
            raise OSError("simulated disk failure")

        monkeypatch.setattr(os, "fsync", fail)
        with pytest.raises(OSError, match="simulated disk failure"):
            write_file_atomic(target, b"new")
        monkeypatch.undo()

        assert target.read_bytes() == b"old"
        assert _leftovers(tmp_path, "state.json") == []


class TestCreateOnce:
    def test_creates_a_missing_file(self, tmp_path):
        target = tmp_path / "record"

        write_file_atomic(target, b"first", create_once=True)

        assert target.read_bytes() == b"first"
        assert _leftovers(tmp_path, "record") == []

    def test_an_existing_file_is_kept_and_reported(self, tmp_path):
        target = tmp_path / "record"
        target.write_bytes(b"first")

        with pytest.raises(FileExistsError):
            write_file_atomic(target, b"second", create_once=True)

        assert target.read_bytes() == b"first"
        assert _leftovers(tmp_path, "record") == []


@posix_only
class TestDirectoryDescriptor:
    def test_publishes_relative_to_the_descriptor_and_syncs_it(
        self, tmp_path, monkeypatch
    ):
        synced_directories = []
        real_fsync = os.fsync

        def recording_fsync(fd):
            synced_directories.append(stat.S_ISDIR(os.fstat(fd).st_mode))
            real_fsync(fd)

        monkeypatch.setattr(os, "fsync", recording_fsync)
        directory_fd = os.open(tmp_path, os.O_RDONLY | os.O_DIRECTORY)
        try:
            write_file_atomic("journal", b"line\n", dir_fd=directory_fd)
        finally:
            os.close(directory_fd)

        assert (tmp_path / "journal").read_bytes() == b"line\n"
        assert synced_directories == [False, True]

    def test_create_once_removes_the_staged_name_before_the_directory_sync(
        self, tmp_path, monkeypatch
    ):
        listings = []
        real_fsync = os.fsync

        def recording_fsync(fd):
            if stat.S_ISDIR(os.fstat(fd).st_mode):
                listings.append(sorted(os.listdir(fd)))
            real_fsync(fd)

        monkeypatch.setattr(os, "fsync", recording_fsync)
        directory_fd = os.open(tmp_path, os.O_RDONLY | os.O_DIRECTORY)
        try:
            write_file_atomic("seal", b"x", dir_fd=directory_fd, create_once=True)
        finally:
            os.close(directory_fd)

        assert listings == [["seal"]]

    @pytest.mark.parametrize(
        ("path", "make_parents"), [("sub/journal", False), ("journal", True)]
    )
    def test_requires_one_name_in_the_directory(self, tmp_path, path, make_parents):
        directory_fd = os.open(tmp_path, os.O_RDONLY | os.O_DIRECTORY)
        try:
            with pytest.raises(ValueError, match="one name"):
                write_file_atomic(
                    path, b"x", dir_fd=directory_fd, make_parents=make_parents
                )
        finally:
            os.close(directory_fd)


class TestCheckedWrites:
    def test_short_writes_are_completed_through_the_handle(self, tmp_path, monkeypatch):
        real_write = os.write

        def chunked_write(fd, buf):
            return real_write(fd, bytes(buf)[:3])

        monkeypatch.setattr(os, "write", chunked_write)
        with open_staged_file(tmp_path, hint="stream") as staged:
            staged.handle.write(b"first chunk ")
            staged.handle.write(b"second chunk")
            staged.publish("stream")
        monkeypatch.undo()

        assert (tmp_path / "stream").read_bytes() == b"first chunk second chunk"

    def test_a_write_that_makes_no_progress_fails_with_eio(self, tmp_path, monkeypatch):
        target = tmp_path / "journal"
        target.write_bytes(b"old")
        monkeypatch.setattr(os, "write", lambda _fd, _buf: 0)

        with pytest.raises(OSError) as raised:
            write_file_atomic(target, b"new")
        monkeypatch.undo()

        assert raised.value.errno == errno.EIO
        assert target.read_bytes() == b"old"
        assert _leftovers(tmp_path, "journal") == []


class TestStagedFile:
    def test_an_unpublished_staged_file_is_removed(self, tmp_path):
        staged = open_staged_file(tmp_path, hint="archive")
        staged.handle.write(b"partial")
        temporary = staged.temporary_path
        assert temporary.exists()

        def abandon() -> None:
            with staged:
                raise RuntimeError("abandon")

        with pytest.raises(RuntimeError, match="abandon"):
            abandon()

        assert list(tmp_path.iterdir()) == []

    def test_streams_into_the_handle_and_names_the_temporary_path(self, tmp_path):
        with open_staged_file(tmp_path, hint="archive") as staged:
            assert staged.handle.name == str(staged.temporary_path)
            assert staged.temporary_path.parent == tmp_path
            staged.handle.write(b"a")
            staged.handle.write(b"b")
            staged.publish("archive")

        assert (tmp_path / "archive").read_bytes() == b"ab"

    def test_publishes_at_most_once(self, tmp_path):
        with open_staged_file(tmp_path) as staged:
            staged.publish("first")
            with pytest.raises(ValueError, match="at most once"):
                staged.publish("second")

    def test_a_planted_name_is_never_reused_or_removed(self, tmp_path, monkeypatch):
        planted = tmp_path / ".x.0000000000000000.tmp"
        planted.write_bytes(b"foreign")
        monkeypatch.setattr("secrets.token_hex", lambda _n: "0000000000000000")

        with pytest.raises(FileExistsError):
            open_staged_file(tmp_path, hint="x")

        assert planted.read_bytes() == b"foreign"

    def test_verify_mode_requires_a_mode(self, tmp_path):
        with pytest.raises(ValueError, match="requires a mode"):
            open_staged_file(tmp_path, mode=None, verify_mode=True)

    @posix_only
    def test_a_mode_that_does_not_stick_fails_before_publication(
        self, tmp_path, monkeypatch
    ):
        target = tmp_path / "config"
        monkeypatch.setattr(os, "fchmod", lambda _fd, _mode: None)

        with pytest.raises(FileModeError) as raised:
            write_file_atomic(target, b"x", mode=0o644, verify_mode=True)

        assert raised.value.path == target
        assert raised.value.effective == 0o600
        assert not target.exists()
        assert _leftovers(tmp_path, "config") == []

    @posix_only
    def test_an_unverified_mode_failure_raises_the_os_error(self, tmp_path, monkeypatch):
        def deny(_fd, _mode):
            raise PermissionError("denied")

        monkeypatch.setattr(os, "fchmod", deny)

        with pytest.raises(PermissionError):
            write_file_atomic(tmp_path / "config", b"x", mode=0o644)


def test_the_staged_name_pattern_matches_generated_names(tmp_path):
    pattern = staged_name_pattern(r"[0-9a-f]{4}\.json")
    with open_staged_file(tmp_path, hint="abcd.json") as staged:
        assert pattern.fullmatch(staged.temporary_path.name)
    assert not pattern.fullmatch(".abcd.json.123.4.tmp")
    assert not pattern.fullmatch("abcd.json")
