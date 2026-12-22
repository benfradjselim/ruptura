#!/usr/bin/env bash
# Installs and removes Ruptura on the current cluster with the commands of
# site/docs/install.md only, and fails on anything left behind.
# Run it on a throwaway cluster: it deletes every RupturaInstance.
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
page="$repo_root/site/docs/install.md"
public_url="https://raw.githubusercontent.com/benfradjselim/ruptura/main"
out="${OUT_DIR:-$(mktemp -d)}"
install_target=600
report_target=1800
# The last release whose operator set a finalizer.
old_release="v8.10.0"

note() { printf '\n== %s\n' "$*"; }
fail() { echo "FAIL: $*" >&2; exit 1; }

# step runs the commands under a heading; the manifest is the one of this
# commit, which main serves after the merge.
step() {
  note "doc: $1"
  local commands
  commands="$("$repo_root/scripts/doc-blocks.sh" "$page" "$1")"
  ${step_timeout:+timeout "$step_timeout"} bash -euo pipefail -c "${commands//"$public_url"/"$repo_root"}"
}

# inventory lists every object of the cluster, without those Kubernetes renews
# by itself.
inventory() {
  local kinds
  kinds="$(kubectl api-resources --verbs=list -o name |
    grep -Ev '^(events|leases|componentstatuses|endpoints|endpointslices|pods|nodes|csinodes|controllerrevisions|replicasets)(\.|$)|metrics' |
    paste -sd, -)"
  kubectl get "$kinds" --all-namespaces --ignore-not-found \
    -o jsonpath='{range .items[*]}{.kind}{" "}{.metadata.namespace}{"/"}{.metadata.name}{"\n"}{end}' |
    sort -u
}

# show_owners prints who owns the objects of the instance, to explain a leftover.
show_owners() {
  kubectl -n ruptura get deployments,services,secrets,serviceaccounts,persistentvolumeclaims,roles,rolebindings --ignore-not-found \
    -o jsonpath='{range .items[*]}{.kind}{"/"}{.metadata.name}{" owners="}{.metadata.ownerReferences[*].kind}{" "}{.metadata.ownerReferences[*].uid}{"\n"}{end}'
}

# expect_clean waits until the cluster is back to its inventory of before the
# install, the namespace of the user apart.
expect_clean() {
  local left
  for _ in $(seq 1 24); do
    inventory > "$out/after.txt"
    left="$(comm -13 "$out/before.txt" "$out/after.txt" |
      grep -Ev '^(Namespace /ruptura|ServiceAccount ruptura/default|ConfigMap ruptura/kube-root-ca.crt)$' || true)"
    [[ -z "$left" ]] && break
    sleep 5
  done
  if [[ -n "$left" ]]; then
    show_owners
    kubectl -n kube-system logs -l component=kube-controller-manager --tail=-1 | grep -i garbage | tail -40 || true
    fail "$1 left: $left"
  fi
  timeout 120 kubectl delete namespace ruptura || fail "$1: namespace ruptura stuck"
  echo "PASS: $1 leaves nothing"
}

delete_operator() {
  step_timeout=180 step "2. Delete the operator" || fail "$1"
}

expect_no_binding() {
  for _ in $(seq 1 18); do
    [[ -z "$(kubectl get clusterrolebindings -l app.kubernetes.io/managed-by=ruptura-operator -o name)" ]] && return
    sleep 5
  done
  fail "bindings left after the instance"
}

check_target() {
  echo "$1: $2 s (target: less than $3 s)" | tee -a "$out/times.txt"
  (("$2" < "$3")) || fail "$1 took $2 s"
}

test_first_install() {
  local start
  start=$(date +%s)
  step "1. Prometheus"
  inventory > "$out/before.txt"
  step "2. Operator"
  step "3. Instance"
  check_target "install, Prometheus included" $(($(date +%s) - start)) "$install_target"
  step "4. First report" | tee "$out/first-report.txt"
  check_target "first report, from the start" $(($(date +%s) - start)) "$report_target"
  grep -q '^# ' "$out/first-report.txt" || fail "the report is not readable"
}

test_uninstall() {
  step "1. Delete the instances"
  expect_no_binding
  delete_operator "deleting the operator is stuck"
  step "3. What stays"
  expect_clean "instance, then operator"
}

# test_shared_namespace removes one of two instances: the other keeps the
# ServiceAccount they share.
test_shared_namespace() {
  note "two instances in one namespace"
  kubectl -n ruptura get rupturainstance ruptura -o json |
    jq '{apiVersion, kind, metadata: {name: "second", namespace: "ruptura"}, spec}' | kubectl apply -f -
  kubectl -n ruptura wait rupturainstance/second --for=jsonpath='{.status.phase}'=Running --timeout=5m
  kubectl -n ruptura delete rupturainstance ruptura --timeout=60s
  sleep 45
  kubectl -n ruptura get serviceaccount ruptura-instance
  kubectl -n ruptura rollout restart deploy/second
  kubectl -n ruptura rollout status deploy/second --timeout=3m
}

test_reverse_order() {
  step "2. Operator"
  step "3. Instance"
  note "operator first, instance still there"
  delete_operator "deleting the operator first is stuck"
  expect_clean "operator first"
}

# test_leftovers makes Kubernetes keep the objects of a deleted instance, as it
# can when the operator is deleted right after an upgrade.
test_leftovers() {
  note "objects left after the operator"
  step "2. Operator"
  step "3. Instance"
  kubectl -n ruptura delete rupturainstance ruptura --cascade=orphan --timeout=60s
  delete_operator "deleting the operator is stuck"
  kubectl -n ruptura get deploy/ruptura pvc/ruptura-data
  step "Objects left after the operator"
  expect_clean "removing the leftovers by label"
}

# test_upgrade deletes the operator first, once Kubernetes has settled: right
# after an upgrade it sometimes misses the deletion, which the page says.
test_upgrade() {
  note "upgrade from $old_release"
  kubectl apply -f "https://raw.githubusercontent.com/benfradjselim/ruptura/$old_release/install/operator.yaml"
  kubectl -n ruptura-system rollout status deploy/ruptura-operator --timeout=5m
  step "3. Instance"
  local key
  key="$(kubectl -n ruptura get secret ruptura-api-key -o jsonpath='{.data.api-key}' | sha256sum)"
  step "2. Operator"
  for _ in $(seq 1 24); do
    [[ -z "$(kubectl -n ruptura get rupturainstance ruptura -o jsonpath='{.metadata.finalizers}')" ]] && break
    sleep 5
  done
  [[ -z "$(kubectl -n ruptura get rupturainstance ruptura -o jsonpath='{.metadata.finalizers}')" ]] || fail "finalizer kept after the upgrade"
  [[ "$key" == "$(kubectl -n ruptura get secret ruptura-api-key -o jsonpath='{.data.api-key}' | sha256sum)" ]] || fail "the upgrade changed the API key"
  kubectl -n ruptura get rupturainstance ruptura -o jsonpath='{.metadata.uid}{"\n"}'
  show_owners
  sleep 120
  delete_operator "deleting the operator after the upgrade is stuck"
  expect_clean "upgrade from $old_release, operator first"
}

test_first_install
test_uninstall
test_reverse_order
note "reinstall"
step "2. Operator"
step "3. Instance"
step "4. First report" > /dev/null
test_shared_namespace
test_uninstall
test_leftovers
test_upgrade
note "all passed"
cat "$out/times.txt"
