#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
COMPOSE_FILE="${ROOT_DIR}/deploy/docker-compose.bench.yml"
PROJECT_NAME="gateway-bench"

cleanup() {
  if [[ "${BENCH_KEEP_UP:-0}" != "1" ]]; then
    docker compose -p "${PROJECT_NAME}" -f "${COMPOSE_FILE}" down -v --remove-orphans >/dev/null 2>&1 || true
  fi
}
trap cleanup EXIT

cd "${ROOT_DIR}"
mkdir -p "${ROOT_DIR}/bench/results"
docker compose -p "${PROJECT_NAME}" -f "${COMPOSE_FILE}" up -d --build --wait
docker compose -p "${PROJECT_NAME}" --profile runner -f "${COMPOSE_FILE}" build bench-runner

GO_CONTAINER="$(docker compose -p "${PROJECT_NAME}" -f "${COMPOSE_FILE}" ps -q go-gateway)"
PY_CONTAINER="$(docker compose -p "${PROJECT_NAME}" -f "${COMPOSE_FILE}" ps -q fastapi-baseline)"

docker compose -p "${PROJECT_NAME}" --profile runner -f "${COMPOSE_FILE}" run --rm bench-runner \
  -go-url "http://go-gateway:8080" \
  -py-url "http://fastapi-baseline:8081" \
  -redis-addr "redis:6379" \
  -concurrency "${BENCH_CONCURRENCY:-200,500,1000}" \
  -multiplier "${BENCH_MULTIPLIER:-2}" \
  -disconnect-count "${BENCH_DISCONNECT_COUNT:-200}" \
  -lease-ttl "${BENCH_LEASE_TTL:-2s}" \
  -go-container "${GO_CONTAINER}" \
  -py-container "${PY_CONTAINER}" \
  -docker-sock "/var/run/docker.sock" \
  -out-dir "/results"
