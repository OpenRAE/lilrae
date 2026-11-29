# ADR-072: One Live RAE Owner per Range

## Status

accepted

## Date

2026-11-27

## Context

Docker Compose can keep the range containers running after the startup command exits.
The admitted scenario also needs a live owner for runtime operations, participant actions, and teardown.
RAES ADR-104 defines a local durable profile with one writer and startup reconciliation.

## Decision

Run one supervised LilRAE process per active range. Embed one RAES P1 runtime for that range.
This decision governs the Go cutover. The Python release retains its documented command lifetime.
Keep the existing Docker Engine and Compose adapter for backend effects.
The control plane uses the admitted RAE plan as its authority for the range.

Bind the owner to the workspace, run, admitted plan, and selected Docker daemon.
Hold the existing project lifecycle lock for the live owner's term. Use the RAES store lease for the runtime writer.
CLI clients send typed requests to the live owner. The owner authenticates the caller and authorizes each request.
Browser and MCP routes retain their existing identity and admission boundaries.

On restart, reopen the scoped RAES store and observe only verified resources.
Use RAES reconciliation for interrupted operations. Keep mutations closed when ownership or an effect is indeterminate.
Persist the run and resource identities, operation state, and audit records needed for this decision.

## Consequences

A CLI process can exit while the supervised owner continues to manage the range.
The supervisor can restart that owner after a failure. The restart does not establish ownership or readiness by itself.
The Go integration needs the upstream RAES runtime core and durable store.
The [runtime design](../architecture/go-range-runtime.md) specifies composition, identity, and recovery.

This decision updates the Go process lifetime described by ADR-007 and ADR-065.
It preserves the CLI entry point and the RAE realization authority in ADR-046.

## References

- [RAES ADR-104](https://github.com/OpenRAE/rae/blob/bfe4493079ed18c65f157d4c77d595b37d8fbf50/docs/decisions/adrs/adr-104-runtime-control-plane-architecture.md)
- [Kubernetes controller pattern](https://kubernetes.io/docs/concepts/architecture/controller/)
- [ADR-046 Dynamic RAES Scenario Realization](adr-046-dynamic-raes-scenario-realization.md)
- [ADR-055 Local Runtime Authority and Ownership](adr-055-local-runtime-authority-and-ownership.md)
