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

# expect_claims checks that the claims of the deleted instances are still there,
# then removes them with the command of the page.
expect_claims() {
  local command name
  command="$(grep -oP '`\Kkubectl -n <namespace> delete pvc <name>-data(?=`)' "$page")" || fail "the page does not say how to delete the claim"
  for name in "$@"; do
    [[ "$(kubectl -n ruptura get "pvc/$name-data" -o jsonpath='{.status.phase}')" == Bound ]] || fail "the claim of $name is not kept"
    command="${command//<namespace>/ruptura}"
    bash -euo pipefail -c "timeout 120 ${command//<name>/$name}" || fail "the claim of $name cannot be deleted"
  done
  echo "PASS: volume claims kept, then deleted with the command of the page"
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

uninstall() {
  step "1. Delete the instances"
  expect_no_binding
  delete_operator "deleting the operator is stuck"
}

test_uninstall() {
  uninstall
  expect_claims "$@"
  step "3. What stays"
  expect_clean "instance, then operator"
}

claim_uid() { kubectl -n ruptura get pvc/ruptura-data -o jsonpath='{.metadata.uid}'; }

# test_kept_volume removes Ruptura, then installs it again on the claim that
# stayed: the first report comes at once and knows the former ones.
test_kept_volume() {
  note "reinstall on the kept volume"
  local before
  before="$(claim_uid)"
  uninstall
  step "2. Operator"
  step "3. Instance"
  [[ "$(claim_uid)" == "$before" ]] || fail "the new instance does not use the kept claim"
  step_timeout=600 step "4. First report" | tee "$out/kept-volume-report.txt" || fail "no first report on the kept volume"
  grep -Eq 'still open [1-9]' "$out/kept-volume-report.txt" || fail "the history of the kept volume is lost"
  echo "PASS: the new instance uses the kept volume"
}

# test_delete_claim asks for the claim to go with its instance.
test_delete_claim() {
  note "storage.onDelete: Delete"
  step "2. Operator"
  step "3. Instance"
  kubectl -n ruptura patch rupturainstance ruptura --type merge -p '{"spec":{"storage":{"onDelete":"Delete"}}}'
  sleep 60
  uninstall
  expect_clean "storage.onDelete: Delete"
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
  expect_claims ruptura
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
  expect_claims ruptura
  expect_clean "upgrade from $old_release, operator first"
}

test_first_install
test_kept_volume
test_uninstall ruptura
test_delete_claim
test_reverse_order
note "reinstall"
step "2. Operator"
step "3. Instance"
step "4. First report" > /dev/null
test_shared_namespace
test_uninstall ruptura second
test_leftovers
test_upgrade
note "all passed"
cat "$out/times.txt"
