"""Config file credential rendering.

Renders credentialized service configuration from the checked-in
``config/`` baseline files into the project's ignored ``.aptl/config/``
state tree. The checked-in source files are never written — they are
source-owned templates (see ADR-028: Runtime-Rendered Service Config).
``lilrae lab start`` mounts the rendered copies into the containers.

The render functions own construction of both their canonical
project-relative *source* path and *output* path, and validate
containment against the resolved project root before any I/O — on both
ends. Symlinks under either canonical location pointing outside the
project are rejected. ADR-007's "Security Guardrail: Project-Rooted
Credential Writes" (issue #266) still applies; ADR-028 only changes
*where* the credentialized result is written (the ignored ``.aptl/``
state tree instead of back over ``config/``).
"""

import re
from collections.abc import Callable
from pathlib import Path
from xml.sax.saxutils import escape as xml_escape

from aptl.utils.atomic_write import write_file_atomic
from aptl.utils.file_modes import FileModeError, enforce_mode
from aptl.utils.logging import get_logger

log = get_logger("credentials")

# Matches: password: "anything" (with optional surrounding whitespace)
_PASSWORD_PATTERN = re.compile(r'(password:\s*)"[^"]*"')
_DASHBOARD_USERNAME_MARKER = 'username: "__APTL_API_USERNAME__"'

# Matches: <key>anything</key> (used only within pre-extracted <cluster> blocks)
_KEY_PATTERN = re.compile(r"<key>[^<]*</key>")

# Canonical project-relative source templates (checked in, never written).
_DASHBOARD_SOURCE_RELPATH = Path("config/wazuh_dashboard/wazuh.yml")
_MANAGER_SOURCE_RELPATH = Path("config/wazuh_cluster/wazuh_manager.conf")

# Canonical project-relative rendered outputs (under the ignored .aptl/
# state tree). docker-compose.yml mounts exactly these paths; keep the
# two in sync.
RENDERED_DASHBOARD_RELPATH = Path(".aptl/config/wazuh_dashboard/wazuh.yml")
RENDERED_MANAGER_RELPATH = Path(".aptl/config/wazuh_cluster/wazuh_manager.conf")

# Root of the rendered-config tree.
_RENDERED_CONFIG_ROOT = Path(".aptl/config")

# Host-side permissions. The directory is owner-only (``0o700``) — that
# is the real access control for local users, since nobody but the owner
# can traverse into it. The files themselves are ``0o644`` deliberately:
# each is bind-mounted into a container whose process may run under a UID
# that does not match the host UID that ran ``lilrae lab start`` (the Wazuh
# Dashboard image runs as a non-root user), so an owner-only file would
# leave the container unable to read its own config. ``0o644`` under a
# ``0o700`` parent is still unreadable by other local users, and ``.aptl/``
# is gitignored, so the credential never reaches the repo. (ADR-028's
# ``0o600`` ideal is relaxed here for exactly this bind-mount-readability
# reason.)
_DIR_MODE = 0o700
_FILE_MODE = 0o644


class PathContainmentError(ValueError):
    """Raised when a resolved config path escapes the project root.

    Subclasses :class:`ValueError` for backward compatibility — every
    historical caller that does ``except ValueError`` keeps working —
    but lets policy code (e.g. ``_step_sync_credentials``) match on
    the narrow type so unrelated parsing/validation ``ValueError``\\ s
    are not misclassified as security guardrail breaches.
    """


class CredentialRenderError(ValueError):
    """Raised when a credential template cannot be rendered safely.

    The most important case: a substitution that matched **zero** times.
    Since the rendered file is a mandatory Compose bind-mount source
    (ADR-028), silently emitting a verbatim copy would let the lab start
    with the placeholder/stale credential baked into the template. A
    zero-match render is therefore an error, not a warning.

    Subclasses :class:`ValueError` (not :class:`PathContainmentError`) so
    ``_step_sync_credentials`` reports it as a generic render failure
    rather than a security-guardrail breach — both abort lab start.
    """


