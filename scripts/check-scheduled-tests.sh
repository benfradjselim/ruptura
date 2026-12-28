#!/usr/bin/env bash
# Checks that the scheduled install tests still run. GitHub disables a schedule
# after 60 days without activity in the repository, without a failed run: this
# check makes it visible.
#   scripts/check-scheduled-tests.sh            fails when a test is disabled
#   scripts/check-scheduled-tests.sh --release  also fails when its last
#                                               scheduled run failed or is old
set -euo pipefail

repository="${GITHUB_REPOSITORY:-benfradjselim/ruptura}"
mode="${1:-}"
# workflow file and the oldest age of its last scheduled run, in days
required=(
  "compose-smoke.yml 3"
  "install-manifest-smoke.yml 3"
  "install-methods.yml 9"
  "readme-smoke.yml 3"
)
errors=0

problem() { echo "::error::$*"; errors=$((errors + 1)); }
later() { if [[ "$mode" == --release ]]; then problem "$*"; else echo "::warning::$*"; fi; }

check_last_run() {
  local file="$1" days="$2" run conclusion created age
  run="$(gh api "repos/$repository/actions/workflows/$file/runs?event=schedule&status=completed&per_page=1" \
    --jq '.workflow_runs[0] // empty | "\(.conclusion) \(.created_at)"')"
  if [[ -z "$run" ]]; then
    later "$file: no scheduled run yet"
    return
  fi
  read -r conclusion created <<< "$run"
  age=$((($(date +%s) - $(date -d "$created" +%s)) / 86400))
  if ((age > days)); then later "$file: last scheduled run $age days ago"; fi
  if [[ "$conclusion" != success ]]; then later "$file: last scheduled run: $conclusion, $created"; fi
  echo "$file: active, last scheduled run $conclusion, $created"
}

workflows="$(gh api --paginate "repos/$repository/actions/workflows?per_page=100" --jq '.workflows[] | "\(.path | split("/") | last) \(.state)"')"
[[ -n "$workflows" ]] || { echo "::error::cannot read the workflows of $repository"; exit 1; }

for entry in "${required[@]}"; do
  read -r file days <<< "$entry"
  state="$(awk -v file="$file" '$1 == file {print $2}' <<< "$workflows")"
  case "$state" in
    active) check_last_run "$file" "$days" ;;
    "") later "$file: not on the main branch, so GitHub never starts it on schedule" ;;
    *) problem "$file: $state. Start it again: gh workflow enable $file -R $repository" ;;
  esac
done

# The other scheduled workflows do not test an install: name the disabled ones.
while read -r file state; do
  [[ "$state" == active || " ${required[*]} " == *" $file "* ]] || echo "::warning::$file: $state"
done <<< "$workflows"

((errors == 0)) || exit 1
