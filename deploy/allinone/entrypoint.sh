#!/bin/sh
set -eu

log() {
  printf '[allinone] %s\n' "$*"
}

warp_enabled() {
  case "$(printf '%s' "${WARP_ENABLED:-false}" | tr '[:upper:]' '[:lower:]')" in
    true|1|yes|on) return 0 ;;
    *) return 1 ;;
  esac
}

# seed_config creates the config file from the bundled example and makes it
# usable behind a platform proxy: persistent auth dir, remote management, and a
# generated API key instead of the example keys.
seed_config() {
  config_file="$1"
  if [ -f "${config_file}" ]; then
    return 0
  fi
  log "seeding ${config_file} from /shinway/config.example.yaml"
  cp /shinway/config.example.yaml "${config_file}"
  sed -i "s|^auth-dir:.*|auth-dir: \"${DATA_DIR}/auths\"|" "${config_file}"
  # Platforms proxy management traffic, so the panel needs remote management
  # to reach the API from outside the container.
  sed -i "s|^  allow-remote:.*|  allow-remote: true|" "${config_file}"
  generated_key="sk-$(od -An -N24 -tx1 /dev/urandom | tr -d ' \n')"
  sed -i '/^  - "123"$/d' "${config_file}"
  sed -i "/^api-keys:/a\\  - \"${generated_key}\"" "${config_file}"
}

# pin_api_key replaces the api-keys list with SHINWAY_DEFAULT_API_KEY on boot.
pin_api_key() {
  config_file="$1"
  if [ -z "${SHINWAY_DEFAULT_API_KEY:-}" ]; then
    return 0
  fi
  tmp_cfg="${config_file}.seed.tmp"
  : > "${tmp_cfg}"
  in_keys=0
  while IFS= read -r line || [ -n "${line}" ]; do
    case "${line}" in
      api-keys:*)
        printf 'api-keys:\n  - "%s"\n' "${SHINWAY_DEFAULT_API_KEY}" >> "${tmp_cfg}"
        in_keys=1
        ;;
      "  - "*)
        if [ "${in_keys}" -eq 0 ]; then printf '%s\n' "${line}" >> "${tmp_cfg}"; fi
        ;;
      *)
        in_keys=0
        printf '%s\n' "${line}" >> "${tmp_cfg}"
        ;;
    esac
  done < "${config_file}"
  mv "${tmp_cfg}" "${config_file}"
}

set_config_port() {
  sed -i "s|^port:.*|port: $2|" "$1"
}

set_config_proxy_url() {
  config_file="$1"
  proxy_url="$2"
  if grep -q '^proxy-url:' "${config_file}"; then
    sed -i "s|^proxy-url:.*|proxy-url: \"${proxy_url}\"|" "${config_file}"
  else
    printf 'proxy-url: "%s"\n' "${proxy_url}" >> "${config_file}"
  fi
}

if ! warp_enabled; then
  # Optional persistent volume mode: when DATA_DIR is set (e.g. /data mounted as a Railway volume),
  # keep config.yaml, auths, db, logs and plugins on that directory across restarts/redeploys.
  if [ -n "${DATA_DIR:-}" ]; then
    CONFIG_FILE="${DATA_DIR}/config.yaml"
    SHINWAY_PORT="${PORT:-8317}"

    mkdir -p "${DATA_DIR}/auths" "${DATA_DIR}/db" "${DATA_DIR}/logs" "${DATA_DIR}/plugins" "${DATA_DIR}/pgstore"

    seed_config "${CONFIG_FILE}"
    set_config_port "${CONFIG_FILE}" "${SHINWAY_PORT}"
    pin_api_key "${CONFIG_FILE}"

    cd "${DATA_DIR}"
    if [ "$#" -eq 0 ]; then
      exec /shinway/shinway -config "${CONFIG_FILE}"
    fi
    case "$1" in
      ./shinway|/shinway/shinway)
        shift
        exec /shinway/shinway -config "${CONFIG_FILE}" "$@"
        ;;
      -*) exec /shinway/shinway -config "${CONFIG_FILE}" "$@" ;;
      *) exec "$@" ;;
    esac
  fi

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
WARP_SOCKS5_PORT="${WARP_SOCKS5_PORT:-1080}"
WARP_HEALTH_PORT="${WARP_HEALTH_PORT:-9080}"

