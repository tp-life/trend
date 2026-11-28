#!/usr/bin/env bash
# Create the TrendRadar PostgreSQL database (if missing) and apply all schema
# migrations and seed sources. Uses Go pgx directly — no local psql/createdb needed.
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

exec go run ./cmd/initdb "$@"
