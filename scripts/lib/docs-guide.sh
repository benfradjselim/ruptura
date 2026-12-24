# Shared by the tests of the guide: runs the commands of a page on the current
# cluster and waits for the instance "ruptura". Sourced.
# shellcheck shell=bash

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
# shellcheck disable=SC2034 # read by the scripts that source this file
docs="$repo_root/site/docs"
public_url="https://raw.githubusercontent.com/benfradjselim/ruptura/main"
work="$(mktemp -d)"

# The pages for OpenShift use oc, which takes the same arguments.
mkdir "$work/bin"
ln -s "$(command -v kubectl)" "$work/bin/oc"
export PATH="$work/bin:$PATH"

note() { printf '\n== %s\n' "$*"; }
fail() { echo "FAIL: $*" >&2; exit 1; }

# commands prints the blocks under a heading, with the manifest of this commit,
# which main serves after the release.
commands() {
  local text
  text="$("$repo_root/scripts/doc_blocks.py" show "$1" "$2" "${3:-bash}")"
  printf '%s\n' "${text//"$public_url"/"$repo_root"}"
}

# step runs the commands under a heading, in the current directory. A third
# argument is a sed script that fills in the names the page leaves open.
step() {
  local text
  text="$(commands "$1" "$2" | sed "${3:-}")"
  note "$1: $2" >&2
  timeout 900 bash -euo pipefail -c "$text" || fail "$1: the commands under \"$2\" fail"
}

# expect runs a step until its output matches a pattern: a page may be read while
# the engine restarts.
expect() {
  local page="$1" heading="$2" pattern="$3" seconds="${4:-180}" end
  end=$((SECONDS + seconds))
  while true; do
    # A file, because a port-forward left behind would keep a pipe open.
    (step "$page" "$heading") > "$work/output" 2>&1 || pkill -f 'port-forward' || true
    grep -Eq -- "$pattern" "$work/output" && break
    ((SECONDS < end)) || { cat "$work/output"; fail "$page, \"$heading\": no \"$pattern\" after $seconds s"; }
    sleep 5
  done
  note "$page: $heading"
  grep -E -- "$pattern" "$work/output" | cut -c1-400 | head -5
  echo "PASS: $page, \"$heading\" shows \"$pattern\""
}

status_of() { kubectl -n ruptura get rupturainstance ruptura -o jsonpath='{.status.phase}: {.status.message}'; }

# handled is true once the operator has seen the last change.
handled() {
  kubectl -n ruptura get rupturainstance ruptura -o json |
    jq -e '.status.observedGeneration == .metadata.generation' >/dev/null
}

wait_handled() {
  for _ in $(seq 1 90); do
    handled && return
    sleep 2
  done
  fail "the operator did not read the change: $(status_of)"
}

# wait_running waits for the engine of the last change.
wait_running() {
  wait_handled
  kubectl -n ruptura rollout status deploy/ruptura --timeout=5m >/dev/null || fail "the engine does not start: $(status_of)"
  for _ in $(seq 1 60); do
    [[ "$(status_of)" == Running:* ]] && handled && return
    sleep 2
  done
  fail "the instance does not reach Running: $(status_of)"
}

set_spec() {
  kubectl -n ruptura patch rupturainstance ruptura --type merge -p "{\"spec\":$1}" >/dev/null
}
