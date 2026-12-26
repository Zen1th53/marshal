#!/bin/sh
# Marshal installer.
#
# Downloads the newest release for this computer, checks it against the
# checksums of the release and puts it into ~/.local/bin. When that folder is not
# on your PATH, one line in the start file of your shell adds it. It never asks
# for more rights than you have, installs nothing else and changes no other file.
# At the end it says what else Marshal needs.
#
#   MARSHAL_VERSION         the release to install (default: the newest)
#   MARSHAL_INSTALL_DIR     the folder to install into (default: ~/.local/bin)
#   MARSHAL_NO_MODIFY_PATH  1 leaves the start file of your shell alone
#
# With --dry-run it only says what it would do: it downloads no program and
# changes nothing. Through a pipe:  ... | sh -s -- --dry-run

set -eu

# The one place that says where releases are downloaded from.
repo="Zen1th53/marshal"
dir="${MARSHAL_INSTALL_DIR:-$HOME/.local/bin}"
tag="${MARSHAL_VERSION:-}"

say() { printf '%s\n' "$*" >&2; }
die() {
    say "marshal: $*"
    exit 1
}

dry=""
case "$#:${1:-}" in
    0:) ;;
    1:--dry-run) dry=yes ;;
    *) die "the only thing that can be said here is --dry-run" ;;
esac

case "${MARSHAL_CLOUD_ENDPOINT:-}" in
    [Oo][Ff][Ff]|0|[Ff][Aa][Ll][Ss][Ee]|[Nn][Oo][Nn][Ee]|[Dd][Ii][Ss][Aa][Bb][Ll][Ee][Dd])
        [ -n "$dry" ] && [ -n "$tag" ] || die "Marshal downloads are switched off." ;;
esac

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

case "$tag" in
    *[!A-Za-z0-9._+-]*|.|..) die "The release name is invalid." ;;
esac
case "$dir" in /*) ;; *) dir="$PWD/$dir" ;; esac
[ ! -d "$dir/marshal" ] || die "The destination for the program is a folder."

archive="marshal_${tag#v}_${os}_${arch}.tar.gz"
base="https://github.com/$repo/releases/download/$tag"

if [ -n "$dry" ]; then
    say "This is a dry run: nothing is installed and nothing is changed."
    say "Marshal $tag for $os/$arch would be installed like this:"
    say "  download  $base/$archive"
    say "  download  $base/checksums.txt"
    say "  check     the archive against its line in checksums.txt, with $checksum"
    say "  put       the program into $dir/marshal"
    [ ! -e "$dir/marshal" ] || say "            in place of the one that is there; no copy of it is kept"
else

tmp=$(mktemp -d)
new=""
trap 'rm -rf "$tmp"; [ -z "$new" ] || rm -f "$new"' EXIT
trap 'exit 1' HUP INT TERM

say "Downloading Marshal $tag for $os/$arch..."
fetch -o "$tmp/$archive" "$base/$archive" || die "$archive could not be downloaded"
fetch --max-time 60 -o "$tmp/checksums.txt" "$base/checksums.txt" ||
    die "the checksums of $tag could not be downloaded, so nothing was installed"

want=$(awk -v name="$archive" '$2 == name || $2 == "*" name { print $1 }' "$tmp/checksums.txt")
have=$($checksum "$tmp/$archive" | awk '{ print $1 }')
[ -n "$want" ] && [ "$want" = "$have" ] ||
    die "the download does not match its checksum, so nothing was installed"

tar -xzf "$tmp/$archive" -C "$tmp" marshal || die "$archive could not be unpacked"

[ -s "$tmp/marshal" ] && [ -f "$tmp/marshal" ] && [ ! -L "$tmp/marshal" ] ||
    die "The archive has no regular Marshal program."

# The new file is made beside the old one and then takes its name in one step.
mkdir -p "$dir" || die "the folder $dir could not be made"
# The whole path, since a relative one means something else in another folder.
dir=$(CDPATH="" cd -- "$dir" && pwd -P) || die "the folder for Marshal could not be opened"
new=$(mktemp "$dir/.marshal-install.XXXXXX") || die "files cannot be written in $dir"
cat "$tmp/marshal" >"$new" && chmod 755 "$new" && mv -f "$new" "$dir/marshal" ||
    die "Marshal could not be put into $dir"
new=""

say ""
say "Marshal $tag is installed: $dir/marshal"

fi # dry run

# Make the entire shell entry visible together, even after an interruption.
add_path() {
    mkdir -p "${start%/*}" || return 1
    [ ! -L "$start" ] || return 1
    new=$(mktemp "$start.marshal-path-new.XXXXXX") || return 1
    if [ -e "$start" ]; then
        [ -f "$start" ] && cp -p "$start" "$new" || return 1
    fi
    printf '\n# Added by the Marshal installer\n%s\n' "$line" >>"$new" &&
        mv -f "$new" "$start" || return 1
    new=""
}

todo=""
later() {
    todo="$todo
  - $*"
}

# A shell that is already open does not read its start file again. now is what
# makes marshal known in this one, and run is what starts it.
now=""
run="marshal"
case ":$PATH:" in
    *":$dir:"*) ;;
    *)
        line="export PATH=\"$dir:\$PATH\""
        shell="${SHELL:-}"
        case "${shell##*/}" in
            zsh) start="${ZDOTDIR:-$HOME}/.zshrc" ;;
            bash)
                start="$HOME/.bashrc"
                if [ "$os" = darwin ]; then
                    # bash reads only the first of these three, so a new
                    # .bash_profile would hide the others.
                    start="$HOME/.bash_profile"
                    for file in .profile .bash_login .bash_profile; do
                        [ ! -f "$HOME/$file" ] || start="$HOME/$file"
                    done
                fi
                ;;
            fish)
                start="$HOME/.config/fish/conf.d/marshal.fish"
                line="fish_add_path \"$dir\""
                ;;
            *) start="$HOME/.profile" ;;
        esac
        # In a folder with these signs the line would mean something else.
        plain=yes
        case "$dir" in *[\"\$\`\\:]*) plain="" ;; esac
        if [ -n "$plain" ] && [ -f "$start" ] && grep -Fx "$line" "$start" >/dev/null 2>&1; then
            now="$line"
        elif [ -n "$dry" ] && [ -n "$plain" ] && [ -z "${MARSHAL_NO_MODIFY_PATH:-}" ]; then
            say "  add       this line to $start: $line"
        elif [ -n "$plain" ] && [ -z "${MARSHAL_NO_MODIFY_PATH:-}" ] &&
            add_path 2>/dev/null; then
            say "$dir was added to your PATH in $start, so new terminals know marshal."
            now="$line"
        else
            case "$dir" in
                *\'*) run="\"$dir/marshal\"" ;;
                *) run="'$dir/marshal'" ;;
            esac
            if [ -n "$plain" ]; then
                later "$dir is not on your PATH. To start Marshal by its name, add this line to $start: $line"
            else
                later "$dir is not on your PATH, so Marshal starts only by its whole path."
            fi
        fi
        ;;
