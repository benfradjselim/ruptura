#!/usr/bin/env bash
# Checks the API key Job of install/ruptura.yaml on a throwaway cluster where it
# has just run: what its ServiceAccount may do, what it logs, and that a second
# run keeps the key. It never prints the key.
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
namespace=ruptura-system
account=ruptura-init-apikey
# The name of the Job ends with a digest of its pod template.
job="$(grep -oP "^  name: \K$account-[0-9a-f]+$" "$repo_root/install/ruptura.yaml")"
secret=ruptura-secret

fail() { echo "FAIL: $*" >&2; exit 1; }

# allowed prints yes or no; kubectl also ends with an error on no.
allowed() {
  kubectl -n "$namespace" auth can-i "$@" --as="system:serviceaccount:$namespace:$account" 2>/dev/null || true
}

expect_allowed() {
  local want="$1" got
  shift
  got="$(allowed "$@")"
  [[ "$got" == "$want" ]] || fail "can-i $*: got \"$got\", want \"$want\""
  echo "PASS: can-i $*: $want"
}

key() { kubectl -n "$namespace" get secret "$secret" -o jsonpath='{.data.api-key}' | base64 -d; }

expect_silent_logs() {
  local logs
  logs="$(kubectl -n "$namespace" logs "job/$job")"
  [[ -n "$logs" ]] || fail "the Job logs nothing: nothing to check"
  [[ "$logs" != *"$(key)"* ]] || fail "the key is in the logs of the Job"
  echo "PASS: the key is not in the logs of the Job"
}

expect_allowed yes get "secret/$secret"
expect_allowed no get secret/another-secret
expect_allowed no list secrets
for verb in update patch delete; do expect_allowed no "$verb" "secret/$secret"; done

[[ "$(key | wc -c)" == 64 ]] || fail "the key does not have 64 characters"
expect_silent_logs

before="$(key | sha256sum)"
kubectl -n "$namespace" delete job "$job" --wait=true
kubectl apply -f "$repo_root/install/ruptura.yaml" >/dev/null
kubectl -n "$namespace" wait --for=condition=complete "job/$job" --timeout=180s
[[ "$(key | sha256sum)" == "$before" ]] || fail "a second run replaced the key"
echo "PASS: a second run keeps the key"
expect_silent_logs
