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

# shellcheck source=scripts/lib/install-methods.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/install-methods.sh"

# record writes the result of the run, whatever its end.
record() {
  local code=$? result=OK cause="" seconds=$SECONDS
  if ((code != 0)); then
    result=BROKEN
    cause="$(cat "$work/cause" 2>/dev/null || echo "exit $code, see the log")"
  fi
  stop_forwards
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
