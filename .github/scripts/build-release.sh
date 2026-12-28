#!/usr/bin/env bash
# Builds the release binaries and their checksums into dist/.
# Usage: build-release.sh <version>, e.g. v0.5.0.
set -euo pipefail
cd "$(dirname "$0")/../.."
version="${1:?usage: build-release.sh <version>}"

mkdir -p dist
for target in darwin/arm64 darwin/amd64 linux/arm64 linux/amd64; do
  CGO_ENABLED=0 GOOS="${target%/*}" GOARCH="${target#*/}" \
    go build -trimpath -ldflags "-s -w -X main.version=$version" \
    -o "dist/taskroll-${target%/*}-${target#*/}" ./cmd/taskroll
done
cd dist
if command -v sha256sum >/dev/null; then sha256sum taskroll-*; else shasum -a 256 taskroll-*; fi > checksums.txt
