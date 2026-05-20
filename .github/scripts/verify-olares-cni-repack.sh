#!/usr/bin/env bash
# Fail if any file other than dhcp differs from the official upstream tgz.
set -euo pipefail

OFFICIAL_ARCH="${OFFICIAL_ARCH:?}"
CNI_UPSTREAM_VERSION="${CNI_UPSTREAM_VERSION:-1.6.2}"
CNI_OLARES_VERSION="${CNI_OLARES_VERSION:-v1.6.2-olares1}"
OUT_DIR="${OUT_DIR:?}"

OFFICIAL_NAME="cni-plugins-linux-${OFFICIAL_ARCH}-v${CNI_UPSTREAM_VERSION}.tgz"
OLARES_NAME="cni-plugins-linux-${OFFICIAL_ARCH}-${CNI_OLARES_VERSION}.tgz"
OFFICIAL_URL="https://github.com/containernetworking/plugins/releases/download/v${CNI_UPSTREAM_VERSION}/${OFFICIAL_NAME}"

WORKDIR="$(mktemp -d)"
trap 'rm -rf "${WORKDIR}"' EXIT

curl -fsSL -o "${WORKDIR}/official.tgz" "${OFFICIAL_URL}"
mkdir -p "${WORKDIR}/official" "${WORKDIR}/olares"
tar -zxf "${WORKDIR}/official.tgz" -C "${WORKDIR}/official"
tar -zxf "${OUT_DIR}/${OLARES_NAME}" -C "${WORKDIR}/olares"

cd "${WORKDIR}/official"
for f in *; do
  [[ "${f}" == "dhcp" ]] && continue
  if ! cmp -s "${f}" "../olares/${f}"; then
    echo "MISMATCH (non-dhcp): ${f}" >&2
    exit 1
  fi
done

echo "OK: only dhcp differs for ${OFFICIAL_ARCH}"
