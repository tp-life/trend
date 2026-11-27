#!/usr/bin/env bash
# Start TrendRadar natively: PostgreSQL is external, API serves the built SPA.
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

ENV_FILE="${TRENDRADAR_ENV_FILE:-$ROOT/.env.native}"
if [[ ! -f "$ENV_FILE" ]]; then
  echo "Missing $ENV_FILE. Copy .env.native.example to .env.native and edit it." >&2
  exit 1
fi
set -a
# shellcheck disable=SC1090
. "$ENV_FILE"
set +a
: "${TRENDRADAR_DATABASE_URL:?TRENDRADAR_DATABASE_URL must be set in $ENV_FILE}"

BUILD=1
BUILD_WEB=0
for arg in "$@"; do
  case "$arg" in
    --no-build) BUILD=0 ;;
    --build-web) BUILD_WEB=1 ;;
    *) echo "unknown argument: $arg" >&2; exit 1 ;;
  esac
done

RUN_DIR="$ROOT/.run"
mkdir -p "$RUN_DIR" "$ROOT/bin"

if ! psql "$TRENDRADAR_DATABASE_URL" -Atc 'select 1' >/dev/null 2>&1; then
  echo "Cannot connect to PostgreSQL: $TRENDRADAR_DATABASE_URL" >&2
  echo "Start PostgreSQL and create the database, e.g. createdb trendradar" >&2
  exit 1
fi

if (( BUILD )); then
  echo "Building Go binaries..."
  CGO_ENABLED=0 go build -trimpath -o bin/trendradar-api ./cmd/api
  CGO_ENABLED=0 go build -trimpath -o bin/trendradar-worker ./cmd/worker
fi

if (( BUILD_WEB )) || [[ ! -f web/dist/index.html ]]; then
  echo "Building frontend..."
  (
    cd web
    if [[ ! -d node_modules ]]; then npm ci --no-audit --no-fund; fi
    npm run build
  )
fi

export TRENDRADAR_WEB_DIR="${TRENDRADAR_WEB_DIR:-$ROOT/web/dist}"

# Stop only processes started by this script (PID files under .run/).
"$ROOT/scripts/native-down.sh" >/dev/null 2>&1 || true

echo "Starting API..."
nohup "$ROOT/bin/trendradar-api" >"$RUN_DIR/api.log" 2>&1 &
echo $! >"$RUN_DIR/api.pid"
echo "Starting worker..."
nohup "$ROOT/bin/trendradar-worker" >"$RUN_DIR/worker.log" 2>&1 &
echo $! >"$RUN_DIR/worker.pid"

ADDR="${TRENDRADAR_HTTP_ADDR:-:8080}"
PORT="${ADDR##*:}"
URL="http://127.0.0.1:${PORT}"
for _ in $(seq 1 60); do
  if curl -fsS "$URL/healthz" >/dev/null 2>&1; then
    echo "TrendRadar is running:"
    echo "  Web/API : $URL"
    echo "  Web dir : $TRENDRADAR_WEB_DIR"
    echo "  Logs    : $RUN_DIR/api.log, $RUN_DIR/worker.log"
    echo "  Stop    : $ROOT/scripts/native-down.sh"
    exit 0
  fi
  if ! kill -0 "$(cat "$RUN_DIR/api.pid")" 2>/dev/null; then
    break
  fi
  sleep 0.5
done

echo "API failed to become healthy. Last log lines:" >&2
tail -n 30 "$RUN_DIR/api.log" >&2 || true
"$ROOT/scripts/native-down.sh" >/dev/null 2>&1 || true
exit 1
