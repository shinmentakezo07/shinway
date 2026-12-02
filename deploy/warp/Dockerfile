FROM alpine:3.22

ARG WIREPROXY_VERSION=1.1.3
ARG WGCF_VERSION=2.3.1
ARG TARGETARCH=amd64
ARG TARGETVARIANT=

RUN apk add --no-cache ca-certificates curl

COPY install-binaries.sh /tmp/install-binaries.sh
RUN sh /tmp/install-binaries.sh && rm -f /tmp/install-binaries.sh

COPY entrypoint.sh /entrypoint.sh
RUN chmod 0755 /entrypoint.sh && mkdir -p /data

EXPOSE 1080 9080
VOLUME ["/data"]

HEALTHCHECK --interval=15s --timeout=5s --start-period=60s --retries=5 \
  CMD curl -fsS "http://127.0.0.1:${HEALTH_PORT:-${PORT:-9080}}/readyz" >/dev/null || exit 1

ENTRYPOINT ["/entrypoint.sh"]
