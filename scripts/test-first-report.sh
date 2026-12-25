#!/usr/bin/env bash
# Checks what the first page says against what kubectl shows, on a new cluster
# with the commands of site/docs/install.md.
#   scripts/test-first-report.sh healthy   nothing wrong for 15 minutes, then
#                                          one workload broken on purpose, then
#                                          the same cluster at the other scopes
#   scripts/test-first-report.sh startup   a report taken while the cluster
#                                          starts, then one after a restart of
#                                          the node, once its pods are ready
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
page="$repo_root/site/docs/install.md"
public_url="https://raw.githubusercontent.com/benfradjselim/ruptura/main"
out="${OUT_DIR:-$(mktemp -d)}"
settle=900
broken="shop/cart"

note() { printf '\n== %s\n' "$*"; }
fail() { echo "FAIL: $*" >&2; exit 1; }

# step runs the commands under a heading, with the manifest of this commit.
step() {
  local commands
  commands="$("$repo_root/scripts/doc-blocks.sh" "$page" "$1")"
  bash -euo pipefail -c "${commands//"$public_url"/"$repo_root"}"
}

# fetch saves the current report of the engine as <name>.json and <name>.md.
fetch() {
  local key forward status=0
  key="$(kubectl -n ruptura get secret ruptura-api-key -o jsonpath='{.data.api-key}' 2>/dev/null | base64 -d)" || return 1
  kubectl -n ruptura port-forward svc/ruptura 18080:8080 >/dev/null 2>&1 &
  forward=$!
  sleep 3
  curl -sf -m 10 -H "Authorization: Bearer $key" http://localhost:18080/api/v2/audit/report -o "$out/$1.json" &&
    curl -sf -m 10 -H "Authorization: Bearer $key" http://localhost:18080/api/v2/audit/report.md -o "$out/$1.md" || status=1
  kill "$forward" 2>/dev/null || true
  wait "$forward" 2>/dev/null || true
  return "$status"
}

# wait_report waits for a report made after a time that meets a jq condition.
wait_report() {
  local name="$1" after="$2" seconds="$3" condition="${4:-true}" end
  end=$(($(date +%s) + seconds))
  while (($(date +%s) < end)); do
    if fetch "$name" &&
      jq -e --argjson after "$after" "(.generatedAt | sub(\"\\\\..*Z\"; \"Z\") | fromdate) >= \$after and ($condition)" "$out/$name.json" >/dev/null; then
      kubectl get pods -A -o wide > "$out/$name-pods.txt"
      note "$name"
      sed '/^# Technical detail/,$d' "$out/$name.md"
      return
    fi
    sleep 5
  done
  kubectl get pods -A
  fail "no report \"$name\" after $seconds s"
}

failing() { jq -r '[.ongoing[]?, .ruptura.ongoing[]?] | .[] | "\(.workload // .target) \(.card)"' "$out/$1.json"; }

expect_no_failure() {
  local found
  found="$(failing "$1")"
  [[ -z "$found" ]] || { cat "$out/$1-pods.txt"; fail "$1: failures on a cluster where nothing is broken: $found"; }
  echo "PASS: $1: 0 failures"
}

# pods_of lists the pods of a workload named as the report names it.
pods_of() {
  kubectl -n "${1%%/*}" get pods -o json | jq --arg name "${1#*/}" \
    '[.items[]? | select(.metadata.name | test("^" + $name + "(-[a-z0-9]+){0,2}$"))]'
}

# is_true asks kubectl whether a finding of the report is true.
is_true() {
  local id="$1" target="$2"
  case "$id" in
    W1) pods_of "$target" | jq -e 'any(.[]; .status.phase == "Running" and any(.spec.containers[]; .resources.limits.memory == null))' ;;
    NS2) [[ -z "$(kubectl -n "$target" get limitranges -o name)" ]] ;;
    N2) kubectl describe node "$target" | awk '/^Allocated resources/ {on = 1} on && $1 == "memory" {gsub(/[(%)]/, "", $5); exit !($5 > 100)}' ;;
    C1) [[ "$(kubectl -n "${target%%/*}" get pdb "${target#*/}" -o jsonpath='{.status.disruptionsAllowed}')" == 0 ]] ;;
    *) return 1 ;;
  esac >/dev/null
}

