#!/bin/sh
set -eu

# Without WARP_ENABLED=true, keep the original shinway image behavior.
if [ "${WARP_ENABLED:-false}" != "true" ]; then
  # Railway injects PORT and expects the server to listen on it.
  if [ -n "${PORT:-}" ] && [ -f /shinway/config.yaml ]; then
    sed -i "s|^port:.*|port: ${PORT}|" /shinway/config.yaml
  fi
  if [ "$#" -eq 0 ]; then
    exec /shinway/shinway
  fi
  case "$1" in
    -*) exec /shinway/shinway "$@" ;;
    *) exec "$@" ;;
  esac
fi

DATA_DIR="${DATA_DIR:-/data}"
CONFIG_FILE="${CONFIG_FILE:-${DATA_DIR}/config.yaml}"
SHINWAY_PORT="${PORT:-8317}"

log() {
  printf '[allinone] %s\n' "$*"
}

mkdir -p "${DATA_DIR}/auths" "${DATA_DIR}/db"

if [ ! -f "${CONFIG_FILE}" ]; then
  log "seeding ${CONFIG_FILE} from config.example.yaml"
  cp /shinway/config.example.yaml "${CONFIG_FILE}"
  sed -i "s|^auth-dir:.*|auth-dir: \"${DATA_DIR}/auths\"|" "${CONFIG_FILE}"
  sed -i "s|^proxy-url:.*|proxy-url: \"warp://127.0.0.1:1080\"|" "${CONFIG_FILE}"
fi

# Railway injects PORT and expects the server to listen on it.
sed -i "s|^port:.*|port: ${SHINWAY_PORT}|" "${CONFIG_FILE}"

# Keep WARP on loopback so it is never exposed outside the container.
BIND_ADDR=127.0.0.1 \
SOCKS5_PORT=1080 \
HEALTH_PORT=9080 \
DATA_DIR="${DATA_DIR}" \
  /usr/local/bin/warp-entrypoint.sh &
WARP_PID=$!

ready=0
checks=0
while [ "${checks}" -lt 30 ]; do
  if curl -fsS "http://127.0.0.1:9080/readyz" >/dev/null 2>&1; then
    ready=1
    break
  fi
  checks=$((checks + 1))
  sleep 2
done
if [ "${ready}" -eq 1 ]; then
  log "WARP is ready"
else
  log "WARP did not become ready; starting shinway anyway"
fi

SHINWAY_PID=""
shutdown() {
  if [ -n "${SHINWAY_PID}" ]; then
    kill -TERM "${SHINWAY_PID}" 2>/dev/null || true
  fi
  if [ -n "${WARP_PID}" ]; then
    kill -TERM "${WARP_PID}" 2>/dev/null || true
  fi
}
trap shutdown TERM INT

cd "${DATA_DIR}"
log "starting shinway on port ${SHINWAY_PORT} with config ${CONFIG_FILE}"
/shinway/shinway -config "${CONFIG_FILE}" &
SHINWAY_PID=$!

if wait "${SHINWAY_PID}"; then
  status=0
else
  status=$?
fi

SHINWAY_PID=""
kill -TERM "${WARP_PID}" 2>/dev/null || true
wait "${WARP_PID}" 2>/dev/null || true
exit "${status}"
