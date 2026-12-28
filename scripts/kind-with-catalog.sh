#!/usr/bin/env bash
# Creates a kind cluster like kind-with-registry.sh, with OLM and a catalog that
# holds the operator bundle of this commit only, under the name operatorhub.io
# uses. The public Subscription then installs this commit, before operatorhub.io
# has it.
#   scripts/kind-with-catalog.sh <image>...
# It replaces OLM's own catalog on the cluster: use a throwaway one.
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
work="$(mktemp -d)"
# opm does not run as root.
chmod 755 "$work"
opm="quay.io/operator-framework/opm:v1.74.0"
bundle_image="quay.io/ruptura-test/ruptura-operator-bundle:commit"
catalog_image="quay.io/ruptura-test/catalog:commit"
olm_version="v0.46.0"

# The catalog has one version, so this one replaces none.
cp -r "$repo_root/bundle" "$work/bundle"
csv="$work/bundle/manifests/ruptura-operator.clusterserviceversion.yaml"
sed -i '/^  replaces:/d' "$csv"
name="$(awk '/^  name:/ {print $2; exit}' "$csv")"
docker build -q -t "$bundle_image" "$work/bundle"

mkdir -p "$work/catalog/configs/ruptura-operator"
docker run --rm -v "$work/bundle:/bundle:ro" "$opm" render /bundle -o json |
  jq --arg image "$bundle_image" '.image = $image' > "$work/bundle.json"
jq -n --arg name "$name" '
  {schema: "olm.package", name: "ruptura-operator", defaultChannel: "stable"},
  {schema: "olm.channel", package: "ruptura-operator", name: "stable", entries: [{name: $name}]}' |
  cat - "$work/bundle.json" > "$work/catalog/configs/ruptura-operator/catalog.json"
cat > "$work/catalog/Dockerfile" <<DOCKERFILE
FROM $opm
COPY configs /configs
RUN ["/bin/opm", "serve", "/configs", "--cache-dir=/tmp/cache", "--cache-only"]
ENTRYPOINT ["/bin/opm"]
CMD ["serve", "/configs", "--cache-dir=/tmp/cache"]
DOCKERFILE
docker build -q -t "$catalog_image" "$work/catalog"

"$repo_root/scripts/kind-with-registry.sh" "$@" "$bundle_image" "$catalog_image"

curl -fsSL "https://github.com/operator-framework/operator-lifecycle-manager/releases/download/$olm_version/install.sh" -o "$work/olm.sh"
bash "$work/olm.sh" "$olm_version"
kubectl -n olm patch catalogsource operatorhubio-catalog --type merge -p "{\"spec\":{\"image\":\"$catalog_image\"}}"
for _ in $(seq 1 60); do
  if kubectl get packagemanifests -o json | jq -e --arg name "$name" 'any(.items[]?; .metadata.name == "ruptura-operator" and any(.status.channels[]; .currentCSV == $name))' >/dev/null; then
    echo "PASS: the catalog serves $name"
    exit 0
  fi
  sleep 5
done
kubectl -n olm get pods,catalogsources -o wide
echo "FAIL: the catalog does not serve $name" >&2
exit 1