mkdir -p "${DATA_DIR}/auths" "${DATA_DIR}/db" "${DATA_DIR}/logs" "${DATA_DIR}/plugins" "${DATA_DIR}/pgstore"

seed_config "${CONFIG_FILE}"
set_config_port "${CONFIG_FILE}" "${SHINWAY_PORT}"
pin_api_key "${CONFIG_FILE}"
# WARP_ENABLED=true routes every upstream request through the local WARP
# sidecar, including configs that already exist on a persisted volume.
set_config_proxy_url "${CONFIG_FILE}" "warp://127.0.0.1:${WARP_SOCKS5_PORT}"
# The platform proxies panel/API traffic, so remote management must stay on
# even for a config file created by an older image.
sed -i "s|^  allow-remote:.*|  allow-remote: true|" "${CONFIG_FILE}"

SHINWAY_PID=""
WARP_PID=""
STOPPING=0
shutdown() {
  STOPPING=1
  if [ -n "${SHINWAY_PID}" ]; then
    kill -TERM "${SHINWAY_PID}" 2>/dev/null || true
  fi
  if [ -n "${WARP_PID}" ]; then
    kill -TERM "${WARP_PID}" 2>/dev/null || true
  fi
}
trap shutdown TERM INT

# Keep WARP on loopback so it is never exposed outside the container.
BIND_ADDR=127.0.0.1 \
SOCKS5_PORT="${WARP_SOCKS5_PORT}" \
HEALTH_PORT="${WARP_HEALTH_PORT}" \
DATA_DIR="${DATA_DIR}" \
  /usr/local/bin/warp-entrypoint.sh &
WARP_PID=$!

ready=0
checks=0
while [ "${checks}" -lt 30 ]; do
  if curl -fsS "http://127.0.0.1:${WARP_HEALTH_PORT}/readyz" >/dev/null 2>&1; then
    ready=1
    break
  fi
  if ! kill -0 "${WARP_PID}" 2>/dev/null; then
    if [ "${STOPPING}" -eq 1 ]; then
      wait "${WARP_PID}" 2>/dev/null || true
      exit 0
    fi
    log "WARP exited before becoming ready"
    wait "${WARP_PID}" 2>/dev/null || true
    WARP_PID=""
    exit 1
  fi
  checks=$((checks + 1))
  sleep 2
done
if [ "${ready}" -eq 1 ]; then
  log "WARP is ready"
else
  log "WARP did not become ready; starting shinway anyway"
fi

cd "${DATA_DIR}"
log "starting shinway on port ${SHINWAY_PORT} with config ${CONFIG_FILE}"
if [ "$#" -eq 0 ]; then
  /shinway/shinway -config "${CONFIG_FILE}" &
elif [ "$1" = "./shinway" ] || [ "$1" = "/shinway/shinway" ]; then
  shift
  /shinway/shinway -config "${CONFIG_FILE}" "$@" &
elif [ "${1#-}" != "$1" ]; then
  /shinway/shinway -config "${CONFIG_FILE}" "$@" &
else
  "$@" &
fi
SHINWAY_PID=$!

status=0
while kill -0 "${SHINWAY_PID}" 2>/dev/null && kill -0 "${WARP_PID}" 2>/dev/null; do
  sleep 2
done

if [ "${STOPPING}" -eq 1 ]; then
  wait "${SHINWAY_PID}" 2>/dev/null || true
  wait "${WARP_PID}" 2>/dev/null || true
  exit 0
fi

if kill -0 "${SHINWAY_PID}" 2>/dev/null; then
  log "WARP exited; stopping shinway"
  kill -TERM "${SHINWAY_PID}" 2>/dev/null || true
  wait "${SHINWAY_PID}" 2>/dev/null || true
  SHINWAY_PID=""
  status=1
else
  if wait "${SHINWAY_PID}"; then
    status=0
  else
    status=$?
  fi
  SHINWAY_PID=""
fi

kill -TERM "${WARP_PID}" 2>/dev/null || true
wait "${WARP_PID}" 2>/dev/null || true
exit "${status}"
