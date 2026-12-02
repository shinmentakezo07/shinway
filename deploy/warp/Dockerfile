FROM alpine:3.22

ARG WIREPROXY_VERSION=1.1.3
ARG WGCF_VERSION=2.3.1
ARG TARGETARCH=amd64
ARG TARGETVARIANT=

RUN set -eux; \
    apk add --no-cache ca-certificates curl; \
    case "${TARGETARCH}" in \
      amd64) WGCF_ARCH=amd64; WIREPROXY_ARCH=amd64 ;; \
      arm64) WGCF_ARCH=arm64; WIREPROXY_ARCH=arm64 ;; \
      arm) \
        case "${TARGETVARIANT:-v7}" in \
          v5) WGCF_ARCH=armv5 ;; \
          v6) WGCF_ARCH=armv6 ;; \
          *) WGCF_ARCH=armv7 ;; \
        esac; \
        WIREPROXY_ARCH=arm ;; \
      386) WGCF_ARCH=386; WIREPROXY_ARCH=386 ;; \
      *) echo "unsupported TARGETARCH: ${TARGETARCH}" >&2; exit 1 ;; \
    esac; \
    mkdir -p /tmp/warp; \
    WGCF_ASSET="wgcf_${WGCF_VERSION}_linux_${WGCF_ARCH}"; \
    WIREPROXY_ASSET="wireproxy_linux_${WIREPROXY_ARCH}.tar.gz"; \
    curl -fsSL --retry 3 --retry-delay 2 \
      "https://github.com/ViRb3/wgcf/releases/download/v${WGCF_VERSION}/${WGCF_ASSET}" \
      -o "/tmp/warp/${WGCF_ASSET}"; \
    curl -fsSL --retry 3 --retry-delay 2 \
      "https://github.com/pufferffish/wireproxy/releases/download/v${WIREPROXY_VERSION}/${WIREPROXY_ASSET}" \
      -o "/tmp/warp/${WIREPROXY_ASSET}"; \
    curl -fsSL --retry 3 --retry-delay 2 \
      "https://github.com/ViRb3/wgcf/releases/download/v${WGCF_VERSION}/checksums.txt" \
      -o /tmp/warp/wgcf-checksums.txt; \
    curl -fsSL --retry 3 --retry-delay 2 \
      "https://github.com/pufferffish/wireproxy/releases/download/v${WIREPROXY_VERSION}/checksums.txt" \
      -o /tmp/warp/wireproxy-checksums.txt; \
    cd /tmp/warp; \
    grep " ${WGCF_ASSET}$" wgcf-checksums.txt | sha256sum -c -; \
    grep " ${WIREPROXY_ASSET}$" wireproxy-checksums.txt | sha256sum -c -; \
    install -m 0755 "${WGCF_ASSET}" /usr/local/bin/wgcf; \
    tar xzf "${WIREPROXY_ASSET}" -C /usr/local/bin wireproxy; \
    chmod 0755 /usr/local/bin/wireproxy; \
    rm -rf /tmp/warp

COPY entrypoint.sh /entrypoint.sh
RUN chmod 0755 /entrypoint.sh && mkdir -p /data

EXPOSE 1080 9080
VOLUME ["/data"]

HEALTHCHECK --interval=15s --timeout=5s --start-period=60s --retries=5 \
  CMD wget -qO- "http://127.0.0.1:${HEALTH_PORT:-${PORT:-9080}}/readyz" >/dev/null || exit 1

ENTRYPOINT ["/entrypoint.sh"]
