#!/bin/bash
# Builds the release archives for one version.
#
#   scripts/release.sh v0.3.0
#
# Writes dist/kfactory_<os>_<arch>.tar.gz, each holding the kfactory binary, LICENSE,
# THIRD_PARTY_NOTICES.txt and README.md. No windows build: the controller and the TUI are not tested there.
# The image is built from the Dockerfile by the release workflow.
set -euo pipefail

VERSION="${1:?usage: scripts/release.sh <version, for example v0.3.0>}"
PLATFORMS="darwin/arm64 darwin/amd64 linux/amd64 linux/arm64"

cd "$(dirname "$0")/.."
rm -rf dist
mkdir -p dist

for p in $PLATFORMS; do
  os="${p%/*}"; arch="${p#*/}"; bin=kfactory
  stage="dist/stage_${os}_${arch}"; archive="kfactory_${os}_${arch}.tar.gz"
  mkdir -p "$stage"
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o "$stage/$bin" .
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" bash internal/licenses.sh > "$stage/THIRD_PARTY_NOTICES.txt"
  cp README.md LICENSE "$stage/"
  tar -C "$stage" -czf "dist/$archive" "$bin" README.md LICENSE THIRD_PARTY_NOTICES.txt
  rm -rf "$stage"
done

scripts/checksums.sh
ls -l dist
