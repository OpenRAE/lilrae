# ADR-029: Control-Plane Secret Handling in Run Data and Local State

## Status

accepted

## Date

2026-05-10

## Status update—2026-07-25

The per-asset inventory implementation mentioned in the historical text below
was removed from APTL by issue #690/#757. RAES now owns inventory methodology and semantic capture evidence. LilRAE keeps this ADR's classification and serialization rules for native observations and run evidence. New work must not recreate an APTL inventory
tree, bundle ledger, or capture runner merely to carry out redaction.

## Status update—2026-11-15

Pull request #1773 removes redaction from the run store and removes default
redaction from evidence persistence. `write_json`, `write_jsonl`, `append_jsonl`,
and the create-once writes keep the supplied content without change. Evidence
capture applies a redaction policy only when a capture binding requests one. The
exporter archives the run-store bytes without change, and the evidence bundle
builder copies its metadata without redaction. The rows for these paths in
the artifact boundary audit below are superseded. The other rows stay in force.

## Reader boundary

This Explanation records design reasons and constraints.
Dated examples, versions, estimates, and measurements describe their stated revision.
They do not establish current interface support or installed qualification.
The [run Reference](../reference/experiment-runs.md) describes maintained use.
The record's status and amendments still determine its decision scope.

## Context

APTL intentionally contains vulnerable lab targets and designed lab
credentials. Those values are different from operator/control-plane secrets
that let a user or automation control infrastructure, external services, or
private systems. Run data, snapshots, traces, exports, CLI JSON, and local
state are analysis artifacts, not credential stores.

Existing guardrails already cover part of the boundary:

- ADR-012 makes OpenTelemetry span attributes, snapshot JSON, CLI JSON output,
  and exported run artifacts subject to shared serialization-boundary
  redaction.
- `src/aptl/utils/redaction.py` and `mcp/aptl-mcp-common/src/redaction.ts`
  are the canonical redaction helpers for Python and TypeScript boundaries.
- `RangeSnapshot.to_dict()` redacts the Python snapshot DTO shape before JSON
  serialization.
- `traceToolCall()` redacts MCP tool arguments and responses before writing
  OTel span attributes.
- ADR-027 keeps red-team structured logging on the common MCP command boundary
  and requires the TypeScript redaction helper for command-bearing records.
- `src/aptl/utils/curl_safe.py` keeps bearer/API-token headers and request
  bodies out of process argv by writing temporary `0600` files for curl.
- ADR-028 keeps rendered service config under ignored state, out of checked-in
  `config/`, and out of snapshots/archives except as redacted data or hashes.
- An operator lab-access key bind-mounted into a target (the pre-SEC-#417
  whole-`./keys` mount) is a control-plane/operator secret even when observed
  from inside that target. The durable fix is to keep such keys out of
  scenario containers entirely rather than to scrub them after capture.

The remaining risk is classification confusion. An intentional target credential can still become a control-plane disclosure when copied into an operator artifact without classification or redaction.

## Decision

APTL separates secret-like values into two classes:

| Class | Examples | Artifact rule |
| --- | --- | --- |
| Designed-vulnerable target data | Lab passwords, weak application credentials, CTF flags, compromise-produced hashes or dumps, and documented vulnerable-range defaults | Can appear in target systems and necessary realism or scoring evidence. Generic serialization should minimize and redact values when their shape cannot distinguish control-plane material. |
| Control-plane/operator secrets | Real API keys, service tokens, bearer tokens, cookies, JWTs, private SSH/TLS keys, runtime secrets, cloud credentials, MCP environment secrets, and replayable session identifiers | Must never appear unredacted in snapshots, OTel traces, exports, run archives, CLI output, logs, API error envelopes, or normal local-state artifacts. |

The invariant is: **control-plane/operator secrets are redacted before they
cross a serialization, observability, archive, CLI, API-response, or log
boundary.** File permissions, ignored paths, S3 bucket access controls, and
archive location are defense in depth only.

Use the existing shared helper for the boundary in the language that owns the
artifact. Extend the canonical helper first when it cannot express a required classification. Do not add parallel taxonomies, models, exceptions, or call-site-only filters.

## Artifact Boundary Audit

