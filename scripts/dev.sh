#!/usr/bin/env bash

set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

API_HOST="${API_HOST:-127.0.0.1}"
API_PORT="${API_PORT:-8080}"
GOCACHE="${GOCACHE:-$ROOT_DIR/.gocache}"
export GOCACHE
mkdir -p "$GOCACHE"

API_PID=""
UI_PID=""

cleanup() {
  trap '' INT TERM

  # Each job leads its own process group, including the binaries spawned by
  # go run and npm. Stop the group even if its launcher has already exited.
  if [[ -n "${API_PID}" ]]; then
    kill -TERM -- "-${API_PID}" 2>/dev/null || true
  fi

  if [[ -n "${UI_PID}" ]]; then
    kill -TERM -- "-${UI_PID}" 2>/dev/null || true
  fi

  if [[ -n "${API_PID}" ]]; then
    wait "${API_PID}" 2>/dev/null || true
  fi

  if [[ -n "${UI_PID}" ]]; then
    wait "${UI_PID}" 2>/dev/null || true
  fi
}

trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

set -m
echo "Starting API on http://${API_HOST}:${API_PORT}"
go run -mod=readonly . api --host "${API_HOST}" --port "${API_PORT}" &
API_PID=$!

echo "Starting UI on http://127.0.0.1:5173"
(
  cd ui
  if [[ ! -x node_modules/.bin/vite ]]; then
    npm ci
  fi
  exec npm run dev
) &
UI_PID=$!
set +m

while kill -0 "${API_PID}" 2>/dev/null && kill -0 "${UI_PID}" 2>/dev/null; do
  sleep 1
done

if ! kill -0 "${API_PID}" 2>/dev/null; then
  echo "API process exited; shutting down UI"
  wait "${API_PID}"
else
  echo "UI process exited; shutting down API"
  wait "${UI_PID}"
fi
