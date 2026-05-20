#!/usr/bin/env bash
# Build dhcp CNI plugin from repository root (requires go.mod here).
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "${ROOT}"

export CGO_ENABLED=0
export GOOS="${GOOS:-linux}"
export GOARCH="${GOARCH:-amd64}"
BUILD_VERSION="${BUILD_VERSION:-v1.6.2-olares1}"
BUILD_COMMIT="${BUILD_COMMIT:-$(git rev-parse --short HEAD 2>/dev/null || echo unknown)}"

mkdir -p "${ROOT}/bin"
OUT="${OUT:-${ROOT}/bin/dhcp-linux-${GOARCH}}"

LDFLAGS="-extldflags -static"
LDFLAGS+=" -X github.com/containernetworking/plugins/pkg/utils/buildversion.BuildVersion=${BUILD_VERSION}"
LDFLAGS+=" -X github.com/containernetworking/plugins/pkg/utils/buildversion.BuildCommit=${BUILD_COMMIT}"

echo "Building dhcp -> ${OUT}"
echo "  BUILD_VERSION=${BUILD_VERSION}"
echo "  BUILD_COMMIT=${BUILD_COMMIT}"

go build -trimpath -ldflags "${LDFLAGS}" -o "${OUT}" ./plugins/ipam/dhcp

echo "Smoke:"
HOST_ARCH="$(uname -m)"
CAN_RUN=0
if [[ "${GOARCH}" == "amd64" && "${HOST_ARCH}" =~ ^(x86_64|amd64)$ ]]; then
  CAN_RUN=1
elif [[ "${GOARCH}" == "arm64" && "${HOST_ARCH}" =~ ^(aarch64|arm64)$ ]]; then
  CAN_RUN=1
fi
if [[ "${CAN_RUN}" == 1 ]]; then
  "${OUT}" 2>&1 | head -2 || true
else
  echo "(skip execute: GOARCH=${GOARCH} on host ${HOST_ARCH})"
fi
go version -m "${OUT}" 2>/dev/null | head -3 || true
sha256sum "${OUT}"
echo "OK: ${OUT}"
