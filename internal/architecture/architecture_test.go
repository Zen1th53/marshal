package architecture

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// open copies the sample out of this repository, so that no Git is asked.
func open(t *testing.T, ask func(context.Context, string) <-chan Event) *Project {
	t.Helper()
	t.Setenv("PATH", "") // no test here may start a program
	folder := t.TempDir()
	if err := os.CopyFS(folder, os.DirFS("testdata/sample")); err != nil {
		t.Fatal(err)
	}
	p, err := New().Open(Needs{Folder: folder, Keep: t.TempDir(), Ask: ask})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	return p
}

func index(t *testing.T, p *Project) {
	t.Helper()
	var last Progress
	for last = range p.Index(t.Context()) {
	}
	if !last.Finished {
		t.Fatalf("%+v", last)
	}
}

func handMap(t *testing.T, p *Project) Map {
	t.Helper()
	data, err := os.ReadFile("testdata/map.json")
	if err != nil {
		t.Fatal(err)
	}
	var m Map
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	if m, err = p.Save(t.Context(), m, "by hand"); err != nil {
		t.Fatal(err)
	}
	return m
}

func change(t *testing.T, p *Project, file, old, now string) {
	t.Helper()
	name := filepath.Join(p.folder, file)
	data, err := os.ReadFile(name)
	if err != nil || !strings.Contains(string(data), old) {
		t.Fatalf("%s: %v", file, err)
	}
	if err := os.WriteFile(name, []byte(strings.Replace(string(data), old, now, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
}

func spots(places []Place) []string {
	var out []string
	for _, p := range places {
		out = append(out, p.File+":"+p.Text)
	}
	return out
}

func TestLookup(t *testing.T) {
	p := open(t, nil)
	ctx := t.Context()
	if _, err := p.Find(ctx, "Total", Page{}); err == nil {
		t.Fatal("found a name without an index")
	}
	if left, _ := os.ReadDir(p.keep); len(left) != 0 {
		t.Fatal("a question made an index by itself")
	}
	index(t, p)

	found, err := p.Find(ctx, "Total", Page{})
	if err != nil || len(found.Places) != 1 {
		t.Fatalf("%+v %v", found, err)
	}
	if x := found.Places[0]; x.File != "internal/price/price.go" || x.From != 4 || x.To != 11 || !strings.HasPrefix(x.Text, "// Total adds") || !strings.HasSuffix(x.Text, "}") {
		t.Errorf("%+v", x)
	}
	used, err := p.Uses(ctx, "Total", Page{})
	if err != nil || !slices.Equal(spots(used.Places), []string{
		"cmd/shop/main.go:\tfmt.Println(price.Total(basket.Prices))", "internal/price/price_test.go:\tif got := Total([]int{100}); got != 112 {"}) {
		t.Errorf("%q %v", spots(used.Places), err)
	}
	if one, _ := p.Uses(ctx, "Total", Page{Limit: 1}); one.Total != 2 || one.Next != 1 || len(one.Places) != 1 {
		t.Errorf("%+v", one)
	}
	if ts, _ := p.Find(ctx, "start", Page{}); len(ts.Places) != 1 || ts.Places[0].From != 3 || ts.Places[0].To != 5 {
		t.Errorf("%+v", ts)
	}
	if x, err := p.Lines("internal/price/tax.go", 3, 3); err != nil || x.Text != "const rate = 12" {
		t.Errorf("%+v %v", x, err)
	}
	if _, err := p.Lines("../secret", 1, 1); err == nil {
		t.Error("read outside the project")
	}
	related, err := p.Related(ctx, "internal/price/price.go", Page{})
	var names []string
	for _, x := range related.Places {
		names = append(names, x.File+" "+x.Name)
	}
	if err != nil || !slices.Equal(names, []string{"internal/price/price_test.go its test", "cmd/shop/main.go imports it", "internal/price/tax.go in the same folder"}) {
		t.Errorf("%q %v", names, err)
	}
	if s, err := p.Search(ctx, "TAX", Page{}); err != nil || s.Total < 3 || s.Places[0].Name != "withTax" {
		t.Errorf("%+v %v", s, err)
	}
	if o, err := p.Overview(ctx, Page{}); err != nil || o.Total != 5 {
		t.Errorf("%+v %v", o, err)
	}

	// A name of the language can be a name of the project too.
	change(t, p, "internal/store/store.go", "// Load returns", "func (b Basket) close() {}\n\nfunc end(b Basket) { b.close() }\n\n// Load returns")
	if closed, err := p.Uses(ctx, "close", Page{}); err != nil || closed.Total != 1 {
		t.Errorf("%+v %v", closed, err)
	}

	// An edit is seen by the next question.
	change(t, p, "internal/price/price.go", "// Total adds", "\n// Total adds")
	if found, _ = p.Find(ctx, "Total", Page{}); len(found.Places) != 1 || found.Places[0].From != 5 {
		t.Errorf("%+v", found)
	}
	if err := os.Remove(filepath.Join(p.folder, "internal/price/price.go")); err != nil {
		t.Fatal(err)
	}
	if found, err = p.Find(ctx, "Total", Page{}); err != nil || found.Total != 0 {
		t.Errorf("%+v %v", found, err)
	}

	// A damaged index is made again when it is asked for.
	p.Close()
	if err := os.WriteFile(filepath.Join(p.keep, "index", "index.db"), bytes.Repeat([]byte("broken "), 1000), 0o600); err != nil {
		t.Fatal(err)
	}
	index(t, p)
	if found, err = p.Find(ctx, "Load", Page{}); err != nil || found.Total != 1 {
		t.Errorf("%+v %v", found, err)
	}
}

func TestTools(t *testing.T) {
	p := open(t, nil)
	index(t, p)
	list := string(p.HandleTool(t.Context(), []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)))
	for _, name := range []string{"project_overview", "find_symbol", "references", "related_files", "project_search", "code_context", "code_expand"} {
		if !strings.Contains(list, `"name":"`+name+`"`) {
			t.Errorf("%s is missing in %s", name, list)
		}
	}
	const call = `{"jsonrpc":"2.0","id":"x","method":"tools/call","params":{"name":"find_symbol","arguments":{"query":"withTax"}}}`
	answer := string(p.HandleTool(t.Context(), []byte(call)))
	if !strings.Contains(answer, `internal/price/tax.go:5-7`) || !strings.Contains(answer, `"isError":false`) {
		t.Error(answer)
	}
	if wrong := string(p.HandleTool(t.Context(), []byte(strings.Replace(call, "query", "name", 1)))); !strings.Contains(wrong, `"isError":true`) {
		t.Error(wrong)
	}
	// A long answer is cut into pages that fit an agent, and nothing is lost between them.
	long := "package price\n"
	for range 60 {
		long += "\nfunc (t T) many() {\n" + strings.Repeat("\t_ = \"some words to fill the line\"\n", 30) + "}\n"
	}
	if err := os.WriteFile(filepath.Join(p.folder, "internal/price/long.go"), []byte(long), 0o600); err != nil {
		t.Fatal(err)
	}
	many := string(p.HandleTool(t.Context(), []byte(strings.Replace(call, "withTax", "many", 1))))
	shown := strings.Count(many, "method T.many")
	if len(many) > 30_000 || shown == 0 || shown >= 20 || !strings.Contains(many, fmt.Sprintf("60 places in all; the next page has offset %d.", shown)) {
		t.Errorf("%d bytes, %d places", len(many), shown)
	}
	// The same over stdio, as an engine starts it.
	var out bytes.Buffer
	in := strings.NewReader(`{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}` + "\n" +
		`{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n" + call + "\n")
	ok, err := New().ServeTools(t.Context(), p.Tools("marshal").Args, in, &out)
	if !ok || err != nil || strings.Count(out.String(), "\n") != 2 || !strings.HasSuffix(out.String(), answer+"\n") {
		t.Errorf("%v %v %s", ok, err, out.String())
	}
}

func TestPoint(t *testing.T) {
	p := open(t, nil)
	index(t, p)
	m := handMap(t, p)
	files := func(x Pointed) []string {
		var out []string
		for _, s := range x.Places {
			out = append(out, s.File)
		}
		return out
	}
	area := Selection{Kind: SelectArea, Parts: []string{"inside", "price"}, Lines: []string{"l1"}, Revision: m.Revision, Digest: m.Digest}
	got, err := p.Point(t.Context(), area, "make withTax round up")
	if err != nil || !slices.Equal(files(got), []string{"internal/price/price.go", "internal/price/price_test.go", "internal/price/tax.go", "internal/store/store.go"}) {
		t.Fatalf("%q %v", files(got), err)
	}
	if len(got.Named) != 1 || got.Named[0].File != "internal/price/tax.go" || got.Named[0].From != 5 || got.Places[2].To != 7 {
		t.Errorf("%+v", got)
	}
	t.Log("\n" + got.Text)
	line, err := p.Point(t.Context(), Selection{Kind: SelectLine, ID: "l1", Revision: m.Revision, Digest: m.Digest}, "")
	if err != nil || len(line.Places) != 1 || line.Places[0].File != "cmd/shop/main.go" || line.Places[0].From != 13 {
		t.Errorf("%+v %v", line, err)
	}

	crossing := Selection{Kind: SelectArea, Lines: []string{"l1", "l2"}, Revision: m.Revision, Digest: m.Digest}
	if x, err := p.Point(t.Context(), crossing, ""); err != nil || !slices.Equal(files(x), []string{"cmd/shop/main.go", "cmd/shop/main.go"}) {
		t.Errorf("%+v %v", x, err)
	}

	// Accepting changes nothing on the map; a new revision does.
	if err := p.Accept(m.Revision, m.Digest); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Point(t.Context(), area, ""); err != nil {
		t.Error(err)
	}
	m.Parts[0].Name = "Command"
	if _, err := p.Save(t.Context(), m, "renamed"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Point(t.Context(), area, ""); !errors.Is(err, ErrMapChanged) || err.Error() != "the map changed; choose again" {
		t.Errorf("an old selection: %v", err)
	}
	if h, err := p.History(); err != nil || len(h) != 2 || h[0].Accepted || !h[1].Accepted {
		t.Errorf("%+v %v", h, err)
	}
	m.Parts[3].Files = nil // the program
	m.Revision = 2
	if _, err := p.Save(t.Context(), m, ""); err == nil || !strings.Contains(err.Error(), "has no files") {
		t.Errorf("a part without files: %v", err)
	}
}

func TestShow(t *testing.T) {
	p := open(t, nil)
	handMap(t, p)
	d, err := p.Show(Look{Chosen: "inside"})
	if err != nil || len(d.Parts) != 3 || len(d.Lines) != 2 {
		t.Fatalf("%+v %v", d, err)
	}
	if in := d.Parts[0]; in.ID != "inside" || in.Files != 4 || in.Inner != 2 || !in.Lit {
		t.Errorf("%+v", in)
	}
	if page := d.Parts[1]; page.ID != "page" || !page.Dim || d.Lines[0].To != "inside" || !d.Lines[0].Shown {
		t.Errorf("%+v %+v", page, d.Lines[0])
	}
	if d, err = p.Show(Look{Inside: "inside"}); err != nil || len(d.Parts) != 2 || len(d.Lines) != 0 || len(d.Beyond) != 2 || d.Path[0].Name != "Inside" {
		t.Errorf("%+v %v", d, err)
	}
}

func TestCreateAndConform(t *testing.T) {
	answers := []string{
		`{"title":"Shop","parts":[{"id":"program","name":"Program","files":["cmd/"]},{"id":"price","name":"Prices","files":["internal/"]},{"id":"ghost","name":"Ghost","files":[]}]}`,
		"Here it is:\n" + `{"title":"Shop","parts":[{"id":"program","name":"Program","files":["cmd/"]},{"id":"price","name":"Prices","files":["internal/"]},` +
			`{"id":"store","name":"Store","files":["internal/store/"]},{"id":"page","name":"Page","files":["web"]}],` +
			`"lines":[{"from":"program","to":"price","label":"asks for the total"},{"from":"page","to":"program","label":"starts it"}]}`,
	}
	var asked []string
	p := open(t, func(_ context.Context, text string) <-chan Event {
		answer := answers[len(asked)]
		asked = append(asked, text)
		out := make(chan Event, 4)
		out <- Event{Kind: KindThinking, Thinking: Thinking{On: true}}
		out <- Event{Kind: KindText, Text: answer[:20]}
		out <- Event{Kind: KindText, Text: answer[20:]}
		out <- Event{Kind: KindFinished, Finished: Finished{Engine: "fake", TokensIn: 5}}
		close(out)
		return out
	})
	var last Event
	seen := ""
	for last = range p.Create(t.Context(), "") {
		seen += last.Text
	}
	if last.Kind != KindFinished || last.Finished.Revision != 1 || last.Finished.TokensIn != 10 || strings.Contains(seen, "{") {
		t.Fatalf("%+v %q", last, seen)
	}
	if !strings.Contains(asked[1], `the part "ghost" has no files`) || !strings.Contains(asked[1], "web/app.ts is in no part") {
		t.Error(asked[1])
	}
	m, err := p.Map()
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, l := range m.Lines {
		lines = append(lines, l.ID+" "+l.Label)
		if l.Stated != (l.From == "page") {
			t.Errorf("%+v", l)
		}
	}
	if !slices.Equal(lines, []string{"page>program starts it", "program>price asks for the total", "program>store uses store.Load"}) {
		t.Errorf("%q", lines)
	}

	if _, err := p.Conform(t.Context(), ""); err == nil {
		t.Error("compared with a map that nobody accepted")
	}
	if err := p.Accept(m.Revision, m.Digest); err != nil {
		t.Fatal(err)
	}
	r, err := p.Conform(t.Context(), "")
	if err != nil || !r.Matches || len(r.Findings) != 0 {
		t.Fatalf("%+v %v", r, err)
	}
	// The store begins to use prices, the program stops using them, a file comes and one goes.
	change(t, p, "internal/store/store.go", "package store\n", "package store\n\nimport \"example.org/shop/internal/price\"\n\nvar sum = price.Total(nil)\n")
	change(t, p, "cmd/shop/main.go", "\t\"example.org/shop/internal/price\"\n", "")
	change(t, p, "cmd/shop/main.go", "price.Total(basket.Prices)", "basket")
	if err := os.Rename(filepath.Join(p.folder, "web/draw.ts"), filepath.Join(p.folder, "web/paint.ts")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p.folder, "web/start.sh"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if r, err = p.Conform(t.Context(), ""); err != nil || r.Matches {
		t.Fatalf("%+v %v", r, err)
	}
	var texts, unknown []string
	for _, f := range r.Findings {
		if f.Unknown {
			unknown = append(unknown, f.File)
		} else {
			texts = append(texts, f.Text)
		}
	}
	if !slices.Equal(unknown, []string{"web/app.ts", ""}) { // draw.ts is gone, and a shell script is not read
		t.Errorf("%q", unknown)
	}
	want := []string{
		`web/draw.ts is on the map in "Page", but it is no longer in the project.`,
		`web/paint.ts is in no part of the map.`,
		`web/start.sh is in no part of the map.`,
		`"Store" uses "Prices" (internal/store/store.go, line 6: price.Total), but the map has no such line.`,
		`The map says that "Program" uses "Prices", but the code does not show it.`,
	}
	if !slices.Equal(texts, want) {
		t.Errorf("%q", texts)
	}
	if d, err := p.Show(Look{Layers: []string{LayerProblems}}); err != nil || d.Parts[0].Problems != 1 || !d.Parts[0].ShowProblems {
		t.Errorf("%+v %v", d, err)
	}
}

func TestCreateFails(t *testing.T) {
	p := open(t, func(ctx context.Context, _ string) <-chan Event {
		out := make(chan Event)
		go func() { <-ctx.Done(); close(out) }()
		return out
	})
	ctx, cancel := context.WithCancel(t.Context())
	var last Event
	for last = range p.Create(ctx, "") {
		cancel()
	}
	cancel()
	if last.Kind != KindFailed || last.Text != "Stopped." {
		t.Errorf("%+v", last)
	}
	if _, err := p.Map(); !errors.Is(err, ErrNoMap) {
		t.Error(err)
	}
}