| Path / surface | Can carry target data | Can carry control-plane secrets | Boundary status |
| --- | --- | --- | --- |
| `src/aptl/core/snapshot.py` / `RangeSnapshot.to_dict()` / `aptl lab status --json` / `--output` | Container names, ports, service endpoints, designed lab service credentials | Service credentials if endpoint DTOs include them; key path references are safe, private key bytes are not | Redaction is already at the DTO boundary through `redact(asdict(self))`; keep new snapshot fields behind `to_dict()`. |
| MCP `traceToolCall()` / OTel spans | Tool args, command lines, target evidence returned by tools | API tokens, cookies, auth headers, private keys, command-line passwords/hashes | Redaction is already at the common telemetry wrapper; individual MCP handlers must not bypass it. |
| `src/aptl/core/runstore.py` `write_json`, `write_jsonl`, `append_jsonl`, `copy_file` | Flags, alerts, logs, traces, scenario artifacts, target evidence | Any caller-provided JSON/JSONL/file content, including collector responses and copied files | Treat as the Python persistence serialization boundary for run archives. New run-artifact writes that can contain control-plane secrets must pass redacted objects or use a redacting write path before bytes hit disk. |
| `src/aptl/core/collectors.py` | Wazuh alerts, Suricata EVE, TheHive/MISP/Shuffle records, container logs, OTel spans | SOC API tokens in responses/errors, auth headers, cookies, service logs containing generated config or env, tool spans from Tempo | Collection should stay fault-tolerant and transport-safe, but persistence of collector output must use the shared redaction policy. Collector logs must report counts/status, not payload secrets. |
| `src/aptl/core/exporter.py` / local tar.gz / S3 export | All persisted run artifacts | Whatever reached the run directory | Exporter is a packaging boundary, not the canonical redactor. It must not be the first place secrets are sanitized; tests should prove runstore inputs are already safe. |
| `src/aptl/cli/runs.py` | Run IDs, scenario names, artifact paths, counts | Manifest fields if future code adds tokens, absolute paths can expose local layout but not secret values | CLI should display metadata only. Any future `--json` or content-viewing output must reuse redacted runstore/DTO shapes. |
| `aptl config show --json` | First-party configuration values | Should not contain `.env` secrets; future config fields might contain tokens if schema boundaries drift | `AptlConfig` remains the canonical non-secret config schema. Do not move runtime secrets from `.env` into `aptl.json` without an explicit secret-handling design. |
| `aptl lab continuity-audit --json` and `continuity-events.jsonl` | Firewall rules, target containers, continuity evidence | Usually no secrets; command/error strings could leak if backend output is copied verbatim in the future | Keep event schema narrow. Do not include raw backend command output unless redacted first. |
| `.aptl/trace-context.json`, `.aptl/session.json`, generated `.aptl/config/*` | Trace/session correlation IDs and generated lab config | Replayable IDs and generated service secrets | Ignored state keeps restrictive permissions where applicable. Generated secret-bearing configuration must not enter archives or output. Analysis artifacts must redact replayable identifiers. |

## Security Layers

- **Secret classification:** use the two classes above before deciding whether
  data may be shown, persisted, traced, or exported.
- **Serialization redaction:** Python artifacts use
  `src/aptl/utils/redaction.py`; MCP/TypeScript artifacts use
  `mcp/aptl-mcp-common/src/redaction.ts`. The helpers must stay shape-aligned.
  Both read the command-line flag rules and the mapping-key rules from
  `src/aptl/utils/redaction_rules.json`.
- **RAES evidence capture:** the strongest protection excludes operator keys from Compose mounts. A key that never reaches the target cannot enter its capture. SEC #417 applies this directly: the targets mount only
  public keys plus a dedicated scenario pivot key, and the operator control-plane
  key is never bind-mounted into a scenario container. Inventory capture must classify sensitive paths before writing bytes to `evidence/`. Blanket PEM removal must not erase intentional fixtures. A hook exception does not waive classification.
  Exclusion and redaction decisions must be pinned by the per-asset inventory
  tests and reflected in the bundle README, ledger, capture limits, and evidence
  checksums.
- **Command-line exposure:** use `curl_safe` for SOC API calls so bearer/API
  tokens and request bodies avoid process argv. Avoid new subprocess calls that
  put tokens, passwords, NTLM hashes, cookies, or private key material in argv.
