"""Scenario adapter selection behavior that the Go port keeps (#1567).

The cases are in ``conformance/testdata/adapter/selection.json``. A Go test
reads the same file. Each case holds plain JSON values only.

This module runs each case against the Python release. It replaces the
installed entry points with fakes and calls the release's own selection code.

Format notes:

* A candidate is one installed entry point. ``entry`` is its name, and
  ``release`` is its distribution. ``provider`` holds the attributes of the
  loaded object. ``methods`` names its callable members.
* A candidate with ``repeat`` stands for that number of copies. The copies
  have the ids ``<id>-1`` to ``<id>-<repeat>``.
* A ``plan`` candidate is a static MCP smoke plan. Each operation validator
  accepts every result.
* An ``evidence-payload`` candidate is a payload validator. The method
  ``validate`` makes the loaded object callable. Without it, the loaded
  object is not callable.
* A ``qualify`` case covers all five family capabilities. Each candidate
  names its capability. The case capability is ``serving``, the first
  capability that qualification selects.
* An ``evidence-payload`` case uses the ``legacy`` path. A null
  ``capture_release`` is an archive without family qualification.
"""

from __future__ import annotations

import json
from dataclasses import asdict
from importlib import metadata
from pathlib import Path
from types import SimpleNamespace

import pytest

from aptl.backends.identity import BackendIdentity
from aptl.backends.pack_interaction import (
    ComponentGroupMembership,
    PackBackendInteractionContext,
    PackBackendInteractionResult,
)
from aptl.backends.pack_interaction_discovery import (
    PackBackendInteractionError,
    resolve_pack_backend_interaction,
)
from aptl.backends.participant_desktop import (
    ParticipantDesktopProviderError,
    ParticipantDesktopSpec,
    select_participant_desktop,
)
from aptl.backends.scenario_capture import (
    ScenarioCaptureContext,
    ScenarioCaptureContribution,
    ScenarioCaptureResumeContext,
)
from aptl.backends.scenario_capture_discovery import (
    ScenarioCaptureProviderError,
    resolve_family_capture_resume,
    resolve_scenario_capture,
)
from aptl.backends.scenario_family import (
    QualifiedFamilyTarget,
    require_family_capabilities,
    resolve_family_provider,
)
from aptl.backends.scenario_family_models import FamilyProviderIdentity
from aptl.backends.scenario_runtime_parameters import (
    RuntimeParameterProviderError,
    resolve_runtime_parameters,
)
from aptl.backends.scenario_startup import (
    ScenarioStartupPlan,
    ScenarioStartupProviderError,
    StartupHookContext,
    StartupProviderProvenance,
    run_persisted_startup_reset,
    select_scenario_startup,
)
from aptl.core.evidence_bundle._collect import _collect_blob
from aptl.core.evidence_bundle.models import Disclosures
from aptl.core.scenario_bundle import PackIdentity, ScenarioBundle, ScenarioSourceKind
from aptl.utils.strict_json import loads_strict
from aptl.validation.participant_mcp_smoke import (
    McpSmokeCheck,
    McpSmokeOperation,
    ParticipantMcpSmokeError,
    discover_participant_mcp_smoke_checks,
)
from aptl.validation.scenario_verification import QualifiedTarget, ScenarioIdentity
from aptl.validation.scenario_verification_discovery import select_verifier

CORPUS = (
    Path(__file__).resolve().parents[1]
    / "conformance"
    / "testdata"
    / "adapter"
    / "selection.json"
)

GROUPS = {
    "serving": "aptl.pack_backend_interactions",
    "runtime-parameters": "aptl.scenario_runtime_parameters",
    "startup": "aptl.scenario_startup",
    "capture": "aptl.scenario_capture",
    "verifier": "aptl.scenario_verifiers",
    "participant-desktop": "aptl.participant_desktop",
    "participant-mcp-smoke": "aptl.participant_mcp_smoke_plans",
    "evidence-payload": "aptl.evidence_payload",
}
PATHS = {
    "serving": {"legacy", "family", "qualify"},
    "runtime-parameters": {"legacy", "family"},
    "startup": {"legacy", "family", "legacy-reset", "family-reset"},
    "capture": {"legacy", "family", "capture-resume"},
    "verifier": {"legacy", "family"},
    "participant-desktop": {"legacy"},
    "participant-mcp-smoke": {"legacy"},
    "evidence-payload": {"legacy"},
}
_CASE_FIELDS = {"id", "capability", "path", "candidates", "request", "expect", "note"}
_CANDIDATE_FIELDS = {
    "id",
    "capability",
    "entry",
    "release",
    "provider",
    "plan",
    "repeat",
}
_EXPECT_FIELDS = {"selected", "absent", "error", "blocked", "qualified"}
_ABSENT_KINDS = {"omitted", "default", "not-validated"}
_DEFAULT_SERVING = "aptl.core.unprofiled-default"
_BLOB = "evidence/blobs/payload.json"
_PLAN_ID = "plan-a"
_DEMAND_ID = "demand-a"
_CAPTURE_GROUP = GROUPS["capture"]


