package architecture

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/architecture/revisions"
)

func says(text string) func(context.Context, Worker, string) (<-chan Event, func(string, string) error) {
	return func(context.Context, Worker, string) (<-chan Event, func(string, string) error) {
		out := make(chan Event, 2)
		out <- Event{Kind: KindText, Text: text}
		out <- Event{Kind: KindFinished, Finished: Finished{Engine: "Fake"}}
		close(out)
		return out, nil
	}
}

const oneMap = `{"title":"Old shop","parts":[{"id":"all","name":"All","files":["/"]}]}`

func written(t *testing.T, folder string, all map[string]string) {
	t.Helper()
	for file, data := range all {
		name := filepath.Join(folder, file)
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func holding(t *testing.T, all map[string]string) *Project {
	t.Helper()
	t.Setenv("PATH", "")
	n := Needs{Folder: t.TempDir(), Keep: t.TempDir(), ConverseWith: says(oneMap)}
	written(t, n.Folder, all)
	p := must(New().Open(n))
	t.Cleanup(func() { p.Close() })
	return p
}

func finished(t *testing.T, events <-chan Event) {
	t.Helper()
	if last := lastOf(events); last.Kind != KindFinished {
		t.Fatalf("%+v", last)
	}
}

func copied(t *testing.T, p *Project) string {
	t.Helper()
	folder := filepath.Join(t.TempDir(), "worker")
	if err := os.CopyFS(folder, os.DirFS(p.folder)); err != nil {
		t.Fatal(err)
	}
	return folder
}

// An empty shop, from the first sentence to the joining of a one-time code.
func TestShopGrows(t *testing.T) {
	ctx := t.Context()
	p := holding(t, nil)
	if s := must(p.Tree()); !s.Empty || s.Held || must(p.OfferStudy()).Study != "" {
		t.Fatalf("%+v", s)
	}
	if _, err := p.StartTree(ctx); err != ErrNoPlan {
		t.Fatal(err)
	}
	p.converseWith = says("Here it is:\n```json\n" + `{"name":"Shop","does":"Runs the shop.","language":"typescript","branches":[{"name":"accounts","does":"Keeps the customers."},{"name":"orders","does":"Takes orders."}]}` + "\n```")
	finished(t, p.PlanTreeWith(ctx, "Build a shop with accounts and orders.", Worker{}))
	plan := must(p.TreePlan())
	if plan.Text != "Shop (typescript): Runs the shop.\naccounts: Keeps the customers.\norders: Takes orders." || plan.Start != "Start this tree" || plan.Change != "Change the plan" {
		t.Fatalf("%+v", plan)
	}
	if left := must(os.ReadDir(p.folder)); len(left) != 0 {
		t.Fatal("a plan wrote into the project")
	}
	// "Change the plan" sends the old one along.
	answer := p.converseWith
	p.converseWith = func(ctx context.Context, w Worker, text string) (<-chan Event, func(string, string) error) {
		if visible, err := p.TreePlan(); err != nil || visible.Text != plan.Text {
			t.Errorf("plan during change: %v %v", visible, err)
		}
		if !strings.Contains(text, "The plan until now is:") || !strings.Contains(text, "Keeps the customers.") {
			t.Error(text)
		}
		return answer(ctx, w, text)
	}
	finished(t, p.PlanTreeWith(ctx, "Leave it so.", Worker{}))

	begun := must(p.StartTree(ctx))
	if o := must(p.OfferStudy()); o.Show || o.Study != "Study this project" {
		t.Fatalf("study after starting: %+v", o)
	}
	if !slices.Equal(begun.Made, []string{"TREE.md", "src/accounts/index.ts", "src/accounts/node.json", "src/main.ts", "src/node.json", "src/orders/index.ts", "src/orders/node.json"}) ||
		!begun.Map.Accepted || begun.Map.Revision != 1 || len(begun.Map.Parts) != 3 || begun.Map.Title != "Shop" {
		t.Fatalf("%+v", begun)
	}
	if s := must(p.Tree()); !s.Held || s.Folder != "src" || s.Empty || !strings.Contains(s.Rule, "begins in the folder src") {
		t.Fatalf("%+v", s)
	}
	clean(t, check("src", ".", nil, disk(t, p.folder)))
	orders := must(p.TreeHead(ctx, "orders", ""))
	if orders.Folder != "src/orders" || orders.Revision != 1 || orders.Digest == "" {
		t.Fatalf("%+v", orders)
	}
	if _, err := p.TreeHead(ctx, "orders/otp", ""); err != ErrNoBranch {
		t.Fatal(err)
	}

	// The lookup finds the father, and the branch grows where it says.
	s := must(p.SuggestBranch(ctx, "Add a one-time code to orders", ""))
	if s.Address != "orders/one_time_code" || s.Father != "orders" || s.Question != "Grow orders/one_time_code under orders?" {
		t.Fatalf("%+v", s)
	}
	otp := must(p.GrowBranch(ctx, TreeBranch{Address: "orders/otp", Does: "Checks one-time codes.", Imports: []string{"example.org/time"}}))
	if otp.Folder != "src/orders/otp" || !slices.Equal(otp.Made, []string{"src/orders/otp/index.ts", "src/orders/otp/node.json"}) || !slices.Equal(otp.Changed, []string{"src/orders/node.json"}) {
		t.Fatalf("%+v", otp)
	}
	base := disk(t, p.folder)
	clean(t, check("src", ".", nil, base)) // what grows passes the check
	if m := must(p.Map()); m.Revision != 2 || !m.Accepted || len(m.Parts) != 4 {
		t.Fatalf("%+v", m)
	}
	if _, err := p.GrowBranch(ctx, TreeBranch{Address: "orders/otp", Does: "Again."}); err == nil {
		t.Fatal("grew the same branch twice")
	}
	if err := p.CheckPlace(ctx, orders.Reference); err != nil {
		t.Fatal("a branch lost its head because a child grew:", err)
	}

	// A worker opens its copy, edits, looks up again, and its session is resumed.
	folder := copied(t, p)
	l := must(p.ToolsFor(ctx, "marshal", folder, otp.Reference))
	if got := ask(t, l, "tree_find", `{}`); !strings.Contains(got, `"Address":"orders/otp"`) {
		t.Fatal(got)
	}
	written(t, folder, map[string]string{"src/orders/otp/index.ts": "export function validCode() {}\n"})
	if got := ask(t, l, "find_symbol", `{"query":"validCode"}`); !strings.Contains(got, "src/orders/otp/index.ts") {
		t.Fatal("the lookup stopped after the first edit:", got)
	}
	must(p.ToolsFor(ctx, "marshal", folder, otp.Reference))
	must(p.GrowBranch(ctx, TreeBranch{Address: "billing", Does: "Writes bills."})) // meanwhile, elsewhere
	if got := ask(t, l, "tree_branch", `{"id":"tree-root"}`); !strings.Contains(got, "orders/otp") || strings.Contains(got, "billing") {
		t.Fatal("a worker reads another map than its own:", got)
	}
	if err := p.CheckPlace(ctx, otp.Reference); err != nil {
		t.Fatal(err)
	}
	clean(t, check("src", otp.Folder, base, disk(t, folder)))
	written(t, folder, map[string]string{"src/orders/otp/index.ts": "import '../../accounts'\n"})
	refused(t, check("src", otp.Folder, base, disk(t, folder)),
		"src/orders/otp/index.ts, line 1: orders/otp points sideways to accounts. Only the root may use accounts. Write what orders/otp needs in orders/otp.")

	// Joined work comes onto the map without an engine.
	written(t, p.folder, map[string]string{"src/orders/otp/send.ts": "", "src/orders/otp/mail/index.ts": "", "src/orders/otp/mail/node.json": `{"address":"orders/otp/mail","does":"Sends codes.","children":[]}`})
	m := must(p.FollowTree(ctx))
	if found := must(p.FindPlace(ctx, "src/orders/otp/send.ts")); len(found.Matches) != 1 || found.Matches[0].Address != "orders/otp" {
		t.Fatalf("%+v", found)
	}
	if again := must(p.FollowTree(ctx)); again.Revision != m.Revision || !m.Accepted {
		t.Fatal(again)
	}

	// The tree is known without what Marshal remembers.
	other := must(New().Open(Needs{Folder: p.folder, Keep: t.TempDir()}))
	defer other.Close()
	if s := must(other.Tree()); !s.Held || s.Folder != "src" || must(other.OfferStudy()).Show {
		t.Fatalf("%+v", s)
	}
}

func TestPlanIsCorrected(t *testing.T) {
	p := holding(t, map[string]string{"README.md": "# Shop\n"})
	asked := 0
	p.converseWith = func(ctx context.Context, w Worker, text string) (<-chan Event, func(string, string) error) {
		asked++
		return says(`{"name":"Shop","does":"Runs.","language":"go","branches":[{"name":"One-time","does":"x"}]}`)(ctx, w, text)
	}
	if last := lastOf(p.PlanTreeWith(t.Context(), "A shop", Worker{})); last.Kind != KindFailed || asked != 2 || !strings.Contains(last.Text, `"One-time" needs a folder name`) {
		t.Fatal(last, asked)
	}
	if _, err := p.TreePlan(); err != ErrNoPlan {
		t.Fatal(err)
	}
}

func TestOfferReadsNothing(t *testing.T) {
	p := holding(t, map[string]string{"a/x.js": "", "b/y.js": ""})
	closed := filepath.Join(p.folder, "a")
	if err := os.Chmod(closed, 0); err != nil { // reading the code would now fail
		t.Fatal(err)
	}
	defer os.Chmod(closed, 0o755)
	p.converseWith = func(context.Context, Worker, string) (<-chan Event, func(string, string) error) {
		t.Error("an engine was asked")
		return nil, nil
	}
	if s := must(p.Tree()); s.Empty || s.Studied || s.Held || s.Rule != "" {
		t.Fatalf("%+v", s)
	}
	if left, _ := os.ReadDir(p.keep); len(left) != 0 {
		t.Fatal("opening kept something:", left)
	}
	o := must(p.OfferStudy())
	if !o.Show || o.Study != "Study this project" || o.Later != "Not now" || !must(p.OfferStudy()).Show { // both windows
		t.Fatalf("%+v", o)
	}
	if left := must(os.ReadDir(p.keep)); len(left) != 1 || left[0].Name() != "tree" || p.Indexed() {
		t.Fatal("the offer made more than its mark:", left)
	}
	if err := p.DeferStudy(); err != nil || must(p.OfferStudy()).Show {
		t.Fatal(err)
	}
	again := must(New().Open(Needs{Folder: p.folder, Keep: p.keep}))
	defer again.Close()
	if o := must(again.OfferStudy()); o.Show || o.Study == "" {
		t.Fatal("the offer nags, or cannot be reached:", o)
	}
	if _, err := again.LastStudy(); err != ErrNoStudy {
		t.Fatal(err)
	}
}

const general = " Nobody points sideways in a tree, so a branch can be changed, rebuilt or given to one worker without touching the others. What two branches need is written in each."

func TestEachProjectGetsItsProposal(t *testing.T) {
	for _, tc := range []struct {
		name, shape, root, choice, why string
		files                          map[string]string
	}{
		{"a tree", "tree", "src", "Keep it a tree", "I found 2 main folders and no link that breaks a tree.",
			map[string]string{"vite.config.js": "import 'vite'", "src/main.js": "import './orders/list.js'", "src/orders/list.js": "", "src/accounts/user.js": "", "tests/all.js": "import '../src/orders/list.js'"}},
		{"nearly a tree", "tree", ".", "Keep it a tree", "I found 2 main folders, and only 1 link between folders outside a tree.",
			map[string]string{"main.js": "import './orders/list.js'", "orders/list.js": "import '../accounts/user.js'", "accounts/user.js": ""}},
		{"tangled", "tangled", "src", "Grow new features as new branches", "I found 3 main folders, and 3 links between folders outside a tree. accounts and orders reach into each other in 3 places; a change in one can break the other. New features grown as their own branches cannot add to that.",
			map[string]string{"src/accounts/user.js": "import '../orders/list.js'\nimport '../orders/more.js'", "src/orders/list.js": "import '../accounts/user.js'", "src/orders/more.js": "", "src/mail/send.js": ""}},
		{"flat", "flat", ".", "Start a root and the first branches", "I found 2 code files and no main folders. There is nothing yet that divides the work, so every change meets every other one.",
			map[string]string{"main.js": "import './list.js'", "list.js": ""}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			p := holding(t, tc.files)
			before := disk(t, p.folder)
			// Stopping keeps no study.
			stopped, cancel := context.WithCancel(ctx)
			engine := p.converseWith
			p.converseWith = func(ctx context.Context, w Worker, text string) (<-chan Event, func(string, string) error) {
				cancel()
				return engine(ctx, w, text)
			}
			if last := lastOf(p.StudyWith(stopped, Worker{})); last.Kind != KindFailed || last.Text != "Stopped." {
				t.Fatal(last)
			}
			if _, err := p.LastStudy(); err != ErrNoStudy {
				t.Fatal(err)
			}
			if o := must(p.OfferStudy()); !o.Show || o.Study != "Study again" || o.Later != "Not now" {
				t.Fatalf("after stop: %+v", o)
			}
			p.converseWith = engine
			said := 0
			for e := range p.StudyWith(ctx, Worker{}) {
				if e.Kind == KindProgress {
					said++
				} else if e.Kind != KindFinished {
					t.Fatalf("%+v", e)
				}
			}
			s := must(p.LastStudy())
			x := s.Proposal
			if said < 3 || s.Revision != 1 || x.Shape != tc.shape || x.Root != tc.root || x.Choice != tc.choice || x.Leave != "Leave it as it is" || x.Ask != "Why this way?" {
				t.Fatalf("%d %+v", said, x)
			}
			if x.Why != tc.why+general {
				t.Fatal(x.Why)
			}
			if tc.shape == "tangled" && (!slices.Equal(x.Alone, []string{"mail"}) || !slices.Equal(x.Knots, []TreeKnot{{"accounts", "orders", 3, true}}) || len(s.Findings) != 3) {
				t.Fatalf("%+v", s)
			}
			if _, _, err := p.ChooseTree(ctx, x.Ask); err == nil {
				t.Fatal("asking why chose something")
			}
			// "Leave it as it is" holds nobody to anything, and is no last word.
			state, made, err := p.ChooseTree(ctx, x.Leave)
			if got := must(p.LastStudy()).Proposal; got.Summary != "I will leave the project as it is." || got.Choice != x.Choice {
				t.Fatal(got.Summary)
			}
			if err != nil || state.Held || state.Rule != "" || state.Choice != x.Leave || len(made) != 0 {
				t.Fatal(state, made, err)
			}
			if _, err := p.GrowBranch(ctx, TreeBranch{Address: "cart", Does: "Holds items."}); err == nil {
				t.Fatal("grew a branch in a project that is left as it is")
			}
			state, made, err = p.ChooseTree(ctx, x.Choice)
			if got := must(p.LastStudy()).Proposal; got.Summary != x.Summary {
				t.Fatal(got.Summary)
			}
			if err != nil || !state.Held || state.Folder != tc.root || (len(made) != 0) != (tc.shape == "flat") {
				t.Fatal(state, made, err)
			}
			again := must(New().Open(Needs{Folder: p.folder, Keep: p.keep}))
			defer again.Close()
			if got := must(again.Tree()); got != state || must(again.OfferStudy()).Study != "" {
				t.Fatal("the choice was forgotten:", got)
			}
			grown := must(p.GrowBranch(ctx, TreeBranch{Address: "cart", Does: "Holds items."}))
			now := disk(t, p.folder)
			clean(t, check(tc.root, ".", before, now))
			clean(t, check(tc.root, grown.Folder, now, with(now, grown.Folder+"/items.js", "export {}\n")))
			for file, old := range before {
				if now[file] != old {
					t.Error("an old file was changed:", file)
				}
			}
		})
	}
}

// An old project keeps its breaks, gets no new one, and grows beside them.
func TestTangledProjectGrows(t *testing.T) {
	ctx := t.Context()
	p := holding(t, map[string]string{"main.js": "import './a/ui.js'\n", "a/ui.js": "import '../b/list.js'\n", "b/list.js": "import '../a/ui.js'\n", "b/old.rb": "puts 1\n"})
	finished(t, p.StudyWith(ctx, Worker{}))
	s := must(p.LastStudy())
	if len(s.Findings) != 2 || s.Findings[0].String() != "a/ui.js, line 1: a points sideways to b. Only the root may use b. Write what a needs in a." || len(s.Limits) != 1 {
		t.Fatalf("%+v", s)
	}
	if _, _, err := p.ChooseTree(ctx, s.Proposal.Choice); err != nil {
		t.Fatal(err)
	}
	// The part on the map is no folder of its own, so the feature begins at the root.
	if x := must(p.SuggestBranch(ctx, "a new cart", "")); x.Address != "cart" || x.Father != "the root" {
		t.Fatalf("%+v", x)
	}
	cart := must(p.GrowBranch(ctx, TreeBranch{Address: "cart", Does: "Holds items.", Imports: []string{"react"}}))
	inner := must(p.GrowBranch(ctx, TreeBranch{Address: "a/panel", Does: "Shows items."})) // under an old folder without a card
	if len(cart.Changed)+len(inner.Changed) != 0 || inner.Address != "a/panel" {
		t.Fatalf("%+v %+v", cart, inner)
	}
	base := disk(t, p.folder)
	c := check(".", "cart", base, with(base, "cart/index.js", "import 'react'\nexport {}\n"))
	clean(t, c)
	if len(c.Findings) != 2 || !c.Findings[0].Existing {
		t.Fatal("the old breaks are hidden:", c.Findings)
	}
	refused(t, check(".", "cart", base, with(base, "cart/index.js", "import '../b/list.js'\n")), "cart/index.js, line 1: cart points sideways to b. Only the root may use b. Write what cart needs in cart.")
	clean(t, check(".", "a", base, with(base, "a/ui.js", "import '../b/list.js'\nexport const ok = 1\n")))
	clean(t, check(".", ".", base, with(base, "main.js", "import './a/ui.js'\nimport './cart'\n"))) // the click that connects it
}

func TestStaleSelection(t *testing.T) {
	ctx := t.Context()
	p := open(t, nil)
	m := handMap(t, p)
	s := Selection{Kind: "area", Parts: []string{"price"}, Lines: []string{"l2"}, Revision: m.Revision, Digest: m.Digest}
	got := must(p.ResolvePlace(ctx, s, "Round withTax"))
	if len(got.Reference) != 32 || strings.Contains(got.Text, got.Reference) || !slices.Equal(got.Branches, []string{"cmd/shop", "internal/price", "internal/store"}) {
		t.Fatalf("%+v", got)
	}
	stale := func(err error) {
		t.Helper()
		if !errors.Is(err, ErrPlaceChanged) || !errors.Is(err, ErrMapChanged) || err.Error() != "This place changed. Choose it again." {
			t.Fatalf("%v", err)
		}
	}
	// A place in several branches needs one address for each task and stays whole.
	if _, err := p.TreeHead(ctx, "", got.Reference); err == nil || !strings.Contains(err.Error(), "internal/price, internal/store") {
		t.Fatal(err)
	}
	if h := must(p.TreeHead(ctx, "internal/price", got.Reference)); h.Folder != "internal/price" || h.Reference != got.Reference || h.Digest != m.Digest {
		t.Fatalf("%+v", h)
	}
	missing := s
	missing.Lines = []string{"none"}
	_, err := p.ResolvePlace(ctx, missing, "")
	stale(err)
	stale(p.CheckPlace(ctx, "0123"))
	other := open(t, nil)
	stale(other.CheckPlace(ctx, got.Reference))

	folder := copied(t, p)
	l := must(p.ToolsFor(ctx, "marshal", folder, got.Reference))

	// Another title changes nothing here: an old click is refused, the kept place holds.
	next := sample(t)
	next.Title = "Another shop"
	save(t, p, next, 1, "Title")
	_, err = p.ResolvePlace(ctx, s, "")
	stale(err)
	if err := p.CheckPlace(ctx, got.Reference); err != nil {
		t.Fatal(err)
	}
	if text := ask(t, l, "project_map", `{}`); strings.Contains(text, "Another shop") {
		t.Fatal("the worker reads another map than the user chose from")
	}
	if text := ask(t, l, "project_map", `{"revision":2}`); text != ErrPlaceChanged.Error() {
		t.Fatal(text)
	}

	const file = "internal/price/tax.go"
	change(t, p, file, "12", "13")
	stale(p.CheckPlace(ctx, got.Reference))
	_, err = p.ToolsFor(ctx, "marshal", copied(t, p), got.Reference)
	stale(err)
	must(p.ToolsFor(ctx, "marshal", folder, got.Reference)) // a session that began before goes on
	change(t, p, file, "13", "12")

	// A copy without the user's own changes is another matter than a changed place.
	bare := copied(t, p)
	written(t, bare, map[string]string{file: "package price\n"})
	if _, err := p.ToolsFor(ctx, "marshal", bare, got.Reference); err != ErrNotCommitted {
		t.Fatal(err)
	}
	next.Parts[2].Does = "Another purpose"
	save(t, p, next, 2, "Purpose")
	stale(p.CheckPlace(ctx, got.Reference))
}

func TestTreeReads(t *testing.T) {
	p := open(t, nil)
	written(t, p.folder, map[string]string{
		"src/node.json":            `{"address":"","does":"Runs the shop.","children":["orders","accounts"]}`,
		"src/accounts/node.json":   `{"address":"accounts","does":"Keeps customer details.","children":[]}`,
		"src/orders/node.json":     `{"address":"orders","does":"Takes customer orders.","children":["otp"]}`,
		"src/orders/otp/node.json": `{"address":"orders/otp","does":"Checks codes.","children":[]}`,
		"src/orders/otp/code.go":   "package otp\nfunc validatePin() {}\n",
		"docs/features.yaml":       "features:\n  - name: Refunds\n    component: b\n",
	})
	save(t, p, revisions.Map{Title: "Shop", Parts: []revisions.Part{
		{ID: "r", Name: "Shop", Files: []string{"src/node.json"}},
		{ID: "a", Name: "Customers", Parent: "r", Files: []string{"src/accounts/node.json"}},
		{ID: "b", Name: "Customers", Parent: "r", Files: []string{"src/orders/node.json"}},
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
	read("find", `{"place":"src/orders/otp/code.go","feature":"accounts"}`, `"Address":"orders/otp"`, `"Reference":"`)
	read("find", `{"feature":"validatePin"}`, "validatePin src/orders/otp/code.go:2-2")
	read("find", `{"feature":"refunds"}`, `"Evidence":"Refunds"`)
	read("find", `{"place":"use"}`, `"ID":"b"`, `"ID":"c"`)
	tie := must(p.FindPlace(t.Context(), "customer"))
	if len(tie.Choices) != 2 || tie.Choices[0].Label != "Customers (accounts)" || tie.Choices[1].Label != "Customers (orders)" {
		t.Fatal(tie)
	}
	read("card", `{"id":"c"}`, `"Parent":"b"`, `"Incoming":[{"ID":"use"`, "src/orders/otp/code.go:1-2", "Checks codes.")
	first := read("branch", `{"id":"r","max_records":1}`, `"Descendants":[{"ID":"b","Address":"orders"`, `"Next":1`)
	_, key, _ := strings.Cut(first, `"Reference":"`)
	key, _, _ = strings.Cut(key, `"`)
	page := `{"id":"r","offset":1,"reference":"` + key + `"}`
	read("branch", page, `"Descendants":[{"ID":"c"`, `},{"ID":"a"`)
	read("branch", `{"id":"r","offset":1}`, "needs the Reference")
	for range 2 {
		read("grow", `{"feature":"otp","id":"b"}`, `"Address":"orders/otp_2"`, `"FatherID":"b"`)
	}
	read("grow", `{"feature":"Refunds"}`, `"FatherID":"b"`, `"Why":"This part includes Refunds."`)
	read("grow", `{"feature":"a new shipping"}`, `"Address":"shipping"`, `"Father":"the root"`)
	read("grow", `{"feature":"доставка"}`, `"Address":"branch"`)
	if _, err := os.Stat(filepath.Join(p.folder, "src/orders/otp_2")); !os.IsNotExist(err) {
		t.Fatal("a read made a folder")
	}
	change(t, p, "src/node.json", "Runs", "Closes")
	read("branch", page, ErrPlaceChanged.Error())
}

func TestUnansweredStudyAfterRestart(t *testing.T) {
	p := holding(t, map[string]string{"app.js": ""})
	first := must(p.OfferStudy())
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	again := must(New().Open(Needs{Folder: p.folder, Keep: p.keep}))
	defer again.Close()
	if got := must(again.OfferStudy()); !got.Show || got != first {
		t.Fatal(got)
	}
}

func TestStudyPlannedTree(t *testing.T) {
	p := holding(t, nil)
	ctx := t.Context()
	p.converseWith = says(`{"name":"Shop","does":"Runs.","language":"go","branches":[{"name":"orders","does":"Takes orders."}]}`)
	finished(t, p.PlanTreeWith(ctx, "Make a shop.", Worker{}))
	must(p.StartTree(ctx))
	if o := must(p.OfferStudy()); o.Study != "Study this project" || o.Show {
		t.Fatal(o)
	}
	p.converseWith = says(oneMap)
	finished(t, p.StudyWith(ctx, Worker{}))
	leave := must(p.LastStudy()).Proposal.Leave
	s, made, err := p.ChooseTree(ctx, leave)
	if err != nil || leave != "Leave it as it is" || s.Held || s.Rule != "" || len(made) != 0 {
		t.Fatal(s, made, err)
	}
	again := must(New().Open(Needs{Folder: p.folder, Keep: p.keep}))
	defer again.Close()
	if must(again.Tree()) != s || must(again.OfferStudy()).Study != "" {
		t.Fatal("lost the choice")
	}
}

func TestDiscountBranch(t *testing.T) {
	ctx := t.Context()
	p := holding(t, map[string]string{
		"price/price.go": "package price\nfunc Total(n int) int {return n*112/100}",
		"site/money.ts":  "export function format(cents:number){return String(cents)}",
		"site/label.ts":  "export const label='item'",
		"store/store.go": "package store\nfunc New() {}",
	})
	p.converseWith = says(`{"title":"Small shop","parts":[
 {"id":"store","name":"Product store","files":["store/"]},
 {"id":"pricing","name":"Price calculation","does":"Works out what a customer pays for a number of items, adding 12% tax.","files":["price/"]},
 {"id":"site-view","name":"Price text formatting","does":"Turns amounts in cents into text such as 3.50 and builds a name-and-price label for display.","files":["site/"]}]}`)
	finished(t, p.StudyWith(ctx, Worker{}))
	if _, _, err := p.ChooseTree(ctx, must(p.LastStudy()).Proposal.Choice); err != nil {
		t.Fatal(err)
	}
	const discount = "Give a discount of ten percent on a total in cents"
	for _, tc := range []struct{ feature, first, other string }{
		{discount, "pricing", "site-view"},
		{discount + " in Go", "pricing", "site-view"},
		{discount + " in TypeScript", "site-view", "pricing"},
		{discount + " in price/price.go", "pricing", "site-view"},
		{discount + " in money.ts", "site-view", "pricing"},
	} {
		s := must(p.SuggestBranch(ctx, tc.feature, ""))
		if len(s.Choices) != 2 || s.Choices[0].ID != tc.first || s.Choices[1].ID != tc.other || s.Choices[0].Label == s.Choices[1].Label {
			t.Errorf("%s: %+v", tc.feature, s)
			continue
		}
		for _, c := range s.Choices {
			address := map[string]string{"pricing": "price/give_discount_ten", "site-view": "site/give_discount_ten"}[c.ID]
			if picked := must(p.SuggestBranch(ctx, tc.feature, c.ID)); picked.Address != address || len(picked.Choices) > 0 {
				t.Fatal(picked)
			}
		}
	}
	pick := must(p.SuggestBranch(ctx, discount, ""))
	first := must(p.SuggestBranch(ctx, discount, pick.Choices[0].ID))
	grown := must(p.GrowBranch(ctx, TreeBranch{Address: first.Address, Does: discount + "."}))
	if !slices.Contains(grown.Made, "price/give_discount_ten/doc.go") {
		t.Fatal(grown.Made)
	}
}

func TestDiscountWithDifferentDescriptions(t *testing.T) {
	ctx := t.Context()
	p := holding(t, map[string]string{
		"price/price.go":      "package price\nfunc Total(prices []int) int { sum:=0; for _,price:=range prices { sum+=price }; return sum }",
		"site/money.ts":       "export function format(cents:number){return String(cents)}",
		"site/price-label.ts": "export const label=1",
	})
	p.converseWith = says(`{"title":"Shop","parts":[
 {"id":"site","name":"Website","does":"Shows a total in cents as text on the site.","files":["site/"]},
 {"id":"price","name":"Orders","does":"Sums the prices of an order.","files":["price/"]}]}`)
	finished(t, p.StudyWith(ctx, Worker{}))
	if _, _, err := p.ChooseTree(ctx, must(p.LastStudy()).Proposal.Choice); err != nil {
		t.Fatal(err)
	}
	s := must(p.SuggestBranch(ctx, "Give a discount of ten percent on a total in cents", ""))
	if len(s.Choices) != 2 || s.Choices[0].ID != "price" || s.Choices[1].ID != "site" || !strings.Contains(s.Why, "Total") || !strings.Contains(s.Why, "price/price.go") || !strings.HasSuffix(s.Why, ".") {
		t.Fatal(s)
	}
	if short := must(p.SuggestBranch(ctx, "price", "")); len(short.Choices) != 2 || short.Choices[0].ID != "price" || short.Choices[1].ID != "site" {
		t.Fatal(short)
	}
}
