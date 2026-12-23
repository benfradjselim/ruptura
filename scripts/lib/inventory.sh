# Lists what exists on a cluster or in Docker, to compare before an install and
# after an uninstall.
# shellcheck shell=bash

# cluster_inventory prints every object of the cluster, one per line, without
# those Kubernetes renews by itself. A volume is named after its claim.
cluster_inventory() {
  local kinds
  kinds="$(kubectl api-resources --verbs=list -o name |
    grep -Ev '^(events|componentstatuses|endpoints|endpointslices|nodes|csinodes|controllerrevisions|certificatesigningrequests|packagemanifests)(\.|$)|metrics' |
    sort -u | paste -sd, -)" || return 1
  kubectl get "$kinds" --all-namespaces --ignore-not-found -o json > "$work/objects.json" || return 1
  jq -r '.items[]
    | select((.kind | IN("Pod", "ReplicaSet", "Lease")) and
        ((.metadata.namespace // "") | IN("kube-system", "kube-node-lease", "olm", "monitoring")) | not)
    | if .kind == "PersistentVolume" then "\(.kind) of \(.spec.claimRef.namespace)/\(.spec.claimRef.name)"
      else "\(.kind) \(.metadata.namespace // "")/\(.metadata.name)" end' "$work/objects.json" | sort -u
}

# compose_inventory prints the containers, networks, volumes and images of
# Docker, and whether it has a build cache.
compose_inventory() {
  {
    docker ps -a --format 'container {{.Names}}'
    docker network ls --format 'network {{.Name}}'
    docker volume ls --format 'volume {{.Name}}'
    docker image ls -a --format 'image {{.Repository}}:{{.Tag}}'
    docker system df --format '{{.Type}} {{.TotalCount}}' | awk '/^Build Cache/ && $3 > 0 {print "build cache"}'
    if [[ -e "$work/ruptura" ]]; then echo "folder ruptura"; fi
  } | sort -u
}

inventory() { if [[ "$method" == compose ]]; then compose_inventory; else cluster_inventory; fi; }

# explain says what holds an object of the inventory.
explain() {
  [[ "$method" != compose ]] || return 0
  jq -r --arg line "$1" '.items[] | select("\(.kind) \(.metadata.namespace // "")/\(.metadata.name)" == $line)
    | "   deleted: \(.metadata.deletionTimestamp // "no"), finalizers: \(.metadata.finalizers // [] | join(",")), owners: \([.metadata.ownerReferences[]? | "\(.kind)/\(.name)"] | join(",")), labels: \(.metadata.labels // {} | tojson)"' "$work/objects.json"
}
