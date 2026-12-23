#!/usr/bin/env bash
# Installs Ruptura with one documented method, waits for its first report,
# removes it with the commands of the "Uninstall" section of that method, and
# compares every object with the list made before the install. Then it installs
# again on the kept volume, removes everything, and does the same after installs
# that failed or were stopped.
#   scripts/test-uninstall-method.sh <method> <published|commit>
# Methods: operator helm manifest compose operatorhub disconnected
# Run it on a throwaway cluster or machine: it deletes every RupturaInstance.
set -euo pipefail
export LC_ALL=C

# shellcheck source=scripts/lib/install-methods.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/install-methods.sh"
# shellcheck source=scripts/lib/inventory.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/inventory.sh"

page="$docs/site/docs/install.md"
disconnected_page="$docs/site/docs/install-disconnected.md"
node=kind-control-plane
install_result="-" uninstall_result="-" left_result="-" reinstall_result="-"
first_report="" volume_created=""

record() {
  local code=$? result=OK cause=""
  if ((code != 0)); then
    result=BROKEN
    cause="$(cat "$work/cause" 2>/dev/null || echo "exit $code, see the log")"
  fi
  stop_forwards
  note "RESULT | $method | install $install_result | uninstall $uninstall_result | left $left_result | reinstall $reinstall_result | $result | $cause"
  if [[ -n "${GITHUB_STEP_SUMMARY:-}" ]]; then
    printf '| Method | Version | Install | Uninstall | Left | Reinstall | Result |\n|---|---|---|---|---|---|---|\n| %s | %s | %s | %s | %s | %s | %s %s |\n' \
      "$method" "$version" "$install_result" "$uninstall_result" "$left_result" "$reinstall_result" "$result" "${cause//|//}" >> "$GITHUB_STEP_SUMMARY"
  fi
  exit "$code"
}

# in_page prints the command of a page that starts with some words, written
# inside a sentence or a table.
in_page() { grep -oPm1 "\`\\K$2[^\`]*(?=\`)" "$1" || fail "$1 has no command \"$2\""; }

# --- what must stay --------------------------------------------------------

# kept lists what the page says stays after the uninstall.
kept() {
  local namespace=ruptura-system claim=ruptura-data
  case "$method" in
    compose)
      printf '%s\n' "build cache" "folder ruptura" "image ruptura-ruptura-ui:latest" "image ruptura-ruptura:latest" "volume ruptura_ruptura-data"
      return ;;
    operator | operatorhub) namespace=ruptura-demo claim=shop-data ;;
  esac
  printf '%s\n' "Namespace /$namespace" "ServiceAccount $namespace/default" "ConfigMap $namespace/kube-root-ca.crt" \
    "PersistentVolumeClaim $namespace/$claim" "PersistentVolume of $namespace/$claim"
}

# expect_left waits until the difference with the list of before the install is
# exactly the lines of standard input.
expect_left() {
  local what="$1" line
  sort -u | sed '/^$/d' > "$work/expected"
  for _ in $(seq 1 24); do
    if inventory > "$work/after"; then
      comm -13 "$work/before" "$work/after" > "$work/left"
      comm -23 "$work/before" "$work/after" > "$work/gone"
      if cmp -s "$work/left" "$work/expected" && [[ ! -s "$work/gone" ]]; then
        echo "PASS: $what: left as the page says: $(paste -sd, "$work/left")"
        return
      fi
    fi
    sleep 5
  done
  echo "left and not in the page:"
  comm -23 "$work/left" "$work/expected" | tee "$work/extra" | while read -r line; do echo "$line"; explain "$line"; done
  echo "in the page and not left:"
  comm -13 "$work/left" "$work/expected"
  echo "there before the install and deleted:"
  cat "$work/gone"
  fail "$what: left: $(paste -sd, "$work/extra"); missing: $(comm -13 "$work/left" "$work/expected" | cat - "$work/gone" | paste -sd, -)"
}