def _resolve_within_project(
    project_dir: Path,
    relative_path: Path,
) -> Path:
    """Resolve ``project_dir / relative_path`` and assert containment.

    Both sides are resolved (symlinks followed) before the
    ``is_relative_to`` check so a symlink under the canonical relative
    location cannot escape the project root.

    Used for the *input* template, where a symlink that still resolves
    inside the project is acceptable. Generated outputs use the stricter
    :func:`_canonical_generated_path`.

    Raises:
        PathContainmentError: if the resolved target is not contained
            under the resolved project root.
    """
    project_root = project_dir.resolve()
    target = (project_dir / relative_path).resolve()
    if not target.is_relative_to(project_root):
        raise PathContainmentError(
            f"Resolved config path {target} escapes project root"
            f" {project_root}; refusing to read or write."
        )
    return target


def _canonical_generated_path(
    project_dir: Path,
    output_relpath: Path,
) -> Path:
    """Return ``<project_root>/<output_relpath>``, rejecting symlinked chains.

    Unlike :func:`_resolve_within_project` — which accepts any path that
    *resolves* inside the project root — a generated credential artifact
    must sit at exactly the literal expected location with **no symlink
    rewriting anywhere in the chain**. A symlink at e.g. ``.aptl/config``
    pointing at ``.`` or at a tracked file would otherwise pass a plain
    containment check (the target is still inside the project) and let
    the renderer write the live credential straight back into a
    checked-in file — exactly the exposure ADR-028 removes. So the
    resolved path must equal the literal expectation.

    Raises:
        PathContainmentError: if resolving the path changes it (a
            symlink in the chain) or it escapes the project root.
    """
    project_root = project_dir.resolve()
    expected = project_root / output_relpath
    actual = (project_dir / output_relpath).resolve()
    if actual != expected:
        raise PathContainmentError(
            f"Generated output {(project_dir / output_relpath)} resolves to "
            f"{actual}, not the expected {expected}; refusing to render "
            "through a symlinked path component."
        )
    return expected


def _mode_error(exc: FileModeError, kind: str) -> CredentialRenderError:
    """Translate a mode failure into the rendered-config error message."""

    if exc.effective is None:
        return CredentialRenderError(
            f"Could not set required mode {oct(exc.required)} on rendered-config "
            f"{kind} {exc.path}: {exc.__cause__}"
        )
    return CredentialRenderError(
        f"Rendered-config {kind} {exc.path} retained mode {oct(exc.effective)}, "
        f"required {oct(exc.required)} (filesystem may not honour POSIX modes); "
        "refusing to render credentials here"
    )


def ensure_rendered_dir(directory: Path) -> None:
    """Create *directory* (and parents) and enforce ``0o700`` on it.

    Parents are created with the OS default mode; *directory* itself is
    ``0o700`` (owner-only) — the real host-side access control for the
    credentialized files underneath, since no other local user can
    traverse into it, even though the files themselves are ``0o644`` so a
    container process can read them across a bind mount.

    The rendered-config tree's permissions are part of the artifact
    contract, not a best-effort diagnostic. So a ``chmod`` that errors, or
    that the filesystem silently ignores, fails the render rather than
    letting lab start succeed with wrong permissions. Off POSIX (where file
    modes are advisory) the chmod is best-effort and not verified.

    Raises:
        CredentialRenderError: on POSIX, if the mode cannot be enforced.
    """
    directory.mkdir(parents=True, exist_ok=True)
    try:
        enforce_mode(directory, _DIR_MODE)
    except FileModeError as exc:
        raise _mode_error(exc, "directory") from exc


def enforce_rendered_file_mode(path: Path) -> None:
    """Enforce the rendered-config file mode on an existing *path*.

    Raises:
        CredentialRenderError: on POSIX, if the mode cannot be enforced.
    """
    try:
        enforce_mode(path, _FILE_MODE)
    except FileModeError as exc:
        raise _mode_error(exc, "file") from exc


