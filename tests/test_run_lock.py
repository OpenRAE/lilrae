"""Tests for the per-run finalization lock in ``aptl.core.run_lock``."""

import threading
from pathlib import Path

import pytest

from aptl.core import run_lock
from aptl.core.runstore import LocalRunStore

RUN_ID = "run-lock-test"


@pytest.fixture(params=["flock", "no-flock"])
def store(request, tmp_path: Path, monkeypatch) -> LocalRunStore:
    if request.param == "no-flock":
        monkeypatch.setattr(run_lock, "fcntl", None)
    return LocalRunStore(tmp_path / "runs")


def test_a_second_thread_waits_for_the_holder(store: LocalRunStore) -> None:
    held, release, acquired = threading.Event(), threading.Event(), threading.Event()

    def holder() -> None:
        with store.finalization_lock(RUN_ID):
            held.set()
            release.wait(timeout=5)

    def contender() -> None:
        with store.finalization_lock(RUN_ID):
            acquired.set()

    first = threading.Thread(target=holder)
    first.start()
    assert held.wait(timeout=5)
    second = threading.Thread(target=contender)
    second.start()

    assert not acquired.wait(timeout=0.3)
    release.set()
    assert acquired.wait(timeout=5)
    first.join(timeout=5)
    second.join(timeout=5)


def test_the_lock_is_reentrant_in_one_thread_and_forgotten_after_release(
    store: LocalRunStore,
) -> None:
    with store.finalization_lock(RUN_ID):
        with store.finalization_lock(RUN_ID):
            pass

    assert run_lock._MUTEXES == {}
    assert run_lock._HOLDINGS == {}
