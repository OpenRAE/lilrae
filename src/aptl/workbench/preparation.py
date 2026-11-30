"""Guest management enrollment and refresh, independent of VM construction."""

from __future__ import annotations

from datetime import UTC, datetime
from pathlib import Path
from typing import Literal

from pydantic import BaseModel, ConfigDict, Field

from aptl.backends.raes_evidence_acquisition import load_active_transcript_authorities
from aptl.backends.raes_profiles import normalized_identifier_aliases
from aptl.utils.atomic_write import write_file_atomic
from aptl.core.config import AptlConfig, load_config
from aptl.core.mcp_policy import McpRunAdmission, configured_server_ids
from aptl.core.deployment.docker_compose import DockerComposeBackend
from aptl.core.scenario_bundle import PackIdentity, env_pack_bundle
from aptl.validation.curated_live_proof import ExpectedMatrix, expected_bundle_matrix
from aptl.workbench.access import (
    CallerGrant,
    Identifier,
    SeatAccessRecord,
    SeatEndpoint,
)
from aptl.workbench.dispatch import key_fingerprint, restricted_key, sshd_policy
from aptl.workbench.guest_binding import (
    ApplianceAccessPaths,
    GuestDispatchBinding,
    observe_guest,
    observe_guest_containers,
    read_private_binding,
    read_management_bytes,
    verify_guest_observation,
)
from aptl.workbench.profiles import WorkbenchConfigurationError


class EnrolledKey(BaseModel):
    """An operator-admitted public key and its expiring role assignment."""

    model_config = ConfigDict(extra="forbid", frozen=True)
    grant_id: Identifier
    public_key: str
    profile: Literal["red", "blue"]
    expires_at: datetime


class TransportPreparation(BaseModel):
    """Operator inputs; contains no private key or model-provider credential."""

    model_config = ConfigDict(extra="forbid", frozen=True)
    owner_id: Identifier
    seat_id: Identifier
    instance_id: Identifier
    generation: int = Field(strict=True, ge=1)
    run_id: str = Field(pattern=r"^(?:[a-f0-9]{32}|run_[0-9]{8}T[0-9]{6}Z)$")
    guest_endpoint: SeatEndpoint
    outer_endpoint: SeatEndpoint
    project_dir: Path
    management_home: Path
    docker_socket: Path = Path("/var/run/docker.sock")
    node_executable: Path
    aptl_executable: Path
    host_key: Path
    host_public_key: Path
    username: str
    keys: tuple[EnrolledKey, ...] = Field(min_length=1, max_length=16)
    delivery: Literal["rootful-integration", "appliance"]
    appliance: ApplianceAccessPaths | None = None


def verify_full_inventory(matrix: ExpectedMatrix, containers: dict[str, str]) -> None:
    """Require every expected service in the observed native inventory."""
    observed = set().union(
        *(set(normalized_identifier_aliases(name)) for name in containers)
    )
    if not matrix.service_aliases or any(
        not (set(aliases) & observed) for aliases in matrix.service_aliases.values()
    ):
        raise WorkbenchConfigurationError(
            "full TechVault workload inventory is incomplete"
        )


def load_run_admission(project: Path, run_id: str) -> McpRunAdmission | None:
    """Read the private MCP admission bound to this run and its MCP configuration.

    An absent record returns ``None``. A record of another run, or one whose
    servers differ from the run's ``.mcp.json`` selection, is refused.
    """
    selection_path = project / ".aptl" / "mcp-admission.json"
    if not selection_path.exists():
        return None
    admission = McpRunAdmission.model_validate_json(
        read_management_bytes(selection_path)
    )
    if admission.run_id != run_id or admission.server_ids != configured_server_ids(
        project, run_id
    ):
        raise WorkbenchConfigurationError("guest MCP admission belongs to another run")
    return admission


def _transport_inventory(
    project: Path, config: AptlConfig, run_id: str, containers: dict[str, str]
) -> tuple[PackIdentity, tuple[str, ...]]:
    """Validate the admitted workload and server selection for guest enrollment."""
    server_ids = configured_server_ids(project, run_id)
    admission = load_run_admission(project, run_id)
    if admission is not None:
        observed = set().union(
            *(set(normalized_identifier_aliases(name)) for name in containers)
        )
        if not admission.container_aliases or any(
            not (set(aliases) & observed) for aliases in admission.container_aliases
        ):
            raise WorkbenchConfigurationError(
                "admitted workload inventory is incomplete"
            )
        pack_identity = admission.pack
    else:
        bundle = env_pack_bundle(
            project / ".aptl" / "transport-pack", config.scenario.identity
        )
        verify_full_inventory(
            expected_bundle_matrix(project, config, bundle), containers
        )
        pack_identity = bundle.pack_identity
    if pack_identity is None:
        raise WorkbenchConfigurationError("guest scenario identity is unavailable")
    return pack_identity, server_ids


