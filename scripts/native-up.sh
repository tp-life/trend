#!/usr/bin/env bash
# Start TrendRadar natively: PostgreSQL is external, API serves the built SPA.
# Works with zero config (safe defaults) or an optional .env file.
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

ENV_FILE="${TRENDRADAR_ENV_FILE:-}"
if [[ -z "$ENV_FILE" ]]; then
  if [[ -f "$ROOT/.env" ]]; then
    ENV_FILE="$ROOT/.env"
  elif [[ -f "$ROOT/.env.native" ]]; then
    ENV_FILE="$ROOT/.env.native"
  fi
fi

if [[ -n "$ENV_FILE" ]]; then
  if [[ ! -f "$ENV_FILE" ]]; then
    echo "Configured TRENDRADAR_ENV_FILE does not exist: $ENV_FILE" >&2
    exit 1
  fi
  set -a
  # shellcheck disable=SC1090
  . "$ENV_FILE"
  set +a
fi

export TRENDRADAR_DATABASE_URL="${TRENDRADAR_DATABASE_URL:-postgres://localhost:5432/trendradar?sslmode=disable}"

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

if (( BUILD )) || [[ ! -x "$ROOT/bin/trendradar-initdb" ]] || [[ ! -x "$ROOT/bin/trendradar-api" ]] || [[ ! -x "$ROOT/bin/trendradar-worker" ]]; then
  echo "Building Go binaries..."
  CGO_ENABLED=0 go build -trimpath -o bin/trendradar-initdb ./cmd/initdb
  CGO_ENABLED=0 go build -trimpath -o bin/trendradar-api ./cmd/api
  CGO_ENABLED=0 go build -trimpath -o bin/trendradar-worker ./cmd/worker
fi

echo "Ensuring PostgreSQL database and schema..."
"$ROOT/bin/trendradar-initdb"

if (( BUILD_WEB )) || [[ ! -f web/dist/index.html ]] || [[ -n "$(find web/src -newer web/dist/index.html -print -quit 2>/dev/null)" ]]; then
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

ADDR="${TRENDRADAR_HTTP_ADDR:-:8080}"
PORT="${ADDR##*:}"
if command -v lsof >/dev/null 2>&1; then
  OCCUPIED="$(lsof -nP -iTCP:"$PORT" -sTCP:LISTEN 2>/dev/null | awk 'NR>1 {print $1 " (pid " $2 ")"}' | head -n 1 || true)"
  if [[ -n "$OCCUPIED" ]]; then
    echo "Port $PORT is already occupied by another process: $OCCUPIED" >&2
    echo "Update TRENDRADAR_HTTP_ADDR in .env (for example TRENDRADAR_HTTP_ADDR=:8090) and retry." >&2
    exit 1
  fi
fi

echo "Starting API..."
nohup "$ROOT/bin/trendradar-api" >"$RUN_DIR/api.log" 2>&1 </dev/null &
echo $! >"$RUN_DIR/api.pid"
echo "Starting worker..."
nohup "$ROOT/bin/trendradar-worker" >"$RUN_DIR/worker.log" 2>&1 </dev/null &
echo $! >"$RUN_DIR/worker.pid"

URL="http://127.0.0.1:${PORT}"
for _ in $(seq 1 60); do
  if curl --noproxy '*' -fsS "$URL/healthz" 2>/dev/null | grep -q '"trendradar-api"'; then
    echo "TrendRadar is running:"
    echo "  Web/API : $URL"
    echo "  Config  : ${ENV_FILE:-built-in defaults}"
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
