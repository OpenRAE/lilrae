# Shared concerns preflight for issue #1511

This explanation records design constraints for the consolidation in issue #1511.
The source baseline is `72523bc91cd5` and includes the #1510 architecture gate.
The issue is the delivery contract. [ADR-064][layers] owns the layer and reuse rules.

## Ownership and compatibility

Put reusable mechanisms in `aptl.utils`. Keep resource identity, authorization,
validation, state transitions, and operator messages with their current owners.
Use the existing ports and test doubles where they fit. A small callable is enough
for a single operation. Keep policy arguments at the caller and outside user configuration.

| Concern | Incumbent and guardrail | Variation the caller owns |
| --- | --- | --- |
| Atomic writes and modes | Build on the publication in `utils.pathsafe` and `pathsafe_stream`. Share secure temporary creation and publication where the contracts match. Keep create-once links, replacement, verified content-addressed streams, verified resumable downloads, and journal appends distinct. | Final mode and ownership, trusted directory or open parent descriptor, publication rule, data and directory sync. |
| Path containment | Use `utils.pathsafe` and its reason codes. Keep lexical locator validation, resolved paths that admit in-root symlinks, and descriptor-relative no-follow I/O distinct. `deterministic_archive.open_nofollow` has a trusted parent and checks only the leaf. | Trusted root, symlink policy, and any missing-leaf behavior. |
| Canonical digests | Use `rfc8785` and `hashlib`. Share the repeated encoding and hashing for each existing scheme. Keep identity projections and domain separation in the modules that define them. | The named scheme, projection, prefix, truncation, or file framing already used by the contract. |
| Timestamps | Move the generic UTC formatting from `core.correlation.clock` to Foundation. Keep `ClockProvider`, `SystemClockProvider`, and `FixedClockProvider` with evidence clock provenance. | Injectable wall clock, existing suffix and precision, and the caller's rules for naive times and offsets. |
| Strict JSON | Extend `utils.strict_json` and its `JsonValue` type. Share duplicate-member detection across the three copies. Preserve Pydantic's JSON-mode validation. | Existing duplicate-only or finite-number policy, input bounds, schema validation, and error translation. |
| File locks | Reuse the platform mechanics in `core.lifecycle_guard`. Keep the `LocalRunStore`, seat, session, discovery journal, participant connection, and recorder lock scopes. | Shared or exclusive, blocking or timed or immediate, reentry owner, lock-file identity, and platform capability. |
| Deadline waits | Reuse the injectable clock and sleep pattern in `core.services.wait_for_service` and Compose readiness. Share monotonic budget and polling mechanics. Use native event, condition, socket, or async waits where they already do the job. | Absolute deadline, cancellation, eligible retries, cadence, first and last attempts, and progress reporting. |
| Subprocess runs | Build on `workbench.process.BoundedProcessRunner`, `core.bounded_process.ProcessRequest`, and `utils.probe_execution`. Keep `DeploymentBackend` and the Compose local/SSH runner as the deployment boundary. | Explicit argv, cwd, environment, stdin, permitted descriptors, output mode and cap, timeout, and cancellation. |
| Process termination | Reuse the owned process-group supervision in `workbench.process`. `core.kill` signals individual discovered PIDs. Keep its Linux identity recheck before escalation and its current result mapping. | Owned child or group versus discovered PID, escalation grace, ongoing pipe drain, reaping, and cessation evidence. |
| Host HTTP | Use the contracts of `utils.curl_safe`, `appliance.download`, and `workbench.browser_gateway` to select one in-process transport. Consider the existing `httpx` dependency after checking base-install and async compatibility. | Sync or async streaming, TLS trust, redirect and proxy rules, byte and time bounds, and the caller's error projection. |

### Filesystem and lock invariants

- Resolve the destination through the caller's trusted root. Use the same checked
  descriptor for I/O when the caller relies on no-follow or race protection.
  Check before normalizing a lexical path. Preserve in-root symlinks where admitted.
  Keep the SPA's `index.html` fallback and the seed and Compose mount validation.
