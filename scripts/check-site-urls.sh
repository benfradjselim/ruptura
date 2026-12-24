#!/usr/bin/env bash
# Fails when a page of the published docs has no page at the same address in a
# new build.
#   scripts/check-site-urls.sh <build dir>
set -euo pipefail

build="$1"
published="https://benfradjselim.github.io/ruptura"
missing=0 total=0

paths="$(curl -fsSL "$published/sitemap.xml" | grep -oP "<loc>\Q$published/\E\K[^<]+" || true)"
[[ -n "$paths" ]] || { echo "FAIL: no address in the published sitemap" >&2; exit 1; }
while read -r path; do
  total=$((total + 1))
  [[ -f "$build/${path%/}/index.html" || -f "$build/$path" ]] || { echo "missing: /$path" >&2; missing=$((missing + 1)); }
done <<< "$paths"
echo "$total published addresses, $missing missing"
((missing == 0))
