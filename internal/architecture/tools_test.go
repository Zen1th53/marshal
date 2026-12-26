package architecture

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// speak sends messages to the tools over stdio, as an engine starts them.
func speak(t *testing.T, l Launch, messages string) string {
	t.Helper()
	var out bytes.Buffer
	if ok, err := New().ServeTools(t.Context(), l.Args, strings.NewReader(messages+"\n"), &out); !ok || err != nil {
		t.Fatal(ok, err)
	}
	return out.String()
}

// ask calls a tool.
func ask(t *testing.T, l Launch, tool, arguments string) string {
	t.Helper()
	out := speak(t, l, fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":%q,"arguments":%s}}`, tool, arguments))
	var answer struct {
		Result struct{ Content []struct{ Text string } }
	}
	if err := json.Unmarshal([]byte(out), &answer); err != nil || len(answer.Result.Content) != 1 {
		t.Fatalf("%s %v", out, err)
	}
	return answer.Result.Content[0].Text
}

func TestMapTools(t *testing.T) {
	p := open(t, nil)
	l := p.Tools("marshal")
	has := func(answer string, want ...string) {
		t.Helper()
		for _, w := range want {
			if !strings.Contains(answer, w) {
				t.Errorf("no %q in\n%s", w, answer)
			}
		}
	}
	has(ask(t, l, "project_map", `{}`), "there is no map of this project yet")
	m := handMap(t, p)
	has(ask(t, l, "project_map", `{}`), "a draft that the user did not accept")
	if err := p.Accept(m.Revision, m.Digest); err != nil {
		t.Fatal(err)
	}
	next := sample(t)
	for i := range next.Parts {
		if next.Parts[i].ID == "program" {
			next.Parts[i].Name = "Shop program"
		}
	}
	next.Lines = next.Lines[:1]
	save(t, p, next, 1, "Shorter")
	// The accepted map counts, not the newer draft.
	has(ask(t, l, "project_map", `{}`), "revision 1, accepted by the user", "  Prices (price): Adds up. 3 files", "Program (program) uses Store (store): loads the basket")
	has(ask(t, l, "project_map", `{"path":"internal/price/tax.go"}`), "Prices (price): Adds up.", "It lies in Inside (inside).", "Program (program) uses Prices (price)", "file internal/price/tax.go")
	if err := p.ChooseBuilder("price", Builder{Engine: "codex", Effort: "high"}); err != nil {
		t.Fatal(err)
	}
	if err := p.ChooseBuilder("nowhere", Builder{Engine: "codex"}); err == nil || len(must(p.Builders())) != 1 {
		t.Error(err)
	}
	has(ask(t, l, "project_map", `{"part":"price"}`), "the user wants it built by codex high")
	if err := p.ChooseBuilder("price", Builder{}); err != nil || len(must(p.Builders())) != 0 {
		t.Error(err)
	}
	has(ask(t, l, "project_map", `{"part":"prices","max_records":1}`), "6 lines in all; the next page has offset 1.")
	has(ask(t, l, "project_map", `{"part":"pric"}`), "did you mean Prices (price)?")
	has(ask(t, l, "project_map", `{"revision":2,"part":"program"}`), "Shop program (program)")
	has(ask(t, l, "project_map_history", `{}`), "Shorter\n  Shop program (program): it was called \"Program\"\n  the line went: Program (program) uses Store (store)", "by hand")
	has(ask(t, l, "project_map_check", `{}`), "of the map")

	// The first question builds the index.
	if p.Indexed() {
		t.Error("the map's tools made an index")
	}
	has(ask(t, l, "find_symbol", `{"query":"withTax"}`), "internal/price/tax.go:5-7")

	// An engine in a copy finds the lines of the copy, on the same map.
	folder := filepath.Join(t.TempDir(), "copy")
	if err := os.CopyFS(folder, os.DirFS(p.folder)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "internal/price/new.go"), []byte("package price\n\nfunc fresh() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	there, err := p.ToolsIn("marshal", folder)
	if err != nil {
		t.Fatal(err)
	}
	has(ask(t, there, "find_symbol", `{"query":"fresh"}`), "internal/price/new.go:3-3")
	has(ask(t, l, "find_symbol", `{"query":"fresh"}`), "Nothing found.")
	has(ask(t, there, "project_map_check", `{}`), "internal/price/new.go")
	if _, found, err := p.LastReport(t.Context()); found || err != nil || len(must(p.Problems())) != 0 {
		t.Error("the check of an engine counts as one of the user", err)
	}
	if err := os.RemoveAll(folder); err != nil {
		t.Fatal(err)
	}
	if _, err := p.ToolsIn("marshal", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if left, _ := os.ReadDir(filepath.Join(p.keep, "copies")); len(left) != 1 {
		t.Errorf("%d copies are kept", len(left))
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func TestTakeEarlier(t *testing.T) {
	p := open(t, nil)
	old := EarlierMap{Purpose: "Sells things", Parts: []EarlierPart{
		{ID: "shop_program", Does: "Starts.", Paths: []string{"cmd"}},
		{ID: "Inside", Paths: []string{"internal"}},
		{ID: "price", Does: "Adds up.", Parent: "Inside", Paths: []string{"internal/price/*"}},
		{ID: "tax", Parent: "price", Paths: []string{"internal/price/tax.go"}},
		{ID: "gone", Parent: "nowhere", Paths: []string{"old"}},
	}, Lines: []EarlierLine{{From: "shop_program", To: "price", Label: "asks"}, {From: "price", To: "gone"}, {From: "tax", To: "Inside", Planned: true}},
		Rules: []string{"Prices are never\nnegative.", " ", "The list of prices stays"}}
	if taken, err := p.TakeEarlier(t.Context(), old); !taken || err != nil {
		t.Fatal(taken, err)
	}
	m := must(p.Map())
	got := ""
	for _, x := range m.Parts {
		got += fmt.Sprintln(x.ID, x.Name, x.Parent, x.Files)
	}
	const want = "inside Inside  [internal/store/store.go]\nprice Price inside [internal/price/price.go internal/price/price_test.go]\n" +
		"shop-program Shop program  [cmd/shop/main.go]\ntax Tax price [internal/price/tax.go]\n"
	if got != want || !m.Accepted || m.Title != "Sells things" || len(m.Lines) != 2 || !m.Lines[1].Stated {
		t.Errorf("%s%+v", got, m)
	}
	if why := must(p.History())[0].Why; why != "Taken over from an earlier Marshal. Left out, because none of their files are in the project now: Gone. The rules it had then: Prices are never negative; The list of prices stays." {
		t.Error(why)
	}
	long := old // it does not fit into a title, and must not be lost
	long.Purpose, long.Accepted, long.Rules = strings.Repeat("Sells things. ", 9), time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC), nil
	other := open(t, nil)
	if taken, err := other.TakeEarlier(t.Context(), long); !taken || err != nil {
		t.Fatal(taken, err)
	}
	if m, why := must(other.Map()), must(other.History())[0].Why; m.Title != filepath.Base(other.folder) || !strings.Contains(why, "accepted on 5 January 2026. What the project is for: Sells things. Sells") {
		t.Errorf("%q %q", m.Title, why)
	}
	if r := must(p.Conform(t.Context(), "")); r.Matches { // the page is in no part
		t.Errorf("%+v", r)
	}
	if taken, err := p.TakeEarlier(t.Context(), old); taken || err != nil {
		t.Error(taken, err)
	}
}

// TestEngineCheckKeepsNothing: an engine that only advises must not change what the user
// sees as the last comparison.
func TestEngineCheckKeepsNothing(t *testing.T) {
	p := open(t, nil)
	m := handMap(t, p)
	if err := p.Accept(m.Revision, m.Digest); err != nil {
		t.Fatal(err)
	}
	must(p.Conform(t.Context(), ""))
	before, found, err := p.LastReport(t.Context())
	if !found || err != nil {
		t.Fatal("the comparison of the user was not kept", err)
	}
	problems := len(must(p.Problems()))
	if err := os.WriteFile(filepath.Join(p.folder, "web/extra.ts"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if answer := ask(t, p.Tools("marshal"), "project_map_check", `{}`); !strings.Contains(answer, "web/extra.ts") {
		t.Error(answer)
	}
	after, _, _ := p.LastReport(t.Context())
	if !after.Made.Equal(before.Made) || len(after.Findings) != len(before.Findings) || !after.Old || len(must(p.Problems())) != problems {
		t.Errorf("%+v, before %+v", after, before)
	}
}

// TestPages goes through all pages of a long answer, as an engine does.
func TestPages(t *testing.T) {
	p := open(t, nil)
	folder := filepath.Join(p.folder, "many")
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	const files = 450
	for i := range files {
		if err := os.WriteFile(filepath.Join(folder, fmt.Sprintf("f%03d.go", i)), fmt.Appendf(nil, "package many\n\nvar wanted%03d = 0\n", i), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if taken, err := p.TakeEarlier(t.Context(), EarlierMap{Purpose: "Shop", Parts: []EarlierPart{{ID: "all", Paths: []string{"cmd", "internal", "many"}}}}); !taken || err != nil {
		t.Fatal(taken, err)
	}
	l := p.Tools("marshal")
	for tool, arguments := range map[string]string{"project_map": `"part":"all","max_records":200`, "project_search": `"query":"wanted","max_records":200`} {
		seen, pages := map[string]int{}, 0
		for offset := 0; ; pages++ {
			answer := ask(t, l, tool, fmt.Sprintf(`{%s,"offset":%d}`, arguments, offset))
			if len(answer) > 30_000 || pages > files {
				t.Fatalf("%s: page %d has %d bytes", tool, pages, len(answer))
			}
			for _, name := range regexp.MustCompile(`(?m)^(?:file )?many/(f\d+)\.go`).FindAllStringSubmatch(answer, -1) {
				seen[name[1]]++
			}
			_, next, more := strings.Cut(answer, "the next page has offset ")
			if !more {
				break
			}
			if _, err := fmt.Sscanf(next, "%d", &offset); err != nil {
				t.Fatal(err)
			}
		}
		if len(seen) != files || pages < 2 {
			t.Errorf("%s: %d of %d files on %d pages", tool, len(seen), files, pages+1)
		}
		for name, n := range seen {
			if n != 1 {
				t.Errorf("%s: %s came %d times", tool, name, n)
			}
		}
	}
}

func TestToolsFollowTreeChoice(t *testing.T) {
	p := holding(t, map[string]string{"a/app.js": "", "b/app.js": ""})
	checkList := func(held bool) {
		t.Helper()
		var list struct {
			Result struct{ Tools []struct{ Name string } }
		}
		if err := json.Unmarshal([]byte(speak(t, p.Tools("marshal"), `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)), &list); err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, tool := range list.Result.Tools {
			if strings.HasPrefix(tool.Name, "tree_") {
				names = append(names, tool.Name)
			}
		}
		want := ""
		if held {
			want = "tree_find tree_card tree_branch tree_grow"
		}
		if len(list.Result.Tools) != 10+len(names) || strings.Join(names, " ") != want {
			t.Errorf("held %v: %+v", held, list)
		}
	}
	checkList(false)
	finished(t, p.StudyWith(t.Context(), Worker{}))
	proposal := must(p.LastStudy()).Proposal
	for _, choice := range []string{proposal.Choice, proposal.Leave} {
		state, _, err := p.ChooseTree(t.Context(), choice)
		if err != nil {
			t.Fatal(err)
		}
		checkList(state.Held)
	}
}
