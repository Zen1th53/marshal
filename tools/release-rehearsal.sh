#!/bin/sh
# Does everything of a release but publishing it: the whole check, then the four
# archives and checksums.txt by release.sh, and a look at what came out. The release
# workflow runs this same script. Commit first.
#
#   tools/release-rehearsal.sh <version> <folder>   such as 1.2.0; the folder is new
#
#   MAX_LOAD   wait before each heavy step until the computer's load is below this number

set -eu

cd "$(dirname "$0")/.."
version="${1:-}"
out="${2:-}"
[ -n "$version" ] && [ -n "$out" ] || {
    echo "release-rehearsal.sh: name the version and a new folder" >&2
    exit 2
}
# The checks take minutes, so what release.sh would refuse at the end is refused now.
[ ! -e "$out" ] && [ -z "$(git status --porcelain)" ] || {
    echo "release-rehearsal.sh: $out is there already, or not everything is committed" >&2
    exit 2
}

# No test looks for a server or a browser.
export MARSHAL_CLOUD_ENDPOINT=off MARSHAL_WEB_OPEN=0

step() {
    while [ -n "${MAX_LOAD:-}" ] &&
        [ "$(uptime | sed 's/.*load average[s]*: *\([0-9]*\).*/\1/')" -ge "$MAX_LOAD" ]; do
        sleep 5
    done
    echo "== $*"
    "$@"
}

step go build ./...
step go vet ./...
step go run ./tools/treecheck
step go run ./tools/deadcheck
step go test -timeout 30m ./...
step ./release.sh "$version" "$out"

cd "$out"
echo "== The checksums"
if command -v sha256sum >/dev/null 2>&1; then
    sha256sum -c checksums.txt
else
    shasum -a 256 -c checksums.txt
fi
[ "$(ls | wc -l)" -eq 5 ] && [ "$(wc -l <checksums.txt)" -eq 4 ] || {
    echo "release-rehearsal.sh: there have to be four archives and checksums.txt" >&2
    exit 1
}

echo "== The program for this computer"
system=$(uname -s | tr '[:upper:]' '[:lower:]')
case $(uname -m) in
    x86_64 | amd64) processor=amd64 ;;
    *) processor=arm64 ;;
esac
archive="$PWD/marshal_${version}_${system}_${processor}.tar.gz"
commit=$(git -C "$OLDPWD" rev-parse --short=9 HEAD)
unpacked=$(mktemp -d)
trap 'rm -rf "$unpacked"' EXIT
cd "$unpacked"
tar -xzf "$archive"
ls -l
said=$(./marshal version)
echo "$said"
case "$said" in
    "marshal $version, commit $commit,"*) ;;
    *)
        echo "release-rehearsal.sh: the program does not name version $version and commit $commit" >&2
        exit 1
        ;;
esac
./marshal tree >tree.txt
echo "marshal tree: $(wc -l <tree.txt | tr -d ' ') lines, the first one:"
head -n 1 tree.txt

echo "== The sizes in bytes"
wc -c "${archive%/*}"/*
echo "Nothing was published."
