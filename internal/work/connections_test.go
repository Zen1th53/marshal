//go:build unix

package work

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/work/deliver"
)

// Both workers start before either connection. The root is one line, so
// a second edit based on the original line would conflict with the first.
func TestTwoConnectionsToOneRoot(t *testing.T) {
	n := shop(t)
	n.Engine = Engine{
		OpenFor: func(_ context.Context, o Opening) (Session, error) { return o.Folder, nil },
		Close:   func(Session) {},
		Send: func(_ context.Context, s Session, m Message) <-chan Event {
			folder := s.(string)
			data, err := os.ReadFile(filepath.Join(folder, "main.go"))
			if err != nil {
				t.Error(err)
			}
			name := "basket"
			if strings.Contains(m.Text, "register orders") {
				name = "orders"
			}
			put(t, folder, "main.go", string(data)+" "+name)
			ch := make(chan Event, 1)
			ch <- Event{Kind: Finished}
			close(ch)
			return ch
		},
	}
	h := connected(n)
	defer h.Close()
	main := "base"
	line := map[string]string{"base": "shop", "basket": "shop", "orders": "shop"}
	parent := map[string]string{}
	h.workers.Git = func(_ context.Context, dir string, a ...string) (string, string, int) {
		switch a[0] {
		case "rev-parse":
			name := strings.TrimSuffix(strings.TrimPrefix(a[3], "refs/heads/"), "^{commit}")
			if name == "main" {
				name = main
			}
			return name, "", 0
		case "worktree":
			if a[1] == "add" {
				folder := a[len(a)-2]
				if err := os.MkdirAll(folder, 0700); err != nil {
					t.Error(err)
				}
				put(t, folder, "main.go", line[a[len(a)-1]])
			}
		case "add":
		case "write-tree":
			data, err := os.ReadFile(filepath.Join(dir, "main.go"))
			if err != nil {
				t.Error(err)
			}
			return string(data), "", 0
		case "commit-tree":
			id := newID()
			line[id], parent[id] = a[1], a[3]
			return id, "", 0
		case "merge-base":
			return "", "", 1
		case "merge-tree":
			left, right := a[len(a)-2], a[len(a)-1]
			if right == "basket" || right == "orders" {
				return line[left], "", 0
			}
			if line[left] != line[parent[right]] {
				return "", "", 1
			}
			return line[right], "", 0
		case "diff-tree":
			return "M\x00main.go\x00", "", 0
		case "update-ref":
			if a[3] != "refs/heads/main" || a[5] != main {
				return "", "", 1
			}
			main = a[4]
		default:
			t.Error(a)
			return "", "", 1
		}
		return "", "", 0
	}
	for _, name := range []string{"basket", "orders"} {
		k := kept{Run: Run{ID: name, Branch: name, Commit: name, Base: "base", Into: "main", State: RunFinished, Join: []string{"main.go register " + name}}, Top: n.Folder, Owner: name, Scope: TreeHead{Folder: "src/" + name}, Choice: EngineChoice{Engine: "played"}}
		if err := h.save(k); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"basket", "orders"} {
		k, err := h.load(name)
		if err != nil {
			t.Fatal(err)
		}
		var last Event
		for last = range h.JoinTreeAt(t.Context(), name, k.decision()) {
		}
		if last.Kind != Finished {
			t.Fatal(last)
		}
		k, err = h.load(name)
		if err != nil {
			t.Fatal(err)
		}
		_, err = deliver.Merge(t.Context(), deliver.Git(h.workers.Git), k.Top, k.Branch, k.Into, name, k.Commit, func(base, result string) (string, error) {
			return h.checkedTree(t.Context(), &k, base, result, true)
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if line[main] != "shop basket orders" {
		t.Fatal(line[main])
	}
}