- Use unpredictable, exclusive temporary names for the writers that already require
  them. Never unlink an unknown contender's name on a collision. Keep existing
  short-write handling, cleanup on interruption, and file and directory durability.
  Preserve `O_NOFOLLOW`, close-on-exec, and nonblocking opens for regular-file checks.
  Keep pre-publication failures distinct from durability failures after publication.
- Verify modes on POSIX where required. Prefer descriptor-based mode changes.
  Keep the existing non-POSIX behavior. The owner-only parent protects rendered
  `0644` files that a non-root container must read. Keep `0600` private keys and
  state, read-only cache artifacts, and `/etc/hosts` owner and mode preservation.
- Export one `PathContainmentError` from `utils.pathsafe`. It carries stable reason
  codes. The credential and SOC CA copies currently subclass `ValueError`.
  The `pathsafe` class subclasses `Exception` directly. Audit broad catches and
  preserve mappings in lab startup, config validation, seeds, SSH pins, and run storage.
  Keep `CredentialRenderError`, `HostKeyError`, and other domain failures distinct.
- Keep the lock inode and the critical section stable across competing processes.
  Preserve thread-local reentry, lock ordering, and release on errors. Keep
  Windows lifecycle `msvcrt` exclusive locking and no-reparse traversal. Shared
  locking unavailable on Windows must still report unsupported instead of busy.
  The session's pre-lock `O_TRUNC` and the run-store fallback's lack of inter-thread
  exclusion are pre-existing behaviors. Do not copy either behavior into a shared lock.

### Atomic writes and modes for issue #1826

Share the temporary-file and publication mechanics with `utils.pathsafe` and
`pathsafe_stream`. Keep the existing public containment operations. Use a small
typed callable for byte writes and accept a held parent descriptor where a caller
requires it. Make the final mode and sync policy explicit at the call site.
Stream or publish an already prepared candidate where an archive, downloader,
or image tool owns its creation. Keep verification, resume, and retry policy with
that owner.

Set and verify required modes on the open inode before publication. Start
secret-bearing candidates owner-only. Account for the umask on new files.
Verify an existing inode separately where the caller reuses it.

Keep exact modes and clear-only policies distinct. The run store can leave
another owner's directory alone. The SSH key boundary still uses Windows ACLs
where applicable.

| Consumer | Permission or publication contract |
| --- | --- |
| Wazuh renders and MISP web TLS | Keep `0644` under an owner-only `0700` directory where a non-root bind-mount reader requires it. Reapply the mode on reused MISP TLS copies. Keep the original SOC private keys at `0600`. |
| MISP cache credential, account credentials, and environment files | Publish owner-only. The cache password and ACL file both finish at `0600`. Preserve their exact bytes and existing reuse checks. |
| Seat, workbench, and privileged hosts publisher | Preserve the seat's read-only artifacts and dispatcher group access. Keep journal ordering, locks, and conflict checks. Preserve the hosts file's UID, GID, and mode. Keep its pre-publication inode check and both sync operations. |
| Suricata rule and hash sidecar writer | Preserve access through the shared rules volume and the service's effective UID and umask. Keep unchanged-file detection and reload retry behavior. |
| Run store, evidence export, and discovery journal | Preserve no-replace for seals and bundles. Preserve the export's existing output-directory policy. Keep discovery rebuild under its lock, with file and directory sync. |

Use the same Foundation source for independently installed Python copies where
applicable. The seat image and `scripts/setup-rdp.sh` install the hosts publisher
as a privileged script. Any shared import there must resolve from its trusted
installation. Its existing test runs under `python -I -S` without a LilRAE install.

The RAES Docker materializer executes its write inside the target.
Keep its stdin delivery and digest readback.

Keep encoding, validation, and errors at the caller. A mode failure must
still reach each caller's current error mapping. Treat a failed directory
sync after publication as a durability failure. The replacement may already
be visible. Use existing consumer tests for permissions and byte parity.
Exercise concurrent writes, symlink refusal, cleanup, and sync failures at
the shared boundary.

### Bytes and time