esac

# What Marshal needs is only looked for and named here, never installed.
have() { command -v "$1" >/dev/null 2>&1; }

# macOS always has a /usr/bin/git, which only offers to install the real one.
git=yes
if ! have git; then
    git=""
elif [ "$os" = darwin ] && [ "$(command -v git)" = /usr/bin/git ] && ! xcode-select -p >/dev/null 2>&1; then
    git=""
fi
if [ -z "$git" ]; then
    sudo="sudo "
    [ "$(id -u)" != 0 ] || sudo=""
    get="see https://git-scm.com/downloads"
    if [ "$os" = darwin ]; then
        if have brew; then get="brew install git"; else get="xcode-select --install"; fi
    elif have pacman; then
        get="${sudo}pacman -S --needed git"
    elif have apt-get; then
        get="${sudo}apt-get install git"
    elif have dnf; then
        get="${sudo}dnf install git"
    elif have zypper; then
        get="${sudo}zypper install git"
    elif have apk; then
        get="${sudo}apk add git"
    elif have brew; then
        get="brew install git"
    fi
    later "Git is missing, and Marshal needs it to keep track of changes: $get"
fi

if have claude || have codex; then
    node=""
    if have node && have npm; then
        node=$(node --version 2>/dev/null | sed -n 's/^v\([0-9][0-9]*\)\..*/\1/p') || true
    fi
    [ "${node:-0}" -ge 22 ] ||
        later "Claude Code and Codex need Node.js 22 or newer with npm: https://nodejs.org/en/download"
elif ! have agy; then
    later "Marshal works with an engine, and one is enough: Claude Code, Codex or Antigravity. Marshal shows you where to get them."
fi

if [ -n "$todo" ]; then
    say ""
    say "Still to do:$todo"
fi
[ -z "$dry" ] || exit 0
say ""
if [ -z "$git" ]; then
    say "Marshal can work as soon as Git is there."
    exit 1
fi
say "To start it, go to the folder of your project:"
[ -z "$now" ] || say "  $now   # only in this terminal"
say "  cd your-project && $run"