def _corpus() -> dict[str, object]:
    # The Go port rejects a duplicate member, so the corpus has none.
    return loads_strict(CORPUS.read_bytes())


def _cases() -> list[dict[str, object]]:
    return list(_corpus()["cases"])


def _expanded(candidates: list[dict[str, object]]) -> list[dict[str, object]]:
    """Return the candidates with each repeated candidate as its copies."""

    out = []
    for candidate in candidates:
        count = candidate.get("repeat")
        if count is None:
            out.append(candidate)
            continue
        out.extend(
            {**candidate, "id": f"{candidate['id']}-{number}"}
            for number in range(1, count + 1)
        )
    return out


def _pack(value: dict[str, str] | None) -> PackIdentity | None:
    return None if value is None else PackIdentity(**value)


def _backend(value: dict[str, str]) -> BackendIdentity:
    return BackendIdentity(**value)


def _target(value: dict[str, object]) -> QualifiedFamilyTarget:
    return QualifiedFamilyTarget(
        PackIdentity(**value["pack"]),
        value["family_id"],
        value["family_digest"],
        _backend(value["backend"]),
    )


def _requirement(item: dict[str, str]) -> str:
    """Render one JSON requirement as a Python requirement string."""

    bounds = []
    if "minimum" in item:
        bounds.append(f">={item['minimum']}")
    if "below" in item:
        bounds.append(f"<{item['below']}")
    return item["name"] + ",".join(bounds)


def _attribute(name: str, value: object) -> object:
    """Convert one JSON provider attribute to the Python value core reads."""

    if name == "qualified_family_targets":
        return tuple(_target(item) for item in value)
    if name == "qualified_targets":
        return tuple(
            QualifiedTarget(
                scenario=ScenarioIdentity(**item["scenario"]),
                backend=_backend(item["backend"]),
            )
            for item in value
        )
    if name == "checks":
        return tuple(McpSmokeCheck(**item) for item in value)
    if isinstance(value, list):
        return tuple(value)
    return value


def _result(capability: str, method: str) -> object:
    """Return a valid minimal result for one fake provider method."""

    if method == "reset":
        return None
    if capability == "serving":
        return PackBackendInteractionResult((ComponentGroupMembership("a"),))
    if capability == "runtime-parameters":
        return {}
    if capability == "startup":
        return ScenarioStartupPlan()
    if capability == "capture":
        return ScenarioCaptureContribution(registrations=())
    if capability == "participant-desktop":
        return ParticipantDesktopSpec()
    return None


class _Provider(SimpleNamespace):
    """A fake loaded provider. An absent member stays absent."""


