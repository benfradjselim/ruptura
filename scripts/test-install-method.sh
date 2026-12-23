#!/usr/bin/env bash
# Runs one documented install method, with the commands of its page, on a new
# environment, and checks that Ruptura answers. It logs in to no registry.
#   scripts/test-install-method.sh <method> <published|commit>
# published  the commands as they are, with the public images and chart
# commit     the same commands, on the files of this commit
# DOCS_DIR is the checkout that holds the pages: the one of main for published.
# REPORT_ONLY=true records a broken method without failing.
# Methods: manifest operator operator-site helm helm-site compose operatorhub
#          disconnected
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
docs="$(cd "${DOCS_DIR:-$repo_root}" && pwd)"
method="${1:?usage: $0 <method> <published|commit>}"
version="${2:?usage: $0 <method> <published|commit>}"
work="$(mktemp -d)"
raw_url="https://raw.githubusercontent.com/benfradjselim/ruptura/main"
chart_url="oci://ghcr.io/benfradjselim/charts/ruptura"
clone_url="https://github.com/benfradjselim/ruptura"
site_url="https://getruptura.dev/"
olm_version="v0.46.0"
demo_key="ruptura-local-dev"

note() { printf '\n== %s\n' "$*"; }
fail() { echo "$*" > "$work/cause"; echo "FAIL: $*" >&2; exit 1; }
blocks() { "$repo_root/scripts/doc-blocks.sh" "$@"; }

# of_version turns the public addresses of a command into the files of this
# commit, which main serves after the release.
of_version() {
  local commands="$1"
  if [[ "$version" == commit ]]; then
    commands="${commands//"$raw_url"/"$repo_root"}"
    commands="${commands//"$chart_url"/"$repo_root/helm"}"
    commands="${commands//"$clone_url"/"$repo_root"}"
  fi
  printf '%s\n' "$commands"
}

# run runs the commands of a page in an empty directory.
run() {
  local commands
  [[ -n "$1" ]] || fail "no command found in the page"
  commands="$(of_version "$1")"
  note "commands"
  printf '%s\n' "$commands"
  if ! (cd "$work" && timeout 900 bash -euo pipefail -c "$commands") 2> "$work/errors"; then
    cat "$work/errors" >&2
    fail "the commands of the page fail: $(tail -1 "$work/errors")"
  fi
}

site_block() { curl -fsSL "$site_url" | "$repo_root/scripts/site-blocks.py" "$1"; }

# status prints the HTTP status of a local address, 000 without an answer.
status() { curl -s -m 10 -o /dev/null -w '%{http_code}' "$@" || true; }

expect_status() {
  local want="$1" what="$2" got
  shift 2
  for _ in $(seq 1 30); do
    got="$(status "$@")"
    [[ "$got" == "$want" ]] && { echo "PASS: $what: HTTP $got"; return; }
    sleep 2
  done
  fail "$what: HTTP $got, want $want"
}

wait_ready() {
  local namespace="$1" deployment="$2"
  timeout 420 bash -c "until kubectl -n $namespace get deploy/$deployment >/dev/null 2>&1; do sleep 2; done" ||
    fail "Deployment $deployment was never created"
  kubectl -n "$namespace" rollout status "deploy/$deployment" --timeout=420s || fail "$deployment does not start: $(why "$namespace")"
}

# why gives the reason Kubernetes shows for the containers that wait.
why() {
  kubectl -n "$1" get pods -o json |
    jq -r '[.items[] | .metadata.name as $pod | .status.containerStatuses[]?, .status.initContainerStatuses[]? | select(.state.waiting) | "\($pod): \(.state.waiting.reason) \(.state.waiting.message // "" | .[0:200])"] | unique | join("; ")'
}

check_engine() {
  local url="$1" key="$2"
  expect_status 200 "engine health" "$url/api/v2/health"
  expect_status 401 "request without a key" "$url/api/v2/inputs"
  expect_status 200 "request with the key" -H "Authorization: Bearer $key" "$url/api/v2/inputs"
}

