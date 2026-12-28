# Reads the reports of the installed engine, to prove that its history is kept.
# Sourced after install-methods.sh; the script sets first_report.
# shellcheck shell=bash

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