def write_rendered_file(target: Path, content: str) -> None:
    """Write *content* to *target* atomically with mode ``_FILE_MODE``.

    The caller has containment-checked *target*'s parent directory. The
    staged file cannot be redirected by a planted file or symlink (see
    :mod:`aptl.utils.atomic_write`), so a reader never sees a partially
    written credential file. The ``_FILE_MODE`` (``0o644``) mode lets the
    container process read the file across its bind mount; the ``0o700``
    parent directory is what keeps other local users out.

    Raises:
        CredentialRenderError: on POSIX, if the mode cannot be enforced.
    """
    try:
        write_file_atomic(
            target, content.encode("utf-8"), mode=_FILE_MODE, verify_mode=True
        )
    except FileModeError as exc:
        raise _mode_error(exc, "file") from exc


def _render_secure(
    project_dir: Path,
    source_relpath: Path,
    output_relpath: Path,
    transform: Callable[[str], str],
) -> Path:
    """Render a credentialized config file from a checked-in template.

    Reads ``project_dir / source_relpath`` (never written), applies
    *transform*, and writes the result to ``project_dir / output_relpath``
    under the ignored ``.aptl/config/`` tree with restrictive
    permissions and an atomic rename.

    The source template is containment-checked against the project root;
    the generated output is held to the stricter no-symlinked-chain rule
    (:func:`_canonical_generated_path`) so a symlink among
    ``.aptl/config/...`` cannot redirect the credential outside the
    project — or back into a tracked file.

    Args:
        project_dir: APTL project root.
        source_relpath: Project-relative path of the checked-in template.
        output_relpath: Project-relative path of the rendered output
            (must live under ``.aptl/config/``).
        transform: Maps the template's text to the rendered text; raises
            :class:`CredentialRenderError` if the substitution matched
            nothing.

    Returns:
        The path of the rendered output file.

    Raises:
        PathContainmentError: if the resolved source escapes the project
            root, or a generated path component is a symlink.
        CredentialRenderError: if the credential substitution matched
            zero times in the template.
        FileNotFoundError: if the source template does not exist.
    """
    source_path = _resolve_within_project(project_dir, source_relpath)
    if not source_path.exists():
        raise FileNotFoundError(f"Config template not found: {source_path}")

    rendered = transform(source_path.read_text(encoding="utf-8"))

    # Reject a symlinked generated path *before* we mkdir/chmod through
    # it (a symlink at .aptl/config or the output file could otherwise
    # redirect the chmod/write at a tracked file or outside the project).
    output_path = _canonical_generated_path(project_dir, output_relpath)
    ensure_rendered_dir(project_dir / _RENDERED_CONFIG_ROOT)
    ensure_rendered_dir(output_path.parent)
    # The mkdir calls above create real directories; re-verify so a
    # pre-existing component that was a symlink (and thus rejected) can't
    # have been re-introduced between the first check and the write.
    _canonical_generated_path(project_dir, output_relpath)

    write_rendered_file(output_path, rendered)
    return output_path


def _dashboard_transform(
    api_password: str, api_username: str | None = None
) -> Callable[[str], str]:
    """Build the scenario-credential substitutions for dashboard config."""
    # Escape characters that would break YAML double-quoted strings.
    safe_pw = api_password.replace("\\", "\\\\").replace('"', '\\"')

    def transform(content: str) -> str:
        """Substitute the dashboard password, failing on a zero-match."""
        new_content, count = _PASSWORD_PATTERN.subn(
            lambda m: f'{m.group(1)}"{safe_pw}"', content
        )
        if count == 0:
            raise CredentialRenderError(
                "No 'password: \"...\"' line found in the dashboard config "
                "template; refusing to render a copy with the template's "
                "placeholder/stale password"
            )
        if api_username is not None:
            safe_username = api_username.replace("\\", "\\\\").replace('"', '\\"')
            if _DASHBOARD_USERNAME_MARKER not in new_content:
                raise CredentialRenderError(
                    "No dashboard API username marker found; refusing to render "
                    "a copy with a stale username"
                )
            new_content = new_content.replace(
                _DASHBOARD_USERNAME_MARKER,
                f'username: "{safe_username}"',
                1,
            )
        log.info("Rendered %d password occurrence(s) in dashboard config", count)
        return new_content

    return transform


