#!/bin/sh
# Builds Marshal for macOS (arm64) and Linux (amd64) with its version, commit and
# date in it. The commit is the last one, so commit first. Before that it refuses a tree
# that is none any more, and functions that the program never reaches.
#
#   ./build.sh [folder]   the folder for the two programs (default: bin)

set -eu

cd "$(dirname "$0")"
out="${1:-bin}"
version="1.1.0-tree"
setup="github.com/Zen1th53/marshal/internal/install/setup"
flags="-X $setup.version=$version -X $setup.commit=$(git rev-parse HEAD) -X $setup.date=$(date -u +%Y-%m-%dT%H:%M:%SZ)"

go run ./tools/treecheck
go run ./tools/deadcheck

mkdir -p "$out"
GOOS=darwin GOARCH=arm64 go build -ldflags "$flags" -o "$out/marshal-darwin-arm64" ./cmd/marshal
GOOS=linux GOARCH=amd64 go build -ldflags "$flags" -o "$out/marshal-linux-amd64" ./cmd/marshal
