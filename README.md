# Marshal

Marshal drives coding-agent command-line programs and shows their work in a Web
window and in a terminal window. This branch holds Marshal rebuilt as a strict
tree: one root, branches that only go downward, one folder for each node.

All ten branches are connected in the root. A message goes from either window to
Claude Code, Codex or Antigravity, the reply streams back into both windows, and
the conversation is kept. Settings, plans, workers, reviews, merges, memories, the
map of the project, logs, updates and reports are in the windows, each by a click.
The automatic tests use a played engine only.

Build and check (Go 1.26.12 or newer):

    go build ./...
    go vet ./...
    go run ./tools/treecheck
    go run ./tools/deadcheck
    go test ./...

Build the two programs, for macOS (arm64) and Linux (amd64), into `bin/`, with
version, commit and date in them:

    ./build.sh

It runs this line for each of them (`$setup` is
`github.com/Zen1th53/marshal/internal/install/setup`):

    go build -ldflags "-X $setup.version=1.1.0-tree -X $setup.commit=$(git rev-parse HEAD) -X $setup.date=$(date -u +%Y-%m-%dT%H:%M:%SZ)" -o <file> ./cmd/marshal

A version with a dash in it is a trial build: it sends no reports and does not
update itself.

Build what a release consists of, for macOS and Linux on both processors, with
`checksums.txt`; it publishes nothing:

    ./release.sh 1.2.0

The whole way of a release, and its rehearsal, are in [RELEASE.md](RELEASE.md).

For users: [installing by hand and on Windows](docs/install.md), and
[what each setting does](docs/settings.md).

Look at the tree:

    go run ./cmd/marshal tree
    go run ./cmd/marshal tree architecture/point

The rules, and how to add a node, are in [TREE.md](TREE.md).

Licence: see [LICENSE](LICENSE).
