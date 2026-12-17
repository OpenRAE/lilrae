# APTL backend substrate for nodes that require Node.js 22 and systemd-managed
# services.  The product/runtime state remains materialized from the admitted
# scenario; this image supplies only the selected language + init/SSH substrate.
# The backend selects it for a node declaring `nodejs` version 22, so the Node
# major is part of its contract: Dependabot refreshes the digest but never the
# major (issue #1193). The slim variant omits the full buildpack toolchain
# (desktop, media, and kernel-header packages) this substrate never uses.
# Resolve the offline npm cache inputs with the APTL runtime closure. APTL and
# RAES require Python >=3.14,<3.15. Debian 13 does not package it, so this build
# stage uses the official Python 3.14 image on the same Debian release and
# hands over only the verified lockfiles and their identity (issue #1407).
FROM python:3.14-slim@sha256:9aaa474097d094040649f2162a627c0049b408f52138d980916788d80f04802f AS npm-cache-input
COPY requirements/runtime.txt /tmp/aptl-runtime-requirements.txt
COPY src/aptl /tmp/aptl-cache-src/aptl
COPY src/aptl_techvault /tmp/aptl-cache-src/aptl_techvault
RUN set -eu; \
    install -d /opt/aptl; \
    python3 -m pip install --no-deps --require-hashes \
        --target /tmp/aptl-cache-deps -r /tmp/aptl-runtime-requirements.txt; \
    PYTHONPATH=/tmp/aptl-cache-src:/tmp/aptl-cache-deps \
        python3 -m aptl_techvault.build_cache \
        > /opt/aptl/npm-cache-input-identity.json

FROM node:22.24.0-trixie-slim@sha256:8aab0e10f343ab58893adc2250a47ec2bd1d3bf0d255e2d971a3045abbaea4e1
RUN test "$(node --version)" = "v22.23.5" \
    && apt-get update && DEBIAN_FRONTEND=noninteractive apt-get upgrade -y \
    && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
        systemd systemd-sysv dbus gnupg openssh-server ca-certificates \
        iputils-ping nmap python3 python3-pip curl wget dnsutils netcat-openbsd \
        smbclient ldap-utils sqlmap hydra python3-impacket \
    && rm -f /etc/ssh/ssh_host_*_key /etc/ssh/ssh_host_*_key.pub /etc/ssl/private/ssl-cert-snakeoil.key /etc/ssl/certs/ssl-cert-snakeoil.pem \
    && apt-get clean \
    && find /var/lib/apt/lists -mindepth 1 -delete
# Node 22 ships npm 10, whose bundled dependencies carry fixed advisories.
# Replace it with npm 11 (which supports Node >=22.9) from the registry
# tarball, verified against its published sha512 integrity (issue #1193).
# Also drop the unused yarn and corepack tooling (this substrate uses npm only)
# so their bundled dependencies cannot fail the image vulnerability scan.
ARG NPM_VERSION=11.21.3
ARG NPM_SHA512=e427fe8c4f9772d6e11ffce338ea970be8adcbb79e73f4e4938425dfcb5feb0fb586da76c183c7984e1cd51d44b370d8db6ec0735e3e48bae5609c2406271b4e
RUN set -eu; \
    curl -fsSL "https://registry.npmjs.org/npm/-/npm-${NPM_VERSION}.tgz" -o /tmp/npm.tgz; \
    echo "${NPM_SHA512}  /tmp/npm.tgz" | sha512sum -c -; \
    rm -rf /usr/local/lib/node_modules/npm; \
    mkdir /usr/local/lib/node_modules/npm; \
    tar -xzf /tmp/npm.tgz -C /usr/local/lib/node_modules/npm --strip-components=1; \
    rm /tmp/npm.tgz; \
    rm -rf /opt/yarn-* /usr/local/bin/yarn /usr/local/bin/yarnpkg \
        /usr/local/lib/node_modules/corepack /usr/local/bin/corepack; \
    test "$(npm --version)" = "${NPM_VERSION}"
