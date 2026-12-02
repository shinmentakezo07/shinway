#!/bin/sh
set -eu

TARGETARCH="${TARGETARCH:-amd64}"
TARGETVARIANT="${TARGETVARIANT:-}"
WIREPROXY_VERSION="${WIREPROXY_VERSION:-1.1.3}"
WGCF_VERSION="${WGCF_VERSION:-2.3.1}"
DESTDIR="${DESTDIR:-/usr/local/bin}"

case "${TARGETARCH}" in
  amd64) WGCF_ARCH=amd64; WIREPROXY_ARCH=amd64 ;;
  arm64) WGCF_ARCH=arm64; WIREPROXY_ARCH=arm64 ;;
  arm)
    case "${TARGETVARIANT:-v7}" in
      v5) WGCF_ARCH=armv5 ;;
      v6) WGCF_ARCH=armv6 ;;
      *) WGCF_ARCH=armv7 ;;
    esac
    WIREPROXY_ARCH=arm
    ;;
  386) WGCF_ARCH=386; WIREPROXY_ARCH=386 ;;
  *) echo "unsupported TARGETARCH: ${TARGETARCH}" >&2; exit 1 ;;
esac

TMPDIR="$(mktemp -d)"
trap 'rm -rf "${TMPDIR}"' EXIT

WGCF_ASSET="wgcf_${WGCF_VERSION}_linux_${WGCF_ARCH}"
WIREPROXY_ASSET="wireproxy_linux_${WIREPROXY_ARCH}.tar.gz"

curl -fsSL --retry 3 --retry-delay 2 \
  "https://github.com/ViRb3/wgcf/releases/download/v${WGCF_VERSION}/${WGCF_ASSET}" \
  -o "${TMPDIR}/${WGCF_ASSET}"
curl -fsSL --retry 3 --retry-delay 2 \
  "https://github.com/pufferffish/wireproxy/releases/download/v${WIREPROXY_VERSION}/${WIREPROXY_ASSET}" \
  -o "${TMPDIR}/${WIREPROXY_ASSET}"
curl -fsSL --retry 3 --retry-delay 2 \
  "https://github.com/ViRb3/wgcf/releases/download/v${WGCF_VERSION}/checksums.txt" \
  -o "${TMPDIR}/wgcf-checksums.txt"
curl -fsSL --retry 3 --retry-delay 2 \
  "https://github.com/pufferffish/wireproxy/releases/download/v${WIREPROXY_VERSION}/checksums.txt" \
  -o "${TMPDIR}/wireproxy-checksums.txt"

cd "${TMPDIR}"
grep " ${WGCF_ASSET}$" wgcf-checksums.txt | sha256sum -c -
grep " ${WIREPROXY_ASSET}$" wireproxy-checksums.txt | sha256sum -c -

install -d "${DESTDIR}"
install -m 0755 "${WGCF_ASSET}" "${DESTDIR}/wgcf"
tar xzf "${WIREPROXY_ASSET}" -C "${DESTDIR}" wireproxy
chmod 0755 "${DESTDIR}/wireproxy"
