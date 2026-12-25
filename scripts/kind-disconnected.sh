#!/usr/bin/env bash
# Creates a kind cluster that cannot reach the Internet, next to a registry that
# mirrors the images listed in a page of the docs, and no other.
#   scripts/kind-disconnected.sh <page.md> <image>...
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
page="$1"
shift
mirrored=()
for image in "$@"; do
  if grep -qF "| \`${image%:*}\` |" "$page"; then
    mirrored+=("$image")
  else
    echo "not in $page, so not mirrored: $image"
  fi
done
"$repo_root/scripts/kind-with-registry.sh" "${mirrored[@]}"

bridge="br-$(docker network inspect kind --format '{{.Id}}' | cut -c1-12)"
sudo iptables -I DOCKER-USER -i "$bridge" ! -o "$bridge" -j DROP
if docker exec kind-control-plane curl -sS -m 10 -o /dev/null https://ghcr.io/v2/; then
  echo "FAIL: the cluster still reaches the Internet" >&2
  exit 1
fi
echo "PASS: the cluster does not reach the Internet"
