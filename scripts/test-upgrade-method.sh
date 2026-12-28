#!/usr/bin/env bash
# Installs 8.10.0, upgrades it with the commands of the "Upgrade" section of
# the page, and checks that the engine is the new one, with the API key and the
# reports it had. Nothing is done by hand in between.
#   scripts/test-upgrade-method.sh <manifest|helm> <published|commit> <complete|failed|pending>
# The last argument is the state of the Job that makes the API key in 8.10.0:
#   pending   as published: its image needs a Red Hat account
#   failed    its image is there: the script ends with an error, SIGPIPE
#   complete  its image is there, and so is the Secret
# In each case the key is a Secret the user created: 8.10.0 makes none itself.
# Run it on a throwaway cluster.
set -euo pipefail

# shellcheck source=scripts/lib/install-methods.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/install-methods.sh"
# shellcheck source=scripts/lib/reports.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/reports.sh"

job_state="${3:?usage: $0 <manifest|helm> <published|commit> <complete|failed|pending>}"
page="$docs/site/docs/install.md"
old_version=v8.10.0
old_job=ruptura-init-apikey
old_job_image=registry.access.redhat.com/openshift4/ose-cli:latest
public_job_image=docker.io/alpine/k8s:1.33.4
namespace=ruptura-system
old_files="$work/ruptura-${old_version#v}"

record() {
  local code=$? result=OK cause=""
  if ((code != 0)); then
    result=BROKEN
    cause="$(cat "$work/cause" 2>/dev/null || echo "exit $code, see the log")"
  fi
  stop_forwards
  note "RESULT | upgrade $method | from $old_version | old Job $job_state | $version | $result | $SECONDS s | $cause"
  if [[ -n "${GITHUB_STEP_SUMMARY:-}" ]]; then
    printf '| Upgrade | From | Old Job | Version | Result |\n|---|---|---|---|---|\n| %s | %s | %s | %s | %s %s |\n' \
      "$method" "$old_version" "$job_state" "$version" "$result" "${cause//|//}" >> "$GITHUB_STEP_SUMMARY"
  fi
  exit "$code"
}

get_old_files() {
  curl -fsSL "$clone_url/archive/refs/tags/$old_version.tar.gz" | tar -xz -C "$work"
  if [[ "$job_state" != pending ]]; then
    sed -i "s|$old_job_image|$public_job_image|" "$old_files/install/ruptura.yaml" "$old_files/helm/templates/job-init-apikey.yaml"
  fi
}

create_key() {
  kubectl -n "$namespace" create secret generic ruptura-secret --from-literal=api-key="$(openssl rand -hex 32)"
}

install_old() {
  case "$method" in
    manifest) kubectl apply -f "$old_files/install/ruptura.yaml" ;;
    helm) helm install ruptura "$old_files/helm" --namespace "$namespace" ;;
  esac
}

wait_old_job() {
  case "$job_state" in
    complete | failed)
      kubectl -n "$namespace" wait "job/$old_job" --for="condition=$job_state" --timeout=420s || fail "the old Job is not $job_state" ;;
    pending)
      timeout 120 bash -c "until kubectl -n $namespace get pods -o json | grep -q ImagePullBackOff; do sleep 2; done" ||
        fail "the image of the old Job is not refused" ;;
  esac
  kubectl -n "$namespace" get jobs,pods
}

# The chart installs no console unless it is asked to.
check_all() {
  case "$method" in
    manifest) check_cluster "$namespace" ruptura 80 ruptura-secret ruptura-ui 80 ;;
    helm) check_cluster "$namespace" ruptura 80 ruptura-secret ;;
  esac
}

key_sum() { kubectl -n "$namespace" get secret ruptura-secret -o jsonpath='{.data.api-key}' | sha256sum; }
claim_uid() { kubectl -n "$namespace" get pvc ruptura-data -o jsonpath='{.metadata.uid}'; }
engine_image() { kubectl -n "$namespace" get deploy ruptura -o jsonpath='{.spec.template.spec.containers[0].image}'; }

upgrade() {
  case "$method" in
    manifest) run "$(blocks "$page" "Upgrade: engine manifest")" ;;
    helm) run "$(blocks "$page" "Upgrade: Helm")" ;;
  esac
}

# expect_new_job waits for the Job of the new version, the one with another image.
expect_new_job() {
  local job
  job="$(kubectl -n "$namespace" get jobs -o json |
    jq -r --arg old "$old_job_image" --arg public "$public_job_image" \
      '.items[] | select(.spec.template.spec.containers[0].image | IN($old, $public) | not) | .metadata.name')"
  [[ -n "$job" ]] || fail "no Job of the new version"
  kubectl -n "$namespace" wait "job/$job" --for=condition=complete --timeout=300s || fail "the new Job does not complete: $(why "$namespace")"
}

main() {
  local start key claim image
  get_old_files
  kubectl create namespace "$namespace"
  if [[ "$job_state" == complete ]]; then create_key; fi
  start=$(date +%s)
  install_old
  wait_old_job
  if [[ "$job_state" != complete ]]; then create_key; fi
  check_all
  wait_report "$start"
  first_report="$(jq -r .id "$work/report.json")"
  stored_report
  key="$(key_sum)" claim="$(claim_uid)" image="$(engine_image)"
  stop_forwards

  upgrade
  [[ "$(engine_image)" != "$image" ]] || fail "the engine is still $image"
  expect_new_job
  check_all
  [[ "$(key_sum)" == "$key" ]] || fail "the upgrade replaced the API key"
  echo "PASS: same API key"
  [[ "$(claim_uid)" == "$claim" ]] || fail "the upgrade replaced the volume"
  stored_report
  note "the same command again"
  upgrade
  run "$(blocks "$page" "Upgrade: Job left by 8.10.0")"
  expect_new_job
  [[ "$(key_sum)" == "$key" ]] || fail "removing the old Job changed the API key"
}

case "$method:$job_state" in
  manifest:complete | manifest:failed | manifest:pending | helm:complete | helm:failed | helm:pending) ;;
  *) fail "unknown upgrade: $method, old Job $job_state" ;;
esac
trap record EXIT
SECONDS=0
main
