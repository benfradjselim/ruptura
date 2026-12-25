#!/usr/bin/env bash
# Creates a kind cluster that pulls every image itself. The images built from
# this commit are in no public registry: a local one serves them under their
# real names, and the nodes fetch all the others from the Internet.
#   scripts/kind-with-registry.sh <image>...
# KIND_WAIT is how long to wait for a ready cluster, 0s to return at once.
set -euo pipefail

registry=kind-registry
port=5001

docker run -d --restart=always -p "127.0.0.1:$port:5000" --name "$registry" registry:2 >/dev/null
for image in "$@"; do
  local_image="localhost:$port/${image#*/}"
  docker tag "$image" "$local_image"
  docker push -q "$local_image"
done

kind create cluster --wait "${KIND_WAIT:-3m}"
docker network connect kind "$registry"
for image in "$@"; do
  host="${image%%/*}"
  dir="/etc/containerd/certs.d/$host"
  docker exec kind-control-plane mkdir -p "$dir"
  docker exec -i kind-control-plane tee "$dir/hosts.toml" >/dev/null <<TOML
server = "https://${host/#docker.io/registry-1.docker.io}"

[host."http://$registry:5000"]
  capabilities = ["pull", "resolve"]
TOML
done

for image in "$@"; do
  if docker exec kind-control-plane crictl images | grep -q "${image%:*}"; then
    echo "FAIL: $image is already on the node" >&2
    exit 1
  fi
done