- Preserve RFC 8785, compact sorted standard-library JSON, and standard-library
  JSON with default whitespace. Preserve ASCII escaping, UTF-8 encoding,
  framing newlines, ordering, null handling, and input normalization where used.
  `raes_runtime_model_artifact` hashes its trailing newline. `scenario_capture`
  uses default whitespace. Docker recording and reset state hash compact JSON lines.
  Preserve signatures, comparisons, and IDs in run storage, provenance,
  evidence bundles, trial plans, participant arguments, and appliance receipts.
- `LocalRunStore` normalizes its payload before RFC 8785 encoding.
  `core.provenance.identity` validates and embeds its domain separator.
  Preserve both contracts. Keep raw, streamed, and signed bytes separate from
  JSON projections. Direct serialization for display or wire framing can use the library.
- Preserve fractional precision, `Z` and `+00:00` spellings, and parse acceptance at
  each boundary. Use aware UTC for current time. Keep persisted UTC deadlines and
  source clock evidence separate from local monotonic waits. Pass remaining time
  down to bounded operations. Keep cleanup and cancellation budgets with their owners.
  Service readiness can try immediately and at the deadline. Preserve each caller's
  boundary behavior and prevent nested waits from starting a fresh budget.

## Security gates and failure contracts

| Layer | Boundary the shared mechanism must preserve |
| --- | --- |
| API and participant authentication | `api.deps.WebAuthSettings` and `verify_token`, `api.middleware.bff.BFFMiddleware`, `BrowserRoute`, and `workbench.access.authorize_server` own admission. Preserve session, Host, CSRF, role, expiry, and target checks. Browser HTTP keeps fixed loopback targets, per-chunk reauthorization, header filtering, and cookie and redirect rewriting. WebSocket admission stays with the gateway. |
| Config, pack, and environment shapes | Keep `AptlConfig`, `ScenarioSourceConfig`, `_credential_sources.EnvironmentGrant`, `env.validate_required_env`, and `utils.placeholders`. Preserve `_environment_bindings` grants by pack, consumer, and variable. Keep authored, generated, and sourced values distinct. Reuse `_compose_environment.compose_process_environment` and Compose literal escaping. Keep typed RAES contracts and the two env-packs validation gates in `scenario_bundle.env_pack_bundle`. |
| Structured input | Keep experiment `spec_loading` size and UTF-8 checks, RAES associated-artifact validation, compact provider selection shape and range, and `access_clients` ownership checks. The three duplicate-key hooks have different error behavior. Preserve that behavior without widening strict decoding to every JSON boundary or changing Pydantic coercion. Keep the YAML, signed seat record, and containment request gates. |
| Secret material and OS exposure | Keep [ADR-029][secrets] and [ADR-034][tls]. Only the admitted caller supplies headers, body, environment, stdin, or file bytes. Keep secrets out of argv, shell strings, URLs, inherited environment, diagnostics, and representations. Preserve scoped Compose/SSH requests, `runtime_authority` mount admission, known-host pins, and Bubblewrap's descriptor and environment controls. |
| Errors, logs, and evidence | Use `utils.logging.get_logger` and existing redaction, `core.mcp_results`, `core.telemetry_export`, and domain result types. Preserve `WazuhApiProbe`, the browser gateway's fixed errors, `BackendTimeoutError`, readiness diagnostics, containment reports, and CLI/API projections. Logging requires safe fields at the call site. A redacted export cannot make a raw exception safe to log locally. |

Keep process startup, pipe exchange, group supervision, and result projection
distinct. `BoundedProcessRunner` counts combined output during acquisition. Keep
its cleanup evidence when the child exits before its descendants. Keep `utils.shell`
responsible for platform shell discovery and existing script invocation conventions.

### Host HTTP compatibility gate

Use the current TLS defaults, CA precedence, and legacy opt-ins. Preserve the
collector's explicit CA and `APTL_LAB_CA_PATH` resolution. Keep MISP sync's
`ServiceConfig` key-file and CA validation. Check connection, timeout, reset,
empty-reply, TLS, and HTTP outcomes.

`WazuhApiProbe.describe()` exposes numeric curl exits today.
Keep exact startup reasons and the distinction between HTTP status and transport
failure. Keep JSON-only callers' `None` behavior distinct from classified outcomes.
Resolve curl-specific cases such as `curl_unavailable` before selecting a transport.
Treat an unprovable mapping as a compatibility conflict. Avoid fabricated exit codes.

