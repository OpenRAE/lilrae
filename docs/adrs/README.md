# Architecture Decision Records

These records explain significant design choices and their reasons.
Each decision keeps its original identifier, date, status, and amendment history.
An accepted record can describe an earlier implementation without proving current behavior.
Current interfaces belong to the linked maintained Reference pages.

## Format

The project uses its existing MADR structure.
The [format reference](../reference/architecture-decisions.md) contains the template.
[ADR-000](adr-000-use-adrs.md) explains the decision and its governance.

## Principles

An editorial rewrite preserves decision meaning.
A successor ADR states which earlier clauses it replaces.
Historical examples and measurements keep their original scope.
A proposal remains proposed until a recorded decision changes its status.

## Index

| ADR | Title | Status | Date |
|-----|-------|--------|------|
| [000](adr-000-use-adrs.md) | Use Architecture Decision Records | accepted | 2026-03-20 |
| [001](adr-001-docker-compose-deployment.md) | Migrate from AWS/Terraform to Local Docker Compose | accepted | 2025-08-06 |
| [002](adr-002-wazuh-siem.md) | Wazuh SIEM over Splunk and qRadar | accepted | 2025-08-06 |
| [003](adr-003-mcp-common-library.md) | MCP Common Library with Config-Driven Server Generation | superseded in part by ADR-065 | 2025-08-30 |
| [004](adr-004-persistent-ssh-sessions.md) | Persistent SSH Session Architecture with Command Queuing | accepted | 2025-08-30 |
| [005](adr-005-docker-compose-profiles.md) | Docker Compose Profiles for Selective Deployment | accepted | 2025-09-01 |
| [006](adr-006-four-network-segmentation.md) | Four-Network Segmentation Architecture | accepted | 2026-02-07 |
| [007](adr-007-python-cli-control-plane.md) | Python CLI as Primary Control Plane | superseded in part by ADR-065 | 2026-02-07 |
| [008](adr-008-soc-stack-integration.md) | Integrated SOC Stack (MISP, TheHive, Cortex, Shuffle, Suricata) | superseded in part by ADR-063 | 2026-02-22 |
| [009](adr-009-scenario-engine.md) | Scenario Engine with YAML Specs and Run Archive Collectors | accepted | 2026-03-02 |
| [010](adr-010-sonarcloud-quality.md) | SonarCloud for Continuous Code Quality | superseded in part by ADR-064 and ADR-065 | 2026-03-07 |
| [011](adr-011-web-ui.md) | Notebook-Style Web UI (SvelteKit + FastAPI) | superseded in part by ADR-065 | 2026-03-20 |
| [012](adr-012-opentelemetry-integration.md) | OpenTelemetry Integration | accepted | 2026-03-21 |
| [013](adr-013-deployment-abstraction.md) | Deployment Backend Abstraction Layer | accepted | 2026-03-22 |
| [014](adr-014-scenario-description-language.md) | Scenario Description Language (SDL) | accepted | 2026-03-29 |
| [015](adr-015-declarative-sdl-objectives.md) | Declarative Experiment Objectives in the SDL | accepted | 2026-03-29 |
| [016](adr-016-workflows-targetable-subobjects-and-enum-variables.md) | Workflows, Targetable Sub-Objects, and Leaf Enum Variables in the SDL | accepted | 2026-03-29 |
| [017](adr-017-sdl-runtime-layer.md) | SDL Runtime Layer | proposed | 2026-03-30 |
| [018](adr-018-control-flow-primitives.md) | Control Flow Primitives in the SDL | accepted | 2026-04-01 |
| [019](adr-019-suricata-ids-only-prevention-via-wazuh-ar.md) | Suricata stays IDS-only; packet-level prevention via Wazuh active-response | accepted | 2026-05-02 |
| [020](adr-020-wazuh-agents-in-process-vs-sidecar.md) | Wazuh agents run in-process on target containers; sidecars only for upstream-image carve-outs | accepted | 2026-05-02 |
| [021](adr-021-active-response-whitelist-via-wrapper.md) | Active-response whitelist enforcement via a standalone iptables AR script | accepted | 2026-05-02 |
| [022](adr-022-misp-driven-suricata-rules.md) | MISP-driven Suricata rules via a tag-graduated sync service | accepted | 2026-05-03 |
| [023](adr-023-container-interaction-in-deployment-backend.md) | Container interaction (list/logs/shell/exec/inspect) on the DeploymentBackend Protocol | accepted | 2026-05-03 |
| [024](adr-024-orchestrator-side-purple-continuity-carve-out.md) | Orchestrator-side purple-team continuity carve-out | accepted | 2026-05-03 |
| [025](adr-025-strict-first-party-config-schema.md) | Strict first-party config schema | superseded in part by ADR-065 | 2026-05-05 |
| [026](adr-026-advisory-ci-vulnerability-scanning.md) | Advisory CI Vulnerability Scanning (scanners made blocking by the #1193 amendment) | accepted (amended) | 2026-05-09 |
| [027](adr-027-red-team-structured-logging.md) | Red Team Structured Logging Boundary (SIEM-transport superseded by ADR-033) | accepted (amended 2026-05-17 by [ADR-033](adr-033-agent-reasoning-trace-boundary.md)) | 2026-05-09 |
| [028](adr-028-runtime-rendered-service-config.md) | Runtime-Rendered Service Config | accepted | 2026-05-10 |
| [029](adr-029-control-plane-secret-handling.md) | Control-Plane Secret Handling in Run Data and Local State | accepted | 2026-05-10 |
| [030](adr-030-startup-partial-readiness-classification.md) | Startup Partial-Readiness Classification | accepted | 2026-05-11 |
| [031](adr-031-lab-orchestration-contract-guards.md) | Lab Orchestration Contract Guards | accepted | 2026-05-12 |
| [032](adr-032-conversation-surface-hardening.md) | Conversation Surface Hardening | accepted | 2026-05-17 |
| [033](adr-033-agent-reasoning-trace-boundary.md) | Red-Side Behavioural Capture and Non-Contamination Boundary | accepted | 2026-05-17 |
| [034](adr-034-lab-managed-soc-tls-ca.md) | Lab-Managed CA for Verified SOC Stack TLS | accepted | 2026-05-18 |
| [035](adr-035-raes-sdl-adoption.md) | Adopt RAES SDL as APTL's Scenario Authoring Surface (realization model superseded by ADR-046) | accepted (amended 2026-06-29, 2026-07-12, and 2026-07-19 by [ADR-046](adr-046-dynamic-raes-scenario-realization.md)) | 2026-05-18 |
| [036](adr-036-snapshot-endpoint-registry.md) | Snapshot Endpoint Registry Boundary | accepted | 2026-05-18 |
| [037](adr-037-docker-compose-backend-cohesion.md) | Docker Compose Backend Cohesion | superseded in part by ADR-065 | 2026-05-18 |
| [038](adr-038-docs-style-lint-and-published-site.md) | Documentation Style Lint and Published Docs Site | accepted | 2026-06-11 |
| [039](adr-039-web-control-plane-authentication.md) | Web Control Plane Authentication and Loopback Exposure | accepted | 2026-06-14 |
| [040](adr-040-terminal-ssh-host-key-verification-boundary.md) | Terminal SSH Host-Key Verification Boundary | accepted | 2026-06-13 |
| [041](adr-041-kali-capture-sidecar-ownership-boundary.md) | Kali Capture Sidecar Ownership Boundary (PTY-typescript residual superseded by ADR-042; audit and process-accounting ownership withdrawn by the #1328 update) | accepted (amended) | 2026-06-20 |
| [042](adr-042-sidecar-owned-pty-master.md) | Sidecar-Owned PTY Master for Kali Transcript Authenticity | accepted | 2026-06-20 |
| [043](adr-043-suricata-runtime-config-ownership-boundary.md) | Suricata Runtime Config Ownership Boundary | accepted | 2026-06-20 |
| [044](adr-044-raes-aligned-run-reproducibility-record.md) | RAES-Aligned Run Reproducibility Record | accepted | 2026-06-25 |
| [045](adr-045-ephemeral-lifecycle-policy-enforcement.md) | Ephemeral Lifecycle Policy Enforcement | accepted | 2026-06-28 |
| [046](adr-046-dynamic-raes-scenario-realization.md) | Dynamic RAES Scenario Realization (Image Realization Addendum superseded by ADR-048) | accepted (amended 2026-10-31) | 2026-06-29 |
| [047](adr-047-raes-experiment-admission-and-trial-plan-boundary.md) | RAES Experiment Admission and Trial-Plan Boundary | accepted | 2026-07-19 |
| [048](adr-048-image-free-placement-realization.md) | APTL Image-Free, Placement-Based Realization Envelope (historical term; see [Node Realization Routes](../components/node-realization.md)) | accepted; superseded in part by ADR-051 | 2026-07-20 |
| [049](adr-049-sealed-disposable-lab-appliance.md) | Sealed, Disposable Lab Appliance Delivery Boundary | accepted; superseded in part by ADR-060 | 2026-07-25 |
| [050](adr-050-terminal-attempt-archival-and-atomic-seal.md) | Terminal Attempt Archival And Atomic Seal Boundary | accepted | 2026-07-28 |
| [051](adr-051-component-level-raes-realization.md) | Component-Level RAES Realization | accepted | 2026-07-28 |
| [052](adr-052-configured-participant-credential-sourcing.md) | Configured Participant Credential Sourcing | accepted | 2026-08-12 |
| [053](adr-053-pack-backend-deployment-serving-interaction-seam.md) | Pack-Backend Deployment-Serving Interaction Seam | accepted | 2026-08-10 |
| [054](adr-054-lilrae-core-and-experience-ownership.md) | APTL-to-LilRAE Identity Continuity and Capability Ownership | proposed | 2026-09-05 |
| [055](adr-055-local-runtime-authority-and-ownership.md) | Local Runtime Authority and Ownership | proposed | 2026-09-05 |
| [056](adr-056-scenario-led-capability-qualification.md) | Scenario-Led Capability Qualification | proposed | 2026-09-05 |
| [057](adr-057-agent-execution-compartments.md) | Agent Execution Compartments | proposed | 2026-09-05 |
| [058](adr-058-adoption-and-security-release-gates.md) | Adoption and Security Release Gates | proposed | 2026-09-05 |
| [059](adr-059-canonical-techvault-delivery-and-host-mcp-access.md) | Canonical TechVault Delivery and Host MCP Access | superseded in part by ADR-060 and ADR-061 | 2026-09-17 |
| [060](adr-060-vm-only-seat-containment.md) | VM-Only Seat Containment | superseded in part by ADR-061 | 2026-09-20 |
| [061](adr-061-gateless-vm-seat-access.md) | Browser Desktop for VM Seats | accepted | 2026-09-30 |
| [062](adr-062-lilrae-name-and-naming-convention.md) | LilRAE Name and Naming Convention for New Code | superseded in part by ADR-064 | 2026-10-05 |
| [063](adr-063-remove-thehive-and-cortex.md) | Remove TheHive and Cortex from the TechVault SOC Stack | accepted | 2026-10-30 |
| [064](adr-064-layered-architecture-and-code-conventions.md) | Layered Architecture and Code Conventions | superseded in part by ADR-065 | 2026-10-31 |
| [065](adr-065-go-implementation-and-engineering-standards.md) | Go Implementation, Architecture Model, and Engineering Standards | superseded in part by ADR-066 | 2026-10-31 |
| [066](adr-066-descriptor-walk-for-contained-files.md) | Descriptor Walk for Contained Files on Unix | accepted | 2026-11-01 |
| [067](adr-067-admitted-participant-smoke-providers.md) | Admitted Participant Smoke Providers | accepted | 2026-11-07 |
| [068](adr-068-dev-merge-queue.md) | Merge Queue for the dev Branch | accepted | 2026-11-11 |
| [069](adr-069-shared-containment-wrapper.md) | Shared Containment Wrapper | accepted | 2026-11-10 |
| [070](adr-070-executable-participant-action-boundaries.md) | Executable Participant Action Boundaries | Proposed for the #1418 delivery PR. | 2026-10-31 |
| [071](adr-071-runtime-readback-reports-realized-state.md) | Runtime Readback Reports Realized State | accepted | 2026-10-31 |
| [072](adr-072-one-live-rae-owner-per-range.md) | One live RAE owner per range | accepted | 2026-11-27 |
| [073](adr-073-read-only-project-credential-sources.md) | Read-only project credential sources | accepted | 2026-11-27 |
