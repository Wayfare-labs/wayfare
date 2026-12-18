#!/usr/bin/env bash
# The single reproducible build recipe used by the Makefile, the Dockerfile
# and CI (issue #1068).
#
# Flags, in one place so the recipe CI verifies is the recipe the image ships:
#   CGO_ENABLED=0     static binary, no host C library input
#   -trimpath         no host filesystem paths in the binary
#   -buildvcs=false   no working-tree git state embedded
#   -ldflags="-s -w"  no symbol table or DWARF debug info
#
# Provenance stamps come from CODE_COMMIT and DATA_COMMIT environment variables
# so the same recipe works in a checkout with .git and in an exported tree or a
# Docker build context without it.
set -euo pipefail

out="${1:?usage: build-reproducible.sh <output> [package]}"
pkg="${2:-./cmd/wayfared}"
code_commit="${CODE_COMMIT:-}"
data_commit="${DATA_COMMIT:-}"

ldflags="-s -w"
if [ -n "$code_commit" ]; then
  ldflags="${ldflags} -X github.com/Wayfare-labs/wayfare/buildinfo.codeCommit=${code_commit}"
fi
if [ -n "$data_commit" ]; then
  ldflags="${ldflags} -X github.com/Wayfare-labs/wayfare/buildinfo.dataCommit=${data_commit}"
fi

CGO_ENABLED=0 GOOS="${GOOS:-linux}" go build \
  -trimpath -buildvcs=false -ldflags="$ldflags" \
  -o "$out" "$pkg"