class _Installation:
    """The fake entry points of one case and what core did with them."""

    def __init__(self, case: dict[str, object]) -> None:
        self.calls: list[str] = []
        self.loaded: list[str] = []
        self.objects: dict[int, str] = {}
        self.entries = [
            self._entry(candidate.get("capability", case["capability"]), candidate)
            for candidate in _expanded(case["candidates"])
        ]

    def entry_points(self, **selection: str) -> list[SimpleNamespace]:
        return [entry for entry in self.entries if entry.group == selection["group"]]

    def selected(self, recorded: list[str]) -> dict[str, str] | None:
        """Return the one candidate that core used, or None for none."""

        if not recorded:
            return None
        if len(set(recorded)) != 1:
            raise AssertionError("core used more than one candidate")
        return {"selected": recorded[0]}

    def _entry(self, capability: str, candidate: dict[str, object]) -> SimpleNamespace:
        cid = candidate["id"]
        loaded = self._loaded(capability, candidate)
        self.objects[id(loaded)] = cid
        release = candidate["release"]
        requires = [_requirement(item) for item in release.get("requires", [])]

        def load() -> object:
            self.loaded.append(cid)
            return loaded

        return SimpleNamespace(
            group=GROUPS[capability],
            name=candidate["entry"],
            dist=SimpleNamespace(
                name=release["name"],
                version=release["version"],
                requires=requires or None,
            ),
            load=load,
        )

    def _loaded(self, capability: str, candidate: dict[str, object]) -> object:
        if "plan" in candidate:
            return tuple(
                McpSmokeOperation(
                    check_id=item["check_id"],
                    server_id=item["server_id"],
                    tool_name=item["tool_name"],
                    arguments=item["arguments"],
                    validates=lambda result: True,
                )
                for item in candidate["plan"]
            )
        declared = dict(candidate["provider"])
        methods = declared.pop("methods", [])
        if capability == "evidence-payload":
            return (
                self._method(candidate["id"], capability, "validate")
                if ("validate" in methods)
                else _Provider()
            )
        provider = _Provider(
            **{name: _attribute(name, value) for name, value in declared.items()}
        )
        for method in methods:
            setattr(provider, method, self._method(candidate["id"], capability, method))
        return provider

    def _method(self, cid: str, capability: str, method: str) -> object:
        def call(*_args: object, **_kwargs: object) -> object:
            self.calls.append(cid)
            return _result(capability, method)

        return call


def _bundle(pack: dict[str, str] | None, root: Path) -> ScenarioBundle:
    kind = (
        ScenarioSourceKind.PROJECT_TREE if pack is None else ScenarioSourceKind.ENV_PACK
    )
    return ScenarioBundle("scenario", root, root / "scenario.yaml", kind, _pack(pack))


def _serving(
    case: dict[str, object], installation: _Installation, tmp_path: Path
) -> object:
    request = case["request"]
    context = PackBackendInteractionContext(
        _pack(request["pack"]), _backend(request["backend"]), ("a",)
    )
    try:
        resolved = resolve_pack_backend_interaction(context)
    except PackBackendInteractionError as exc:
        return {"error": exc.code}
    if not installation.calls and resolved.provider_id == _DEFAULT_SERVING:
        return {"absent": "default"}
    return installation.selected(installation.calls)


def _runtime_parameters(
    case: dict[str, object], installation: _Installation, tmp_path: Path
) -> object:
    try:
        resolve_runtime_parameters(_bundle(case["request"]["pack"], tmp_path))
    except RuntimeParameterProviderError as exc:
        return {"error": str(exc)}
    return installation.selected(installation.calls) or {"absent": "omitted"}


def _startup(
    case: dict[str, object], installation: _Installation, tmp_path: Path
) -> object:
    try:
        selection = select_scenario_startup(_bundle(case["request"]["pack"], tmp_path))
    except ScenarioStartupProviderError as exc:
        return {"error": str(exc)}
    if selection.provider is None:
        return {"absent": "omitted"}
    return installation.selected(installation.calls)


def _capture(
    case: dict[str, object], installation: _Installation, tmp_path: Path
) -> object:
    request = case["request"]
    context = ScenarioCaptureContext(
        _pack(request["pack"]), _backend(request["backend"])
    )
    try:
        resolve_scenario_capture(context)
    except ScenarioCaptureProviderError as exc:
        return {"error": str(exc)}
    return installation.selected(installation.calls)


def _verifier(
    case: dict[str, object], installation: _Installation, tmp_path: Path
) -> object:
    request = case["request"]
    discovered, reason = select_verifier(
        ScenarioIdentity(**request["scenario"]), _backend(request["backend"])
    )
    if discovered is None:
        return {"blocked": reason}
    return {"selected": installation.objects[id(discovered.verifier)]}


def _desktop(
    case: dict[str, object], installation: _Installation, tmp_path: Path
) -> object:
    request = case["request"]
    try:
        spec = select_participant_desktop(
            _bundle(request["pack"], tmp_path), required=request["required"]
        )
    except ParticipantDesktopProviderError as exc:
        return {"error": exc.code}
    if spec is None:
        return {"absent": "omitted"}
    return installation.selected(installation.calls)


def _smoke(
    case: dict[str, object], installation: _Installation, tmp_path: Path
) -> object:
    try:
        discover_participant_mcp_smoke_checks(case["request"]["selector"])
    except ParticipantMcpSmokeError as exc:
        return {"error": str(exc)}
    return installation.selected(installation.loaded)


