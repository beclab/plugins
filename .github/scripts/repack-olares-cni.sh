#!/usr/bin/env bash
# Download official CNI plugins tgz, replace dhcp with a custom build, emit Olares tgz + checksum.
set -euo pipefail

GOARCH="${GOARCH:?GOARCH required (amd64|arm64)}"
OFFICIAL_ARCH="${OFFICIAL_ARCH:-${GOARCH}}"
CNI_UPSTREAM_VERSION="${CNI_UPSTREAM_VERSION:-1.6.2}"
CNI_OLARES_VERSION="${CNI_OLARES_VERSION:-v1.6.2-olares1}"
DHCP_BIN="${DHCP_BIN:?DHCP_BIN required}"
OUT_DIR="${OUT_DIR:?OUT_DIR required}"

OFFICIAL_NAME="cni-plugins-linux-${OFFICIAL_ARCH}-v${CNI_UPSTREAM_VERSION}.tgz"
OLARES_NAME="cni-plugins-linux-${OFFICIAL_ARCH}-${CNI_OLARES_VERSION}.tgz"
OFFICIAL_URL="https://github.com/containernetworking/plugins/releases/download/v${CNI_UPSTREAM_VERSION}/${OFFICIAL_NAME}"

mkdir -p "${OUT_DIR}"
WORKDIR="$(mktemp -d)"
trap 'rm -rf "${WORKDIR}"' EXIT

echo "Download ${OFFICIAL_URL}"
curl -fsSL -o "${WORKDIR}/official.tgz" "${OFFICIAL_URL}"
mkdir -p "${WORKDIR}/root"
tar -zxf "${WORKDIR}/official.tgz" -C "${WORKDIR}/root"

install -m 0550 "${DHCP_BIN}" "${WORKDIR}/root/dhcp"

OUT_TGZ="${OUT_DIR}/${OLARES_NAME}"
tar -czf "${OUT_TGZ}" -C "${WORKDIR}/root" .
sha256sum "${OUT_TGZ}" | tee "${OUT_TGZ}.sha256"

echo "Wrote ${OUT_TGZ}"
