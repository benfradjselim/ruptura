#!/usr/bin/env bash
# Applies every value of site/options-status.yaml on the current cluster, one at
# a time: the operator must refuse those the docs call refused, and only those.
set -euo pipefail

# shellcheck source=scripts/lib/docs-guide.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/docs-guide.sh"

# options prints "status path value" for each value of the list.
options() {
  python3 - "$repo_root/site/options-status.yaml" <<'PY'
import sys, yaml
for path, value in yaml.safe_load(open(sys.argv[1])).items():
    if value.keys() != {"status", "note"}:
        for option, entry in value.items():
            print(entry["status"], path, option)
PY
}

# spec_of builds the spec that holds one value, a boolean when it is one.
spec_of() {
  jq -nc --arg path "${1#spec.}" --arg value "$2" \
    'setpath($path | split("."); if $value == "true" then true elif $value == "false" then false else $value end)'
}

step get-started.md "3. Install Ruptura"
total=0
while read -r status path value; do
  kubectl -n ruptura get rupturainstance ruptura -o json |
    jq --argjson spec "$(spec_of "$path" "$value")" 'del(.status) | .spec = $spec' | kubectl replace -f - >/dev/null ||
    fail "Kubernetes refuses $path: $value"
  wait_handled
  got="$(status_of)"
  if [[ "$status" == refused ]]; then
    [[ "$got" == "Failed: "*"\"$value\""* ]] || fail "$path: $value is not refused: $got"
  else
    [[ "$got" != Failed:* && "$got" != Degraded:* ]] || fail "$path: $value is refused: $got"
  fi
  echo "PASS: $path: $value, $status, $got"
  total=$((total + 1))
done < <(options)
((total > 30)) || fail "only $total values read"

if set_spec '{"level":{"scope":"unknown"}}' 2>"$work/refused"; then fail "Kubernetes accepts a value out of the schema"; fi
cat "$work/refused"
# Back to the spec of the page, with the same replace as the loop: after a
# replace, kubectl apply sends an update without resourceVersion and is refused.
page_spec="$(commands get-started.md "3. Install Ruptura" | sed -n '/^apiVersion/,/^YAML/p' | sed '$d' |
  python3 -c 'import json, sys, yaml; print(json.dumps(yaml.safe_load(sys.stdin)["spec"]))')"
kubectl -n ruptura get rupturainstance ruptura -o json |
  jq --argjson spec "$page_spec" 'del(.status) | .spec = $spec' | kubectl replace -f - >/dev/null
wait_running
echo "PASS: $total values, as the docs say"