def _manager_transform(cluster_key: str) -> Callable[[str], str]:
    """Build the ``<cluster><key>...</key>`` substitution for the manager config.

    Finds ``<cluster>`` blocks by string search (O(n), no backtracking),
    then replaces ``<key>`` only within each block so non-cluster ``<key>``
    elements (e.g. ``<indexer><ssl><key>``) are left alone (#183).
    """
    safe_key = xml_escape(cluster_key)

    def transform(content: str) -> str:
        """Substitute ``<cluster><key>``, failing on a zero-match."""
        count = 0
        result: list[str] = []
        pos = 0
        while True:
            block_start = content.find("<cluster>", pos)
            if block_start == -1:
                result.append(content[pos:])
                break
            block_end = content.find("</cluster>", block_start)
            if block_end == -1:
                result.append(content[pos:])
                break
            block_end += len("</cluster>")
            result.append(content[pos:block_start])
            block = content[block_start:block_end]
            new_block, n = _KEY_PATTERN.subn(
                lambda _, _safe_key=safe_key: f"<key>{_safe_key}</key>", block
            )
            count += n
            result.append(new_block)
            pos = block_end

        new_content = "".join(result)
        if count == 0:
            raise CredentialRenderError(
                "No <cluster><key>...</key> element found in the manager "
                "config template; refusing to render a copy with the "
                "template's placeholder/stale cluster key"
            )
        log.info("Rendered %d cluster <key> occurrence(s) in manager config", count)
        return new_content

    return transform


def sync_dashboard_config(
    project_dir: Path, api_password: str, api_username: str | None = None
) -> Path:
    """Render Wazuh Dashboard config with admitted scenario API credentials.

    Reads the checked-in template at
    ``<project_dir>/config/wazuh_dashboard/wazuh.yml``, replaces the
    ``password: "..."`` value, and writes the result to
    ``<project_dir>/.aptl/config/wazuh_dashboard/wazuh.yml`` (the path
    ``docker-compose.yml`` mounts into the dashboard container). The
    checked-in template is never modified.

    Args:
        project_dir: APTL project root.
        api_password: The admitted scenario API password to inject.
        api_username: The admitted scenario API username to inject. The
            optional default preserves the narrow transformation helper API
            used by callers that provide their own source fixture.

    Returns:
        The path of the rendered output file.

    Raises:
        PathContainmentError: if the resolved source escapes the project
            root, or a generated path component is a symlink.
        CredentialRenderError: if the ``password: "..."`` line is absent
            from the template.
        FileNotFoundError: if the checked-in template does not exist.
    """
    return _render_secure(
        project_dir,
        _DASHBOARD_SOURCE_RELPATH,
        RENDERED_DASHBOARD_RELPATH,
        _dashboard_transform(api_password, api_username),
    )


def sync_manager_config(project_dir: Path, cluster_key: str) -> Path:
    """Render the Wazuh Manager config with the real cluster key.

    Reads the checked-in template at
    ``<project_dir>/config/wazuh_cluster/wazuh_manager.conf``, replaces
    the ``<key>...</key>`` elements inside ``<cluster>`` blocks, and
    writes the result to
    ``<project_dir>/.aptl/config/wazuh_cluster/wazuh_manager.conf`` (the
    path ``docker-compose.yml`` mounts into the manager container). The
    checked-in template is never modified.

    Args:
        project_dir: APTL project root.
        cluster_key: The real cluster key to inject.

    Returns:
        The path of the rendered output file.

    Raises:
        PathContainmentError: if the resolved source escapes the project
            root, or a generated path component is a symlink.
        CredentialRenderError: if no ``<cluster><key>`` element is present
            in the template.
        FileNotFoundError: if the checked-in template does not exist.
    """
    return _render_secure(
        project_dir,
        _MANAGER_SOURCE_RELPATH,
        RENDERED_MANAGER_RELPATH,
        _manager_transform(cluster_key),
    )