- **Config and env binding:** `AptlConfig` owns durable non-secret config;
  `.env` parsing and placeholder validation belong to `src/aptl/core/env.py`.
  Generated secret-bearing config follows ADR-028.
- **Persistence and exports:** `LocalRunStore` owns run artifact writes;
  `exporter.py` packages already-safe artifacts. Do not rely on tar/S3/export
  code as the primary redaction point.
- **Observability and errors:** logs, OTel attributes, CLI output, API
  responses, and exception text may name the failed system, path, or validation
  layer, but not the secret value.
- **OS/filesystem exposure:** secret-bearing local state belongs under ignored
  paths with restrictive permissions. That does not relax the redaction
  invariant for copied, archived, printed, or traced forms.

## Extensibility

The extensibility seam is the shared redaction helper plus a single artifact
classification table. New artifact kinds should add one row to the boundary
audit and route through the existing language boundary. Extend the shared
policy for new command-line credential forms. Cover them in both language test
suites.

Different treatment of target fixtures and operator secrets should use explicit artifact metadata or a small classification input at the shared redaction boundary. Do not infer safety from the
source container name alone.

Compose mounts are the first inventory boundary. An operator key should not enter a scenario container and therefore cannot enter its capture. SEC #417 split the operator
control-plane key from the kali pivot key for exactly this reason. The fallback is shared sensitive-path classification by asset ID and path. It can cover another operator key without changing every capture script. Asset-specific fixture exceptions preserve planted keys, host keys, and flags.

### Command-line flag rules for issue #1512

Both redactors read one ordered rule file,
`src/aptl/utils/redaction_rules.json`. Each rule gives the flag spellings,
the tool scope, the attached spellings, and a closed keep condition. Each
engine builds its own patterns from the rule and keeps its earlier match order
and output. The shell segment scanner, the argument-list adapters, and the
positional target matcher keep their owners. The argument-list adapters use
the same rule decisions as the shell passes.

The file also holds the
mapping-key rules, so both redactors classify keys the same way. Other
command-line parsers, such as the mcp-red extractor, use the flag rule scopes
through `isFlagCredentialTool`.

The Python package reads the file with `importlib.resources`. `npm run build`
copies it into the `aptl-mcp-common` build output, which the installed and
relocated MCP packages carry. Both loaders validate the file before use. If
the file is missing or invalid, import stops with a fixed message. The parity
corpus continues to supply independent expected values.

TechVault also builds MCP servers from verified pack artifacts. Those
artifacts keep their admitted source and identity. The offline npm dependency
cache supplies dependencies only. Checkout parity does not prove parity for
the separately delivered pack build.

[Issue #1512 design](../architecture/issue-1512-redaction-rules-design.md)
gives the rule fields, the failure behavior, and the data flow.

## Non-Goals

- Do not remove intentional vulnerable target credentials from the lab.
- Do not remove intentional target fixture evidence, host-key evidence, or
  participant-visible weak credentials from RAES inventory bundles merely
  because they are secret-shaped.
- Do not make run artifacts complete forensic vaults for plaintext secrets.
- Do not redact every target username, host, port, file path, rule ID, or
  non-secret diagnostic field.
- Do not redesign OTel, OCSF red-team logging, run archive layout, or Docker
  Compose service configuration as part of secret classification.
- Do not treat export/S3 access controls, `.gitignore`, or `0600` permissions
  as a substitute for serialization-boundary redaction.

## Anti-Patterns

- Adding a new `sanitize_*` helper beside `redact()` for one artifact path.
- Weakening the global `redact()` helper with RAES-specific fixture allowlists;
  path-sensitive fixture classification belongs at the RAES evidence writer.
- Exempting committed evidence paths from private-key scanning without a
  compensating test that fails on operator/control-plane private key bytes.
- Redacting inside one CLI command while leaving the same DTO unsafe elsewhere.
- Letting `exporter.py` mutate archive contents to hide leaks that were already
  written to the run directory.
- Passing credentials, hashes, cookies, tokens, or private key material through
  process argv, logs, exception messages, or span attributes.
- Treating `.env`, generated config, target container data, run archive data,
  and OTel attributes as the same concept because they all contain
  credential-shaped strings.
- Incomplete cross-language redaction copies. Both helper suites must cover `--password value`, Hydra `-p`, Samba `user%pass`, Basic auth, NTLM hashes, LDAP passwords, and impacket credentials.