# --- reports ---------------------------------------------------------------

# wait_report waits for a report made after a time. The demo of docker compose
# makes no audit report: there, the engine must announce failures.
wait_report() {
  local after="$1" path=audit/report
  # shellcheck disable=SC2016
  local condition='(.generatedAt | sub("\\..*Z"; "Z") | fromdate) >= $after'
  if [[ "$method" == compose ]]; then path=failures condition='[.. | objects | select(has("workload"))] | length > 0'; fi
  for _ in $(seq 1 120); do
    if curl -sf -m 10 -H "Authorization: Bearer $engine_key" "$engine_url/api/v2/$path" -o "$work/report.json" &&
      jq -e --argjson after "$after" "$condition" "$work/report.json" >/dev/null; then
      echo "PASS: report: $(jq -r '"\(.id? // "failures of the demo") \(.generatedAt? // "")"' "$work/report.json" 2>/dev/null || echo "failures of the demo")"
      return
    fi
    sleep 5
  done
  head -c 2000 "$work/report.json" 2>/dev/null || true
  fail "no report after 600 s"
}

# stored_report checks that the engine still has the first report.
stored_report() {
  expect_status 200 "stored report $first_report" -H "Authorization: Bearer $engine_key" "$engine_url/api/v2/audit/reports/$first_report"
}

volume_date() { docker volume inspect ruptura_ruptura-data --format '{{.CreatedAt}}'; }

# keep_track remembers what proves later that the history was kept.
keep_track() {
  if [[ "$method" == compose ]]; then volume_created="$(volume_date)"; return; fi
  first_report="$(jq -r .id "$work/report.json")"
  stored_report
}

expect_history() {
  if [[ "$method" != compose ]]; then stored_report; return; fi
  [[ "$(volume_date)" == "$volume_created" ]] || fail "the volume was created again"
  echo "PASS: same volume, created $volume_created"
}

# --- uninstall, with the commands of the pages -----------------------------

# delete_instances accepts the one error the page explains: no instance yet.
delete_instances() {
  local commands
  commands="$(blocks "$1" "$2")"
  note "commands"
  echo "$commands"
  timeout 300 bash -euo pipefail -c "$commands" 2> "$work/errors" && return
  cat "$work/errors" >&2
  grep -q "the server doesn't have a resource type \"rupturainstance" "$work/errors" || fail "the instances are not deleted: $(tail -1 "$work/errors")"
}

run_in_clone() {
  local commands
  commands="$(blocks "$page" "$1")"
  note "commands"
  echo "$commands"
  (cd "$work/ruptura" && bash -euo pipefail -c "$commands") || fail "\"$1\" fails"
}

stop_compose() {
  pkill -INT -f 'compose up' || true
  for _ in $(seq 1 60); do
    pgrep -f 'compose up' >/dev/null || return 0
    sleep 1
  done
  fail "docker compose does not stop on Ctrl-C"
}

uninstall_operator() {
  delete_instances "$page" "1. Delete the instances"
  run "$(blocks "$page" "2. Delete the operator")"
}

uninstall_helm() { run "$(blocks "$page" "Helm: keep the history")"; }

uninstall_manifest() { run "$(blocks "$page" "Engine manifest: keep the history")"; }

uninstall_operatorhub() {
  delete_instances "$page" "OperatorHub: delete the instances"
  run "$(blocks "$page" "OperatorHub: delete the operator")"
  run "$(blocks "$page" "OperatorHub: delete what OLM leaves")"
}

uninstall_disconnected() {
  local operator
  operator="$(blocks "$disconnected_page" "Disconnected: delete the operator")"
  [[ "${operator//oc /kubectl }" == "$(blocks "$page" "Keep a volume in ruptura-system")" ]] || fail "the two pages give different commands"
  delete_instances "$disconnected_page" "Disconnected: delete the instance"
  run "$operator"
}

uninstall_compose() {
  stop_compose
  run_in_clone "docker compose: keep the history"
}

# remove_kept deletes what stayed, with the commands of the page.
remove_kept() {
  local claim namespace
  case "$method" in
    operator | operatorhub)
      claim="$(in_page "$page" "kubectl -n <namespace> delete pvc")"
      namespace="$(in_page "$page" "kubectl delete namespace <namespace>")"
      claim="${claim//<namespace>/ruptura-demo}"
      if [[ -n "${1:-}" ]]; then run "${claim//<name>/shop}"; fi
      run "${namespace//<namespace>/ruptura-demo}" ;;
    disconnected) run "$(in_page "$disconnected_page" "oc delete namespace ruptura-system")" ;;
    helm) run "$(blocks "$page" "Helm: remove everything")" ;;
    manifest) run "$(blocks "$page" "Engine manifest: remove everything")" ;;
    compose)
      run_in_clone "docker compose: remove everything"
      run "$(in_page "$page" "docker builder prune")" ;;
  esac
}

