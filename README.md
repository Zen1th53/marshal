# Marshal

Marshal drives coding-agent command-line programs and shows their work in a Web
window and in a terminal window. This branch holds Marshal rebuilt as a strict
tree: one root, branches that only go downward, one folder for each node.

All ten branches are connected in the root. A message goes from either window to
an engine, the reply streams back, and the conversation is kept. A new
conversation starts with the engine, model and effort of the settings, and the
engine gets Marshal's own tools for the project's memory and for finding places in
the code. This was tested with a played engine only. The windows cannot show the
settings, the map, the memories, the workers and the updates yet.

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
