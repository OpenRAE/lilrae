---
design: 1
issue: 1750
packages:
  - path: internal/certverify
    component: certificate-verification
  - path: internal/socca
    component: soc-ca
    imports:
      - github.com/OpenRAE/lilrae/internal/certverify
      - github.com/OpenRAE/lilrae/internal/digest
      - github.com/OpenRAE/lilrae/internal/securefile
  - path: internal/securefile
    component: secure-file
    imports:
      - github.com/ebitengine/purego
      - golang.org/x/sys
model_changes:
  - component:certificate-verification
  - component:secure-file.modules
  - component:soc-ca
---

# Issue #1750 SOC certificate verification and issuance design

[ADR-034](../adrs/adr-034-lab-managed-soc-tls-ca.md) assigns one lab CA to the SOC services.
The [port design](issue-1559-go-config-state-keys-design.md) keeps Wazuh on its own authority.
The source review used `e79bf10b8`, which includes the [#1748 project state port](issue-1748-go-project-state-design.md).

## Components

| Component | Interface and dependencies |
| --- | --- |
| `internal/certverify` | Verifies public certificates with `crypto/x509`. Checks key pairs against the public key. |
| `internal/socca` | Turns admitted output paths and authored host names into requests. Issues, renews, and inspects the SOC CA bundle. Uses `certverify`, `digest`, and `securefile`. |
| `internal/securefile` | Owns contained file operations and permissions. Any exact directory mode adjustment uses the open handle and preserves the other callers' mode rules. |

On macOS, `securefile` uses `purego` to call `fgetattrlist` in libSystem for an open file descriptor.
This binding preserves Darwin cross-compilation and uses the system library's supported entry point.

The SOC CA receives an open root from the `projectstate` lifecycle owner.
The caller holds the existing project or exact-placement mutation lease during issuance.
The caller passes its lifecycle context into issuance and inspection.
On POSIX, use the observation boundary for readback.
Windows shared lifecycle observation is unsupported. The direct inspection tests check certificate storage and policy.

A complete valid bundle supplies `public_root_sha256`, `chain_valid`, and `san_valid` from the material checked.

The extension point is the typed service request derived from admitted output paths and authored HTTPS hosts.
Use the rules of `derive_soc_service_certs` and `_authored_service_hosts.py` for issuance and readback.
The in-tree SOC profile can pass the legacy MISP and Shuffle requests explicitly.
An empty pack request cannot select that fallback.
Keep pack admission and service catalogs outside the SOC CA and product policy outside the verifier.

## Verification policy

The caller supplies the roots, evaluation time, and extended key usages.
An empty root set, zero time, or empty usage list fails before verification.
Go otherwise fills in system trust, the current time, or server authentication.
The verifier takes optional intermediates and checks the path with `x509.Certificate.Verify`.
The caller can require a direct leaf or a self-signed CA.
Self-signature verification uses `CheckSignatureFrom` because a trusted root can terminate its own path.

| Caller input | Check |
| --- | --- |
| Root alias | The Wazuh caller requires the alias DER to match its validated canonical root. |
| Provenance name or admin identity | A sole subject common name equals the supplied common name. |
| Required SAN entries | Every supplied DNS name or IP address occurs in the SAN of its own type. DNS entries use exact text. |
| Endpoint name | `VerifyOptions.DNSName` uses the routine host or address verification rules. |
| Exact issued leaf | The leaf DER bytes equal the caller's public certificate. |

The SOC policy requires one explicit SOC root and a direct RSA non-CA leaf.
The leaf must permit server authentication and digital signatures. It must include every required SAN.
Extra SANs are permitted. A wildcard or CN cannot satisfy literal SAN membership.

The root must be self-issued, self-signed, and allowed to sign for server authentication.
Each private key must match its certificate.

The CA and leaf pairs can be reused only when more than 30 days remain.
Renewal uses the same caller-supplied time as verification. Use `internal/clock` at the owner boundary.
Other callers choose current validity with no renewal margin.

## Issuance and reuse

The SOC bundle stays in `config/soc_certs`.
The output paths are `lab-ca.pem`, `lab-ca.key`, and `server.pem` and `server.key` for each service.
The CA uses a 4096-bit RSA key, the existing subject, and a 3650-day term.
Each service has a 2048-bit RSA key, the `aptl-` subject prefix, and a 1825-day term.

Private keys use PKCS#8 PEM. Certificates use X.509 PEM with SHA-256 RSA signatures.
New certificates use SHA-256 subject key identifiers. Reused certificates keep their original identifiers.
The service SANs include its name, `localhost`, `127.0.0.1`, and authored hosts.

The installed TechVault and TechVault participant-study 7.2.4 SDLs each request PEM outputs only.
The release pin is in `src/aptl_techvault/pack_identity.py`. The in-tree registry also requests only PEM.
The Python PKCS#12 fixtures stand for historical or synthetic requests. This port adds no PKCS#12 module.
Reject unsupported formats and path collisions before writes.

The CA renews before service verification, so leaves signed by an old CA are replaced.
If only a leaf fails, the CA and other valid leaves are reused.
An interrupted write can leave two complete files with different keys. The next run rejects that pair and regenerates it.
Verify the full set before delivery or positive evidence. A stable valid bundle keeps its bytes and fingerprint.

Cancellation stops between pairs. It does not interrupt a pair replacement.
Issuance reports whether it completed any pair replacement before cancellation.

Check the declared locations and access before replacing material.
Refuse a directory on the project-to-bundle path if other users can change or replace its contents.
Keep the configuration parent's original mode.
Check ownership on open directory and file handles before reuse or inspection.

Keep replacements inside the managed bundle. Leave unrelated files under their existing owner.
An active bind mount can retain an old inode after replacement.
Deployment owns dependent refresh and listener readiness.

| Reuse decision | Compatibility consequence |
| --- | --- |
| Root with a matching key but missing CA constraints, incompatible signing usage, or an invalid self-signature | The Python pair check could accept it. Replacing the managed root reissues all requested leaves. |
| Correctly signed leaf with a disallowed usage, unhandled critical extension, or failed path constraint | The Python checks could accept it. Replace the affected leaf under the retained root. Go treats absent EKU as unrestricted. SOC leaves must permit digital signatures. |
| Signature, issuer encoding, or parse shape that Go refuses | Go rejects weak signatures, different encoded issuer names, and trailing PEM material. A failed CA check replaces the authority. A failed leaf check replaces that leaf. |
| DNS and IP identity | Go keeps exact DNS membership and compares IP address values. Equivalent IPv6 spellings can reuse a leaf. Go accepts mapped or unmapped IPv4 SANs and issues unmapped IPv4 SANs. |
| Unsafe path or access failure | Refuse a link, special file, foreign owner, or read failure. Rotate an owned pair if its key was exposed or its certificate was writable by others. Missing, invalid, and oversized PEM material also triggers renewal. |

## Data flows

```mermaid
flowchart LR
    pack[Admitted pack plan]
    operator[Lifecycle owner]
    service[SOC service and verified clients]
    subgraph host[Operator project boundary]
        ca[SOC issuer]
        verify[Certificate verifier]
        files[(Private certificate directory)]
    end
    pack -->|output paths and hosts| ca
    operator -->|locked project root| ca
    files -->|candidate PEM pairs| ca
    ca -->|certificates public keys and policy| verify
    verify -->|verification result| ca
    ca -->|issued certificates and private keys| files
    ca -->|public root digest| operator
    files -->|public CA and service-scoped mounts| service
```

| Threat | Control and evidence |
| --- | --- |
| A wrong root, leaf, or identity is accepted. | Explicit policy and the shared path. Tests exercise substituted roots, signatures, names, and key usages. |
| A path or link redirects the private key. | Validate requests and use contained, no-link file operations. Tests exercise invalid paths and redirected directories. |
| A private key is exposed during a write. | Open each temporary key with mode `0600` before writing. Use `0700` bundle and service directories and `0644` certificates on POSIX. |
| An error discloses key material. | Return a fixed failure category. The digest uses only the public root certificate. |
| Concurrent or interrupted generation leaves a broken pair. | The caller holds the lifecycle lock. Each write uses the secure file replacement operation. Tests cover mismatch and retry. |

## Cross-cutting gates

| Layer | Existing contract and guardrail |
| --- | --- |
| Authority and config | Existing CLI, API, MCP, and pack admission retain authorization. `internal/config` owns strict project config. The port needs no entry point, `aptl.json` member, credential source, or environment grant. A valid path grants no authority. |
| Declaration and environment binding | Keep the `DeploymentGeneratedArtifactRealization` and output contracts in `realization.py`. `raes_stateful_realization.py` checks consumer selection. `_compose_stateful_graph.py` checks provenance, path shape, access, and ordering. `_generated_environment_bindings.py` matches the exact output and consumer. Check SOC output names, sensitivity, disposition, and collisions before mutation. |
| Files and operating system | Use `projectstate.OpenProjectRoot` and `securefile` for no-follow traversal and replacement. Bound PEM reads on an open regular file. Rotate a pair if another user could read its key or modify its certificate. On Windows, check effective ACLs and protect newly written keys and certificates. On macOS, refuse extended grants on managed directories and check new files before writing. |
| Delivery and packaging | `_compose_artifact_paths.py` owns source placement. `_consumer_output_names` limits read-only mounts, which `_certificate_exposure_errors` checks in effective Compose. The CA key stays producer-private. Scope server keys to their servers and trust-only clients to public CA material. MISP nginx staging and Shuffle aliases stay with delivery. `.gitignore` and `.dockerignore` exclude the generated tree. Release asset selection must exclude it too. |
| Host and transport | Keep the local-artifact check for daemons that cannot access host files. `internal/httpclient` owns handshakes and outcomes. The sync config, collectors, and common MCP config and HTTP modules own CA selection and verified defaults. SEC-009 replaces SEC-004. ADR-034 requires the common MCP client to reject `verify_ssl: false`. |
| Errors and logs | Follow ADR-029, ADR-065, and `projectstate`'s safe-error pattern. Preserve classification internally and translate at the existing `CertResult`, `LabResult`, and startup diagnostic boundaries. Keep PEM, private paths, and raw parser and OS text out of output. Existing `slog` and redaction rules apply at the caller. Keys stay out of argv, environment dumps, snapshots, and archives. |

## Scope and verification

Go port 19 owns Wazuh bundle rules, generation, and old-directory reclaim.
Go port 22 owns the desktop's exact leaf check. #1751 owns SSH trust.
Live TLS, service rewiring, and restoration of the retired TheHive and Cortex are outside this port.
Avoid duplicate certificate checks, schemas, exception types, lifecycle loops, and process-wide trust changes.

`_soc_ca_chain.py` and `tests/test_soc_ca.py` supply the acceptance and rejection inventory.

Go tests reproduce the stored PEM and mapped IP forms that Python writes.
Go evidence covers invalid roots, wrong signatures and usages, mismatched pairs, missing names, and the exact renewal boundary.
It also covers rejected output shapes, safe mode and path handling, selective rotation, partial writes, and public-only evidence.

The platform tests check POSIX ownership and inherited ACLs on macOS and Windows.
The format exclusion replaces PKCS#12 parity with evidence that the request is rejected before any write.
Use the targeted test path in CI or an approved VM. Delivery CI owns whole-repository architecture and mutation checks.

## References

- [Go 1.27.4 `crypto/x509`](https://pkg.go.dev/crypto/x509@go1.27.4), `Certificate.Verify`, `VerifyOptions`, and `CreateCertificate`.
- [RFC 5280](https://www.rfc-editor.org/rfc/rfc5280), sections 4.2 and 6, for certificate extensions and path validation.
- [Win32 file security and access rights](https://learn.microsoft.com/en-us/windows/win32/fileio/file-security-and-access-rights), for file ACL inheritance and access masks.
- [XNU attribute list implementation](https://github.com/apple-oss-distributions/xnu/blob/main/bsd/vfs/vfs_attrlist.c), for descriptor-bound extended ACL reads.
- [purego v0.11.3](https://pkg.go.dev/github.com/ebitengine/purego@v0.11.3), for the macOS libSystem binding.
- `src/aptl/core/_soc_ca_chain.py` and `tests/test_soc_ca.py` define the Python reuse cases.
- The [env-packs v7.2.4 SDL](https://github.com/OpenRAE/env-packs/tree/v7.2.4/packs) defines the current TechVault outputs.
- `internal/projectstate` provides lifecycle exclusion. `internal/securefile` provides contained file operations.
