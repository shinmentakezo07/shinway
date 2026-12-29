#!/bin/sh
set -eu

DATA_DIR="${DATA_DIR:-/data}"
WGCF_DIR="${WGCF_DIR:-${DATA_DIR}/wgcf}"
PROFILE="${WGCF_DIR}/wgcf-profile.conf"
CONF_FILE="${CONF_FILE:-${DATA_DIR}/wireproxy.conf}"

BIND_ADDR="${BIND_ADDR:-0.0.0.0}"
SOCKS5_PORT="${SOCKS5_PORT:-1080}"
HTTP_PORT="${HTTP_PORT:-0}"
HEALTH_PORT="${HEALTH_PORT:-${PORT:-9080}}"
WARP_MTU="${WARP_MTU:-1100}"
WARP_LICENSE_KEY="${WARP_LICENSE_KEY:-}"
WARP_RESOLVE_STRATEGY="${WARP_RESOLVE_STRATEGY:-ipv4}"
WARP_ENDPOINT="${WARP_ENDPOINT:-}"

log() {
  printf '[warp] %s\n' "$*"
}

resolve_ahost() {
  if [ "$1" = "ipv4" ]; then
    getent ahostsv4 "$2" 2>/dev/null | awk 'NR==1 { print $1 }'
  else
    getent ahostsv6 "$2" 2>/dev/null | awk 'NR==1 { print $1 }'
  fi
}

# resolve_host is the portable fallback for libc/busybox variants that do not
# implement getent ahostsv4/ahostsv6.
resolve_host() {
  if [ "$1" = "ipv4" ]; then
    getent hosts "$2" 2>/dev/null | awk '$1 ~ /^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$/ { print $1; exit }'
  else
    getent hosts "$2" 2>/dev/null | awk '$1 ~ /:/ { print $1; exit }'
  fi
}

case "${WARP_MTU}" in
  ''|*[!0-9]*)
    log "WARP_MTU must be a number between 576 and 1420"
    exit 1
    ;;
esac
if [ "${WARP_MTU}" -lt 576 ] || [ "${WARP_MTU}" -gt 1420 ]; then
  log "WARP_MTU must be between 576 and 1420"
  exit 1
fi

case "${WARP_RESOLVE_STRATEGY}" in
  ipv4|ipv6|auto) ;;
  *)
    log "WARP_RESOLVE_STRATEGY must be ipv4, ipv6, or auto"
    exit 1
    ;;
  esac

case "${SOCKS5_PORT}" in
  ''|*[!0-9]*)
    log "SOCKS5_PORT must be a number"
    exit 1
    ;;
esac
case "${HEALTH_PORT}" in
  ''|*[!0-9]*)
    log "HEALTH_PORT must be a number"
    exit 1
    ;;
esac
case "${HTTP_PORT}" in
  ''|*[!0-9]*)
    log "HTTP_PORT must be a number (0 disables it)"
    exit 1
    ;;
esac
if [ "${SOCKS5_PORT}" = "${HEALTH_PORT}" ]; then
  log "SOCKS5_PORT and HEALTH_PORT must differ (both ${SOCKS5_PORT})"
  exit 1
fi
if [ "${HTTP_PORT}" != "0" ] && { [ "${HTTP_PORT}" = "${SOCKS5_PORT}" ] || [ "${HTTP_PORT}" = "${HEALTH_PORT}" ]; }; then
  log "HTTP_PORT must differ from SOCKS5_PORT and HEALTH_PORT"
  exit 1
fi

command -v wgcf >/dev/null 2>&1 || {
  log "wgcf is not installed"
  exit 1
}
command -v wireproxy >/dev/null 2>&1 || {
  log "wireproxy is not installed"
  exit 1
}

mkdir -p "${WGCF_DIR}"

# Register once and persist the account in the volume.
NEED_PROFILE=0
if [ ! -f "${WGCF_DIR}/wgcf-account.toml" ]; then
  log "registering a new Cloudflare WARP account"
  (cd "${WGCF_DIR}" && wgcf register --accept-tos)
  NEED_PROFILE=1
fi

# Apply an optional WARP+ license once. The WireGuard keys do not change.
if [ -n "${WARP_LICENSE_KEY}" ] && [ ! -f "${WGCF_DIR}/.license-applied" ]; then
  log "applying WARP+ license key"
  (cd "${WGCF_DIR}" && wgcf update --license-key "${WARP_LICENSE_KEY}")
  : > "${WGCF_DIR}/.license-applied"
fi

if [ "${NEED_PROFILE}" -eq 1 ] || [ ! -f "${PROFILE}" ]; then
  log "generating WireGuard profile"
  (cd "${WGCF_DIR}" && wgcf generate --keepalive)
fi

