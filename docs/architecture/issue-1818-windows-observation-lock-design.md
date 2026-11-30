---
design: 1
issue: 1818
packages:
  - path: internal/projectstate
    component: project-state
    imports:
      - github.com/OpenRAE/lilrae/internal/config
      - github.com/OpenRAE/lilrae/internal/filelock
      - github.com/OpenRAE/lilrae/internal/securefile
  - path: tools/internal/regression
    component: regression-check
    imports:
      - github.com/OpenRAE/lilrae/tools/internal/git
      - github.com/OpenRAE/lilrae/tools/internal/golayout
    test_imports:
      - github.com/OpenRAE/lilrae/tools/internal/gittest
      - github.com/google/go-cmp
  - path: tools/cmd/regressioncheck
    component: regressioncheck-command
    imports:
      - github.com/OpenRAE/lilrae/tools/internal/checkcmd
      - github.com/OpenRAE/lilrae/tools/internal/regression
    test_imports:
      - github.com/OpenRAE/lilrae/tools/internal/gittest
  - path: tools/cmd/mutationcheck
    component: mutationcheck-command
    imports:
      - github.com/OpenRAE/lilrae/tools/internal/checkcmd
      - github.com/OpenRAE/lilrae/tools/internal/mutation
    test_imports:
      - github.com/OpenRAE/lilrae/tools/internal/gittest
  - path: tools/gates
    component: gate-fixtures
    test_imports:
      - github.com/rogpeppe/go-internal
model_changes: []
---

# Issue #1818: Windows observation lock design

This design changes the error of `Observe` on Windows. It also changes the
regression gate, so that the gate can replay a test that only Windows builds.
The front matter of this note is its design record. The
[project state design](issue-1748-go-project-state-design.md), the
[file lock design](issue-1609-filelock-design.md), and the
[Go toolchain design](issue-1553-go-toolchain-design.md) apply.

## Evidence

| Fact | Source |
| --- | --- |
| On Windows, `filelock.TryLock` returns an error that matches `errors.ErrUnsupported` for a shared lock. | `internal/filelock/lock_windows.go` |
| `lockFile` reports that error as busy. | `internal/projectstate/lock.go` |
| After #1808, Python raises `LifecycleLockUnavailableError` with the text `the shared lifecycle lock is not supported on this platform`. | `src/aptl/core/lifecycle_guard.py` on `dev` |
| The regression job runs on Ubuntu only. A test that Linux does not build does not run, and the check rejects it. | `.github/workflows/checks.yml`, `tools/internal/regression/replay.go` |
| The mutation gate leaves out the files that the host does not build, and CI runs it on each product platform. | `tools/internal/mutation/exclusions.go` |
| `go-cutover` requires the check name `Go regression tests`. | Branch protection of `go-cutover` |

## Decisions

1. **Unsupported, not busy.** On Windows, a shared lock that matches
   `errors.ErrUnsupported` gives an error that matches `ErrUnavailable` and
   `errors.ErrUnsupported`. The error does not match `ErrBusy`. Its text is
   the Python text. A real conflict still reports busy.
2. **Platform file boundary.** `lockFailure` in `refusal_windows.go` and
   `refusal_other.go` gives the refusal of a lock error that is not busy. The
   Windows decision is not in a shared file. Thus the Linux and macOS
   mutation gates get no Windows mutant.
3. **Other unsupported locks.** On Linux and macOS, each lock error that is
   not busy is unavailable, with the unavailable text. An example is a file
   system that does not support `flock`. Python reports these errors in the
   same way.
4. **Replay on each platform.** The regression replay runs on Linux, macOS,
   and Windows. Each run replays only the selected tests whose file the host
   builds. `go list -find` gives the test files of the package for each
   target, from the working tree of the head revision.
5. **Exact targets.** `-platforms` names the `GOOS/GOARCH` target of each
   run, and each run gets the same list. The go command lists the files of
   each target with `GOOS`, `GOARCH`, and cgo off. Thus it applies the tool
   tags, such as `amd64.v1`, of that target, not of the host. The replay runs
   `go test` in the same environment. Thus each run predicts each other run
   exactly.
6. **No unreplayed test.** A selected test that the host does not build, but
   another target builds, is listed as replayed elsewhere. A selected test
   that no target builds is a finding. A run whose host is not in the list
   fails. A contract test maps the matrix one to one to the list, so each
   target has a run. Without `-platforms`, the list is the host only.
7. **Bug label.** A test that is replayed elsewhere counts as a regression
   test for the bug label rule. The run on its platform replays it.
8. **One required check.** The matrix job "Go regression replay" runs the
   check on each platform. The job "Go regression tests" passes only when
   each run of the matrix passes. Thus the required check name stays.
9. **No model change.** The changes stay in their components and use only
   their existing dependencies.

## Data flow

```mermaid
flowchart LR
    pr([Pull request: branch name, revisions, test code]) --> label[Label step: read the bug label]
    gh[(GitHub API)] -- labels, read-only token --> label
    label -- issue, bug --> run[regressioncheck on Linux, macOS, Windows]
    pr -- head test files --> run
    run -- go list for each target --> sel{Host builds the file?}
    sel -- yes --> replay[Replay on base and head]
    sel -- no, another platform builds it --> elsewhere[Replayed elsewhere]
    sel -- no platform builds it --> finding[Finding]
    replay --> result[Run result]
    elsewhere --> result
    finding --> result
    result --> agg[Go regression tests: all runs passed]
```

The trust boundaries of the Go toolchain design apply. The pull request is
untrusted. Only the label step has the token, and it runs before the
checkout in each run.

## Threats

| Threat | Mitigation |
| --- | --- |
| An operator waits for a busy owner that does not exist. | The Windows regression test checks the category, the text, and that the error does not match `ErrBusy`. |
| A test that no runner builds passes the gate without a replay. For example, its constraint names an architecture or a feature tag that no runner has. | The go command selects the files of each exact `GOOS/GOARCH` target, with cgo off. A test that no target builds is a finding. Each host must be in the list, and the matrix maps one to one to it. |
| The pull request changes the check itself. | The check runs the tools of the pull request, so it detects mistakes, not a hostile author. Review of the pull request covers a change to the check. |
| A failed platform run passes the required check. | "Go regression tests" fails unless the matrix result is `success`. |
| The test code of a pull request reads the token on a new runner. | Each run keeps the token in the label step only, before the checkout. A test proves it for the matrix job. |
| A Windows branch in a shared file leaves mutants that Linux cannot kill. | Decision 2 keeps the Windows decision in a Windows file. |

## References

| Source | Use |
| --- | --- |
| [cmd/go](https://pkg.go.dev/cmd/go), Go 1.27, "List packages or modules" (`-find`, `-json`) and "Build constraints" | Decisions 4 and 5 |
| [errors](https://pkg.go.dev/errors), Go 1.27, `ErrUnsupported` | Decision 1 |
| [Running variations of jobs](https://docs.github.com/en/actions/how-tos/write-workflows/choose-what-workflows-do/run-job-variations), matrix strategy | Decision 8 |
| [Contexts reference](https://docs.github.com/en/actions/reference/workflows-and-actions/contexts), `needs` context | Decision 8 |
| [Troubleshooting required status checks](https://docs.github.com/en/pull-requests/collaborating-with-pull-requests/collaborating-on-repositories-with-code-quality-features/troubleshooting-required-status-checks), skipped jobs | Decision 8 |
| [Secure use reference](https://docs.github.com/en/actions/reference/security/secure-use), token permissions | Threats |
