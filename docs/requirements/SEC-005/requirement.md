---
id: SEC-005
title: ".env Credential Isolation from Version Control"
status: ACTIVE
type: CONSTRAINT
priority: MUST
wave: 1
created_at: 2026-03-20T06:10:12.887986Z
updated_at: 2026-03-20T06:18:11.648994Z
---

# SEC-005: .env Credential Isolation from Version Control

This Reference preserves the recorded requirement contract.
The front matter states its lifecycle status; this editorial notice does not change that status.
An ACTIVE contract is not a historical implementation or qualification result.
The earlier statement is available at [source revision `6d35d245f11a`](https://github.com/OpenRAE/lilrae/blob/6d35d245f11a7fffcaac1645cd25ccfafbad4599/docs/requirements/SEC-005/requirement.md).


## Statement

The project `.env` and private delivery files shall stay out of version control.
The system shall read external credentials only from sources authorized for the intended consumer.
The Go release shall leave the project `.env` unchanged during startup and recovery.
Compose YAML shall contain no literal operator secrets.
Each service shall receive only the credentials authorized for it.

Operator secrets shall stay out of version control.
ADR-029 governs the distinct handling of designed target fixtures.

## Rationale

Credential leakage to version control is a common and severe security mistake.

## Traceability

- IMPLEMENTS → GITHUB_ISSUE `1749` (Read-only project credential resolution)
- IMPLEMENTS → CODE_FILE `src/aptl/utils/placeholders.py` (.env.example placeholder marker registry)
- IMPLEMENTS → CODE_FILE `src/aptl/core/env.py` (.env loader + sensitive-var placeholder guard)
- IMPLEMENTS → CODE_FILE `src/aptl/core/lab.py` (Lab-start placeholder-secret guard)
- IMPLEMENTS → CODE_FILE `internal/projectenv/dotenv.go` (Read-only project input and constrained interpolation)
- IMPLEMENTS → CODE_FILE `internal/projectenv/diagnostics.go` (Safe Compose parser diagnostics)
- IMPLEMENTS → CODE_FILE `internal/projectenv/bindings.go` (Consumer-scoped grant and adapter resolution)
- IMPLEMENTS → CODE_FILE `internal/projectenv/value.go` (Safe default value output)
- TESTS → TEST `tests/test_env.py` (Placeholder-guard tests)
- TESTS → TEST `internal/projectenv/dotenv_test.go` (Project file integrity and credential output)
- TESTS → TEST `internal/projectenv/diagnostics_test.go` (Sanitized dependency diagnostics)
- TESTS → TEST `internal/projectenv/bindings_test.go` (Grant isolation and fail-closed resolution)
