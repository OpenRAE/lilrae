# ADR-073: Read-Only Project Credential Sources

## Status

accepted

## Date

2026-11-27

## Context

The Python startup path uses `.env` for operator input, generated credentials, and adapter aliases.
Several service and seed paths consume values that startup previously wrote to that file.
The live owner in ADR-072 can perform later operations using an authorized source.

## Decision

Treat the selected project `.env` as read-only input. Use the Compose dotenv parser.
This rule applies to Go. The Python release retains its startup persistence behavior.

Allow process reads only for explicitly selected names and scope the results to their intended consumers.
Resolve aliases in memory. Keep operator grants, authored fixtures, generated outputs, and admitted adapter values distinct.

The runtime performs credentialed operations on behalf of an authorized caller.
Use issued or short-lived credentials where the service supports them.
Reacquire or reissue a credential when an operation needs it after restart.
Refuse that operation if the provider cannot safely recover its binding.

When a service requires a persistent operator credential, use an explicitly configured, authorized credential source.
The service provider proves how to acquire the credential and how to resume use after the owner restarts.
File-only service interfaces may require a scoped delivery file under that provider's contract.
The delivery path must account for crash cleanup before the service can qualify.

## Consequences

Startup, inspection, and recovery leave `.env` unchanged. The Go credential resolver has no write interface.
The delivery contract for each service governs its private material. A project environment file cannot serve as a generated cache.

Designed target data keeps the classification in ADR-029. An alias inherits the source's classification.
The [security architecture](../architecture/go-range-runtime-security.md) defines controls and verification.

This decision replaces ADR-046's `.env` and `EnvVars` storage clauses for Go.
ADR-028 continues to govern approved delivery to services that require rendered configuration.

## References

- [Google Cloud secret-handling guidance](https://docs.cloud.google.com/secret-manager/docs/best-practices)
- [AWS workload credential guidance](https://docs.aws.amazon.com/IAM/latest/UserGuide/best-practices.html)
- [Docker Compose secrets](https://docs.docker.com/compose/how-tos/use-secrets/)
- [ADR-029 Control-Plane Secret Handling](adr-029-control-plane-secret-handling.md)
- [ADR-052 Configured Participant Credential Sourcing](adr-052-configured-participant-credential-sourcing.md)
