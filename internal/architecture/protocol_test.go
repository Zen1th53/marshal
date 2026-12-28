package architecture

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTreeProtocol(t *testing.T) {
	p := holding(t, nil)
	idle := must(p.Tree())
	if idle.LeadProtocol() != "" || idle.BranchProtocol(".", "", nil) != "" {
		t.Fatal("instructions before choosing a tree")
	}
	if _, err := p.TreePlan(); err != ErrNoPlan {
		t.Fatal(err)
	}
	p.converseWith = says(`{"name":"Shop","does":"Runs the shop.","language":"typescript","branches":[{"name":"orders","does":"Takes orders."}]}`)
	finished(t, p.PlanTreeWith(t.Context(), "Build a shop.", Worker{}))
	must(p.StartTree(t.Context()))
	rules := string(must(os.ReadFile(filepath.Join(p.folder, "TREE.md"))))
	if !strings.Contains(rules, "files named in the order") || !strings.Contains(rules, "call or registration") {
		t.Fatal(rules)
	}
	s := must(p.Tree())
	lead := s.LeadProtocol()
	order := s.BranchProtocol("src/orders", "Takes orders.", []string{"guide.md"})
	if strings.Contains(lead, "first tree plan") {
		t.Error("the project already has a tree")
	}
	if !strings.Contains(order, "The person connecting") || strings.Contains(order, "Include the parent's card") {
		t.Error("the worker should request a connection and leave the parent card to the person connecting it")
	}
	for _, prompt := range []string{lead, order} {
		n := len(strings.Fields(prompt))
		t.Log(n, "words")
		if n >= 500 {
			t.Fatal(n)
		}
		for _, want := range []string{"src", "sideways", "copy", "node.json", "connection", "registration", "none needed", "hand in"} {
			if !strings.Contains(prompt, want) {
				t.Errorf("missing %q in %s", want, prompt)
			}
		}
	}
	if !strings.Contains(lead, "edit files and run commands yourself") || !strings.Contains(lead, "permission mode") || !strings.Contains(lead, "when asked") {
		t.Fatal(lead)
	}
	for _, want := range []string{"src/orders", "Takes orders.", "guide.md", "only"} {
		if !strings.Contains(order, want) {
			t.Fatal(order)
		}
	}
}

func TestRepairDetails(t *testing.T) {
	shop := disk(t, "testdata/shop")
	c := check("src", "src/orders", shop, with(shop, "src/orders/index.ts", "// prices\nimport '../accounts'\n"))
	if !c.NeedsRepair() || len(c.Findings) != 1 {
		t.Fatal(c)
	}
	f := c.Findings[0]
	if f.File != "src/orders/index.ts" || f.Line != 2 || !strings.Contains(f.Rule, "child") || !strings.Contains(f.Instead, "copy") {
		t.Fatal(f)
	}
}

func TestAcceptedBreakOnMap(t *testing.T) {
	p := holding(t, map[string]string{
		"node.json":   `{"address":"","does":"Runs.","children":["a","b"]}`,
		"a/node.json": `{"address":"a","does":"Calls.","children":[]}`,
		"b/node.json": `{"address":"b","does":"Answers.","children":[]}`,
		"a/main.js":   "", "b/lib.js": "",
	})
	ctx := t.Context()
	old := must(p.FollowTree(ctx))
	before := disk(t, p.folder)
	written(t, p.folder, map[string]string{"a/main.js": "import '../b/lib'"})
	result := check(".", "a", before, disk(t, p.folder))
	now := must(p.FollowTree(ctx))
	if err := p.RecordAccepted(old.Revision, old.Digest, result.Findings); err != ErrMapChanged {
		t.Fatal(err)
	}
	if len(must(p.Show(Look{})).AcceptedBreaks) != 0 {
		t.Fatal("accepted without a click")
	}
	for range 2 {
		if err := p.RecordAccepted(now.Revision, now.Digest, result.Findings); err != nil {
			t.Fatal(err)
		}
	}
	again := must(New().Open(Needs{Folder: p.folder, Keep: p.keep}))
	defer again.Close()
	got := must(again.Show(Look{})).AcceptedBreaks
	if len(got) != 1 || got[0].File != "a/main.js" || got[0].Line != 1 || !strings.Contains(got[0].String(), "Accepted") {
		t.Fatal(got)
	}
	if len(must(again.ShowAt(old.Revision, Look{})).AcceptedBreaks) != 0 {
		t.Fatal("changed earlier map")
	}
}

func TestPlanOnlyOnRequestWithNotes(t *testing.T) {
	p := holding(t, map[string]string{"docs/idea.md": "A shop"})
	p.converseWith = nil
	if s := must(p.Tree()); s.Held || s.LeadProtocol() != "" {
		t.Fatal(s)
	}
	if _, err := p.TreePlan(); err != ErrNoPlan {
		t.Fatal(err)
	}
	p.converseWith = says(`{"name":"Shop","does":"Runs the shop.","language":"typescript","branches":[{"name":"orders","does":"Takes orders."}]}`)
	finished(t, p.PlanTreeWith(t.Context(), "Build the shop.", Worker{}))
	if must(p.TreePlan()).Name != "Shop" {
		t.Fatal("no plan")
	}
	written(t, p.folder, map[string]string{"app.js": "export {}"})
	if _, err := p.StartTree(t.Context()); err == nil {
		t.Fatal("started despite new code")
	}
}
