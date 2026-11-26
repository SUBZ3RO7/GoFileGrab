#!/usr/bin/env bash
set -euo pipefail

repository_root="$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
cd -- "$repository_root"

binary_name=gofilegrab
if [[ "$(go env GOOS)" == windows ]]; then
  binary_name=gofilegrab.exe
fi
mkdir -p bin
CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags='-s -w' -o "bin/$binary_name" .
printf 'Built bin/%s\n' "$binary_name"