# Reuse the generated WireGuard profile, but pin MTU and add health probes.
awk -v mtu="${WARP_MTU}" '
  /^\[Interface\][[:space:]]*$/ {
    print
    print "MTU = " mtu
    print "CheckAlive = 1.1.1.1"
    print "CheckAliveInterval = 10"
    in_interface = 1
    next
  }
  /^\[/ { in_interface = 0 }
  in_interface && /^[[:space:]]*(MTU|CheckAlive|CheckAliveInterval)[[:space:]]*=/ { next }
  { print }
' "${PROFILE}" > "${CONF_FILE}"

{
  printf '\n[Socks5]\n'
  printf 'BindAddress = %s:%s\n' "${BIND_ADDR}" "${SOCKS5_PORT}"
} >> "${CONF_FILE}"

if [ "${HTTP_PORT}" != "0" ]; then
  {
    printf '\n[http]\n'
    printf 'BindAddress = %s:%s\n' "${BIND_ADDR}" "${HTTP_PORT}"
  } >> "${CONF_FILE}"
fi

if [ -n "${WARP_ENDPOINT}" ]; then
  log "overriding WARP endpoint with ${WARP_ENDPOINT}"
  sed -i "s|^[[:space:]]*Endpoint[[:space:]]*=.*|Endpoint = ${WARP_ENDPOINT}|" "${CONF_FILE}"
fi

# Docker containers commonly have no routable IPv6, while the WARP endpoint
# resolves to both families. Default to IPv4 so the handshake does not stall.
{
  printf '\n[Resolve]\n'
  printf 'ResolveStrategy = %s\n' "${WARP_RESOLVE_STRATEGY}"
} >> "${CONF_FILE}"

# Pin the WARP endpoint to a literal address. This avoids a container that has
# an IPv6 interface address (but no IPv6 route) selecting the AAAA record.
if [ "${WARP_RESOLVE_STRATEGY}" = "ipv4" ] || [ "${WARP_RESOLVE_STRATEGY}" = "ipv6" ]; then
  ENDPOINT="$(awk -F= '/^[[:space:]]*Endpoint[[:space:]]*=/{gsub(/^[[:space:]]+|[[:space:]]+$/, "", $2); print $2; exit}' "${CONF_FILE}")"
  if [ -n "${ENDPOINT}" ]; then
    ENDPOINT_HOST="${ENDPOINT%:*}"
    ENDPOINT_PORT="${ENDPOINT##*:}"
    if [ "${WARP_RESOLVE_STRATEGY}" = "ipv4" ]; then
      ENDPOINT_IP="$(resolve_ahost ipv4 "${ENDPOINT_HOST}" || true)"
      if [ -z "${ENDPOINT_IP}" ]; then
        ENDPOINT_IP="$(resolve_host ipv4 "${ENDPOINT_HOST}" || true)"
      fi
    else
      ENDPOINT_IP="$(resolve_ahost ipv6 "${ENDPOINT_HOST}" || true)"
      if [ -z "${ENDPOINT_IP}" ]; then
        ENDPOINT_IP="$(resolve_host ipv6 "${ENDPOINT_HOST}" || true)"
      fi
    fi
    if [ -n "${ENDPOINT_IP}" ]; then
      sed -i "s|^[[:space:]]*Endpoint[[:space:]]*=.*|Endpoint = ${ENDPOINT_IP}:${ENDPOINT_PORT}|" "${CONF_FILE}"
      log "pinned WARP endpoint ${ENDPOINT_HOST} to ${ENDPOINT_IP}:${ENDPOINT_PORT}"
    else
      log "could not resolve ${ENDPOINT_HOST}; keeping the hostname"
    fi
  fi
fi

HEALTH_HOST="${HEALTH_HOST:-127.0.0.1}"
CHILD_PID=""
forward_signal() {
  if [ -n "${CHILD_PID}" ]; then
    kill -TERM "${CHILD_PID}" 2>/dev/null || true
  fi
}
trap forward_signal TERM INT

# A freshly registered WARP account can take a moment to become usable. If the
# first WireGuard handshake stalls, restarting wireproxy creates a fresh UDP
# socket and usually succeeds.
attempt=1
while [ "${attempt}" -le 3 ]; do
  log "starting wireproxy (attempt ${attempt}): SOCKS5 ${BIND_ADDR}:${SOCKS5_PORT}, health ${BIND_ADDR}:${HEALTH_PORT}"
  wireproxy --config "${CONF_FILE}" --info "${BIND_ADDR}:${HEALTH_PORT}" --silent &
  CHILD_PID=$!

  ready=0
  checks=0
  while [ "${checks}" -lt 10 ]; do
    if ! kill -0 "${CHILD_PID}" 2>/dev/null; then
      break
    fi
    if curl -fsS "http://${HEALTH_HOST}:${HEALTH_PORT}/readyz" >/dev/null 2>&1; then
      ready=1
      break
    fi
    checks=$((checks + 1))
    sleep 2
  done

  if [ "${ready}" -eq 1 ]; then
    log "wireproxy is ready"
    if wait "${CHILD_PID}"; then
      status=0
    else
      status=$?
    fi
    CHILD_PID=""
    exit "${status}"
  fi

  if kill -0 "${CHILD_PID}" 2>/dev/null; then
    log "wireproxy did not become ready; restarting"
    kill -TERM "${CHILD_PID}" 2>/dev/null || true
    wait "${CHILD_PID}" 2>/dev/null || true
  else
    wait "${CHILD_PID}" 2>/dev/null || true
    CHILD_PID=""
    log "wireproxy exited before becoming ready"
    exit 1
  fi
  CHILD_PID=""
  attempt=$((attempt + 1))
  sleep 2
done

log "wireproxy failed to become ready after 3 attempts"
exit 1
