#!/usr/bin/env bash
# Fails when a page of the docs still holds a marker that a measure or an
# output was meant to replace, so such a page never goes online.
set -euo pipefail

docs="$(cd "$(dirname "${BASH_SOURCE[0]}")/../site/docs" && pwd)"
if grep -rnE '\b(TIMES_SUMMARY|OUTPUT_[A-Z_]+)\b' "$docs"; then
  echo "FAIL: replace the markers above with the real times and outputs" >&2
  exit 1
fi
echo "PASS: no marker left in the docs"
