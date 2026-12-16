---
design: 1
issue: 1567
packages:
  - path: adapter
    component: scenario-adapter-api
    imports:
      - github.com/OpenRAE/lilrae/internal/canonical
      - github.com/OpenRAE/rae/implementations/go
      - golang.org/x/mod
    test_imports:
      - github.com/OpenRAE/lilrae/internal/adaptertest
      - github.com/google/go-cmp
  - path: internal/adaptertest
    component: scenario-adapter-fakes
    imports:
      - github.com/OpenRAE/lilrae/adapter
      - github.com/OpenRAE/rae/implementations/go
model_changes:
  - component:scenario-adapter-api
  - component:scenario-adapter-fakes
  - public
---

# Issue #1567 scenario adapter API design

This design gives the Go scenario adapter API and its provider registry.
The [#1567 preflight](issue-1567-scenario-adapter-registry-preflight.md) gives the boundary owners and the binding constraints.
[ADR-065](../adrs/adr-065-go-implementation-and-engineering-standards.md#scenario-adapter-api) gives the package rule and compile-time registration.
The Python reference is revision `3ca169347`.
The [family adapter reference](../reference/family-adapters.md) is the published Python contract.

## Scope

The API has eight capabilities. Five capabilities qualify a family trial. Three capabilities serve particular callers.
[ADR-071](../adrs/adr-071-runtime-readback-reports-realized-state.md) retired planning compatibility. The issue text lists nine interfaces, and this design corrects it to eight.

| Capability | Persisted group name | Exact selector | Callable API |
| --- | --- | --- | --- |
| Serving | `aptl.pack_backend_interactions` | pack ID `.` backend target | `1` |
| Runtime parameters | `aptl.scenario_runtime_parameters` | pack ID | `1` |
| Startup | `aptl.scenario_startup` | pack ID | `1` |
| Capture | `aptl.scenario_capture` | pack ID `.` backend target | `1` |
| Verifier | `aptl.scenario_verifiers` | scenario or family ID `.` backend target | `2` |
| Participant desktop | `aptl.participant_desktop` | pack ID | `1` |
| Participant MCP smoke | `aptl.participant_mcp_smoke_plans` | profile ID `.` scenario catalog ID | `1` |
| Evidence payload | `aptl.evidence_payload` | collector registration ID | none |

The group names are persisted in trial evidence and receipts. The Go code keeps them unchanged.
The first five rows form one family admission.

Ports 17 to 24 own the callers, the callback invocation, and the result validators.
Port 26 (#1577) owns the TechVault adapter. The `cmd/lilrae` composition root owns registration.

## Components

| Component | Layer | Package | Responsibility |
| --- | --- | --- | --- |
| `scenario-adapter-api` | core | `adapter` | Defines the capability interfaces, the callback values, the registry, provider selection, the release-set check, and the admitted family trial. |
| `scenario-adapter-fakes` | core | `internal/adaptertest` | Gives typed fake providers that count calls and return set results. |

`adapter` is the only public package. The model adds it to `public`.
Its exported signatures use only its own types, the standard library, and public RAES types.
A plugin uses only `adapter` and the RAES types that `adapter` names.

The `adapter` package uses these modules:

- `github.com/OpenRAE/rae/implementations/go` gives the admitted plan, the SDL scenario values, trial instantiation, and the evidence and truth bindings.
- `golang.org/x/mod/semver` compares release versions. ADR-065 prefers `golang.org/x` modules after the standard library.
- `internal/canonical` encodes the family target. The encoding is the Python sorted compact JSON form.

## Registry

```mermaid
flowchart LR
    root([cmd/lilrae composition root]) -- host release, adapter releases --> new[adapter.NewRegistry]
    new --> registry[(Immutable registry)]
    caller([Port 17-24 caller]) -- capability, selector, identity --> select[Selection method]
    registry -- exact candidates --> select
    select -- provider, provider identity --> caller
    caller -- callback input --> provider([Compiled provider])
    provider -- callback result --> caller
```

The composition root builds one `Registry` from explicit values. No package-level registration exists.
An `AdapterRelease` holds one release identity, its release requirements, and its registrations for each capability.
A registration holds the entry name, the declared metadata, and one typed provider value.
The registry copies all slices, maps, and byte values. It never changes after construction.

Construction does not validate metadata. Selection validates the metadata of the exact candidates only.
This keeps the Python rule: a malformed candidate fails its own selector and has no effect on other selectors.

Selection takes the candidates with the exact capability and entry name. It reads no other candidate.
Selection checks metadata before the caller invokes a callback.
A selection result gives the typed provider and the safe provider identity.
The provider identity has the group, entry name, provider ID, release name, release version, and callable API.

A compiled provider cannot fail to load. The Go registry has no producer for `provider-load-failed` or `family-provider-load-failed`.
A nil provider value is malformed metadata.

Optional callback members are optional Go interfaces. The caller tests for them with a type assertion.
This replaces the Python attribute checks for absent members.

## Legacy selection rules

Legacy selection applies when no family trial exists.

| Capability | Compatible when | Malformed when | Zero compatible | More than one |
| --- | --- | --- | --- | --- |
| Serving | API, pack ID, target name, pack version, set digest, target version, profile, and transport match. An empty transport list matches all transports. | The provider ID is not an identifier, or the API or a list item is empty. Lists are checked only after the scalars match. | Core default | `provider-ambiguous` |
| Runtime parameters | The pack version and the set digest are in the lists. | The API is not `1`, or the pack ID differs, or a list item is empty. | Omitted | `provider-ambiguous` |
| Startup | The pack version and the set digest are in the lists. | The API is not `1`, or the pack ID differs, or a list item is empty. The digest list is checked only after the version matches. | Omitted | `provider-ambiguous` |
| Capture | All eight capture claims match. An empty transport list matches all transports. | The provider ID is not an identifier, or a list item is empty. All lists are checked. | `provider-missing` | `provider-ambiguous` |
| Verifier | API `2` and one qualified target equals the scenario and backend identity. | The plugin ID, the API, a target, the release name, or the release version is invalid. | Blocked | Blocked |
| Participant desktop | The pack version and the set digest are in the lists. | The API is not `1`, or the pack ID differs, or a list item is empty. | Omitted, or `provider-missing` when required. `provider-incompatible` when candidates exist. | `provider-ambiguous` |
| Participant MCP smoke | Exactly one entry has the selector. | The plan or the provider declaration is invalid. | Refused | Refused |
| Evidence payload | The entry name equals the registration ID. | Not applicable. | Not validated | Release filter |

A verifier refusal keeps the Python diagnostic text and the nearest-mismatch reason.
A family-only candidate has no legacy claims. Legacy selection skips a candidate that declares only family metadata.
This corrects a Python defect, where such a candidate made legacy capture selection fail.

Legacy startup reset selects by the recorded entry name.
It requires a compatible identity, a reset member, and either the recorded release or a supported reset action version.
Zero candidates give `provider-reset-authority-unavailable`. More than one gives `provider-reset-authority-ambiguous`.

## Family selection rules

A family selection receives the qualified target and the callable API of the capability.

1. More than 64 exact candidates give `family-provider-discovery-failed`.
2. The selection skips a candidate without family metadata.
3. Invalid family metadata gives `family-provider-metadata-invalid`. The family API must be `1`. The targets must be 1 to 64 valid, unique targets.
4. The selection skips a candidate whose targets do not contain the exact target.
5. A matching candidate must have the callable API, a valid provider ID, a valid release name, and a release version of 1 to 256 characters.
6. Zero matches give `family-provider-missing`. More than one match gives `family-provider-ambiguous`.

`QualifyFamily` selects all five capabilities before any preparation.
All five selections must come from one release, else `family-provider-installation-mismatch`.
The release-set check then runs on that release. The result pins the release and the five provider identities to the trial.

A later family selection uses the pinned trial. A different release or provider identity gives `family-provider-installation-mismatch`.
A context with a different pack or backend gives `family-context-mismatch`. A verifier context also compares the family ID and digest.

Family runtime parameters resolve before the plan is sealed. They select by target and have no pinned trial.
Family startup reset decodes the recorded target. It requires the recorded release name and the recorded entry name.
A release version change needs a supported reset action version. Any failure gives `provider-reset-authority-unavailable`.
Capture resume compares the recorded provider ID, release name, and release version.

A family target has these rules:

- The pack ID, family ID, target name, and profile are identifiers: `[A-Za-z0-9][A-Za-z0-9._-]{0,127}`.
- The pack version and the target version have 1 to 256 characters.
- The set digest and the family digest match `sha256:[0-9a-f]{64}`.
- The backend provider and transport have at most 128 characters. An empty value is a literal value.

The target encoding is sorted compact JSON with the `family_api_version` member. Decoding accepts at most 4096 bytes and exactly five members.
The `family-target-encoding` vector fixes the bytes.

## Release set

The release set has three members: `lilrae`, `raes`, and `raes-env-packs`.
A requirement names one member and an optional inclusive minimum and an optional exclusive bound.
The host requirements and the selected adapter release requirements must include each installed version.
A requirement on another name does not apply.
An invalid version or an exclusion gives `family-package-versions-inconsistent`.
Prerelease versions take part in the comparison.

The composition root supplies the release values.
The LilRAE version is the version that the release build writes into the binary.
The RAES and env-packs versions are the module versions that the Go build information reports.
An adapter release declares its own requirements in its registration.
An independent build supplies the same values from its own build.

## Admitted family trial

`AdmitFamilyTrial` binds a sealed trial to the acquired source through public RAES functions.

1. The caller parses the source with `sdl.ParseFile` and admits it as a family.
2. The canonical digest of the source must equal the digest of the supplied family.
3. `trial.InstantiateEntry` instantiates the plan entry from `binding.AdmittedTrialPlanV1`.
4. The plan ID, entry ID, and run ID of the trial provenance must be identifiers.
5. `sdl.CanonicalBytes` gives the snapshot. The snapshot is at most 16 MiB. Supplied bytes must be equal to it.
6. The entry digest of the plan entry must equal the provenance entry digest.
7. The participant configurations of the entry become canonical JSON bytes.

Any failure gives `family-trial-invalid`.

The `Trial` value holds bytes only. Each access returns a detached value.
`Scenario` admits the snapshot again through `sdl.AdmitSnapshotWithContext`.
`ParticipantConfigurations` decodes fresh `binding.ParticipantConfigurationResultV1` values.
`Identity` gives the eight safe lineage identifiers. `Evidence` gives the target, the identity, the providers, and the selection and configuration digests.

## Callback contracts

The callback values keep the Python fields and their meanings. The Go names follow Go conventions.
Each callback receives a `context.Context` for cancellation and deadlines.
Each callback returns an `error`. The caller maps a callback error to its own core code.
A provider cannot choose a core error code. This corrects a Python defect in the serving and desktop callers.

| Capability | Provider interface | Optional members | Callback values |
| --- | --- | --- | --- |
| Serving | `Resolve` | none | Pack, backend, and sorted component addresses. Result: one group membership for each address. |
| Runtime parameters | `Resolve` | none | Bundle view. Result: a map from parameter name to value. |
| Startup | `Resolve` | Stack environment, reset, compose startup policy, compose service policy, runtime realization, runtime observation | Bundle view and startup plan. Hook context, runtime operations, node realization views, and concern readings. |
| Capture | `Resolve` | `ResumeCapture` | Capture context, contribution, collector registrations, capture source context, runtime adapter, collectors, and proposition interpreter. |
| Verifier | `Run` | none | Verification context, verification operations, and the report. |
| Participant desktop | `Resolve` | none | Bundle view. Result: consoles, credential references, guide path, and host names. |
| Participant MCP smoke | `Resolve` or a static plan | none | Smoke context with admitted nodes, grants, and checks. Result: smoke operations. |
| Evidence payload | `Validate` | none | The decoded JSON value of the retained payload. |

The runtime operations interface has the eight Python operations.
The node realization view gives the node values that adapters read.
The node runtime is the RAES-admitted runtime configuration JSON. The caller admits it with the RAES schema owner.
A collector registration holds its capture offer as JSON. The caller checks it with `admission.Validator.CheckModelFragment` against the backend manifest model.
Observation strengths and concern kinds are RAES terms. The caller checks them with RAES.
The proposition interpreter receives `binding.ExperimentEvidenceRecordV1` values and returns `binding.PropositionTruthResultV1` values.

Transcript callbacks receive the decoded JSON value, as the Python core passes it.
The capture runtime adapter has the optional `ObserveTrialEnd` member. A windowed source has the optional `CheckReadiness` member.
The Python core already calls both members. This design adds both to the published contract.

## Errors

Selection errors are sentinel values. Their text is the stable Python code.
Callers branch with `errors.Is`. A verifier refusal is a `VerifierRefusal` value with its bounded diagnostic.
Selection errors carry no provider error text and no trial value.

The package has no logger. Callers log bounded codes and identifiers through the ADR-065 logger.

## Security

| Asset | Protection need |
| --- | --- |
| Trial snapshot, provenance, and participant configurations | Confidentiality and integrity. Snapshot values can hold secrets. |
| Runtime parameter values, environment fixture values, and capture environment values | Confidentiality. They are per-run secrets. |
| Provider identity, release identity, and the family target in receipts | Integrity. They decide which code runs on restart. |
| Retained evidence payloads | Integrity and confidentiality. |

The trust boundaries are:

- B1: the composition root and the registry. The composition root is trusted build input.
- B2: core and a compiled provider. Installed providers are trusted code without a sandbox. Core limits the values and the operations that it gives them.
- B3: persisted receipts and core. A receipt is untrusted input on restart.
- B4: core and RAES. RAES admits plans, families, and snapshots.

```mermaid
flowchart LR
    root([Composition root]) -- releases and registrations --> reg
    store[(Cleanup and capture receipts)] -- encoded target, provider identity --> decode
    owner([Trial owner]) -- sealed plan, family, snapshot --> admit
    subgraph core[Core trust boundary]
        reg[(Registry)]
        admit[Admit family trial]
        decode[Decode receipt identity]
        select[Select provider]
        trialv[(Trial bytes)]
        reg -- exact candidates --> select
        decode -- target, recorded release --> select
        admit -- snapshot, configurations --> trialv
        trialv -- target, pins --> select
    end
    admit -- plan, family --> raes([RAES])
    raes -- instantiated scenario --> admit
    select -- selected provider --> caller([Caller port])
    trialv -- detached trial values --> caller
    caller -- callback values --> plugin([Compiled provider])
    plugin -- results --> caller
```

| Threat | Boundary | Control | Verification |
| --- | --- | --- | --- |
| A wrong provider runs for a target. | B1, B2 | Exact selector, exact target, and ambiguity refusal. | Vector cases for each capability and Go tests with fakes. |
| Mixed releases serve one family trial. | B1 | One release for five capabilities, the release-set check, and pinned identities. | Vector cases and pin mismatch tests. |
| A changed receipt selects other code on restart. | B3 | Bounded strict decoding, target validation, and recorded release checks. | `family-target-encoding` vectors and reset tests. |
| A provider changes shared values. | B2 | The registry and the trial copy values in and out. | Mutation tests on returned and supplied values. |
| A provider chooses a core error code. | B2 | Callers map callback errors to their own codes. | Caller tests with a fake that returns a core code. |
| Secret values reach logs or errors. | B2, B4 | Errors carry codes only. Trial values have no text form. | Tests check error text and formatted values. |
| Oversize input uses resources. | B3, B4 | 64 candidates, 64 targets, 4096-byte targets, and a 16 MiB snapshot. | Boundary vector cases. |
| A refused request has effects. | B2 | Selection completes before any callback. | Fakes count calls on refusal paths. |

Residual risk: installed providers are trusted code. Selection does not limit what a provider does inside its process.
The callers keep the operation limits of each capability.

## Architecture as code

`architecture/model.yaml` adds `scenario-adapter-api` and `scenario-adapter-fakes`, and adds `adapter` to `public`.
`archcheck diagram -write` updates [the Go architecture diagram](go-architecture.md).
The RAES module requires Go 1.27.5. Each first-party Go module moves to the newest patch release, 1.27.5.
ADR-065 needs no change. This design applies its scenario adapter API section.

## Python corrections

The contract inventory found defects in the Python seams and in the published reference.
This issue corrects them in the Python release. The issue thread records each correction and its regression test.
The [family adapter reference](../reference/family-adapters.md) changes with the code.
