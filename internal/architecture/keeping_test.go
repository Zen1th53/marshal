package architecture

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/architecture/revisions"
)

func TestMapPublication(t *testing.T) {
	p := open(t, nil)
	first := handMap(t, p)
	if err := p.Accept(first.Revision, first.Digest); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(p.keep, "map")
	// The only visible residue before publication is a partial temporary file.
	written(t, dir, map[string]string{"new-interrupted": "{"})
	q := must(New().Open(Needs{Folder: p.folder, Keep: p.keep}))
	defer q.Close()
	if m := must(q.Map()); !m.Accepted || m.Digest != first.Digest {
		t.Fatal(m)
	}
	same := sample(t)
	slices.Reverse(same.Parts)
	for _, part := range same.Parts {
		slices.Reverse(part.Files)
	}
	if m := save(t, q, same, 1, "reordered"); m.Revision != 1 || m.Digest != first.Digest {
		t.Fatal(m)
	}
	start := make(chan struct{})
	result := make(chan error, 2)
	for i, writer := range []*Project{p, q} {
		next := sample(t)
		next.Title = fmt.Sprint(i)
		go func() { <-start; _, err := writer.book.Save(next, 1, "edit", revisions.By{}); result <- err }()
	}
	close(start)
	a, b := <-result, <-result
	if a != nil {
		a, b = b, a
	}
	if a != nil || !errors.Is(b, ErrMapChanged) {
		t.Fatal(a, b)
	}
	if m := must(p.Map()); m.Revision != 2 || m.Digest == first.Digest || m.Accepted {
		t.Fatal(m)
	}
	for _, file := range []string{"000001.accepted", "000002.json"} {
		written(t, dir, map[string]string{file: "broken"})
		n := 1
		if strings.HasSuffix(file, "json") {
			n = 2
		}
		if _, err := q.MapAt(n); err == nil || !strings.Contains(err.Error(), "damaged") {
			t.Errorf("%s: %v", file, err)
		}
		if n == 2 {
			if _, err := q.book.Save(same, 2, "edit", revisions.By{}); err == nil {
				t.Error("saved over damaged map")
			}
		}
		if string(must(os.ReadFile(filepath.Join(dir, file)))) != "broken" {
			t.Error("overwritten", file)
		}
	}
}

func TestFollowingMatchesFreshTree(t *testing.T) {
	p := holding(t, map[string]string{
		"node.json":   `{"address":"","does":"Runs.","children":["a","b"]}`,
		"a/node.json": `{"address":"a","does":"Calls.","children":[]}`,
		"b/node.json": `{"address":"b","does":"Answers.","children":[]}`,
		"a/call.ts":   "import '../b/reply'",
		"b/reply.ts":  "export const n=1",
	})
	p.converseWith = nil
	var last Map
	verify := func(changed bool, lines int) {
		t.Helper()
		m := must(p.FollowTree(t.Context()))
		fresh := must(New().Open(Needs{Folder: p.folder, Keep: t.TempDir()}))
		defer fresh.Close()
		want := must(fresh.FollowTree(t.Context()))
		next := last.Revision
		if changed {
			next++
		}
		if !m.Accepted || m.Digest != want.Digest || len(m.Lines) != lines || m.Revision != next || (m.Digest != last.Digest) != changed {
			t.Errorf("got %+v want %+v", m, want)
		}
		last = m
	}
	verify(true, 1)
	written(t, p.folder, map[string]string{"b/reply.ts": "export const n=2"})
	verify(false, 1)
	written(t, p.folder, map[string]string{"a/call.ts": "export {}"})
	verify(true, 0)
	written(t, p.folder, map[string]string{"b/extra.js": "import '../a/call'"})
	verify(true, 1)
	for _, pair := range [][2]string{{"a/call.ts", "a/new.ts"}, {"a/new.ts", "b/new.ts"}} {
		if err := os.Rename(filepath.Join(p.folder, pair[0]), filepath.Join(p.folder, pair[1])); err != nil {
			t.Fatal(err)
		}
		verify(true, 0)
	}
	if err := os.Remove(filepath.Join(p.folder, "b/new.ts")); err != nil {
		t.Fatal(err)
	}
	verify(true, 0)
}

func TestWorkBoundary(t *testing.T) {
	base := map[string]treeFile{"a/main.ts": text(""), "b/file.ts": text("")}
	for _, pair := range [][2]string{{"a/main.ts", "b/new.ts"}, {"b/file.ts", "a/new.ts"}, {"b/file.ts", "b/new.ts"}} {
		after := maps.Clone(base)
		after[pair[1]] = after[pair[0]]
		delete(after, pair[0])
		c := check(".", "a", base, after)
		for _, f := range pair {
			if strings.HasPrefix(f, "b/") && (!c.NeedsRepair() || !slices.ContainsFunc(c.Findings, func(x TreeFinding) bool { return x.File == f })) {
				t.Error(pair, c)
			}
		}
	}
	mode := maps.Clone(base)
	mode["b/file.ts"] = treeFile{mode: 0111}
	if !check(".", "a", base, mode).NeedsRepair() {
		t.Error("outside mode")
	}
	if !check(".", "a", base, with(base, "a/main.ts", "export * from '../b/file'")).NeedsRepair() {
		t.Error("sideways")
	}
	if c := check(".", "a", base, with(base, "a/main.ts", "import '../../other'")); !c.NeedsRepair() {
		t.Error("escaped project")
	}
	if c := check(".", "a", base, with(base, "a/new.rs", "fn main(){}")); len(c.Limits) == 0 || c.NeedsRepair() {
		t.Error(c)
	}
	for i := range 20 {
		file := fmt.Sprintf("a/page%d.vue", i)
		body := []string{
			`<!-- <script>import '../b/file'</script> --><script>import './main'</script>`,
			`<script>export * from './main'</script>`,
			`<script>const load=()=>import('./main')</script>`,
			`<script>const msg="import '../b/file'"</script>`,
			`<template>import '../b/file'</template><script src = "./main.ts"></script>`,
		}[i%5]
		after := with(base, file, body)
		clean(t, check(".", "a", base, after))
		base = after
	}
}

func TestCardsSplitAnEnginePart(t *testing.T) {
	p := holding(t, map[string]string{
		"node.json":     `{"address":"","does":"Runs.","children":["one","two"]}`,
		"one/node.json": `{"address":"one","does":"First.","children":[]}`,
		"two/node.json": `{"address":"two","does":"Second.","children":[]}`,
		"one/x.js":      "import '../two/y'",
		"two/y.js":      "",
	})
	finished(t, p.CreateWith(t.Context(), "", Worker{}))
	m := must(p.FollowTree(t.Context()))
	if len(m.Parts) != 3 || len(m.Lines) != 1 {
		t.Fatal(m)
	}
	if err := os.Remove(filepath.Join(p.folder, "one/node.json")); err != nil {
		t.Fatal(err)
	}
	written(t, p.folder, map[string]string{"node.json": `{"address":"","does":"Runs.","children":["two"]}`})
	after := must(p.FollowTree(t.Context()))
	// The root now owns one/x.js and still imports its remaining child.
	if len(after.Parts) != 2 || len(after.Lines) != 1 || after.Lines[0].Stated ||
		after.Lines[0].From != "tree-root" || after.Lines[0].To != m.Lines[0].To {
		t.Fatal(after)
	}
	change(t, p, "one/x.js", "import '../two/y'", "")
	after = must(p.FollowTree(t.Context()))
	if len(after.Parts) != 2 || len(after.Lines) != 0 {
		t.Fatal(after)
	}
}