# npm 11.21.3 bundles the fixed releases of postcss-selector-parser (7.1.6),
# ip-address (10.7.5), undici (6.29.1), and semver (7.8.6).
# Use tar -m for replacements: npm archives share a fixed timestamp, and
# BuildKit can omit a same-size replacement from the layer if its mtime is
# unchanged.
# npm (through 12.2.3) bundles glob 13.0.6 and minimatch 10.2.5, below the
# fixes for CVE-2026-118773 (glob 14.0.2) and CVE-2026-118764 (minimatch
# 11.0.1). npm calls only the API that the new majors keep: minimatch(),
# minimatch.match(), Minimatch#match, and glob(). Replace both, update
# path-scurry and brace-expansion, which only they use, and add the new
# minimatch dependency. Each tarball is integrity-pinned.
ARG GLOB_MATCH_VERSION=1.1.0
ARG GLOB_MATCH_SHA512=18f9bf0dbbe4e512e68519f15c86bb9d3a4ad31b65e04d308f432c96cb8d889d45211394fb6fbd960502fdd805ec4cb84025a17c4b20c6294c44c09d1cf7c37f
ARG BRACE_EXPANSION_VERSION=5.0.12
ARG BRACE_EXPANSION_SHA512=628bd0debce168b308ac38cd0cc90d4b4d6d79af77aa11211b9c72f1febe47497e770dca8bee6c0a822823de368ae2d94c75a881692d830543854d3d88d12299
ARG MINIMATCH_VERSION=11.0.13
ARG MINIMATCH_SHA512=4d67009649a1da8c273691891f8efa4070083e0e0e39ffeda7546c192eb1b2f75cf719ab851bc898e65a9aa4eb716eb3db67bf0c0b8c9c6c063d2d25a0813cf3
ARG PATH_SCURRY_VERSION=3.0.0
ARG PATH_SCURRY_SHA512=d694db42a1f5c08c0c8bf7a5790e657854d30a4cc5b0f7205cd8f0380f181865bf5b8fe41d3dddb2c13b67a347fb3baa34b3b3381d2e683eb5ca5edc01c56182
ARG GLOB_VERSION=14.0.9
ARG GLOB_SHA512=6ffe969e9e3861a0d612382c51db8f78eab65ffd7f66f851a523b0288e7e4290ad2ca1a90b274c5ee4037268aa14e568b133a823e83bbd7c19ae6a73f5b53d2f
# npm (through 12.2.3) bundles tar 7.5.22. Tar 7.5.24 fixes CVE-2026-140242
# with the same dependencies and API.
ARG TAR_VERSION=7.5.24
ARG TAR_SHA512=b68fcec6e0a4e4379538d7238ce0d3eda7a846ae4d20f3e57cf734b4d30bfb02e59dfeaee41709cfded4ba4bf7a53de3ce8ae416151ebf296402206bf99995db
RUN set -eu; \
    patch_bundle() { \
        package="$1"; version="$2"; digest="$3"; \
        curl -fsSL "https://registry.npmjs.org/${package}/-/${package##*/}-${version}.tgz" -o /tmp/npm-dependency.tgz; \
        echo "${digest}  /tmp/npm-dependency.tgz" | sha512sum -c -; \
        target="/usr/local/lib/node_modules/npm/node_modules/${package}"; \
        rm -rf "$target"; mkdir -p "$target"; \
        tar -xmzf /tmp/npm-dependency.tgz -C "$target" --strip-components=1; \
        rm /tmp/npm-dependency.tgz; \
        test "$(node -p "require('$target/package.json').version")" = "$version"; \
        node -e "require('$target')"; \
    }; \
    patch_bundle @isaacs/nonrecursive-glob-match "${GLOB_MATCH_VERSION}" "${GLOB_MATCH_SHA512}"; \
    patch_bundle brace-expansion "${BRACE_EXPANSION_VERSION}" "${BRACE_EXPANSION_SHA512}"; \
    patch_bundle minimatch "${MINIMATCH_VERSION}" "${MINIMATCH_SHA512}"; \
    patch_bundle path-scurry "${PATH_SCURRY_VERSION}" "${PATH_SCURRY_SHA512}"; \
    patch_bundle glob "${GLOB_VERSION}" "${GLOB_SHA512}"; \
    patch_bundle tar "${TAR_VERSION}" "${TAR_SHA512}"; \
    test "$(npm --version)" = "${NPM_VERSION}"
# This image's offline cache is an APTL-owned build integration. Resolve the
# exact compatible pack through the normal acquisition/artifact validators;
# retain dependency cache + identity evidence, never a second runtime source.
COPY requirements/runtime.txt /opt/aptl/runtime-requirements.txt
COPY --from=npm-cache-input /opt/aptl/npm-source /opt/aptl/npm-source
COPY --from=npm-cache-input /opt/aptl/npm-cache-input-identity.json \
    /opt/aptl/npm-cache-input-identity.json
ENV npm_config_cache=/opt/aptl/npm-cache
RUN set -eu; \
    for project in aptl-mcp-common mcp-indexer mcp-network \
        mcp-red mcp-reverse mcp-soar mcp-threatintel mcp-wazuh; do \
        npm --prefix "/opt/aptl/npm-source/$project" ci \
            --include=dev --ignore-scripts --no-audit --no-fund; \
    done; \
    rm -rf /opt/aptl/npm-source
# Ship no private keys; each container generates its own at boot (issue #1193).
COPY containers/_host-identity /tmp/aptl-host-identity
RUN sh /tmp/aptl-host-identity/install.sh && rm -rf /tmp/aptl-host-identity

STOPSIGNAL SIGRTMIN+3
CMD ["/sbin/init"]
