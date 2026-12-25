# The tree

Marshal's code is one tree. Read this page before you change anything. The rules:

1. There is one root. Branches go only downward and never reference each other.
2. What two branches both need is written in each of them. Nothing is shared.
3. Exactly one path leads from the root to any node. That path is the logic.
4. A new feature is a new branch, or a new node under the father that fits best.
   Existing nodes are not reopened to make room for it.
5. The place to change is found by its address, not by reading all the code.
6. Each builder has one branch head and writes everything below it alone.
   You own your branch head's folder and everything below it. You never edit
   another branch, the root, `tools/` or the files at the repository root. The one
   exception is `go.mod` and `go.sum`, changed only by `go get` for a module listed
   in your head's `node.json`. If you need anything else from there, write it in
   your hand-in.

## Folder = address

The node `architecture/point` lives in `internal/architecture/point/`. The root
has the address `""` and lives in `internal/marshal/`. Every folder below
`internal/` is a node, also one that only holds assets. It has:

- `node.json`: `address`, `does` (one line) and `children` (names of its sub-folders);
- `doc.go`: the package comment, with the same line and the address; then its own code.

`testdata` folders are not nodes and are not checked.

The package is named after the folder. If that name is a Go keyword or reads like
something from the standard library, add `node`: `project/open` is `package opennode`.

To find a place: `go run ./cmd/marshal tree`, then `... tree architecture/point`.

## Imports and what a branch needs

A father imports its own children. The root imports the branch heads. Nothing else
in this repository is imported. The Go standard library is free for everyone. A
third-party module is listed by its branch: `"imports": ["example.org/module"]` in
the head's `node.json`. List the module in `imports` of your head's `node.json`, then run
`go get <module>` in your worktree: `go.mod` and `go.sum` are the only root files a
builder may change, and only by `go get` for a module he listed.

A node declares what it needs as its own small types. Its father passes the values
in and gets values or a stream back. When two branches meet, each has its own types
and the root converts. The compiled example is `Info` in every `head.go`, which
`internal/marshal/heads.go` converts into the root's own `head`. With a function:

    // internal/web: what web needs, in its own words
    type Message struct{ Text string }
    type Needs struct{ Send func(Message) error }
    func (h *Head) Connect(n Needs) { h.needs = n }

    // internal/conversation: what conversation can do, in its own words
    type Order struct{ Text string }
    func (h *Head) Take(o Order) error { ... }

    // internal/marshal: only the root sees both
    w.Connect(web.Needs{Send: func(m web.Message) error {
        return c.Take(conversation.Order{Text: m.Text})
    }})

The root calls `New()` and `Describe()` of every head: keep both as they are and add
your own methods beside them. Say in your hand-in what the root has to connect.

## Add a leaf (example: `conversation/compose/draft`)

1. Make `internal/conversation/compose/draft/node.json`:
   `{"address": "conversation/compose/draft", "does": "Keeps the unsent text.", "children": []}`
2. Make `doc.go` beside it: the same line as the package comment, then `package draft`.
3. Add `"draft"` to `children` in the father's `node.json`. No other file changes.
4. Run `go build ./... && go vet ./... && go run ./tools/treecheck && go test ./...`.

## Add a branch (only whoever keeps the root)

1. Make `internal/<branch>/` with `node.json` and `doc.go`, as for a leaf.
2. Copy `head.go` from another branch; change the package name and the address.
3. Add the branch to `children` in `internal/marshal/node.json` and to `heads.go`.

## What `go run ./tools/treecheck` refuses

- an import of another branch, of anything but a direct child, or of a `testdata` folder;
- a package outside the tree, or a folder or package named `common`, `util`, `utils`,
  `shared`, `core`, `types`, `model`, `helpers`, `lib` or `pkg`;
- a folder without a `node.json`, a wrong `address`, or `children` that differ from the
  sub-folders; a third-party import that the branch head does not list.

## What `go run ./tools/deadcheck` refuses

- a function that nothing in the joined program reaches, on macOS or on Linux; `build.sh` and CI run it;
- a name in `unreachable.txt`, the short list of what is unreachable on purpose, that is reached or gone.
  Remove what nothing calls. If the root is yet to call it, say so in your hand-in: the root's keeper adds the line.
