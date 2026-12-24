# Marshal

Marshal drives coding-agent command-line programs and shows their work in a Web
window and in a terminal window. This branch holds Marshal rebuilt as a strict
tree: one root, branches that only go downward, one folder for each node. So far
it holds the empty tree and no features.

Build and check (Go 1.26.12 or newer):

    go build ./...
    go vet ./...
    go run ./tools/treecheck
    go test ./...

Look at the tree:

    go run ./cmd/marshal tree
    go run ./cmd/marshal tree architecture/point

The rules, and how to add a node, are in [TREE.md](TREE.md).

Licence: see [LICENSE](LICENSE).
