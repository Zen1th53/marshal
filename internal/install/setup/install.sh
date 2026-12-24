#!/bin/sh
# Marshal installer.
#
# Downloads the newest release for this computer, checks it against the
# checksums of the release and puts it into ~/.local/bin. It never asks for more
# rights than you have, installs nothing else and changes no other file.
#
#   MARSHAL_VERSION      the release to install (default: the newest)
#   MARSHAL_INSTALL_DIR  the folder to install into (default: ~/.local/bin)

set -eu

repo="Zen1th53/marshal"
dir="${MARSHAL_INSTALL_DIR:-$HOME/.local/bin}"
tag="${MARSHAL_VERSION:-}"

say() { printf '%s\n' "$*" >&2; }
die() {
    say "marshal: $*"
    exit 1
}

case $(uname -s) in
    Linux) os="linux" ;;
    Darwin) os="darwin" ;;
    *) die "there is no Marshal for $(uname -s), only for Linux and macOS" ;;
esac
case $(uname -m) in
    x86_64 | amd64) arch="amd64" ;;
    aarch64 | arm64) arch="arm64" ;;
    *) die "there is no Marshal for the processor $(uname -m), only for amd64 and arm64" ;;
esac

for tool in curl tar; do
    command -v "$tool" >/dev/null 2>&1 || die "$tool is needed to install Marshal and is not on this computer"
done
if command -v sha256sum >/dev/null 2>&1; then
    checksum="sha256sum"
elif command -v shasum >/dev/null 2>&1; then
    checksum="shasum -a 256"
else
    die "sha256sum or shasum is needed to check the download, and neither is on this computer"
fi

# A slow connection may take its time; one that stops delivering is given up.
fetch() {
    curl -fsSL --connect-timeout 15 --speed-limit 1024 --speed-time 30 \
        --retry 3 --retry-delay 2 "$@"
}

if [ -z "$tag" ]; then
    tag=$(fetch --max-time 30 "https://api.github.com/repos/$repo/releases/latest" 2>/dev/null |
        sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -n 1) || true
fi
if [ -z "$tag" ]; then
    # The API answers only so often on a shared network. The release page leads
    # to the newest release as well.
    tag=$(curl -fsSIL --connect-timeout 15 --max-time 30 -o /dev/null -w '%{url_effective}' \
        "https://github.com/$repo/releases/latest" 2>/dev/null |
        sed -n 's#.*/releases/tag/\([^/?]*\).*#\1#p') || true
fi
[ -n "$tag" ] || die "the newest release could not be found; check the internet connection and try again"

archive="marshal_${tag#v}_${os}_${arch}.tar.gz"
base="https://github.com/$repo/releases/download/$tag"

tmp=$(mktemp -d)
new=""
trap 'rm -rf "$tmp"; [ -z "$new" ] || rm -f "$new"' EXIT
trap 'exit 1' HUP INT TERM

say "Downloading Marshal $tag for $os/$arch..."
fetch -o "$tmp/$archive" "$base/$archive" || die "$archive could not be downloaded"
fetch --max-time 60 -o "$tmp/checksums.txt" "$base/checksums.txt" ||
    die "the checksums of $tag could not be downloaded, so nothing was installed"

want=$(awk -v name="$archive" '$2 == name || $2 == "*" name { print $1; exit }' "$tmp/checksums.txt")
have=$($checksum "$tmp/$archive" | awk '{ print $1 }')
[ -n "$want" ] && [ "$want" = "$have" ] ||
    die "the download does not match its checksum, so nothing was installed"

tar -xzf "$tmp/$archive" -C "$tmp" marshal || die "$archive could not be unpacked"

# The new file is made beside the old one and then takes its name in one step.
mkdir -p "$dir" || die "the folder $dir could not be made"
new=$(mktemp "$dir/.marshal-install.XXXXXX") || die "files cannot be written in $dir"
cat "$tmp/marshal" >"$new" && chmod 755 "$new" && mv -f "$new" "$dir/marshal" ||
    die "Marshal could not be put into $dir"
new=""

say "Marshal $tag is installed: $dir/marshal"
case ":$PATH:" in
    *":$dir:"*) ;;
    *) say "$dir is not on your PATH yet; add it there to start Marshal by its name." ;;
esac
