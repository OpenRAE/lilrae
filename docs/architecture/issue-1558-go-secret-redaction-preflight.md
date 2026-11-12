# Issue #1558: Go secret redaction architecture preflight

This note sets boundaries for SYS-009 and Go port 07. It is not an
implementation plan or evidence of a passed design check. Inspection used
`f573683d1` on `1558-go-secret-redaction`. The Go redactor does not exist yet.
[ADR-070](../adrs/adr-070-go-implementation-and-engineering-standards.md),
[ADR-029](../adrs/adr-029-control-plane-secret-handling.md), and the
[#1510 preflight](issue-1510-code-quality-preflight.md) govern.

## Ownership and data flow

Use one internal Go package, `internal/redaction`, assigned to a **core**
component in `architecture/model.yaml`. The credential taxonomy is product
policy; it does not belong in the foundation layer. Foundation packages must
continue to return errors without secrets and must not import core redaction.
The package has no network, filesystem, environment, logging, or process effects.
It accepts values and returns detached redacted values. Callers retain boundary
policy, admission, projection, persistence, and failure handling.

```text
untrusted bytes -> owner parser + schema + authorization -> operation
                                                        -> output projection
                                                        -> shared redaction
                                                        -> serialization / sink
```

Identity and experiment admission also use the shared classification predicates
before constructing executable or persisted records. Redaction cannot make an
invalid input authorized, preserve an executable secret by replacing it, or
establish transcript custody.

The delivery design must name package imports, test imports, and model changes
in `issue-1558-<topic>-design.md` front matter. It must pass
`go run -C tools ./cmd/archcheck design -base origin/go-cutover <note>` before
Go code. This preflight adds no empty packages or speculative model entries.
The implementation updates the model and generated diagram together; CI owns
the whole-repository architecture and PR checks.

## Required contracts and extension seam

Build on `src/aptl/utils/redaction.py`, the MCP common `redaction.ts`, their
tests, and `tests/fixtures/redaction_parity_corpus.json`. Keep the marker,
key-token classification, exact safe-key names, recursive traversal, byte
decoding, argv-pair handling, JSON-in-string behavior, and replacement order.
Expose the key predicate and the value-change predicate from the same rules
and transform. `core/correlation/models.py::assert_non_secret`,
`core/experiment/bindings.py`, and `core/experiment/resolver.py` already depend
on these predicates. They must reject unsafe identities and bindings before
hashing or execution; later output redaction is insufficient.

The extension seam is a private, compiled rule table: flag spellings, tool
scope, accepted value forms, content/keep conditions, and replacement shape.
One scanner handles quoting, escaping, attachment, and segment positions for
all entries. String and argv modes share rule policy while retaining their
different context rules. A further spelling or tool belongs in table data
and contract cases, not another engine. Keep rule order explicit and data
immutable. Do not introduce runtime rule files, plugins, tenant policies,
reloads, or a general policy language.

Use standard Go `regexp` and small scanners, without backreferences or
lookaround. Keep separator text and source positions through replacements;
recompute positions after length changes or apply nonoverlapping spans against
one source. A shell AST or tokenizer that normalizes text does not preserve
this contract. This scanner sanitizes diagnostics; it never validates or
executes shell commands.

## Layers the design must preserve

Paths below are relative to `src/aptl`, except where stated otherwise.

| Layer | Canonical owner and required passage |
| --- | --- |
| Authentication and MCP admission | `api/deps.py`, `api/session.py`, `api/middleware/bff.py`, workbench authorization, and `workbench/relay.py` retain token/session, Host/Origin, revocation, and admitted tool-inventory checks. MCP common `server.ts` validates arguments against closed schemas before tracing, hooks, or effects. Redaction is an output operation, not a replacement for these gates. Do not redact advertised schemas or protocol IDs as captured data. |
| Authorized terminal handles | `workbench/mcp_results.py::redact_mcp_result` owns the exception for the admitted `aptl-red` session tools. It restores only validated handle fields, allowed modes, typed rows, and nonnegative integer counts after redaction. Retain its ASCII handle limit, traversal rejection, server/tool scope, and ordinary credential filtering. This projection belongs to the later boundary port; the generic package must still classify `session` keys as sensitive. Never treat a schema-valid handle as proof of authorization. |
| Config and environment | `core/config.py::AptlConfig`, `core/env.py::EnvVars`, MCP common `config.ts::loadLabConfig`, `core/_credential_sources.py::EnvironmentGrant`, and `core/deployment/_environment_bindings.py` own shapes, placeholders, and exact source grants. No redaction config key, environment lookup, or automatic secret discovery belongs in the engine. Existing env names retain their spelling. |
| OS and transports | `utils/curl_safe.py`, the deployment boundary, and the Go foundation contracts keep secrets outside process argv, preserve TLS/SSH verification, and bound operations. A later redaction call cannot undo process-list exposure. Do not add a redaction subprocess, RPC service, temporary payload file, shell invocation, or new transport. |
| Parsers and values | `internal/canonical` owns strict JSON and canonical forms. Reuse its value model and applicable mechanisms rather than creating another JSON framework. First-party ingress remains bounded and strict under ADR-070. Embedded diagnostic JSON has a different compatibility contract; see the unresolved differences below. Do not JSON-marshal arbitrary DTOs by reflection or silently convert exact integers to floats. |
| Persistence and evidence | `core/runstore.py` already redacts structured JSON/JSONL writes; opaque writes and copies do not. `core/evidence/_persist.py` applies admitted redaction policy before content addressing. Reuse contained file access and private modes through `internal/securefile` in later ports. Preserve retained-byte digests, source-chain digests, redaction disclosures, and semantic qualification as distinct concepts. Archives package safe content; export must not be the first sanitization point. Binary pcaps are not text-redaction inputs. |
| Observability and errors | `utils/logging.py` configures logging but does not sanitize it. `core/telemetry_export.py` and MCP common `telemetry-export.ts` sanitize the final exporter view, including automatic exception data. `traceToolCall` and ADR-027's post-tool hook remain additional boundaries. Later Go callers use explicit `slog` loggers and existing result/error envelopes. Redact before truncating or serializing free-form text; preserve protocol and typed attribute shapes. Never log raw causes, parser errors, validation input, payload diffs, or stacks. No new error hierarchy or exporter is needed. |

A sanitization failure withholds unsafe output. Best-effort capture or logging
must never fall back to emitting the original payload.

**Experiment opt-out correction:** ADR-033's security and maintainability
sections describe a guard inside `redact()`. Both current implementations and
`TestExperimentNoRedactToggle` explicitly forbid that behavior. The generic
redactor always runs, regardless of `APTL_EXPERIMENT_NO_REDACT`. Only an
explicitly designated local experimental sink may consult the existing accessor
and bypass its own redaction call. The toggle must never disable CLI/API,
runstore, stderr, or OTel protection. ADR-033 remains unchanged under ADR-000's
immutability rule; its conflicting wording must not guide the port.

## Compatibility risks to resolve before code

- **The corpus is necessary, not complete.** A direct baseline probe passes all
  43 cases without printing fixture inputs. Python additionally allowlists
  `passed`; TypeScript does not, and the corpus has no case for it. Preserve
  Python's existing qualification outcome for the Python port contract. Do not
  silently align the TypeScript release or claim complete language parity.
  A behavior correction belongs in a separate bug issue, per the milestone.
- **Embedded JSON is not first-party admission.** Python accepts duplicate names
  and non-finite constants inside diagnostic strings and reserializes them;
  `canonical.DecodeStrict` rejects both. Python also preserves object insertion
  order there, whereas Go maps and the existing sorted encoders do not. Pin
  duplicate handling, number spelling, Unicode escapes, key order, invalid
  bytes, and malformed/partial JSON on the Python release before selecting a
  decoding/encoding path. Reuse an applicable canonical mechanism; any required
  compatibility seam needs an explicit design, not relaxed ingress parsing or
  a second ad hoc serializer. A decoder failure must not return unchecked raw
  secrets or expose its input in an error.
- **Bounds are behavior.** Keep the depth-100 subtree marker and the existing
  64-KiB command-scan threshold. Its measurement uses the transformed string,
  and Python counts characters rather than Go bytes or JavaScript code units.
  RE2 does not bound recursive decoding, allocations, or repeated scans. The
  current oversized-input path skips command passes: a baseline probe leaves
  an oversized `hydra -p` value unchanged. Do not call this universally
  fail-closed or silently remove the threshold during the port. Record this
  security gap separately and resolve its disposition before claiming the
  SYS-009 invariant. Test below, at, and above the threshold.
- **Tool context changes meaning.** Preserve numeric password versus port,
  hash versus HTTP header, LDAP password versus wordlist, bare username versus
  credential pair, URLs, impacket positional targets, quoted option text,
  escaped delimiters, `&&`/`||` atomicity, and mixed credential/noncredential
  segments. Python Unicode character classes and case matching differ from
  Go RE2 and JavaScript; ASCII-only rewrites need contract evidence.
- **Complete values precede chunks.** A secret can straddle output frames or
  telemetry truncation. This issue provides whole-value redaction, not a
  streaming guarantee. Later callers must sanitize bounded complete records
  or define tested buffering at their existing boundary, without resetting
  state per arbitrary chunk or silently dropping the unscanned tail.

## Evidence and non-goals

Reuse the unchanged parity corpus with the existing Python and TypeScript
parity tests. Add missing contract vectors against the Python release before
Go implementation. `tests/test_redaction.py`, `tests/test_redaction_fuzz.py`,
`tests/test_mcp_result_redaction.py`, and MCP common redaction tests retain
purity, predicates, bounds, and benign-content coverage. Report case names and
safe failure categories only; generic diff printers and fuzz failure artifacts
must never receive real credentials. Use synthetic inputs throughout.
Go fuzz cases must exercise partial matches, invalid bytes, embedded JSON,
deep values, and large inputs. Assert bounded completion, no panic, input
immutability, and preservation of benign text alongside masking assertions.
Do not infer security from idempotence or corpus equality alone.

Closed bugs [#185](https://github.com/OpenRAE/lilrae/issues/185),
[#417](https://github.com/OpenRAE/lilrae/issues/417), and
[#1201](https://github.com/OpenRAE/lilrae/issues/1201) establish three invariants:
sanitize before retention, exclude operator keys at the source, and qualify
retained transcript structure after redaction. Do not add global `sessions`
exceptions to repair a payload. Reuse the
[#1201 preflight](issue-1201-transcript-redaction-preflight.md) for that boundary.

`.github/workflows/checks.yml`, `tools/ci/select_checks.py`, and
`tools/ci/go-gates.sh` already select Go checks, discover fuzz functions, and
run mutation gates. Reuse them with `.golangci.yml`,
`tools/mutation-thresholds.json`, and `tools/cmd/archcheck`. No parallel CI
workflow, suppression, or weakened threshold is warranted. Local verification
uses explicit paths through `tools/run-targeted-tests.sh` and staged
`pre-commit run`; whole-tree tests, mutation, coverage, and architecture checks
remain in CI. Existing `conformance/testdata/cases/redaction.txtar` protects
CLI streams but does not prove every free-form JSON field is exercised.
Architecture checks enforce imports, not secret-policy uniqueness; review must
also check Go consumers for copied redaction rules.

This issue delivers the Go rules, engine, corpus coverage, and fuzz tests.
Callers and sink wiring belong to their port issues. Keep the Python and
TypeScript implementations and traceability until cutover; add Go SYS-009
`IMPLEMENTS` and `TESTS` links when delivered. The PR targets `go-cutover`.
Do not change the Python release, distribution, user documentation, public
schemas, credential classification, RAES semantics, auth policy, transcript
format, or persistence workflow. Do not add per-caller regexes, allowlists,
exceptions, secret stores, or logging pipelines.