# check_findings compares each finding, risk, incident and unread thing of a
# report with kubectl.
check_findings() {
  local wrong=0 id target restarts
  note "$1: each finding against kubectl"
  while read -r id target; do
    if is_true "$id" "$target"; then echo "true   $id $target"; else echo "FALSE  $id $target"; wrong=1; fi
  done < <(jq -r '[.findings[]?, .risks[]?, .ruptura.findings[]?, .ruptura.risks[]?, .platform.items[]?] | .[] | "\(.id) \(.target)"' "$out/$1.json" | sort -u)
  while read -r target; do
    restarts="$(pods_of "$target" | jq '[.[].status.containerStatuses[]?.restartCount] | add // 0')"
    if ((restarts > 0)); then echo "true   incident $target, $restarts restarts"; else echo "FALSE  incident $target"; wrong=1; fi
  done < <(jq -r '[.incidents.items[]?, .ruptura.incidents[]?] | .[].workload' "$out/$1.json" | sort -u)
  if jq -e '.coverage.notSeen | any(.what == "kube_resourcequota")' "$out/$1.json" >/dev/null; then
    if [[ -n "$(kubectl get resourcequota -A -o name)" ]]; then echo "true   quotas without a measure"; else echo "FALSE  no quota to measure"; wrong=1; fi
  fi
  ((wrong == 0)) || fail "$1: kubectl does not confirm every finding"
}

show_pulls() {
  note "images pulled by the node"
  kubectl get events -A -o json | jq -r '.items[]? | select(.reason == "Pulled") | .message' | grep -i 'successfully pulled' | sort -u || true
}

test_healthy() {
  local start installed
  start=$(date +%s)
  for title in "1. Prometheus" "2. Operator" "3. Instance"; do step "$title"; done
  installed=$(date +%s)
  echo "install, Prometheus and downloads included: $((installed - start)) s" | tee "$out/times.txt"
  step "4. First report" > "$out/first.md"
  echo "first report, from the start: $(($(date +%s) - start)) s" | tee -a "$out/times.txt"
  show_pulls | tee "$out/pulls.txt"
  sleep "$settle"
  wait_report healthy $((installed + settle)) 1200
  expect_no_failure healthy
  check_findings healthy | tee "$out/healthy-findings.txt"
  [[ "$(jq -r .firstPage.state "$out/healthy.json")" == healthy ]] || fail "a healthy cluster is not called healthy"
  echo "PASS: healthy 15 minutes after the install"
}

test_broken() {
  kubectl create namespace "${broken%%/*}"
  kubectl -n "${broken%%/*}" create deployment "${broken#*/}" --image=busybox:1.36 -- tail /dev/zero
  kubectl -n "${broken%%/*}" set resources deployment "${broken#*/}" --limits=memory=32Mi
  wait_report broken "$(date +%s)" 2400 "any(.ongoing[]?; .workload == \"$broken\")"
  [[ "$(jq -r '.firstPage.actions[0].target' "$out/broken.json")" == "$broken" ]] || fail "$broken is not first"
  [[ "$(failing broken | cut -d' ' -f1 | sort -u)" == "$broken" ]] || fail "$broken is not the only failure: $(failing broken)"
  check_findings broken | tee "$out/broken-findings.txt"
  echo "PASS: $broken is first and the only failure"
}

set_scope() {
  kubectl -n ruptura patch rupturainstance ruptura --type merge -p "{\"spec\":{\"level\":{\"scope\":\"$1\"}}}"
}

# levels lists the levels of every entry of a report.
levels() { jq -r '[.ongoing[]?, .risks[]?, .findings[]?, .ruptura.ongoing[]?, .ruptura.risks[]?, .ruptura.findings[]?] | .[].level' "$out/$1.json" | sort -u; }

