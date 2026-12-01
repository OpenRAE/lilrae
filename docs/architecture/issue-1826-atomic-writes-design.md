# Issue #1826: Atomic Writes and File Modes Design

Reader purpose: Explanation.

This design gives atomic file writes and file modes one implementation each.
It refines the [shared concerns preflight](issue-1511-shared-concerns-preflight.md).
[ADR-064](../adrs/adr-064-layered-architecture-and-code-conventions.md) owns the layer and reuse rules.

## Components

| Component | Layer | Responsibility |
| --- | --- | --- |
| `aptl.utils.file_modes` | Foundation | Sets a mode on a path or an open file. On POSIX, it verifies the mode and raises `FileModeError`. Off POSIX, the mode is best effort. |
| `aptl.utils.atomic_write` | Foundation | Stages a file beside its destination, then publishes it by replacement or by create-once link. |
| `aptl.utils.pathsafe` and `pathsafe_stream` | Foundation | Keep the no-follow directory walk. Publish through `atomic_write` on the held parent descriptor. |
| Callers | Core, Adapters, Application | Own the destination, containment, final mode, encoding, and error translation. |

## Interfaces

- `write_file_atomic(path, data, *, dir_fd, mode, verify_mode, create_once, make_parents)` writes bytes in one call.
- `open_staged_file(directory, *, hint, mode, verify_mode)` returns a `StagedFile`.
  A caller streams into `StagedFile.handle`, then calls `publish(name, create_once=...)` or `discard()`.
- `write_all(fd, data)` writes every byte or raises `EIO` when a write makes no progress.
- `enforce_mode(path, mode)` and `enforce_open_mode(fd, mode, path)` set and verify a mode.
- `set_open_mode(fd, mode)` sets a mode without verification.
- `staged_name_pattern(hint_pattern)` matches staged names, so a directory reader can skip them.
- `pathsafe.stage_nofollow(parent_fd, hint)` maps a staging failure to `PathContainmentError` with `REASON_OPEN_FAILED`.

## Decisions

1. **One staging mechanism.** The staged file has an unpredictable name.
   `O_CREAT | O_EXCL | O_NOFOLLOW` opens it in the destination directory.
   A planted file or symlink cannot redirect the bytes. A name collision fails and removes nothing.
2. **The mode is set on the open file before publication.**
   A staged file with a final mode starts at `0600`.
   No reader sees the destination with a transient mode.
3. **Verification is explicit.** Callers that verified a mode before still verify it.
   Other callers keep unverified modes, so a filesystem that ignores modes does not start to fail them.
4. **`mode=None` keeps the umask default.** The Suricata rule writer and the seat configuration copies use it.
   Their readers depend on the default creation mode.
5. **The file is always synced.** A directory sync occurs only with a directory descriptor.
   Path callers did not sync directories, and some mounts reject a directory sync.
6. **`FileModeError` subclasses `RuntimeError`.** The SOC CA writer raised `RuntimeError`.
   Its callers keep their exception handling.
7. **Callers translate errors.** The credential, known-hosts, and SOC CA modules keep their messages and error types.
8. **Create-once is a link.** A run-store seal, an evidence bundle, an overlay identity, and a guest access request never replace an existing file.
   The staged name is removed before the directory sync, so a crash cannot keep a second name for the bytes.
9. **Every write is checked.** The staged handle buffers writes over a raw file that uses `write_all`.
   A short write is completed, and a write without progress raises `EIO`.

## Caller contracts

| Caller | Mode | Publication | Verified |
| --- | --- | --- | --- |
| Rendered Wazuh and MISP configuration (`credentials`) | `0644` | Replace | Yes |
| `known_hosts` (`host_keys`) | `0644` | Replace | Yes |
| SOC CA keys and certificates | `0600`, `0644` | Replace | Yes |
| Seat, workbench, and MCP state that used the SOC CA writer | `0600`, `0640` | Replace | Yes |
| Dotenv, account credentials, MISP cache credential | `0600` | Replace | No |
| Seat records, launcher documents, readiness challenge, VM PID | `0600`, `0444`, `0400` | Replace | No |
| Seat configuration copies, Suricata rules | Umask default | Replace | No |
| Exporter archive | `0600` | Replace | No |
| Evidence bundle | `0400` | Create-once | No |
| Overlay identity, guest access request | `0600`, `0400` | Create-once | No |
| Run store, content-addressed store, discovery journal | `0600` | Through `pathsafe` on a descriptor | No |

