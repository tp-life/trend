#!/usr/bin/env bash
# Show native process and health status.
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
RUN_DIR="$ROOT/.run"
for name in api worker; do
  pidfile="$RUN_DIR/${name}.pid"
  if [[ -f "$pidfile" ]] && kill -0 "$(cat "$pidfile")" 2>/dev/null; then
    echo "${name}: running (pid $(cat "$pidfile"))"
  else
    echo "${name}: stopped"
  fi
done

# Warn about stale `go run ./cmd/worker` children from earlier sessions. They
# can consume jobs with old code and cause "no connector registered" errors.
managed_pid="$(cat "$RUN_DIR/worker.pid" 2>/dev/null || true)"
for pid in $(pgrep -f '(^|/)(trendradar-worker|worker)$' 2>/dev/null || true); do
  [[ "$pid" == "$managed_pid" ]] && continue
  cwd="$(lsof -a -p "$pid" -d cwd -Fn 2>/dev/null | sed -n 's/^n//p' | head -n 1)"
  if [[ "$cwd" == "$ROOT" ]]; then
    echo "warning: stray worker (pid ${pid}) is running from this repo; run ./scripts/native-down.sh"
  fi
done
ENV_FILE="${TRENDRADAR_ENV_FILE:-$ROOT/.env.native}"
if [[ -f "$ENV_FILE" ]]; then
  set -a
  # shellcheck disable=SC1090
  . "$ENV_FILE"
  set +a
  addr="${TRENDRADAR_HTTP_ADDR:-:8080}"
  echo "healthz: $(curl -fsS "http://127.0.0.1:${addr##*:}/healthz" 2>/dev/null || echo unavailable)"
fi