# --- installs that fail or stop --------------------------------------------

# first_documents prints the first documents of a manifest.
first_documents() {
  awk -v max="$2" 'BEGIN {RS = "\n---\n"} /(^|\n)kind:/ && ++count <= max {print "---"; print}' "$1"
}

after_failed_install() {
  local what="$1"
  note "uninstall after: $what"
  case "$method" in
    operator) uninstall_operator ;;
    operatorhub) uninstall_operatorhub ;;
    disconnected) uninstall_disconnected ;;
  esac
  case "$method" in
    operator | operatorhub)
      if kubectl get namespace ruptura-demo >/dev/null 2>&1; then remove_kept; fi ;;
    disconnected)
      if kubectl get namespace ruptura-system >/dev/null 2>&1; then remove_kept; fi ;;
    *) remove_kept ;;
  esac
  if [[ "$method" != compose ]]; then kubectl uncordon "$node" >/dev/null; fi
  expect_left "$what" < /dev/null
}

partial_manifest() {
  local file="$1" count
  shift
  for count in "$@"; do
    note "install stopped after $count objects"
    first_documents "$file" "$count" | tee "$work/partial.yaml" | grep '^kind:'
    kubectl apply -f "$work/partial.yaml"
    after_failed_install "install stopped after $count objects"
  done
}

create_instance() {
  kubectl create namespace ruptura-demo
  blocks "$page" "With the operator" yaml | kubectl apply -f -
}

failed_operator() {
  partial_manifest "$docs/install/operator.yaml" 1 3
  note "no node for the operator"
  kubectl cordon "$node"
  kubectl apply -f "$docs/install/operator.yaml"
  create_instance
  after_failed_install "operator that never starts"
  note "no node for the engine"
  kubectl apply -f "$docs/install/operator.yaml"
  wait_ready ruptura-system ruptura-operator
  kubectl cordon "$node"
  create_instance
  timeout 120 bash -c 'until kubectl -n ruptura-demo get deploy/shop >/dev/null 2>&1; do sleep 1; done' || fail "no Deployment for the engine"
  after_failed_install "engine that never starts"
}

failed_disconnected() {
  note "no node for the operator"
  kubectl cordon "$node"
  kubectl apply -f "$docs/install/operator.yaml"
  kubectl apply -f "$work/instance.yaml"
  after_failed_install "operator that never starts"
}

failed_manifest() {
  partial_manifest "$docs/install/ruptura.yaml" 1 8
  note "no node for the engine"
  kubectl cordon "$node"
  kubectl apply -f "$docs/install/ruptura.yaml"
  sleep 10
  after_failed_install "engine that never starts"
}

helm_command() { of_version "$(blocks "$page" "Kubernetes, with Helm")"; }

