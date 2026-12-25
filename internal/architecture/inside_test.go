package architecture

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInside(t *testing.T) {
	answers := []string{
		`{"functions":[{"name":"Add up","status":"great","file":"internal/price/price.go"}]}`,
		`{"functions":[{"name":"Add up","status":"works","file":"internal/price/price.go"},{"name":"Discount","status":"stub","file":"gone.go"}],
		 "flows":[{"name":"A sum","steps":[{"id":"add","name":"Add","who":"Prices","kind":"decision"},{"id":"tax","name":"Add the tax","file":"internal/price/tax.go"}],
		 "moves":[{"from":"add","to":"tax"},{"from":"tax","to":"nowhere"}]}]}`,
	}
	var asked []string
	p := open(t, func(_ context.Context, text string) <-chan Event {
		out := make(chan Event, 3)
		out <- Event{Kind: KindThinking, Thinking: Thinking{On: true}}
		out <- Event{Kind: KindText, Text: answers[len(asked)]}
		out <- Event{Kind: KindFinished, Finished: Finished{Engine: "fake", TokensOut: 3}}
		close(out)
		asked = append(asked, text)
		return out
	})
	handMap(t, p)
	if _, found, err := p.Inside("price"); found || err != nil {
		t.Errorf("an answer that nobody asked for: %v", err)
	}
	if all, err := p.Functions(); err != nil || len(all) != 0 {
		t.Errorf("%+v %v", all, err)
	}
	list := filepath.Join(p.folder, "docs")
	if err := os.Mkdir(list, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(list, "features.yaml"), []byte(`features:
 - {id: a, name: Discount, component: price, status: partial}
 - {id: b, name: Load, status: works, sources: [internal/store]}
 - {id: c, component: gone, status: soon}
`), 0o600); err != nil {
		t.Fatal(err)
	}
	var last Event
	seen := ""
	for last = range p.ReadPartWith(t.Context(), "price", Worker{}) {
		seen += last.Text
	}
	if last.Kind != KindFinished || last.Finished.TokensOut != 6 || strings.Contains(seen, "{") || !strings.Contains(asked[1], `"Add up" needs a name`) {
		t.Fatalf("%+v %q", last, seen)
	}
	in, found, err := p.Inside("price")
	if err != nil || !found || in.Old || len(in.Functions) != 2 || len(in.Flows) != 1 || len(in.Flows[0].Steps) != 2 || len(in.Flows[0].Moves) != 1 {
		t.Errorf("%+v %v", in, err)
	}
	all, err := p.Functions()
	if err != nil || len(all["price"]) != 2 || all["price"][0].Status != "partial" || all["price"][1] != (Function{"price-1", "Add up", "works"}) ||
		all["store"][0].Title != "Load" || all[""][0] != (Function{"c", "c", "unknown"}) {
		t.Errorf("%+v %v", all, err)
	}
	if flows := must(p.Logic()); len(flows) != 1 || flows[0].Part != "price" || flows[0].Steps[0].Kind != "decision" || flows[0].Steps[1].Kind != "step" {
		t.Errorf("%+v", flows)
	}
	change(t, p, "internal/price/tax.go", "12", "120")
	if flows := must(p.Logic()); len(flows) != 0 {
		t.Errorf("%+v", flows)
	}
	if in, _, _ = p.Inside("price"); !in.Old {
		t.Error("the part changed, and the answer still counts as new")
	}
	if all, _ = p.Functions(); all["price"][1].Status != "unknown" {
		t.Errorf("%+v", all)
	}
	if _, _, err := p.Inside("nowhere"); err == nil {
		t.Error("looked into a part that is not on the map")
	}
}