def prepare_guest_transport(
    request: TransportPreparation, output: Path
) -> GuestDispatchBinding:
    """Publish forced-key policy and discovery for the live admitted deployment."""
    if not output.is_absolute() or output.exists():
        raise WorkbenchConfigurationError(
            "transport output must be a new absolute directory"
        )
    project = request.project_dir.resolve(strict=True)
    config = load_config(project / "aptl.json")
    if (
        config.scenario.source != "env-pack"
        or config.deployment.provider != "docker-compose"
    ):
        raise WorkbenchConfigurationError(
            "host MCP requires an acquired local full lab"
        )
    backend = DockerComposeBackend(
        project,
        config.deployment.project_name,
        docker_socket_path=request.docker_socket,
    )
    if not backend.bind_local_docker_socket().success:
        raise WorkbenchConfigurationError("guest Docker binding failed")
    containers = observe_guest_containers(backend)
    pack_identity, server_ids = _transport_inventory(
        project, config, request.run_id, containers
    )
    authorities = tuple(
        authority
        for authority in load_active_transcript_authorities(project)
        if authority.get("run_id") == request.run_id
    )
    if len(authorities) != 1:
        raise WorkbenchConfigurationError(
            "the current run's live capture authority is required"
        )
    now = datetime.now(UTC)
    record = SeatAccessRecord(
        schema_version="aptl.seat-access/v1",
        owner_id=request.owner_id,
        seat_id=request.seat_id,
        instance_id=request.instance_id,
        generation=request.generation,
        guest_boot_id=Path("/proc/sys/kernel/random/boot_id").read_text().strip(),
        guest_daemon_id=backend._docker_daemon_id,
        guest_project=backend.project_name,
        container_ids=containers,
        scenario_pack=pack_identity,
        guest_endpoint=request.guest_endpoint,
        outer_endpoint=request.outer_endpoint,
        host_key_fingerprint=key_fingerprint(request.host_public_key.read_text()),
        observed_at=now,
        lifecycle_state="ready",
        mcp_server_ids=server_ids,
    )
    grants = _enrolled_grants(request, now)
    binding = GuestDispatchBinding(
        schema_version="aptl.mcp-dispatch/v1",
        access=record,
        grants=tuple(grants),
        project_dir=project,
        node_executable=request.node_executable,
        management_home=request.management_home,
        docker_socket=request.docker_socket,
        run_id=request.run_id,
        delivery=request.delivery,
        appliance=request.appliance,
    )
    verify_guest_observation(record, observe_guest(binding), run_id=binding.run_id)
    _write_transport_files(output, request, binding)
    return binding


def refresh_access(binding_path: Path, output: Path) -> SeatAccessRecord:
    """Refresh discovery without widening a grant or changing an instance."""
    binding = read_private_binding(binding_path)
    verify_guest_observation(
        binding.access, observe_guest(binding), run_id=binding.run_id
    )
    record = binding.access.model_copy(update={"observed_at": datetime.now(UTC)})
    write_file_atomic(
        output,
        (record.model_dump_json() + "\n").encode(),
        mode=0o600,
        verify_mode=True,
        make_parents=True,
    )
    return record


def revoke_grant(binding_path: Path, grant_id: str) -> None:
    """Revoke the live authority; dispatchers re-read it during active calls."""
    import fcntl
    import os

    lock = binding_path.with_suffix(".mutation.lock")
    descriptor = os.open(lock, os.O_CREAT | os.O_RDWR | os.O_NOFOLLOW, 0o600)
    try:
        fcntl.flock(descriptor, fcntl.LOCK_EX)
        _revoke_locked(binding_path, grant_id)
    finally:
        os.close(descriptor)


def _revoke_locked(binding_path: Path, grant_id: str) -> None:
    """Persist grant revocation while holding the mutation lock."""
    binding = read_private_binding(binding_path)
    if grant_id not in {grant.grant_id for grant in binding.grants}:
        raise WorkbenchConfigurationError("unknown transport grant")
    grants = tuple(
        grant.model_copy(update={"revoked": True})
        if grant.grant_id == grant_id
        else grant
        for grant in binding.grants
    )
    updated = binding.model_copy(update={"grants": grants})
    write_file_atomic(
        binding_path,
        (updated.model_dump_json() + "\n").encode(),
        mode=0o600,
        verify_mode=True,
        make_parents=True,
    )


def _enrolled_grants(
    request: TransportPreparation, now: datetime
) -> tuple[CallerGrant, ...]:
    """Require unique caller keys and grant IDs with bounded expiry."""
    grants = []
    fingerprints = set()
    for key in request.keys:
        fingerprint = key_fingerprint(key.public_key)
        if (
            fingerprint in fingerprints
            or key.expires_at.tzinfo is None
            or not 0 < (key.expires_at - now).total_seconds() <= 86400
        ):
            raise WorkbenchConfigurationError(
                "caller keys must be unique and expire within 24 hours"
            )
        fingerprints.add(fingerprint)
        grants.append(
            CallerGrant(
                schema_version="aptl.mcp-grant/v1",
                grant_id=key.grant_id,
                owner_id=request.owner_id,
                seat_id=request.seat_id,
                instance_id=request.instance_id,
                generation=request.generation,
                public_key_fingerprint=fingerprint,
                profile=key.profile,
                expires_at=key.expires_at,
                revoked=False,
            )
        )
    if len({grant.grant_id for grant in grants}) != len(grants):
        raise WorkbenchConfigurationError("grant IDs must be unique")
    return tuple(grants)


def _write_transport_files(
    output: Path, request: TransportPreparation, binding: GuestDispatchBinding
) -> None:
    """Publish private discovery and forced-key SSH policy for the admitted guest."""
    record, grants = binding.access, binding.grants
    keys = "".join(
        restricted_key(
            public_key=key.public_key,
            executable=request.aptl_executable,
            binding=output / "binding.json",
            grant_id=key.grant_id,
        )
        for key in request.keys
    )
    policy = sshd_policy(
        port=request.guest_endpoint.port,
        address=request.guest_endpoint.address,
        username=request.username,
        host_key=request.host_key,
        authorized_keys=output / "authorized_keys",
    )
    output.mkdir(mode=0o700)
    for name, content in {
        "binding.json": binding.model_dump_json(),
        "access.json": record.model_dump_json(),
        "authorized_keys": keys,
        "sshd_config": policy,
        **{grant.grant_id + ".grant.json": grant.model_dump_json() for grant in grants},
    }.items():
        write_file_atomic(
            output / name,
            (content + "\n").encode(),
            mode=0o600,
            verify_mode=True,
            make_parents=True,
        )
