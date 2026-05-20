#!/usr/bin/env bash
# Local dry-run of .github/workflows/olares-cni-dhcp-repack.yml (see workflow header comments).
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "${ROOT}"

export CNI_UPSTREAM_VERSION="${CNI_UPSTREAM_VERSION:-1.6.2}"
export CNI_OLARES_VERSION="${CNI_OLARES_VERSION:-v1.6.2-olares1}"
DIST="${ROOT}/dist"
BIN="${ROOT}/bin"
mkdir -p "${DIST}" "${BIN}"

chmod +x "${ROOT}/scripts/build-dhcp.sh"
chmod +x "${ROOT}/.github/scripts/repack-olares-cni.sh"
chmod +x "${ROOT}/.github/scripts/verify-olares-cni-repack.sh"

for GOARCH in amd64 arm64; do
  GOARCH="${GOARCH}" OUT="${BIN}/dhcp-linux-${GOARCH}" "${ROOT}/scripts/build-dhcp.sh"
done

repack_one() {
  local goarch="$1" official_arch="$2"
  GOARCH="${goarch}" OFFICIAL_ARCH="${official_arch}" \
    DHCP_BIN="${BIN}/dhcp-linux-${goarch}" OUT_DIR="${DIST}" \
    "${ROOT}/.github/scripts/repack-olares-cni.sh"
  OFFICIAL_ARCH="${official_arch}" OUT_DIR="${DIST}" \
    "${ROOT}/.github/scripts/verify-olares-cni-repack.sh"
}

repack_one amd64 amd64
repack_one arm64 arm64
repack_one arm64 arm

(
  cd "${DIST}"
  sha256sum cni-plugins-linux-*-"${CNI_OLARES_VERSION}.tgz" > checksums.sha256
  cat checksums.sha256
)

echo "OK: artifacts in ${DIST}/"
