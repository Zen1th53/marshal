package architecture

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/architecture/revisions"
)

func TestTreeReads(t *testing.T) {
	p := open(t, nil)
	write := func(file, text string) {
		name := filepath.Join(p.folder, file)
		if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("src/node.json", `{"address":"","does":"Runs the shop.","children":["orders","accounts"]}`)
	write("src/accounts/node.json", `{"address":"accounts","does":"Keeps customer details."}`)
	write("src/orders/node.json", `{"address":"orders","does":"Takes customer orders.","children":["otp"]}`)
	write("src/orders/otp/node.json", `{"address":"orders/otp","does":"Checks codes."}`)
	write("src/orders/otp/code.go", "package otp\nfunc validatePin() {}\n")
	write("docs/features.yaml", "features:\n  - name: Refunds\n    component: b\n")
	m := save(t, p, revisions.Map{Title: "Shop", Parts: []revisions.Part{
		{ID: "r", Name: "Shop", Files: []string{"src/node.json"}},
		{ID: "a", Name: "Accounts", Parent: "r", Files: []string{"src/accounts/node.json"}},
		{ID: "b", Name: "Orders", Parent: "r", Files: []string{"src/orders/node.json"}},
		{ID: "c", Name: "Codes", Parent: "b", Files: []string{"src/orders/otp/node.json", "src/orders/otp/code.go"}},
	}, Lines: []revisions.Line{{ID: "use", From: "b", To: "c", Label: "checks"}}}, 0, "Shop")
	l := p.Tools("marshal")
	read := func(tool, args string, want ...string) string {
		t.Helper()
		got := ask(t, l, "tree_"+tool, args)
		for _, s := range want {
			if !strings.Contains(got, s) {
				t.Fatalf("missing %s in %s", s, got)
			}
		}
		return got
	}
	read("find", `{"place":"src/orders/otp/code.go","feature":"accounts"}`, `"Address":"orders/otp"`)
	read("find", `{"feature":"validatePin"}`, "validatePin src/orders/otp/code.go:2-2")
	read("find", `{"feature":"refunds"}`, `"Evidence":"Refunds"`)
	read("find", `{"place":"use"}`, `"Kind":"line"`, `"ID":"use"`)
	tie := must(p.FindPlace(t.Context(), "customer", "start"))
	if len(tie.Choices) != 2 || tie.Choices[0].Label != "Accounts" || tie.Choices[1].Label != "Orders" {
		t.Fatal(tie)
	}
	read("card", `{"id":"c"}`, `"Parent":"b"`, `"Incoming":[{"ID":"use"`, "src/orders/otp/code.go:1-2", "Checks codes.")
	first := read("branch", `{"id":"r","max_records":1}`, `"Descendants":[{"ID":"b","Address":"orders"`, `"Next":1`)
	var page struct{ Reference Reference }
	if err := json.Unmarshal([]byte(first), &page); err != nil || page.Reference.Digest != m.Digest {
		t.Fatal(first)
	}
	args := fmt.Sprintf(`{"id":"r","offset":1,"reference":%q}`, must(json.Marshal(page.Reference)))
	read("branch", args, `"Descendants":[{"ID":"c"`, `},{"ID":"a"`)
	read("branch", `{"id":"r","offset":1}`, ErrPlaceChanged.Error())
	for range 2 {
		read("grow", `{"feature":"otp","id":"b"}`, `"Address":"orders/otp-2"`, `"Father":"b"`)
	}
	read("grow", `{"feature":"Refunds"}`, `"Father":"b"`, `"Why":"Refunds"`)
	read("grow", `{"feature":"shipping"}`, `"Father":"r"`, `"Address":"shipping"`)
	if _, err := os.Stat(filepath.Join(p.folder, "src/orders/otp-2")); !os.IsNotExist(err) {
		t.Fatal("growth reserved an address")
	}
	change(t, p, "src/orders/node.json", "Takes", "Saves")
	read("branch", args, ErrPlaceChanged.Error())
}

func TestPlaceThroughWork(t *testing.T) {
	ctx := t.Context()
	p := open(t, nil)
	m := handMap(t, p)
	if err := p.Accept(m.Revision, m.Digest); err != nil {
		t.Fatal(err)
	}
	next := sample(t)
	next.Title = "New shop"
	m = save(t, p, next, 1, "Draft")
	s := Selection{Kind: "area", Parts: []string{"price"}, Lines: []string{"l2"}, Revision: m.Revision, Digest: m.Digest}
	got := must(p.ResolvePlace(ctx, s, "Round withTax", "start"))
	if !strings.Contains(got.Text, "withTax") || !slices.Equal(got.Heads, []string{"inside", "program"}) {
		t.Fatal(got)
	}
	var ref Reference
	if err := json.Unmarshal(must(json.Marshal(got.Reference)), &ref); err != nil {
		t.Fatal(err)
	}
	if len(ref.Hashes) != 5 || ref.Hashes["internal/store/store.go"] == "" {
		t.Fatal(ref)
	}
	folder := filepath.Join(t.TempDir(), "worker")
	if err := os.CopyFS(folder, os.DirFS(p.folder)); err != nil {
		t.Fatal(err)
	}
	l := must(p.ToolsFor(ctx, "marshal", folder, "start", ref))
	if got := ask(t, l, "project_map", `{}`); !strings.Contains(got, "New shop") {
		t.Fatal(got)
	}
	if got := ask(t, l, "project_map", `{"revision":1}`); got != ErrPlaceChanged.Error() {
		t.Fatal(got)
	}
	if got := ask(t, l, "tree_find", `{}`); !strings.Contains(got, `"Base":"start"`) {
		t.Fatal(got)
	}
	stale := func(err error) {
		t.Helper()
		if err != ErrPlaceChanged {
			t.Fatalf("wanted stale place, got %v", err)
		}
	}
	stale(p.CheckPlace(ctx, ref, folder, "other"))
	missing := s
	missing.Lines = []string{"missing"}
	_, err := p.ResolvePlace(ctx, missing, "Round withTax", "start")
	stale(err)
	wrong := ref
	wrong.Project = "elsewhere"
	stale(p.CheckPlace(ctx, wrong, folder, "start"))
	const file = "internal/price/tax.go"
	if err := os.WriteFile(filepath.Join(folder, file), []byte("package price\n"), 0600); err != nil {
		t.Fatal(err)
	}
	stale(p.CheckPlace(ctx, ref, folder, "start"))
	if got := ask(t, l, "find_symbol", `{"query":"withTax"}`); got != ErrPlaceChanged.Error() {
		t.Fatal(got)
	}
	const added = "internal/price/round.go"
	if err := os.WriteFile(filepath.Join(folder, added), []byte("package price\n"), 0600); err != nil {
		t.Fatal(err)
	}
	edits := must(p.PlaceChanges(ctx, ref, folder, []string{file, added}))
	if edits[file] == ref.Hashes[file] || ref.Base != "start" {
		t.Fatal(edits)
	}
	if err := p.CheckJoin(ctx, ref, p.folder, edits); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p.folder, added), []byte("package price\n"), 0600); err != nil {
		t.Fatal(err)
	}
	stale(p.CheckJoin(ctx, ref, p.folder, edits))
	delete(edits, added)
	next.Title = "Another shop"
	save(t, p, next, 2, "Title")
	stale(p.CheckPlace(ctx, ref, p.folder, "start"))
	_, err = p.ResolvePlace(ctx, s, "Round withTax", "start")
	stale(err)
	carried := must(p.CarryPlace(ctx, ref))
	if carried.Revision != 3 {
		t.Fatal(carried)
	}
	change(t, p, file, "12", "13")
	stale(p.CheckJoin(ctx, carried, p.folder, edits))
	change(t, p, file, "13", "12")
	next.Parts[2].Does = "Another purpose"
	save(t, p, next, 3, "Purpose")
	_, err = p.CarryPlace(ctx, carried)
	stale(err)
}