# check_metrics waits until the engine reads something in Prometheus.
check_metrics() {
  local url="$1" key="$2"
  for _ in $(seq 1 60); do
    if curl -s -m 10 -H "Authorization: Bearer $key" "$url/api/v2/inputs" | tee "$work/inputs.json" |
      jq -e '[.. | objects | select(.available == true and (.targets // 0) > 0)] | length > 0' >/dev/null; then
      echo "PASS: the engine reads Prometheus"
      return
    fi
    sleep 5
  done
  cat "$work/inputs.json"
  fail "the engine reads nothing in the Prometheus of the page"
}

# check_cluster checks the engine and the console of one install.
#   check_cluster <namespace> <engine service> <port> <Secret> [console service] [port]
check_cluster() {
  local namespace="$1" engine="$2" port="$3" secret="$4" console="${5:-}" console_port="${6:-}" key
  wait_ready "$namespace" "$engine"
  key="$(kubectl -n "$namespace" get secret "$secret" -o jsonpath='{.data.api-key}' | base64 -d)" || fail "no API key"
  kubectl -n "$namespace" port-forward "svc/$engine" "18080:$port" >/dev/null &
  sleep 3
  check_engine http://localhost:18080 "$key"
  if [[ -n "$console" ]]; then
    wait_ready "$namespace" "$console"
    kubectl -n "$namespace" port-forward "svc/$console" "18081:$console_port" >/dev/null &
    sleep 3
    expect_status 200 "console" http://localhost:18081/
  fi
  if [[ -n "${with_prometheus:-}" ]]; then check_metrics http://localhost:18080 "$key"; fi
}

# apply_instance creates an instance from standard input and waits for Running.
apply_instance() {
  local namespace="$1" name="$2"
  kubectl create namespace "$namespace" --dry-run=client -o yaml | kubectl apply -f -
  kubectl apply -f - || fail "the instance of the page is refused"
  kubectl -n "$namespace" wait "rupturainstance/$name" --for=jsonpath='{.status.phase}'=Running --timeout=420s ||
    fail "the instance does not reach Running: $(kubectl -n "$namespace" get "rupturainstance/$name" -o jsonpath='{.status.message}')"
  check_cluster "$namespace" "$name" 8080 "$name-api-key" "$name-console" 8080
}

test_manifest() {
  run "$(grep -oP '^#   \Kkubectl .*' "$docs/install/ruptura.yaml" | grep -v ' logs ' | head -2)"
  check_cluster ruptura-system ruptura 80 ruptura-secret ruptura-ui 80
}

test_operator() {
  run "$(blocks "$docs/README.md" "OpenShift and Kubernetes, with the operator")"
  blocks "$docs/site/docs/install.md" "With the operator" yaml > "$work/shop.yaml"
  apply_instance ruptura-demo shop < "$work/shop.yaml"
}

test_operator_site() {
  local page
  page="$(site_block "oc apply")"
  run "$(sed '/^apiVersion:/,$d' <<< "$page")"
  sed -n '/^apiVersion:/,$p' <<< "$page" > "$work/instance.yaml"
  apply_instance ruptura-system ruptura < "$work/instance.yaml"
}

# test_helm also installs the Prometheus of the page, when the page has one, and
# then wants the engine to read it.
test_helm() {
  local page="$docs/site/docs/install.md"
  [[ "$(blocks "$page" "Kubernetes, with Helm")" == "$(blocks "$docs/README.md" "Engine only, with Helm")" ]] ||
    fail "README.md and install.md give different commands"
  if blocks "$page" "1. Prometheus" > "$work/prometheus.sh" 2>/dev/null; then
    run "$(cat "$work/prometheus.sh")"
    with_prometheus=yes
  fi
  run "$(blocks "$page" "Kubernetes, with Helm")"
  check_cluster ruptura-system ruptura 80 ruptura-secret ruptura-ui 80
}

test_helm_site() {
  local page
  page="$(site_block "helm install")"
  run "${page//<your-prometheus>/http://prometheus-server.monitoring.svc}"
  check_cluster ruptura-system ruptura 80 ruptura-secret
}

