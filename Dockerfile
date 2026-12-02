FROM golang:1.26-bookworm AS builder

WORKDIR /app

RUN apt-get update && apt-get install -y --no-install-suggests --no-install-recommends build-essential git curl && rm -rf /var/lib/apt/lists/*

COPY go.mod go.sum ./

RUN go mod download

COPY . .

ARG VERSION=dev
ARG COMMIT=none
ARG BUILD_DATE=unknown

RUN CGO_ENABLED=1 GOOS=linux go build -buildvcs=false -ldflags="-s -w -X 'main.Version=${VERSION}' -X 'main.Commit=${COMMIT}' -X 'main.BuildDate=${BUILD_DATE}'" -o ./shinway ./cmd/server/

FROM oven/bun:1.3.14 AS webbuilder

WORKDIR /app/web

COPY web/package.json web/bun.lock web/tsconfig.json web/tsconfig.node.json web/vite.config.ts web/index.html ./
COPY web/src ./src

RUN bun install --frozen-lockfile && bun run build

FROM alpine:3.22 AS warp-binaries

ARG WIREPROXY_VERSION=1.1.3
ARG WGCF_VERSION=2.3.1
ARG TARGETARCH=amd64
ARG TARGETVARIANT=

RUN apk add --no-cache ca-certificates curl
COPY deploy/warp/install-binaries.sh /tmp/install-binaries.sh
RUN sh /tmp/install-binaries.sh && rm -f /tmp/install-binaries.sh

FROM debian:bookworm

RUN apt-get update && apt-get install -y --no-install-suggests --no-install-recommends tzdata ca-certificates curl && rm -rf /var/lib/apt/lists/*

RUN mkdir /shinway && mkdir /shinway/db

COPY --from=builder ./app/shinway /shinway/shinway
COPY --from=webbuilder ./app/web/dist/index.html /shinway/static/management.html

# Optional WARP mode (WARP_ENABLED=true) runs wireproxy on loopback.
COPY --from=warp-binaries /usr/local/bin/wgcf /usr/local/bin/wgcf
COPY --from=warp-binaries /usr/local/bin/wireproxy /usr/local/bin/wireproxy
COPY deploy/warp/entrypoint.sh /usr/local/bin/warp-entrypoint.sh
COPY deploy/allinone/entrypoint.sh /entrypoint.sh
RUN chmod 0755 /usr/local/bin/warp-entrypoint.sh /entrypoint.sh

COPY config.example.yaml /shinway/config.example.yaml
COPY config.example.yaml /shinway/config.yaml

WORKDIR /shinway

EXPOSE 8317
EXPOSE 8085
EXPOSE 1455
EXPOSE 54545
EXPOSE 51121
EXPOSE 11451

ENV TZ=Asia/Shanghai
# Pre-built management panel asset; local web/ source is intentionally omitted.
ENV MANAGEMENT_STATIC_PATH=/shinway/static/management.html

RUN cp /usr/share/zoneinfo/${TZ} /etc/localtime && echo "${TZ}" > /etc/timezone

ENTRYPOINT ["/entrypoint.sh"]
CMD ["./shinway"]
