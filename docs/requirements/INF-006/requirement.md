---
id: INF-006
title: "Environment-Based Credential Management"
status: ACTIVE
type: CONSTRAINT
priority: MUST
wave: 1
created_at: 2026-03-20T06:09:07.001355Z
updated_at: 2026-03-20T06:18:11.648589Z
---

# INF-006: Environment-Based Credential Management

This Reference preserves the recorded requirement contract.
The front matter states its lifecycle status; this editorial notice does not change that status.
An ACTIVE contract is not a historical implementation or qualification result.
The earlier statement is available at [source revision `6d35d245f11a`](https://github.com/OpenRAE/lilrae/blob/6d35d245f11a7fffcaac1645cd25ccfafbad4599/docs/requirements/INF-006/requirement.md).


## Statement

The Python release shall use the private project `.env` for operator input and selected startup-generated credentials.
It shall render approved Wazuh runtime configuration when the admitted deployment requires it.

The Go release shall treat the project `.env` as read-only credential input.
It shall resolve credentials only from sources authorized for the intended consumer.
`aptl.json` shall contain source locators without credential values.
The runtime shall generate or acquire credentials in memory and deliver them only through the approved service interface.
The service provider shall define how to reacquire or reissue any credential needed after restart.
The project `.env` and operator secrets shall stay out of version control.

## Rationale

Private storage and scoped delivery reduce credential exposure and support reproducible deployments.

## Traceability

- IMPLEMENTS → GITHUB_ISSUE `1749` (Read-only project credential resolution)
- IMPLEMENTS → CODE_FILE `src/aptl/core/env.py` (Python project dotenv and credential input)
- IMPLEMENTS → CODE_FILE `internal/projectenv/dotenv.go` (Read-only Compose dotenv and exact source resolution)
- IMPLEMENTS → CODE_FILE `internal/projectenv/bindings.go` (Scoped credential grants and admitted in-memory bindings)
- TESTS → TEST `tests/test_serialization_vectors.py` (Python parser conformance)
- TESTS → TEST `internal/projectenv/dotenv_test.go` (Go parser conformance and project input)
- TESTS → TEST `internal/projectenv/bindings_test.go` (Credential source and binding scope)
