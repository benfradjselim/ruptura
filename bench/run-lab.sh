#!/bin/bash
# Runs the bench tests on the lab node in a Python container.
# Usage (on the lab, as root): run-lab.sh <branch> [P05_DIR]
# Start lock: refuses to start while a scored test runs (lock file) or when the
# node has less than 3 GiB of memory available.
set -eu
BRANCH=$1; RAW=${2:-}
LOCK=/var/tmp/scored-test.lock
MIN_AVAILABLE_KIB=$((3 * 1024 * 1024))
if [ -e "$LOCK" ]; then echo "BENCH_REFUSED scored test running: $(cat $LOCK)"; exit 2; fi
avail=$(awk '/^MemAvailable:/ {print $2}' /proc/meminfo)
if [ "$avail" -lt "$MIN_AVAILABLE_KIB" ]; then echo "BENCH_REFUSED only $((avail / 1024)) MiB available, 3072 needed"; exit 2; fi
mount=""; env=""
if [ -n "$RAW" ]; then mount="-v $RAW:/raw:ro,z"; env="-e P05_DIR=/raw"; fi
podman run --rm --memory=4g $mount $env docker.io/library/python:3.11 sh -c "
  git clone -q --depth 3 --branch $BRANCH https://github.com/benfradjselim/ruptura /src && cd /src/bench || exit 1
  echo head \$(git rev-parse --short HEAD)
  pip install -q -r requirements.txt >/dev/null 2>&1 || { echo BENCH_FAIL pip; exit 1; }
  python3 -m pytest -q -rP tests 2>&1 | tail -40
"