def _write(path: Path, value: object) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(value), encoding="utf-8")


def _evidence(
    case: dict[str, object], installation: _Installation, tmp_path: Path
) -> object:
    """Collect one blob whose capture plan pins the requested registration."""

    request = case["request"]
    run_dir = tmp_path / "run"
    _write(run_dir / _BLOB, {"ok": True})
    binding = {
        "registration_id": request["registration_id"],
        "demand": {"demand_id": _DEMAND_ID},
    }
    _write(
        run_dir / "evidence" / "capture-plans" / f"{_PLAN_ID}.json",
        {"bindings": [binding]},
    )
    release = request["capture_release"]
    if release is not None:
        recorded = {
            "distribution": release["name"],
            "distribution_version": release["version"],
        }
        providers = [
            {"group": GROUPS["serving"], **recorded},
            {"group": _CAPTURE_GROUP, **recorded},
        ]
        _write(
            run_dir / "manifest.json",
            {
                "backend_evidence": {
                    "pack_interaction": {"family_trial": {"providers": providers}}
                }
            },
        )
    record = SimpleNamespace(
        raw_content=SimpleNamespace(
            content_uri=_BLOB, content_checksum=SimpleNamespace(value="")
        ),
        capture_spec_ref=SimpleNamespace(ref_id=_PLAN_ID),
        capture_requirement_ref=_DEMAND_ID,
    )
    entries: list[object] = []
    limitations: list[object] = []
    _collect_blob(run_dir, record, Disclosures(), entries, limitations)
    if limitations:
        return {"error": limitations[0].code.rsplit(".", 1)[-1]}
    if len(entries) != 1:
        raise AssertionError("the blob was not collected")
    return installation.selected(installation.calls) or {"absent": "not-validated"}


_LEGACY = {
    "serving": _serving,
    "runtime-parameters": _runtime_parameters,
    "startup": _startup,
    "capture": _capture,
    "verifier": _verifier,
    "participant-desktop": _desktop,
    "participant-mcp-smoke": _smoke,
    "evidence-payload": _evidence,
}


def _legacy(
    case: dict[str, object], installation: _Installation, tmp_path: Path
) -> object:
    return _LEGACY[case["capability"]](case, installation, tmp_path)


def _family(
    case: dict[str, object], installation: _Installation, tmp_path: Path
) -> object:
    request = case["request"]
    pin = request["installation"]
    trial = SimpleNamespace(
        target=_target(request["target"]),
        installation=None if pin is None else (pin["name"], pin["version"]),
        providers=tuple(
            FamilyProviderIdentity(**item) for item in request["providers"]
        ),
    )
    try:
        selected = resolve_family_provider(GROUPS[case["capability"]], trial)
    except ValueError as exc:
        return {"error": str(exc)}
    return {"selected": installation.objects[id(selected.provider)]}


def _reset(
    case: dict[str, object], installation: _Installation, tmp_path: Path
) -> object:
    request = case["request"]
    try:
        run_persisted_startup_reset(
            _pack(request["pack"]),
            StartupProviderProvenance(**request["provenance"]),
            StartupHookContext(backend=None),
            action_version=request["action_version"],
        )
    except ScenarioStartupProviderError as exc:
        return {"error": str(exc)}
    return installation.selected(installation.calls)


def _trial_identity(target: QualifiedFamilyTarget) -> dict[str, str]:
    """Return a valid retained trial identity for the target family."""

    return {
        "family_id": target.family_id,
        "family_digest": target.family_digest,
        "snapshot_digest": "sha256:" + "c" * 64,
        "plan_id": _PLAN_ID,
        "plan_digest": "sha256:" + "d" * 64,
        "plan_entry_id": "entry-a",
        "entry_digest": "sha256:" + "e" * 64,
        "run_id": "run-a",
    }


def _capture_resume(
    case: dict[str, object], installation: _Installation, tmp_path: Path
) -> object:
    request = case["request"]
    target = _target(request["target"])
    recorded = request["recorded"]
    try:
        resolve_family_capture_resume(
            ScenarioCaptureResumeContext(target, _trial_identity(target)),
            recorded["distribution"],
            recorded["distribution_version"],
            recorded["provider_id"],
        )
    except ScenarioCaptureProviderError as exc:
        return {"error": str(exc)}
    return installation.selected(installation.calls)


