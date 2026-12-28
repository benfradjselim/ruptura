#!/usr/bin/env bash
# Checks how the console image starts when the name of the engine does not
# resolve yet, as after a restart of the node, when it starts before the DNS.
#   scripts/test-console-start.sh <image>
set -euo pipefail

image="$1"
network=console-start
fail() { echo "FAIL: $*" >&2; docker logs console 2>&1 | tail -5 >&2 || true; exit 1; }
cleanup() { docker rm -f console engine >/dev/null 2>&1 || true; docker network rm "$network" >/dev/null 2>&1 || true; }
trap cleanup EXIT
running() { [[ "$(docker inspect -f '{{.State.Running}}' console)" == true ]]; }
start_console() { docker run -d --name console --network "$network" -e RUPTURA_BACKEND_URL="$1" "$image" >/dev/null; }

cleanup
docker network create "$network" >/dev/null

start_console http://engine:8080
sleep 10
running || fail "the console stopped because the engine has no name yet"
docker run -d --name engine --network "$network" --entrypoint sleep "$image" 300 >/dev/null
for _ in $(seq 30); do
  if docker exec console curl -sf -o /dev/null http://localhost:8080/index.html; then served=yes; break; fi
  sleep 1
done
[[ "${served:-}" == yes ]] || fail "the console does not serve once the engine has a name"
echo "PASS: the console waits for the name of the engine, then serves"

docker rm -f console engine >/dev/null
start_console http://engine:8080
sleep 3
asked=$(date +%s)
docker stop -t 30 console >/dev/null
(($(date +%s) - asked < 15)) || fail "the console does not stop while it waits"
echo "PASS: the console stops at once while it waits"

docker rm -f console >/dev/null
start_console 'http://engine:not-a-port'
sleep 10
if running; then fail "the console waits on a wrong configuration"; fi
echo "PASS: a wrong configuration stops the console at once"
