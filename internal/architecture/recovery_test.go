package architecture

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAcceptedConnectionOnRename(t *testing.T) {
	p := holding(t, map[string]string{"a/run.js": "", "b/lib.js": ""})
	p.converseWith = says(pairMap[:len(pairMap)-1] + `,"links":[{"from":"a","to":"b","label":"sends reports"}]}`)
	finished(t, p.CreateWith(t.Context(), "Show how A sends reports to B.", Worker{}))
	m := must(p.Map())
	if err := p.Accept(m.Revision, m.Digest); err != nil {
		t.Fatal(err)
	}
	p.converseWith = says(strings.Replace(pairMap[:len(pairMap)-1]+`,"links":[]}`, `"A"`, `"Reports"`, 1))
	var notes string
	for e := range p.CreateWith(t.Context(), "Rename A to Reports.", Worker{}) {
		notes += e.Text
	}
	if len(must(p.Show(Look{})).Lines) == 0 && !strings.Contains(notes, "sends reports") {
		t.Fatal(notes)
	}
}

func TestStartNeedsWritableState(t *testing.T) {
	p := holding(t, nil)
	p.converseWith = says(`{"name":"Shop","does":"Runs the shop.","language":"go","branches":[{"name":"orders","does":"Takes orders."}]}`)
	finished(t, p.PlanTreeWith(t.Context(), "Build a shop.", Worker{}))
	dir := filepath.Join(p.keep, "tree")
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0o700)
	if f, err := os.CreateTemp(dir, "probe"); err == nil {
		f.Close()
		t.Skip("directory is still writable")
	}
	if _, err := p.StartTree(t.Context()); err == nil {
		t.Fatal("started without writable state")
	}
	if files := must(os.ReadDir(p.folder)); len(files) > 0 {
		t.Fatal(files)
	}
}

func TestDamagedTreeState(t *testing.T) {
	p := holding(t, map[string]string{"src/node.json": `{"address":"","does":"Runs.","children":[]}`})
	written(t, p.keep, map[string]string{"tree/tree.json": `{"Held":tr`})
	if s, err := p.Tree(); err != nil || !s.Held || s.Folder != "src" {
		t.Fatal(s, err)
	}
}

func TestPlannerDeclines(t *testing.T) {
	for _, answer := range []string{"No project.", "No project: A day has 1,440 minutes."} {
		p := holding(t, nil)
		p.converseWith = func(ctx context.Context, w Worker, q string) (<-chan Event, func(string, string) error) {
			if !strings.Contains(q, "no project") {
				t.Error("planner has no way to decline")
			}
			return says(answer)(ctx, w, q)
		}
		last := lastOf(p.PlanTreeWith(t.Context(), "How many minutes are in a day?", Worker{}))
		if last.Kind != KindFinished || !last.Finished.ContinueChat {
			t.Error(last)
		}
	}
}

func TestSiblingPackage(t *testing.T) {
	shop := disk(t, "testdata/shop")
	after := with(shop, "src/orders/node.json", `{"address":"orders","does":"Takes orders.","children":["otp"],"imports":["accounts"]}`, "src/orders/index.ts", "import 'accounts'")
	clean(t, check("src", "src/orders", shop, after))
}

func TestStudyWithStyles(t *testing.T) {
	p := holding(t, map[string]string{"app.ts": "", "base.scss": "", "theme.scss": ""})
	finished(t, p.StudyWith(t.Context(), Worker{}))
	if x := must(p.LastStudy()).Proposal; x.Choice == "" {
		t.Fatal(x)
	}
}

func TestStudyWithSwap(t *testing.T) {
	p := holding(t, map[string]string{"run.js": ""})
	p.converseWith = func(ctx context.Context, w Worker, q string) (<-chan Event, func(string, string) error) {
		written(t, p.folder, map[string]string{"run.js.swp": "editing"})
		return says(oneMap)(ctx, w, q)
	}
	finished(t, p.StudyWith(t.Context(), Worker{}))
}

func TestDuplicateClaim(t *testing.T) {
	p := holding(t, map[string]string{"a/run.js": "", "b/lib.js": ""})
	p.converseWith = func(ctx context.Context, w Worker, q string) (<-chan Event, func(string, string) error) {
		if strings.Contains(q, "two parts") {
			return says(pairMap)(ctx, w, q)
		}
		return says(strings.Replace(pairMap, `["a/"]`, `["a/","b/"]`, 1))(ctx, w, q)
	}
	finished(t, p.CreateWith(t.Context(), "", Worker{}))
	if m := must(p.Map()); len(m.Parts) != 2 || m.Parts[1].Name != "B" {
		t.Fatal(m.Parts)
	}
}

func TestDuplicateFallback(t *testing.T) {
	p := holding(t, map[string]string{"a/run.js": ""})
	p.converseWith = says(strings.Replace(pairMap, "b/", "a/", 1))
	var notes string
	for e := range p.CreateWith(t.Context(), "", Worker{}) {
		notes += e.Text
	}
	if m := must(p.Map()); len(m.Parts) != 1 || !strings.Contains(notes, "two parts") {
		t.Fatal(m)
	}
}

func TestStudyNewConfig(t *testing.T) {
	p := holding(t, map[string]string{"a/run.ts": "import 'lib'", "b/lib.ts": ""})
	p.converseWith = func(ctx context.Context, w Worker, q string) (<-chan Event, func(string, string) error) {
		written(t, p.folder, map[string]string{"tsconfig.json": `{"compilerOptions":{"paths":{"lib":["./b/lib"]}}}`})
		return says(pairMap)(ctx, w, q)
	}
	if last := lastOf(p.StudyWith(t.Context(), Worker{})); last.Kind != KindFailed || !strings.Contains(last.Text, "changed") {
		t.Fatal(last)
	}
}
