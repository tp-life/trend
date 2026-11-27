#!/usr/bin/env bash
# Stop the API/worker started by native-up.sh.
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
RUN_DIR="$ROOT/.run"

stop_one() {
  local name="$1"
  local pidfile="$RUN_DIR/${name}.pid"
  if [[ ! -f "$pidfile" ]]; then
    return
  fi
  local pid
  pid="$(cat "$pidfile" 2>/dev/null || true)"
  if [[ -n "$pid" ]] && kill -0 "$pid" 2>/dev/null; then
    kill "$pid" 2>/dev/null || true
    for _ in $(seq 1 20); do
      if ! kill -0 "$pid" 2>/dev/null; then break; fi
      sleep 0.25
    done
    if kill -0 "$pid" 2>/dev/null; then
      kill -9 "$pid" 2>/dev/null || true
    fi
    echo "Stopped ${name} (pid ${pid})"
  fi
  rm -f "$pidfile"
}

stop_one api
stop_one worker

# Older `go run ./cmd/worker` sessions leave a go-build child process behind.
# It keeps consuming jobs with stale code and produces confusing "no connector
# registered" errors. Stop only workers whose working directory is this repo.
stop_stray_workers() {
  local current_pid=""
  if [[ -f "$RUN_DIR/worker.pid" ]]; then
    current_pid="$(cat "$RUN_DIR/worker.pid" 2>/dev/null || true)"
  fi
  local pid cwd
  for pid in $(pgrep -f '(^|/)(trendradar-worker|worker)$' 2>/dev/null || true); do
    [[ "$pid" == "$current_pid" ]] && continue
    cwd="$(lsof -a -p "$pid" -d cwd -Fn 2>/dev/null | sed -n 's/^n//p' | head -n 1)"
    if [[ "$cwd" == "$ROOT" ]]; then
      echo "Stopped stray worker (pid ${pid})"
      kill "$pid" 2>/dev/null || true
    fi
  done
}
stop_stray_workers