def _qualify(
    case: dict[str, object],
    installation: _Installation,
    monkeypatch: pytest.MonkeyPatch,
) -> object:
    request = case["request"]
    installed = request["installed"]
    host = [_requirement(item) for item in request["host_requires"]]

    def version(name: str) -> str:
        if name not in installed:
            raise metadata.PackageNotFoundError(name)
        return installed[name]

    monkeypatch.setattr(
        metadata, "requires", lambda name: host if name == "lilrae" else None
    )
    monkeypatch.setattr(metadata, "version", version)
    selections = require_family_capabilities(
        SimpleNamespace(target=_target(request["target"]))
    )
    return {
        "qualified": {
            "installation": {
                "name": selections[0].distribution,
                "version": selections[0].distribution_version,
            },
            "providers": [asdict(item.identity()) for item in selections],
        }
    }


_RUNNERS = {
    "legacy": _legacy,
    "family": _family,
    "legacy-reset": _reset,
    "family-reset": _reset,
    "capture-resume": _capture_resume,
}


def _evaluate(
    case: dict[str, object], monkeypatch: pytest.MonkeyPatch, tmp_path: Path
) -> object:
    installation = _Installation(case)
    monkeypatch.setattr(metadata, "entry_points", installation.entry_points)
    if case["path"] == "qualify":
        try:
            return _qualify(case, installation, monkeypatch)
        except ValueError as exc:
            return {"error": str(exc)}
    return _RUNNERS[case["path"]](case, installation, tmp_path)


_CASES = _cases()


@pytest.mark.parametrize("case", _CASES, ids=[str(case["id"]) for case in _CASES])
def test_python_release_matches_case(
    case: dict[str, object], monkeypatch: pytest.MonkeyPatch, tmp_path: Path
) -> None:
    """Fail when the Python release does not give the result of the case."""

    problem = None
    matches = False
    try:
        matches = _evaluate(case, monkeypatch, tmp_path) == case["expect"]
    except Exception as exc:
        # Unexpected errors still fail the test, without exposing inputs in
        # exception messages, tracebacks, or pytest's local-variable display.
        problem = type(exc).__name__
    if problem is not None:
        # Leave the handler first so pytest cannot print the original error
        # as the context of its own failure.
        pytest.fail(f"{case['id']}: {problem} while evaluating the case", pytrace=False)
    if not matches:
        pytest.fail(
            f"{case['id']}: the Python result differs from the case", pytrace=False
        )


def _check_candidates(case: dict[str, object]) -> None:
    """Check the member names of each candidate in one case."""

    qualify = case["path"] == "qualify"
    candidates = _expanded(case["candidates"])
    ids = [candidate["id"] for candidate in candidates]
    assert len(ids) == len(set(ids)), case["id"]
    for candidate in case["candidates"]:
        fields = set(candidate)
        assert fields <= _CANDIDATE_FIELDS, case["id"]
        assert {"id", "entry", "release"} <= fields, case["id"]
        assert len(fields & {"provider", "plan"}) == 1, case["id"]
        assert ("capability" in fields) == qualify, case["id"]
        assert set(candidate["release"]) <= {"name", "version", "requires"}, case["id"]
    if "selected" in case["expect"]:
        assert case["expect"]["selected"] in ids, case["id"]


def test_corpus_is_well_formed() -> None:
    """Check member names, ids, and the single expected result of each case."""

    corpus = _corpus()
    assert set(corpus) == {"corpus", "owner", "cases"}
    assert corpus["corpus"] == 1
    ids = [case["id"] for case in corpus["cases"]]
    assert len(ids) == len(set(ids))
    for case in corpus["cases"]:
        # Assert on the member names only: a failure must not print a value.
        fields, expected = set(case), set(case["expect"])
        assert fields <= _CASE_FIELDS, case["id"]
        assert _CASE_FIELDS - {"note"} <= fields, case["id"]
        assert case["path"] in PATHS[case["capability"]], case["id"]
        assert len(expected) == 1, case["id"]
        assert expected <= _EXPECT_FIELDS, case["id"]
        if "absent" in expected:
            assert case["expect"]["absent"] in _ABSENT_KINDS, case["id"]
        _check_candidates(case)


def test_corpus_covers_each_capability_path() -> None:
    """Require at least one case for each capability and selection path."""

    covered = {(case["capability"], case["path"]) for case in _CASES}
    required = {
        (capability, path) for capability, paths in PATHS.items() for path in paths
    }
    assert required <= covered
