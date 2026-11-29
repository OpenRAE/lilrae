# Go range runtime architecture

[ADR-072](../adrs/adr-072-one-live-rae-owner-per-range.md) defines the lifetime.
The [security architecture](go-range-runtime-security.md) defines the caller and resource boundaries.
This architecture applies to the Go cutover.

## Ownership

| Component | Authority and inputs |
| --- | --- |
| LilRAE supervisor and CLI | Start and connect to the workspace's owner using the local operating system principal. The CLI sends typed actions and reads safe results. |
| LilRAE application | Select one project, admit its scenario and operator policy, bind the target, and open the scoped RAES runtime. Map authenticated callers to typed, scoped RAE actor contexts. |
| RAES P1 runtime | Own the run, lease, operation ledger, snapshot revision, participant transitions, and restart reconciliation. Use the public RAE API. |
| Docker Engine and Compose adapter | Execute typed effects against the selected daemon and verify native resource ownership through the workspace identity and receipts. |
| Service providers | Select a credential interface, declare required bindings, and carry out approved service operations. Own credential issuance, delivery, and recovery for their services. |
| Project environment core | Read the selected `.env`, resolve explicit sources and grants, and supply values in memory. |

The owner belongs to one workspace and one run.
The owner first acquires the existing project lifecycle lock and then the scoped RAE lease.
Hold both from admission through drain and closure. Live status reads use the owner.
The lifecycle lock excludes a second LilRAE process. The RAE lease protects the durable run store.

The durable RAE store holds the authoritative operation state. The Docker daemon holds the observed native effects.
The project environment does not provide authority over either store.

## Lifetime and recovery

```mermaid
stateDiagram-v2
    [*] --> Starting
    Starting --> Live: Admit scope and verify readiness
    Starting --> RecoveryRequired: Uncertain effect
    Live --> Recovering: Restart after owner loss
    Recovering --> Live: Verify scope and reconcile
    Recovering --> RecoveryRequired: Ownership or effect uncertain
    Live --> Draining: Authorized stop
    Draining --> Closed: Confirm teardown
    Draining --> RecoveryRequired: Uncertain cleanup
    RecoveryRequired --> Recovering: Authorized recovery
    Closed --> [*]
```

The state diagram shows LilRAE admission, availability, and recovery.
The RAES operation contracts supply the durable states and receipts.

On startup the owner binds the workspace ID, run ID, admitted plan identity, and Docker daemon identity.
After a restart it obtains both locks. It compares the recorded identity to the selected project, plan, and daemon.
It observes verified native IDs and reconciles any interrupted operation through RAES.

After recovery, new operations obtain required credentials from their authorized sources.
An indeterminate effect requires authorized recovery. Do not replay an interrupted effect from a stored request alone.

On stop the owner blocks new mutations, drains in-flight work, and uses the admitted teardown plan.
Resource uncertainty stays in the recovery state until observation or an authorized resolution settles it.

## Integration owners

| Issue | Integration |
| --- | --- |
| [#1749](https://github.com/OpenRAE/lilrae/issues/1749) | Read-only credential input, scoped resolution, conformance, and binding policy. |
| [#1560](https://github.com/OpenRAE/lilrae/issues/1560) | Docker endpoint identity, workspace identity, and native receipts. |
| [#1569](https://github.com/OpenRAE/lilrae/issues/1569), [#1570](https://github.com/OpenRAE/lilrae/issues/1570) | Generic and service delivery. Qualify the service's credential interface and recovery. |
| [#1571](https://github.com/OpenRAE/lilrae/issues/1571) | Expose and qualify typed seed operations that the scoped owner can call. |
| [#1573](https://github.com/OpenRAE/lilrae/issues/1573) | Public RAES runtime composition and actor-bound operations. Requires the upstream Go runtime and store. |
| [#1574](https://github.com/OpenRAE/lilrae/issues/1574) | Supervision, client routing, and restart or teardown against verified resources. |

The public runtime core and durable store are tracked in [RAE #1791](https://github.com/OpenRAE/rae/issues/1791) and [RAE #1792](https://github.com/OpenRAE/rae/issues/1792).
The [RAES profile decision](https://github.com/OpenRAE/rae/blob/bfe4493079ed18c65f157d4c77d595b37d8fbf50/docs/decisions/adrs/adr-104-runtime-control-plane-architecture.md) defines P1 guarantees.

## Credential handoff

| Current consumer | Go ownership and restart contract |
| --- | --- |
| The web API reads `APTL_API_TOKEN` for bearer authentication. | The web control plane owns its configured credential and session lifetime. Startup cannot generate an API token into project input. |
| The MISP service, sync service, and seed tooling share a MISP key. | The MISP provider specifies issuance or acquisition. The runtime performs the seed operation. Verify sync delivery and authorized recovery after owner restart. |
| Shuffle uses an authored target fixture. | The admitted provider supplies the fixture for the declared consumer. Apply the ADR-029 fixture classification, including to evidence. |
| Grafana uses an administrator credential. | The observability provider verifies how initial bootstrap and later credential recovery work for retained service state. |
| Wazuh can use a cluster key for a declared cluster. | The Wazuh provider owns that binding and verifies restart behavior when the feature is admitted. |

An explicit process source must be available to the restarted owner if recovery needs it.
A value supplied only to the original CLI process does not meet that restart contract.
The provider can reacquire from the configured source, reissue through an authorized service operation, or refuse the affected operation.

The Python sources and rendered service configuration decision describe the incumbent behavior.
[`core/env.py`](https://github.com/OpenRAE/lilrae/blob/e79bf10b88e0094d2ed5d0ecfdb642c8894319b3/src/aptl/core/env.py) · [`api/deps.py`](https://github.com/OpenRAE/lilrae/blob/e79bf10b88e0094d2ed5d0ecfdb642c8894319b3/src/aptl/api/deps.py) · [ADR-028](../adrs/adr-028-runtime-rendered-service-config.md)
