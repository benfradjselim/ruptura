#!/usr/bin/env bash
# Runs the page site/docs/get-started.md from its first to its last command, in
# one shell as a reader does, and measures each step.
#   scripts/test-get-started.sh <image>...
# The images of this commit are loaded into the cluster the page creates; that
# time is not counted. The outputs and times.txt go to OUT_DIR.
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
page="$repo_root/site/docs/get-started.md"
public_url="https://raw.githubusercontent.com/benfradjselim/ruptura/main"
out="${OUT_DIR:-$(mktemp -d)}"
total=0

fail() { echo "FAIL: $*" >&2; exit 1; }

# step runs the commands of a heading here, so a variable or a port-forward
# stays for the next steps.
step() {
  local title="$1" commands start seconds
  commands="$("$repo_root/scripts/doc-blocks.sh" "$page" "$title")"
  printf '\n== %s\n' "$title"
  start=$(date +%s)
  # The shell of a reader has no pipefail, and "curl | grep -q" fails with it.
  set +o pipefail
  eval "${commands//"$public_url"/"$repo_root"}" > "$out/${title%%.*}.txt"
  set -o pipefail
  seconds=$(($(date +%s) - start))
  total=$((total + seconds))
  cat "$out/${title%%.*}.txt"
  echo "$title: $seconds s, $total s since the start" | tee -a "$out/times.txt"
}

step "1. Create a cluster"
kind load docker-image --name ruptura "$@"
step "2. Install Prometheus"
step "3. Install Ruptura"
step "4. Run an application that leaks"
step "5. See the forecast"
jq -e '.target == "shop/Deployment/leak" and .etaSeconds > 0' "$out/5.txt" >/dev/null || fail "the forecast does not name the leak"
step "6. Read the report"
grep -q shop/leak "$out/6.txt" || fail "the first page does not name the leak"
kubectl -n shop get pods
step "7. Delete everything"
[[ -z "$(kind get clusters 2>/dev/null | grep -x ruptura)" ]] || fail "the cluster is still there"
echo "PASS: every command of the page works"