failed_helm() {
  local installer
  note "helm killed during the install"
  (cd "$work" && exec setsid bash -c "$(helm_command)") &
  installer=$!
  timeout 120 bash -c 'until kubectl -n ruptura-system get secret sh.helm.release.v1.ruptura.v1 >/dev/null 2>&1; do sleep 0.1; done' || fail "helm did not start"
  pkill -KILL -x helm || true
  wait "$installer" || true
  helm -n ruptura-system status ruptura | sed -n '/^STATUS/p'
  after_failed_install "helm killed during the install"
  note "no node for the engine"
  kubectl cordon "$node"
  run "$(blocks "$page" "Kubernetes, with Helm")"
  after_failed_install "engine that never starts"
}

# generated_key covers the Secret the chart creates when it is given no key.
generated_key() {
  note "install without apiKey"
  run "$(blocks "$page" "Kubernetes, with Helm" | sed '/--set apiKey=/d')"
  check_cluster ruptura-system ruptura 80 ruptura-secret
  stop_forwards
  uninstall_helm
  kept | expect_left "uninstall of an install without apiKey"
  run "$(in_page "$page" "kubectl -n ruptura-system delete pvc/ruptura-data")"
  kept | grep -v '^PersistentVolume' | expect_left "claim deleted without the namespace"
  remove_kept
  expect_left "install without apiKey" < /dev/null
}

failed_operatorhub() {
  note "Subscription deleted at once"
  kubectl create -f https://operatorhub.io/install/ruptura-operator.yaml
  after_failed_install "Subscription deleted at once"
  note "no node for the operator"
  kubectl cordon "$node"
  kubectl create -f https://operatorhub.io/install/ruptura-operator.yaml
  sleep 90
  kubectl -n operators get subscriptions,installplans,csv
  after_failed_install "operator that never starts"
}

start_compose() {
  (cd "$work" && exec bash -c "$(of_version "$(blocks "$page" "Locally")")") > "$work/compose.log" 2>&1 &
}

failed_compose() {
  local holder
  note "docker compose stopped during the build"
  start_compose
  sleep 20
  stop_compose
  after_failed_install "docker compose stopped during the build"
  note "port 8080 already used"
  python3 -m http.server 8080 --bind 127.0.0.1 >/dev/null 2>&1 &
  holder=$!
  start_compose
  wait $! && fail "docker compose starts although its port is used"
  tail -3 "$work/compose.log"
  kill "$holder"
  after_failed_install "port 8080 already used"
}

# --- the test --------------------------------------------------------------

prepare() {
  case "$method" in
    helm) install_prometheus ;;
    operatorhub) test_operatorhub() { subscribe; } ;;
  esac
  if [[ "$method" != compose ]]; then
    kubectl -n kube-system rollout status deploy/coredns --timeout=180s
    kubectl -n local-path-storage rollout status deploy/local-path-provisioner --timeout=180s
  fi
  inventory > "$work/before"
  note "before the install: $(wc -l < "$work/before") objects"
}

uninstall() {
  local start=$SECONDS
  uninstall_result=BROKEN
  stop_forwards
  "uninstall_$method"
  kept | expect_left "$1"
  uninstall_result="OK, $((SECONDS - start)) s"
}

main() {
  local start
  prepare
  install_result=BROKEN start=$(date +%s)
  "test_$method"
  wait_report "$start"
  install_result="OK, first report after $(($(date +%s) - start)) s"
  keep_track
  uninstall "uninstall"

  if [[ "$method" == compose ]]; then rm -rf "$work/ruptura"; fi
  reinstall_result=BROKEN start=$(date +%s)
  "test_$method"
  wait_report "$start"
  expect_history
  reinstall_result="OK, new report after $(($(date +%s) - start)) s, history kept"

  uninstall "second uninstall"
  left_result=BROKEN
  remove_kept claim
  expect_left "everything removed" < /dev/null
  if [[ "$method" == helm ]]; then generated_key; fi
  "failed_$method"
  left_result="volume and what the page lists; nothing once deleted, nor after a failed install"
}

case "$method" in
  operator | helm | manifest | compose | operatorhub | disconnected) ;;
  *) fail "unknown method $method" ;;
esac
trap record EXIT
main