Preserve the supported request interface listed in the [family adapter reference][family].

The browser gateway disables ambient proxy settings and redirects. It enforces
async cancellation, request and response bounds, and authorization during reads.
The downloader owns bounded HTTPS redirects, origin-specific 401 challenges,
exact resume range and length checks, and verification before cache publication.
Check system trust, proxy inheritance, credential forwarding, and raw-byte streaming.
Use the existing `OpenRequest` seam and typed status and stream interfaces.

`ReadinessObserver` uses `probe_execution` to bound acquisition and retain
uncertain cessation. Enforce the active byte bound while reading HTTP, before
JSON parsing or buffering the full response. Preserve deadline and cancellation
evidence, and close streams and connections on failure. A read-idle timeout
alone cannot replace a total deadline. Keep protocol validation after acquisition.

## Repository boundaries and evidence

- The #1510 gate reads `pyproject.toml` through `tools/check_architecture.py`.
  Enroll the in-scope Foundation modules with its existing module list. The baseline
  Ruff check reports one finding in `curl_safe` and 19 in the redaction family.
  Enrolling all of `aptl.utils` before #1512 would also enroll those redaction files.
  The AST check also rejects private imports among the path helpers in one package.
  Keep public operation names in their owning modules. Changed consumer lines
  outside enrollment also face the PR-base check.
  Keep the existing `.pre-commit-ci.yaml`, Ruff complexity, and SonarCloud gates.
  Add no exclusions or suppressions.
- Avoid a reverse import from Foundation into Core or Application, including via
  package initializers. ADR-064 restricts plugins to the Core extension API.
  `aptl_techvault` already imports helpers that predate that boundary. Use an admitted
  owner or a narrow Core extension contract for shared behavior there. Adding all
  of `aptl.utils` to the extension API would expose internals scheduled for later work.
- `utils.mcp_packaging` owns LilRAE-specific payload admission today.
  Keep that policy with its current payload boundary when extracting primitives.
  Its seat-image script consumers depend on archive bytes, file allowlists, and no-follow
  reads. Review `hatch_build.py`, `uv.lock`, `requirements/runtime.txt`, base and
  `[web]` installs, the MISP sync image, and installed lab and seat workflows.
- Account for separately shipped code. The privileged `core/participant_hosts.py`
  is copied and installed as a standalone script. It cannot assume an installed
  wheel or import through a user-controlled path. Check the guest scripts, Kali
  broker, containment launcher, and shell tooling against their interpreter and
  packaging boundaries before choosing reuse there. Keep the Node transport and
  endpoint validators in `mcp/aptl-mcp-common`. Keep container HTTP on its backend.
- Existing tests cover the main contracts. Reuse fault injection and golden bytes
  from pathsafe, strict JSON, credentials, host keys, SOC CA, archive, and identity tests.
  Use lifecycle, session, seat, process, containment, readiness, download, and gateway
  tests for policy parity. Include competing writers, lock failure, held pipes, and
  compromised upstream responses in relevant checks. Use CI or an approved VM.
  The existing CI lanes own portability, installed-lab, wheel, and full-suite checks.
- If an owner moves, reconcile live guidance and traceability. Check [ADR-029][secrets],
  [ADR-030][readiness], [ADR-034][tls], [ADR-069][containment], and the family adapter
  reference. EXP-002 and SEC-006 already link affected source files. The preflight
  attaches no new requirement. Check open issues before removing apparently unused code.

Redaction, caller restructuring, new validators or configuration keys, new
identity schemes, and changes to authentication or runtime authority are outside
this issue. Keep policy out of shared helpers. Avoid a generic I/O service, a
second error hierarchy, public exports for test patches, and size-driven splits.

[layers]: ../adrs/adr-064-layered-architecture-and-code-conventions.md
[secrets]: ../adrs/adr-029-control-plane-secret-handling.md
[readiness]: ../adrs/adr-030-startup-partial-readiness-classification.md
[tls]: ../adrs/adr-034-lab-managed-soc-tls-ca.md
[containment]: ../adrs/adr-069-shared-containment-wrapper.md
[family]: ../reference/family-adapters.md