test_scopes() {
  local scope unwanted changed
  [[ "$(jq -r .coverage.scope "$out/broken.json")" == cluster ]] || fail "the default scope is not cluster"
  for scope in namespace node; do
    changed=$(date +%s)
    set_scope "$scope"
    wait_report "$scope" "$changed" 900 ".coverage.scope == \"$scope\" and any(.ongoing[]?; .workload == \"$broken\")"
    unwanted='^(node|cluster)$'
    [[ "$scope" == namespace ]] || unwanted='^(namespace|cluster)$'
    if levels "$scope" | grep -E "$unwanted"; then fail "the $scope report goes beyond its scope"; fi
    echo "PASS: the $scope report stays in its scope"
  done
}

# test_no_report checks that the workload scope says why there is no report,
# keeps the old reports and makes no new one.
test_no_report() {
  local before end
  set_scope workload
  end=$(($(date +%s) + 300))
  until fetch workload && jq -e .message "$out/workload.json" >/dev/null; do
    (($(date +%s) < end)) || fail "no message at workload scope"
    sleep 5
  done
  note "workload"
  jq -r .message "$out/workload.json"
  before="$(kubectl -n ruptura get rupturareports -o name | sort)"
  [[ -n "$before" ]] || fail "the reports made before are gone"
  sleep 180
  [[ "$(kubectl -n ruptura get rupturareports -o name | sort)" == "$before" ]] || fail "a report was made at workload scope"
  kubectl -n ruptura get rupturareports
  echo "PASS: no new report at workload scope, the old ones are still there"
}

# all_ready is true once every pod is ready since a time: right after a restart
# of the node, the API still shows the state from before.
all_ready() {
  kubectl get pods -A -o json 2>/dev/null | jq -e --argjson since "$1" '(.items | length > 0) and all(.items[];
    any(.status.conditions[]?; .type == "Ready" and .status == "True") and
    all(.status.containerStatuses[]?; (.state.running.startedAt // "1970-01-01T00:00:00Z" | fromdate) >= $since))' >/dev/null
}

# show_crashes prints how the containers that ended with an error did so.
show_crashes() {
  local ns pod container restarts
  note "containers that ended with an error"
  while read -r ns pod container restarts; do
    echo "$ns/$pod $container, $restarts restarts"
    kubectl -n "$ns" logs "$pod" -c "$container" --previous --tail=5 || true
  done < <(kubectl get pods -A -o json | jq -r '.items[] | .metadata as $m | .status.containerStatuses[]? | select((.lastState.terminated.exitCode // 0) != 0) | "\($m.namespace) \($m.name) \(.name) \(.restartCount)"')
}

# test_node_restart restarts the node, waits for its pods, then restarts the
# engine for a new report at once: the back-off events are still recent then.
test_node_restart() {
  local restarted end ready
  restarted=$(date +%s)
  note "restart of the node"
  docker restart kind-control-plane
  end=$((restarted + 900))
  until all_ready "$restarted"; do
    (($(date +%s) < end)) || { kubectl get pods -A; fail "pods not ready 900 s after the restart of the node"; }
    sleep 5
  done
  ready=$(date +%s)
  echo "all pods ready $((ready - restarted)) s after the restart"
  note "back-off events since the restart"
  kubectl get events -A -o json | jq -r --argjson since "$restarted" '.items[]? | select(.reason == "BackOff" and ((.lastTimestamp // .eventTime // "1970-01-01T00:00:00Z" | sub("\\..*Z"; "Z") | fromdate) >= $since)) | "\(.lastTimestamp // .eventTime) \(.involvedObject.namespace)/\(.involvedObject.name) \(.message)"'
  show_crashes
  kubectl -n ruptura delete pod -l app.kubernetes.io/name=ruptura --wait=true
  wait_report node-restart "$ready" 900
  expect_no_failure node-restart
}

test_startup() {
  note "cluster at the install"
  kubectl get nodes,pods -A | tee "$out/startup-before.txt"
  step "1. Prometheus" > "$out/prometheus.log" 2>&1 &
  step "2. Operator"
  step "3. Instance"
  wait_report startup 0 900
  expect_no_failure startup
  wait
  test_node_restart
}

case "${1:-}" in
  healthy) test_healthy; test_broken; test_scopes; test_no_report ;;
  startup) test_startup ;;
  *) fail "usage: $0 healthy|startup" ;;
esac
note "all passed"
