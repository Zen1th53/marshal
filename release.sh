#!/bin/sh
# Builds what a release consists of: Marshal for macOS and Linux, each for amd64 and
# arm64, packed as install.sh and the update inside Marshal expect it, and
# checksums.txt over all of them. It publishes nothing. The commit is the last one, so
# commit first.
#
#   ./release.sh <version> [folder]   such as 1.2.0; the folder is new (default: dist)

set -eu

cd "$(dirname "$0")"
version="${1:-}"
out="${2:-dist}"
printf '%s\n' "$version" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$' || {
    echo "release.sh: name the version, such as 1.2.0" >&2
    exit 2
}
[ ! -e "$out" ] || {
    echo "release.sh: $out is there already" >&2
    exit 2
}
[ -z "$(git status --porcelain)" ] || {
    echo "release.sh: not everything is committed" >&2
    exit 2
}

setup="github.com/Zen1th53/marshal/internal/install/setup"
# The date of the commit, so that the same commit gives the same programs.
date=$(TZ=UTC git show -s --format=%cd --date=format-local:%Y-%m-%dT%H:%M:%SZ HEAD)
flags="-s -w -X $setup.version=$version -X $setup.commit=$(git rev-parse HEAD) -X $setup.date=$date"

mkdir -p "$out"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
for os in darwin linux; do
    for arch in amd64 arm64; do
        CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -buildvcs=false -ldflags "$flags" -o "$work/marshal" ./cmd/marshal
        cp LICENSE "$work/LICENSE"
        # Without the variable macOS packs files of its own beside them.
        COPYFILE_DISABLE=1 tar -czf "$out/marshal_${version}_${os}_${arch}.tar.gz" -C "$work" marshal LICENSE
    done
done
cd "$out"
if command -v sha256sum >/dev/null 2>&1; then
    sha256sum marshal_*.tar.gz >checksums.txt
else
    shasum -a 256 marshal_*.tar.gz >checksums.txt
fi
cat checksums.txt