## Exclusions

| Code | Reason |
| --- | --- |
| `core/participant_hosts.py` | A privileged standalone script that `python -I -S` runs without LilRAE installed. It cannot import a second module. |
| `appliance/download.py` | A resumable partial file persists between attempts and is verified before publication. It is not a fresh staged file. |
| `appliance/seat/overlay.py` | `qemu-img` creates the candidate. The code only renames it. |
| `appliance/seat/retained_image.py`, `core/certs.py` | They rename directories, not files. |
| `appliance/seat/private_vm.py` | A temporary resolver file for a bind mount. It is never published. |
| `utils/curl_safe.py` | Temporary secret files for `curl` arguments. Issue #1835 owns host HTTP. |

## Security

| Asset | Threat | Control | Verification |
| --- | --- | --- | --- |
| Credentials, private keys, tokens | A planted symlink redirects a write. | Exclusive no-follow staging in the checked directory. Replacement renames a directory entry and never follows it. | Symlink tests for `atomic_write`, `pathsafe`, and credentials. |
| Same | A reader sees partial content. | Publication by rename or link after a file sync. | Failure tests show the old content stays. |
| Same | A permissive umask exposes bytes. | Staging at `0600`; the final mode is set on the open file. | Mode tests under a `022` umask. |
| Bind-mounted configuration | A filesystem ignores the mode. | Verification fails the caller before publication. | `FileModeError` tests and caller message tests. |
| Concurrent receipt readers | A reader decodes a staged file. | The reader skips `staged_name_pattern` matches. | Receipt concurrency test. |

Residual risks:

- A failed directory sync occurs after the new name is visible. The caller sees the error.
- Off POSIX, modes are best effort, as before.

```mermaid
flowchart LR
    subgraph Caller[Caller process]
        C[Caller: policy, encoding, errors]
        W[atomic_write: stage and publish]
        M[file_modes: set and verify]
    end
    subgraph FS[Filesystem trust boundary]
        T[(Staged file .name.token.tmp)]
        D[(Destination file)]
    end
    R[Reader: container, service, or operator]
    C -- bytes, mode, destination --> W
    W -- exclusive no-follow create --> T
    W -- fd and mode --> M
    M -- fchmod and fstat --> T
    W -- rename or link --> D
    D -- read --> R
```

```mermaid
sequenceDiagram
    participant C as Caller
    participant W as atomic_write
    participant F as Filesystem
    C->>W: write_file_atomic(path, data, mode)
    W->>F: open .name.token.tmp O_EXCL O_NOFOLLOW 0600
    W->>F: write data
    W->>F: fchmod mode, then verify if requested
    W->>F: fsync file
    W->>F: rename, or link and unlink the staged name
    W->>F: fsync directory (descriptor only)
```

## Behavior notes

- The staged names change. Only the receipt reader matched the old `pathsafe` names.
  It now skips `staged_name_pattern` matches and the exact old names that an interrupted earlier release can leave.
- Writers that did not sync files now sync them.
- `host_keys` and `_account_credentials` wrote text with the platform line ending. They now write LF on all platforms, as the `.aptl/` line-ending policy requires.
- The credential writer checked that its temporary path resolved inside the parent. Exclusive creation in the checked parent now gives that protection.
- When a freshly written SOC CA file keeps the wrong mode, the reported phase is `atomic_write`. It was `enforce_mode`.

## Lock defects fixed in this change

The preflight found two lock defects. This change fixes both.

| Defect | Fix |
| --- | --- |
| The session writer truncated `session.json` before it took its lock. A reader could see an empty file and report no session. | The session writer publishes through `write_file_atomic`. A reader sees the old or the new state, so the session needs no file lock. |
| Without `flock`, the run-store lock gave each thread its own entry. Two threads could hold the lock of one run at the same time. | `aptl.core.run_lock` owns the lock. The first hold in a thread takes an in-process mutex for the run, then the lock file where `flock` exists. |

## Policy and architecture as code

`[tool.lilrae.architecture]` enrolls `atomic_write`, `file_modes`, `pathsafe`, `pathsafe_stream`, `_pathsafe_core`, `_pathsafe_read`, and `aptl.core.run_lock`.
The internal path modules use public names, so the private-import check passes.
No ADR changes: ADR-064 reuse rule 1 already requires one implementation.
