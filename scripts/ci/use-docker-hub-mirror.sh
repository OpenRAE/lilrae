#!/usr/bin/env bash
# Pull Docker Hub images through Google's Docker Hub mirror on a CI runner.
#
# The runner sends its own Docker Hub credential with each Docker Hub pull.
# When Docker Hub refuses that credential, every image pull fails. The
# mirror needs no credential. The daemon uses Docker Hub only when the
# mirror does not have an image. Each base image is pinned by digest, so
# the mirror cannot change the content.
set -euo pipefail

mirror=https://mirror.gcr.io
config=/etc/docker/daemon.json

current='{}'
if sudo test -s "$config"; then
    current=$(sudo cat "$config")
fi
jq --arg mirror "$mirror" \
    '."registry-mirrors" = ([$mirror] + ((."registry-mirrors" // []) - [$mirror]))' \
    <<<"$current" | sudo tee "$config" >/dev/null
sudo systemctl restart docker

docker info --format '{{json .RegistryConfig.Mirrors}}' |
    jq -e --arg mirror "$mirror" 'any(.[]; startswith($mirror))' >/dev/null
echo "Docker Hub pulls use $mirror"
