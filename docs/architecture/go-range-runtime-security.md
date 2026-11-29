# Go range runtime security architecture

This architecture applies to the Go cutover.
The runtime admits one workspace, one run, and one Docker daemon.
The runtime process, operating system, and authorized Docker daemon operators are inside the trust boundary.
Scenario content and participant processes stay outside that boundary.

## Identity and authorization

| Principal | Authentication | Authority |
| --- | --- | --- |
| Local operator | Operating system principal verified at the private local connection. | Admitted lifecycle and service actions for the verified workspace and run. |
| Web operator | Existing bearer or session boundary, including Host, Origin, and CSRF checks. | The web host maps the verified identity to a typed actor and its permitted operations. |
| Participant or MCP client | Existing participant admission or MCP capability boundary. | The admitted tool or action for the exact participant, episode, audience, and authority. |
| Supervisor | Local process supervision for the workspace owner. | Start or restart the owner. Recovery operations keep their independently authorized actor and scope. |
| Scenario pack | Validated content identity. | Supplies declared needs and authored data. Operator policy grants access to external sources. |

Use a private Unix-domain socket on Linux and macOS. Verify peer credentials and protect the socket directory.
Use a local Windows named pipe with an explicit owner access list and reject remote clients. Establish peer identity with the operating system.
The client verifies the owner endpoint. The first owner acquires the runtime lease before accepting requests.

The connection identity establishes the caller. The request identifies an operation and target.
Authorize the subject, workspace, run, and action before reading a credential or invoking the runtime.
Apply the same check to result reads and retries.
A receipt, path, resource name, or request ID grants no authority.

### Operation admission

The entry adapter creates the typed actor from verified identity.
Bind the actor to the owner workspace, live run, operation kind, and target resource or participant scope.
The RAES store retains the actor and scope on accepted operations.
The client cannot select a different workspace by putting a path in an operation request.
Recover and stop use separate authorized operations. Status and receipt reads return the permitted projection only.

The owner validates the credential source after action admission.
The authenticated operator can grant a source to an admitted consumer.
A participant can invoke an allowed action through its host boundary. It cannot grant an operator credential or inspect the provider's environment.
Typed service operations expose effects such as seeding instead of returning a token.

## Data flow

```mermaid
flowchart LR
    operator([Operator or web host])
    participant([Participant])
    pack([Admitted scenario pack])
    subgraph host[Trusted control plane]
        auth[Authenticate and authorize]
        owner[Scoped RAE owner]
        store[(Scoped RAE store and resource receipts)]
        resolve[Resolve exact credential source]
        config[(Read-only configuration and authorized sources)]
        delivery[Typed service provider]
    end
    subgraph target[Selected range]
        daemon[Docker Engine and Compose]
        service[Service consumer]
    end
    operator -->|Authenticated request| auth
    participant -->|Admitted action through host| auth
    pack -->|Plan and declared needs| owner
    auth -->|Actor, scope, and operation| owner
    owner <-->|Receipts and observed state| store
    owner -->|Authorized binding| resolve
    config -->|Selected value| resolve
    resolve -->|Consumer-scoped in-memory value| delivery
    delivery -->|Typed deployment or service operation| daemon
    delivery -->|Approved credential delivery| service
    daemon -->|Native resource observation| owner
    owner -->|Authorized safe result| auth
```

## Systems security controls

| Threat | Control | Verification |
| --- | --- | --- |
| A second process mutates a live range. | Hold the project lifecycle lock and RAES lease for the live owner's term. Verify workspace and daemon identity before native operations. | Attempt a competing owner and verify that only the admitted owner can mutate the range. |
| A process impersonates an operator or owner. | Verify local peer identity. Bind accepted operations to an immutable actor. Keep web and participant authentication at their existing boundaries. | Reject a foreign user, an incorrect endpoint, and an unauthorized actor or scope. |
| A pack or tool requests another consumer's secret. | Match the declared destination, grant, and admitted content identity before acquisition. Scope interpolation to authorized inputs. | An ambient canary and a second consumer's canary stay unavailable. An unavailable selected grant fails closed. |
| A secret enters project files, evidence, telemetry, or an error. | Keep `.env` read-only. Keep secret values out of audit and generic serialization. Give each service only its own delivery binding. | Assert project file equality and inspect diagnostic paths with synthetic credentials. Prove delivery and cleanup for each required private file. |
| A crashed owner repeats an uncertain effect or adopts a foreign resource. | Reacquire the run lease, observe verified native IDs, and use RAES operation reconciliation. Refuse new conflicting operations while effect status is uncertain. | Kill the owner around a backend effect. Exercise confirmed, absent, and indeterminate results, and foreign resources. |
| A restarted owner has lost access to a required secret. | Reacquire it with the same grant or use the provider's authorized issuance path. Keep the affected operation closed on failure. | Repeat a protected operation after restart with available, revoked, and absent sources. |

Audit records retain the actor, run, operation, and outcome through the existing RAE and LilRAE owners.
The runtime delivers safe errors to clients and never returns a raw credential or a complete provider environment.
Root, administrator, and Docker daemon operators remain trusted. Processes sharing the same operator identity require separate operating system isolation for a stronger boundary.

## References

- [RAES ADR-104 identity and operating profiles](https://github.com/OpenRAE/rae/blob/bfe4493079ed18c65f157d4c77d595b37d8fbf50/docs/decisions/adrs/adr-104-runtime-control-plane-architecture.md)
- [Linux UNIX-domain sockets](https://man7.org/linux/man-pages/man7/unix.7.html)
- [Apple local socket peer credentials](https://developer.apple.com/library/archive/documentation/System/Conceptual/ManPages_iPhoneOS/man3/getpeereid.3.html)
- [Microsoft named-pipe access control](https://learn.microsoft.com/en-us/windows/win32/ipc/named-pipe-security-and-access-rights)
- [NIST SP 800-207](https://csrc.nist.gov/pubs/sp/800/207/final)
