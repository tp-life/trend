#!/usr/bin/env bash
# Follow API and worker logs from the native runtime.
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
mkdir -p "$ROOT/.run"
touch "$ROOT/.run/api.log" "$ROOT/.run/worker.log"
tail -n 40 -f "$ROOT/.run/api.log" "$ROOT/.run/worker.log"
