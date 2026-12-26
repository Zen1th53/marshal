package architecture

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/architecture/revisions"
)

func featureProject(t *testing.T) *Project {
	t.Helper()
	t.Setenv("PATH", "")
	p := must(New().Open(Needs{Folder: t.TempDir(), Keep: t.TempDir()}))
	t.Cleanup(func() { p.Close() })
	return p
}

func TestFirstShop(t *testing.T) {
	p := featureProject(t)
	ctx := t.Context()
	request := "Build a shop with accounts and orders."
	choice := "Change the plan"
	var staged []string
	n := TreeNeeds{
		Ask: func(_ context.Context, prompt string) (string, error) {
			if !strings.Contains(prompt, request) {
				t.Fatal(prompt)
			}
			return `{"name":"Shop","does":"Runs the shop.","language":"go","branches":[{"name":"accounts","does":"Manages accounts.","imports":["example.org/auth"]},{"name":"orders","does":"Takes orders."}]}`, nil
		},
		Choose: func(_ context.Context, q string, options []string) (string, error) {
			if !strings.Contains(q, "orders — Takes orders.") || !strings.Contains(q, "accounts — Manages accounts.") || !slices.Equal(options, []string{"Start this tree", "Change the plan"}) {
				t.Fatal(q, options)
			}
			return choice, nil
		},
		Prepare: func(_ context.Context, files []string) error {
			if !must(p.Map()).Accepted {
				t.Fatal("no accepted tree before Git setup")
			}
			staged = files
			return nil
		},
	}
	if _, _, err := p.FirstFeature(ctx, request, n); err != nil || len(must(os.ReadDir(p.folder))) != 0 || staged != nil {
		t.Fatal(err, staged)
	}
	choice = "Start this tree"
	r, m, err := p.FirstFeature(ctx, request, n)
	if err != nil || !m.Accepted || m.Revision != 1 || len(m.Parts) != 3 || !reflect.DeepEqual(m, must(p.Map())) {
		t.Fatal(m, err)
	}
	want := []string{"TREE.md", "go.mod", "src/accounts/doc.go", "src/accounts/node.json", "src/doc.go", "src/main.go", "src/node.json", "src/orders/doc.go", "src/orders/node.json"}
	if !slices.Equal(staged, want) {
		t.Fatal(staged)
	}
	sources := map[string]bool{}
	for _, file := range want {
		data := must(os.ReadFile(filepath.Join(p.folder, file)))
		sources[file] = strings.HasSuffix(file, ".go")
		if !strings.HasSuffix(file, "node.json") {
			continue
		}
		var c struct {
			Address, Does     string
			Children, Imports []string
		}
		if err := json.Unmarshal(data, &c); err != nil {
			t.Fatal(err)
		}
		if file != filepath.Join("src", c.Address, "node.json") || c.Children == nil {
			t.Fatal(c)
		}
		switch c.Address {
		case "":
			if !slices.Equal(c.Children, []string{"accounts", "orders"}) || c.Imports != nil {
				t.Fatal(c)
			}
		case "accounts":
			if !slices.Equal(c.Imports, []string{"example.org/auth"}) {
				t.Fatal(c)
			}
		case "orders":
			if len(c.Children) != 0 || c.Imports == nil || c.Does != "Takes orders." {
				t.Fatal(c)
			}
		}
	}
	rev := must(p.book.Newest(true))
	if wrong := revisions.Check(rev.Map, sources); len(wrong) > 0 {
		t.Fatal(wrong)
	}
	for _, part := range r.Parts[1:] {
		if part.Parent != r.Parts[0].ID || !slices.ContainsFunc(m.Parts, func(x Part) bool { return x.ID == part.ID && x.Name == part.Address }) {
			t.Fatal(part)
		}
	}
}

func TestExistingFeature(t *testing.T) {
	p := featureProject(t)
	ctx := t.Context()
	if _, err := p.TreeBaseline(); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	for _, dir := range []string{"a/empty", "b/deep"} {
		if err := os.MkdirAll(filepath.Join(p.folder, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	old := map[string]string{
		"main.js":       "import './b/deep/job.js'\n",
		"a/ui.js":       "import '../main.js'\nimport '../b/list.js'\n",
		"b/list.js":     "import './deep/job.js'\n",
		"b/deep/job.js": "export const count = 1\n",
		"other.rb":      "puts 1\n",
	}
	for file, body := range old {
		if err := os.WriteFile(filepath.Join(p.folder, file), []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	actions := []string{"Show tree breaks", "Leave as it is", "Grow a branch", "Connect the branch"}
	n := TreeNeeds{
		Choose: func(_ context.Context, q string, options []string) (string, error) {
			answer := actions[0]
			actions = actions[1:]
			if !slices.Contains(options, answer) {
				t.Fatal(options)
			}
			if answer == "Leave as it is" {
				for _, want := range []string{"a/ui.js:1 — upward", "a/ui.js:2 — sideways", "main.js:1 — skipped level", "Could not check", "other.rb"} {
					if !strings.Contains(q, want) {
						t.Fatal(q)
					}
				}
			}
			if answer == "Connect the branch" && q != "main.js — Import the new cart." {
				t.Fatal(q)
			}
			return answer, nil
		},
		Suggest: func(_ context.Context, feature string, before TreeReading) (TreeGrowth, error) {
			if feature != "Add a cart" || len(before.Parts) != 5 {
				t.Fatal(feature, before)
			}
			return TreeGrowth{Parent: "a/empty", Language: "javascript", Branch: TreeBranch{Name: "cart", Does: "Holds items."}, JoinFile: "main.js", JoinChange: "Import the new cart."}, nil
		},
	}
	r, _, err := p.FirstFeature(ctx, "Add a cart", n)
	if err != nil || len(r.Before.Breaks) != 3 || len(must(os.ReadDir(filepath.Join(p.folder, "a/empty")))) != 0 {
		t.Fatal(r, err)
	}
	r, _, err = p.FirstFeature(ctx, "Add a cart", n)
	if err != nil || r.Head != "a/empty/cart" || r.JoinFile != "main.js" || len(actions) != 0 || len(r.Files) != 2 {
		t.Fatal(r, err)
	}
	if strings.Contains(r.Parts[0].ID, "/") || !strings.Contains(string(must(os.ReadFile(filepath.Join(p.folder, r.Head, "node.json")))), r.Head) {
		t.Fatal(r)
	}
	for file, body := range old {
		if string(must(os.ReadFile(filepath.Join(p.folder, file)))) != body {
			t.Fatal(file)
		}
	}
	n.Choose = func(context.Context, string, []string) (string, error) { return "Grow a branch", nil }
	n.Suggest = func(context.Context, string, TreeReading) (TreeGrowth, error) {
		return TreeGrowth{Language: "python", Branch: TreeBranch{Name: "orders", Does: "Takes orders."}}, nil
	}
	separate, _, err := p.FirstFeature(ctx, "Take orders", n)
	if err != nil || separate.Head != "orders" || separate.JoinFile != "" || !strings.Contains(separate.Note, "separate") || !slices.Contains(separate.Files, "orders/__init__.py") {
		t.Fatal(separate, err)
	}
	if !reflect.DeepEqual(must(p.TreeBaseline()), r.Before) {
		t.Fatal("lost the original reading")
	}
	if _, err := p.Map(); !errors.Is(err, ErrNoMap) {
		t.Fatal(err)
	}
}
