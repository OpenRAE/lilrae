# Go scenario adapter API and provider selection (#1567)

## Contract corrections

At `3ca169347`, five capabilities qualify a family trial. Three other interfaces serve particular callers.
The nine-capability list in #1567 and the six-provider table in the Python public reference predate the removal of planning compatibility.
[ADR-071](../adrs/adr-071-runtime-readback-reports-realized-state.md) retired the hook, including an empty compatibility decision, and kept family API version `"1"`.
The Python declarations in `pyproject.toml` and `scenario_family.family_capabilities` agree. Startup owns product readback and RAES owns the compiled plan.

[ADR-065](../adrs/adr-065-go-implementation-and-engineering-standards.md#scenario-adapter-api) specifies Go registration. ADR-070 governs participant action admission.
The [RAES consumer inventory](raes-consumer-inventory.md#stored-and-adapter-visible-types) identifies the upstream owners. Root `go.mod` has no RAES dependency at this revision.

The inventory names the admitted plan, expanded family, instantiated scenario, canonical snapshot bytes and digest, trial provenance, and participant configuration results.
The inventory leaves the exact public Go import paths to RAES.
Verify the public imports before the #1567 design check. Missing upstream APIs block implementation. A local model or JSON surrogate would duplicate RAES semantics.

The DSL-008 boundary follows `admit_raes_scenario` through runtime qualification and Compose.
Serving labels admitted addresses. `scenario_startup_policy.py` accepts health dependencies only on declared edges to probed services.
The deployment owner checks the effective model before mutation. Fresh readback of endpoints and declared health establishes whether the running range satisfies the plan.
The [runtime materialization preflight](issue-956-sdl-runtime-authority-materialization-preflight.md) identifies the checks on both sides of startup.

## Public contract and composition

Use one public core package, `github.com/OpenRAE/lilrae/adapter`, for typed capability interfaces and provider selection.
Only the entry package `cmd/lilrae` may import concrete plugins. It supplies explicit compiled registrations to a registry instance.
An independent adapter owner can compose its own binary. Qualification supplies no sandbox or host authorization.

The extension point is a release registration with capability, exact selector, typed provider, and qualification metadata.
A second family, backend, or transport can register another qualified tuple without a core branch.

Keep the registry immutable after construction. Copy retained slices, maps, and byte buffers at ownership boundaries.
Multiple candidates may share a selector for disjoint targets. Select from exact candidates before inspecting a provider or invoking any callback.
Avoid global registration, reflection-based dispatch, first-match selection, executable pack locators, and automatic installation.

Keep `supported_pack_id` explicit. Today `tools/check_pack_boundary.py` reads this claim from Python distributions and scans generic Go source and tests.
An independent Go build must retain the ownership claim alongside its compiled registration. A selector string cannot identify the owner.
Keep `CollectorRegistry`, `ProvenanceProviderRegistry`, endpoint tables, and the RAES runtime registry with their present owners.

| Capability | Exact selector | Contract that callers rely on |
| --- | --- | --- |
| Serving | pack ID + "." + backend target | API 1. Receives pack, backend, and admitted component addresses only. Validate the complete membership mapping. Legacy absence uses the unprofiled mapping. |
| Runtime parameters | pack ID | API 1. Bind before sealing. Validate parameter names and detach values. A sealed binding cannot be overwritten. Ordinary starts can omit a provider. |
| Startup | pack ID | API 1. Ordinary starts can omit a provider. Preserve validated startup policy, scoped realization, declared observation sources, and receipt-authorized reset. |
| Capture | pack ID + "." + backend target | API 1. Capture discovery requires one compatible provider. Validate its registrations, credential keys, output references, and preparation versus measurement authority. |
| Verifier | family ID + "." + backend target on family trials | API 2, with `plugin_id`. Legacy selection uses the admitted scenario identity and its qualified scenario/backend pair. Preserve the `blocked`, `failed`, and `passed` results. |
| Participant desktop | pack ID | API 1. Optional absence, required absence, and incompatible candidates have distinct outcomes. Validate declared references before resolving credentials, published ports, guide paths, or TLS names. |
| Participant MCP smoke | profile ID + "." + scenario catalog ID | Preserve static plans and API 1 providers. Declaration discovery has no effects. Resolution checks the admitted nodes, readiness checks, servers, and tool grants. |
| Evidence payload validation | registration ID from the retained capture plan | Optional semantic validation. For a family archive, filter candidates by the recorded capture release. Preserve legacy archive handling and closure limitations. |

The first five rows form one family admission. The last three retain their own selection and failure rules.
The [family adapter contract](family-adapter-contract.md), [serving decision](../adrs/adr-053-pack-backend-deployment-serving-interaction-seam.md), and [pack boundary](pack-boundary-design.md) define the callback boundaries.
The implementations under `src/aptl/backends/`, `src/aptl/validation/`, and `src/aptl/core/evidence_bundle/_collect.py` own their result checks.

Evidence export distinguishes an absent optional validator from an invalid installed validator.
For a family archive with exact candidates, exactly one validator must match the recorded capture release. A mismatch or duplicate yields an `INVALID_TRANSCRIPT` limitation.
The exporter gives the selected validator bounded, decoded payload data. It retains control of archive paths and checksums.

The [verification](issue-878-scenario-verification-plugin-seam-preflight.md), [installation](issue-980-pack-adapter-install-seam-preflight.md), and [independent adapter](issue-1414-rpt-family-adapter-preflight.md) preflights explain the original failure cases. ADR-071 supersedes their planning-hook guidance.

## Identity, errors, and restart

Use `scenario_family.py`, `scenario_family_models.py`, and `_lilrae_family_release_set.py` as the behavioral references.
Match one entire pack (ID, version, set digest), family (ID, expanded-family digest), and backend (target, version, profile, provider, transport).
An empty backend provider or transport is a literal family field.

Legacy serving and capture accept any transport when their transport list is empty.
Legacy providers can check separate version and digest lists. Family qualification permits only pairs present in a single target.
Preserve the distinction between an unrelated selector, a valid incompatible claim, and malformed metadata at the exact selector.

Check the literal callable API separately from the family API. Preserve the 64-candidate bound per family selector and 1–64 unique, valid targets per family provider.
Skip legacy-only and valid nonmatching candidates on family selection. An invalid exact-candidate declaration can fail lookup even when another candidate matches.

All five selections must identify one adapter release before preparation. Bind its observed name and version to the compiled registration at composition.
Preserve host and adapter constraints on the actual LilRAE, RAES, and env-packs releases.
The Python oracle normalizes distribution names, evaluates applicable markers with an empty extra, and includes prereleases in version comparisons.

The composition root supplies build-owned release metadata. The design must identify its source for each release and constraint, including independent builds.
Release Please owns the LilRAE product version. Go module versions and callback declarations alone cannot attest the three installed releases.

Keep `family-provider-missing`, `family-provider-ambiguous`, `family-provider-metadata-invalid`, and `family-provider-installation-mismatch` distinct.
The release-set refusal is `family-package-versions-inconsistent`. Context and result mismatches keep their own bounded reasons.
Preserve `family-provider-discovery-failed` for excessive exact candidates. Preserve `family-provider-load-failed` where construction can fail.

Classify errors with `errors.Is` or `errors.As` where callers branch. Wrap only a safe cause. Entry code owns CLI, HTTP, and MCP envelopes.
Use ADR-065's shared redaction and explicit `slog` logger for diagnostics. Keep logs on stderr and MCP stdout available for protocol messages.

Preserve the verifier's `blocked` outcome for a broken callback or elapsed deadline. A negative observation can produce `failed`.
Report only bounded identifiers, reasons, counts, and timings through diagnostics. Private trial inputs and provider error text can carry secrets.

Keep persisted group, entry name, provider ID, distribution, version, and callable API fields readable across releases.
Capture resume checks the recorded provider and release. Family reset permits a version change only for the recorded distribution and explicitly supported action version.

Use `internal/canonical.SortedCompactJSON` for the family target. The cleanup record's filename derives from its bytes, including the final newline.
Preserve the v1 and v2 receipts through the `family-target-encoding` and `cleanup-action-record` vectors and the family reset tests.
`scenario_trial_archive.py` publishes exact private snapshot bytes separately from safe identity evidence under the run seal lock. Keep storage outside the registry.

## Authority across callers

| Boundary | Existing owner | Constraint on the adapter API |
| --- | --- | --- |
| Ingress | [Go runtime security](go-range-runtime-security.md), `api/deps.py`, `api/middleware/bff.py`, common MCP dispatch | Preserve the verified OS peer or web bearer/session, Host, Origin, and CSRF checks. MCP retains tool schema and action admission. A selector grants no credential or operation. |
| Configuration and scenario admission | `internal/config`, scenario bundle, env-packs, RAES | Keep closed project configuration and verified pack identity. RAES admits the expanded family and reconstructs the sealed entry. Keep family, entry, and snapshot digests distinct. |
| Trial handoff | `AdmittedFamilyTrial`, RAES types named by #1556 | Compare supplied bytes to the RAES-derived snapshot and preserve the 16 MiB limit. Expose detached scenario, provenance, and sealed participant configurations only to authorized callbacks. Ordinary evidence carries safe IDs and digests. |
| Credentials | `EnvironmentGrant`, `_scenario_startup_plan.py`, deployment environment bindings, `internal/projectenv` | Preserve source kind and exact pack, consumer, and variable matching. Check placeholders and Docker/Compose representability before effects. Keep credential resolution outside the registry and the project dotenv file read-only. |
| OS and network | `AdmittedRuntimeOperations`, `CaptureSourceContext`, `VerificationOperations`, deployment backend | Pass bounded operations and explicit generated-output grants. Keep node scope, deadlines, filtered network inspection, path containment, TLS verification, and SSH host pins. Keep secrets out of argv and commands out of selectors. |
| Results | Capability validators, `utils/redaction.py`, verification reports, capture outcomes, archive closure | Retain status, identity joins, size limits, and safe projections. Normalize provider failures before logging. Raw callback errors can escape through a wrapped public error. |

Use `admit_family_source` as the oracle for an import-free SDL source. RAES admits the parsed source as a family before core compares its digest.
Both pre-seal parameter resolution and sealed trial admission need this ordering. A directory name or a digest of raw YAML cannot qualify the family.

`internal/projectenv.Adapter` holds credential fixtures, aliases, and grants for one admitted content identity. It is an input to credential binding.
Keep it internal. A compiled scenario adapter receives only the data and operations of the selected capability.
Direct grants and interpolation grants have distinct scopes. Neither a matching variable name nor an adapter registration grants access to the process environment.

For readback, `_scenario_startup_runtime.py` checks each observation against its declared kind, source, and RAES value shape.
Core and adapter readers merge observations by member identity with one source per kind.
ADR-071 permits a driver-reported preset only for the observed immutable image and admitted family. Live readiness still requires native observation.

## Evidence and delivery boundary

Use the independent and structural family fixtures, `tests/test_family_adapter_contract.py`, and the scenario verification and participant tests as Python oracles.
Run conformance cases on the Python release in CI or an approved VM before writing Go.
Cover mixed version/digest pairs, duplicate matches in either order, legacy absence, release-set exclusion, and metadata failure before effects.
Include restart drift, detached-value mutation, and credential canaries. Count callback invocations to prove that a refused request stopped before effects.

Use neutral typed fakes from an external-package test to exercise the API available to an independent adapter. Inject fresh registrations for each test.
Use the existing serialization corpus for persisted bytes. A passing encoding vector does not exercise provider selection.

The design record must name the public `adapter` package, its core component, actual production and test imports, and the corresponding `architecture/model.yaml` changes.
The current model has an empty `public` list. The design adds only `adapter` to that list. Keep internal types out of public signatures.
An import check alone cannot detect two selectors implemented in the same allowed layer. Inspect Go callers for discovery outside this package.

The [model design](issue-1583-architecture-model-design.md) defines the pre-code check and generated diagram.
Use the design command in `.gc/plan-rules.md` against `origin/go-cutover`. CI runs the architecture and mutation checks through `tools/ci/go-gates.sh`.
At this revision, `tools/mutation-thresholds.json` requires 100% efficacy and 100% mutant coverage.
The delivery PR targets `go-cutover` and adds Go traceability for SCN-010 and DSL-008 alongside the Python links.

This issue covers selection, capability contracts, and fakes. Ports 17–24 own callers. Port 26 owns the concrete scenario adapter.
The Python release, public user documentation, pack contents, backend profiles, and SCN-010 cutover are outside this change.