test_compose() {
  local commands
  commands="$(blocks "$docs/README.md" "Try it in 60 seconds")"
  [[ "$commands" == "$(blocks "$docs/site/docs/install.md" "Locally")" ]] || fail "README.md and install.md give different commands"
  commands="$(of_version "$commands")"
  note "commands"
  printf '%s\n' "$commands"
  (cd "$work" && exec bash -euo pipefail -c "$commands") > "$work/compose.log" 2>&1 &
  local compose=$!
  until [[ "$(status http://localhost:8080/api/v2/health)" == 200 ]]; do
    kill -0 "$compose" 2>/dev/null || { tail -30 "$work/compose.log"; fail "docker compose stopped: $(tail -1 "$work/compose.log")"; }
    ((SECONDS < 900)) || { tail -30 "$work/compose.log"; fail "no answer after 900 s"; }
    sleep 2
  done
  check_engine http://localhost:8080 "$demo_key"
  expect_status 200 "console" http://localhost:8081/
  expect_status 200 "sign in with the password of the page" -H 'Content-Type: application/json' \
    -d "{\"username\":\"admin\",\"password\":\"$demo_key\"}" http://localhost:8081/api/v2/auth/login
}

# test_operatorhub follows operatorhub.io, which serves its own version.
test_operatorhub() {
  curl -fsSL "https://github.com/operator-framework/operator-lifecycle-manager/releases/download/$olm_version/install.sh" -o "$work/olm.sh"
  bash "$work/olm.sh" "$olm_version" || fail "OLM does not install"
  run "kubectl create -f https://operatorhub.io/install/ruptura-operator.yaml"
  for _ in $(seq 1 120); do
    kubectl -n operators get csv -o jsonpath='{range .items[*]}{.metadata.name} {.status.phase}{"\n"}{end}' > "$work/csv"
    grep -q '^ruptura-operator.* Succeeded$' "$work/csv" && break
    sleep 5
  done
  cat "$work/csv"
  grep -q '^ruptura-operator.* Succeeded$' "$work/csv" || fail "the operator is not installed after 600 s: $(cat "$work/csv")"
  blocks "$docs/site/docs/install.md" "With the operator" yaml > "$work/shop.yaml"
  apply_instance ruptura-demo shop < "$work/shop.yaml"
}

# test_disconnected runs on a cluster without internet access, next to a mirror
# of the images the page lists: with one missing from the page, the install
# fails. The OpenShift steps of the page are not covered.
test_disconnected() {
  kubectl apply -f "$docs/install/operator.yaml"
  wait_ready ruptura-system ruptura-operator
  blocks "$docs/site/docs/install-disconnected.md" "4. Create the instance" yaml |
    awk '/^spec:/ && ++specs == 2 {exit} {print}' > "$work/instance.yaml"
  apply_instance ruptura-system ruptura < "$work/instance.yaml"
}

# record writes the result of the run, whatever its end.
record() {
  local code=$? result=OK cause="" seconds=$SECONDS
  if ((code != 0)); then
    result=BROKEN
    cause="$(cat "$work/cause" 2>/dev/null || echo "exit $code, see the log")"
  fi
  pkill -P $$ kubectl 2>/dev/null || true
  note "RESULT | $method | $version | $result | $seconds s | $cause"
  if [[ -n "${GITHUB_STEP_SUMMARY:-}" ]]; then
    printf '| Method | Version | Result | Time | Cause |\n|---|---|---|---|---|\n| %s | %s | %s | %s s | %s |\n' \
      "$method" "$version" "$result" "$seconds" "${cause//|//}" >> "$GITHUB_STEP_SUMMARY"
  fi
  if ((code != 0)) && [[ "${REPORT_ONLY:-false}" == true ]]; then
    echo "::warning::$method, $version version: broken. $cause"
    exit 0
  fi
  exit "$code"
}

trap record EXIT
SECONDS=0
case "$method" in
  manifest | operator | helm | compose | operatorhub | disconnected) "test_$method" ;;
  operator-site | helm-site) "test_${method//-/_}" ;;
  *) fail "unknown method $method" ;;
esac
