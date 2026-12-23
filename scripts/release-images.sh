#!/usr/bin/env bash
# Prints the images the operator of a checkout installs: operator, engine, console.
#   scripts/release-images.sh [checkout]
set -euo pipefail

root="${1:-$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)}"
grep -oPm1 'image: \Kghcr.io/benfradjselim/ruptura-operator:\S+' "$root/install/operator.yaml"
grep -oPm1 'defaultImage = "\K[^"]+' "$root/workdir/operator/controller.go"
grep -oPm1 'defaultConsoleImage = "\K[^"]+' "$root/workdir/operator/console.go"
