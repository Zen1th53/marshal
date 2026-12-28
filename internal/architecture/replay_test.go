package architecture

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/architecture/revisions"
	"github.com/Zen1th53/marshal/internal/architecture/tree"
)

const hooks = `{"title":"Hooks","parts":[
{"id":"docs","name":"Documentation","files":["guide.md"]},
{"id":"config","name":"Configuration","files":["config.go"]},
{"id":"distribution","name":"Packages and releases","files":["pack.sh"]},
{"id":"cli","name":"Command line","files":["main.go"]}]`

func TestRequestedLinks(t *testing.T) {
	p := holding(t, map[string]string{"guide.md": "Guide", "config.go": "package main", "pack.sh": "echo pack", "main.go": "package main"})
	p.converseWith = says(hooks + `,"links":[{"from":"docs","to":"config","label":"describes the settings"},{"from":"distribution","to":"cli","label":"packs the command line program"}]}`)
	finished(t, p.CreateWith(t.Context(), "Show what the guide describes and what the release packs.", Worker{}))
	lines := must(p.Show(Look{})).Lines
	want := map[string]string{"docs>config": "describes the settings", "distribution>cli": "packs the command line program"}
	for _, l := range lines {
		if !l.Stated || l.Label != want[l.ID] {
			t.Fatal(l)
		}
		delete(want, l.ID)
	}
	if len(want) != 0 {
		t.Fatal("missing stated links", want)
	}
}

func TestOmittedConnections(t *testing.T) {
	p := holding(t, map[string]string{"a/run.js": "", "b/lib.js": ""})
	p.converseWith = says(pairMap[:len(pairMap)-1] + `,"lines":[{"from":"a","to":"b","label":"imports"}],"links":[{"from":"b","to":"private-id","label":"sends reports"},{"from":"a","to":"a","label":"runs itself"}]}`)
	var notes string
	for e := range p.CreateWith(t.Context(), "", Worker{}) {
		notes += e.Text
	}
	for _, s := range []string{"A to B", "no import", "sends reports", "missing", "runs itself", "same part"} {
		if !strings.Contains(notes, s) || strings.Contains(notes, "private-id") {
			t.Fatal(notes)
		}
	}
}

func TestShopPlanRefusesSidewaysImports(t *testing.T) {
	p := holding(t, nil)
	p.converseWith = says(`{"name":"Shop","does":"Runs a shop.","language":"go","branches":[{"name":"catalog","does":"Lists goods."},{"name":"basket","does":"Counts items.","imports":["catalog"]},{"name":"orders","does":"Places orders.","imports":["basket"]}]}`)
	ctx := t.Context()
	last := lastOf(p.PlanTreeWith(ctx, "Build a shop.", Worker{}))
	if last.Kind != KindFailed || !strings.Contains(last.Text, "basket") || !strings.Contains(last.Text, "catalog") {
		t.Fatal(last)
	}
	if _, err := p.StartTree(ctx); err != ErrNoPlan {
		t.Fatal(err)
	}
}

func TestOrdinaryQuestionInEmptyFolder(t *testing.T) {
	p := holding(t, map[string]string{"README.md": "Notes"})
	replies := 0
	p.converseWith = func(ctx context.Context, w Worker, q string) (<-chan Event, func(string, string) error) {
		replies++
		return says("no project\n")(ctx, w, q)
	}
	last := lastOf(p.PlanTreeWith(t.Context(), "How many minutes are in a day?", Worker{}))
	if last.Kind != KindFinished || !last.Finished.ContinueChat || replies != 1 {
		t.Fatal(last, replies)
	}
	if _, err := p.TreePlan(); err != ErrNoPlan {
		t.Fatal(err)
	}
}

func TestSecondConversationDuringPlanning(t *testing.T) {
	p := holding(t, nil)
	waiting := make(chan struct{})
	resume := make(chan struct{})
	p.converseWith = func(ctx context.Context, w Worker, q string) (<-chan Event, func(string, string) error) {
		close(waiting)
		<-resume
		return says("no project")(ctx, w, q)
	}
	first := p.PlanTreeWith(t.Context(), "How many minutes in a day?", Worker{})
	<-waiting
	second := lastOf(p.PlanTreeWith(t.Context(), "How many seconds in a minute?", Worker{}))
	close(resume)
	finished(t, first)
	if second.Kind != KindFinished || !second.Finished.ContinueChat {
		t.Fatal(second)
	}
}

func TestCommandPartsSharePackage(t *testing.T) {
	p := holding(t, map[string]string{
		"go.mod":                     "module hooks",
		"internal/command/hooks.go":  "package command\nfunc Hook(){Report()}",
		"internal/command/report.go": "package command\nfunc Report(){Hook()}",
		"internal/command/output.go": "package command\nfunc Log(){Hook()}",
		"main.go":                    "package main\nimport \"hooks/internal/command\"\nfunc main(){command.Hook()}",
	})
	p.converseWith = says(`{"title":"Hooks","parts":[{"id":"hooks","name":"Hook management","files":["internal/command/hooks.go"]},{"id":"reports","name":"Run reports","files":["internal/command/report.go"]},{"id":"output","name":"Output and metrics","files":["internal/command/output.go"]},{"id":"cli","name":"Commands","files":["main.go","go.mod"]}]}`)
	ctx := t.Context()
	finished(t, p.CreateWith(ctx, "", Worker{}))
	m := must(p.Map())
	var imports, inside []string
	for _, l := range m.Lines {
		if l.Package {
			inside = append(inside, l.From+" to "+l.To+": "+l.Label)
		} else {
			imports = append(imports, l.ID)
		}
	}
	slices.Sort(inside)
	if !slices.Equal(imports, []string{"cli>hooks"}) || !slices.Equal(inside, []string{
		"hooks to reports: uses command.Report inside the same package",
		"output to hooks: uses command.Hook inside the same package",
		"reports to hooks: uses command.Hook inside the same package",
	}) {
		t.Fatal(m.Lines)
	}
	if err := p.Accept(m.Revision, m.Digest); err != nil {
		t.Fatal(err)
	}
	if r := must(p.Conform(ctx, "")); !r.Matches {
		t.Fatal(r.Findings)
	}
	at := slices.IndexFunc(m.Lines, func(l Line) bool { return l.Package && l.From == "output" })
	place := must(p.Point(ctx, Selection{Kind: "line", ID: m.Lines[at].ID, Revision: m.Revision, Digest: m.Digest}, ""))
	if !strings.Contains(place.Text, "internal/command/output.go:2-2 (uses command.Hook of internal/command/hooks.go)") {
		t.Fatal(place.Text)
	}
	written(t, p.folder, map[string]string{"internal/command/output.go": "package command\nfunc Log(){Report()}"})
	r := must(p.Conform(ctx, ""))
	if len(r.Findings) != 2 || !strings.Contains(r.Findings[0].Text, `"Output and metrics" uses "Run reports" inside one package`) ||
		!strings.Contains(r.Findings[1].Text, `"Output and metrics" uses "Hook management" inside one package, but the code does not show it`) {
		t.Fatal(r.Findings)
	}
}

// A map accepted before these uses were drawn must not get problems from them.
func TestOlderMapOfSplitPackage(t *testing.T) {
	p := holding(t, map[string]string{"a.go": "package a\nfunc A(){B()}", "b.go": "package a\nfunc B(){}"})
	m := save(t, p, revisions.Map{Exact: true, Title: "Older", Parts: []revisions.Part{
		{ID: "a", Name: "A", Files: []string{"a.go"}}, {ID: "b", Name: "B", Files: []string{"b.go"}}}}, 0, "Drawn before")
	if err := p.Accept(m.Revision, m.Digest); err != nil {
		t.Fatal(err)
	}
	if r := must(p.Conform(t.Context(), "")); len(r.Findings) != 0 {
		t.Fatal(r.Findings)
	}
}

func TestUsesInsidePackage(t *testing.T) {
	project := map[string]string{
		"task.go":        "package task\nimport \"example.org/log\"\ntype Executor struct{ out log.Out; Dir string }\nfunc (e *Executor) Run(){ e.watch(); e.out.watch(); e.out.Setup() }",
		"watch.go":       "package task\nfunc (e *Executor) watch(){ open() }",
		"setup.go":       "package task\nfunc (e *Executor) Setup(){}",
		"open_unix.go":   "//go:build unix\n\npackage task\nfunc open(){}",
		"open_other.go":  "//go:build !unix\n\npackage task\nfunc open(){}",
		"local.go":       "package task\nfunc local(open func()){ open() }",
		"generate.go":    "//go:build ignore\n\npackage task\nfunc main(){ open() }",
		"task_test.go":   "package task_test\nfunc helper(){}",
		"broken_test.go": "package task_test\nfunc test(){ helper(); open() }",
	}
	var parts []string
	for f := range project {
		id := strings.ReplaceAll(strings.TrimSuffix(f, ".go"), "_", "-")
		parts = append(parts, fmt.Sprintf(`{"id":%q,"name":%q,"files":[%q]}`, id, id, f))
	}
	p := holding(t, project)
	p.converseWith = says(`{"title":"Task","parts":[` + strings.Join(parts, ",") + `]}`)
	var last string
	for e := range p.CreateWith(t.Context(), "", Worker{}) {
		if strings.HasPrefix(e.Text, "Parts:") {
			last = e.Text
		}
	}
	var got []string
	for _, l := range must(p.Map()).Lines {
		got = append(got, l.From+" > "+l.To+" "+strings.TrimSuffix(strings.TrimPrefix(l.Label, "uses "), " inside the same package"))
	}
	slices.Sort(got)
	want := []string{
		"broken-test > task-test task_test.helper",
		"setup > task task.Executor",
		"task > watch task.Executor.watch",
		"watch > open-other task.open",
		"watch > open-unix task.open",
		"watch > task task.Executor",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if !strings.Contains(last, "Connections from imports: 0.") || !strings.Contains(last, "Uses inside one package: 6.") {
		t.Fatal(last)
	}
}

func TestShopDiscountLocation(t *testing.T) {
	p := holding(t, map[string]string{
		"price/price.go": "package price\nfunc Total(cents int) int {return cents*112/100}",
		"site/money.ts":  "export function format(cents:number){return String(cents)}",
		"store/store.go": "package store\ntype Product struct {Price int}",
		"tools/list.go":  "package tools",
		"web/price.go":   "package web",
	})
	p.converseWith = says(`{"title":"Shop","parts":[
 {"id":"store","name":"Product catalog","files":["store/"]},
 {"id":"tools","name":"Price lists","files":["tools/"]},
 {"id":"site","name":"Price labels","files":["site/"]},
 {"id":"price","name":"Price calculation","files":["price/"]},
 {"id":"web","name":"Web price lookup","files":["web/"]}]}`)
	ctx := t.Context()
	finished(t, p.StudyWith(ctx, Worker{}))
	proposal := must(p.LastStudy()).Proposal
	if _, _, err := p.ChooseTree(ctx, proposal.Choice); err != nil {
		t.Fatal(err)
	}
	s := must(p.SuggestBranch(ctx, "Give a discount of ten percent on a total in cents", ""))
	if !strings.HasPrefix(s.Address, "price/") || s.Father != "Price calculation" || !strings.Contains(s.Why, "Total") {
		t.Fatal(s)
	}
}

func TestLeaveStudyKeepsMapAvailable(t *testing.T) {
	p := holding(t, map[string]string{"a/run.js": "", "b/lib.js": ""})
	p.converseWith = says(pairMap)
	ctx := t.Context()
	finished(t, p.StudyWith(ctx, Worker{}))
	if _, _, err := p.ChooseTree(ctx, must(p.LastStudy()).Proposal.Leave); err != nil {
		t.Fatal(err)
	}
	if must(p.OfferStudy()).Show || len(must(p.Show(Look{})).Parts) != 2 {
		t.Fatal("study still offered or map unavailable")
	}
}

func TestTwoDescriptionsForOneConnection(t *testing.T) {
	p := holding(t, map[string]string{"a/guide.md": "Guide", "b/lib.js": ""})
	p.converseWith = func(ctx context.Context, w Worker, q string) (<-chan Event, func(string, string) error) {
		if !strings.Contains(q, `"links"`) || strings.Contains(q, "Group and name the parts only") {
			t.Error("drawing instructions exclude stated links")
		}
		return says(pairMap[:len(pairMap)-1]+`,"links":[{"from":"a","to":"b","label":"explains setup"},{"from":"a","to":"b","label":"lists options"}]}`)(ctx, w, q)
	}
	finished(t, p.CreateWith(t.Context(), "Connect the guide to the library.", Worker{}))
	lines := must(p.Show(Look{})).Lines
	if len(lines) != 1 || !lines[0].Stated || !strings.Contains(lines[0].Label, "explains setup") || !strings.Contains(lines[0].Label, "lists options") {
		t.Fatal(lines)
	}
}

func TestStartChecksSavedCardsBeforeWriting(t *testing.T) {
	p := holding(t, nil)
	written(t, p.home, map[string]string{"tree/plan.json": `{"name":"Shop","does":"Runs a shop.","language":"go","branches":[{"name":"basket","does":"Counts items."},{"name":"orders","does":"Places orders.","imports":["project/src/basket"]}]}`})
	if _, err := p.StartTree(t.Context()); err == nil || !strings.Contains(err.Error(), "orders points sideways to basket") {
		t.Fatal(err)
	}
	if files := must(os.ReadDir(p.folder)); len(files) != 0 {
		t.Fatal(files)
	}
}

func TestUnreadableLinkLabel(t *testing.T) {
	p := holding(t, map[string]string{"a/run.js": "", "b/lib.js": ""})
	p.converseWith = says(pairMap[:len(pairMap)-1] + `,"links":[{"from":"a","to":"b","label":"{\"from\":\"a\"}"}]}`)
	finished(t, p.CreateWith(t.Context(), "Connect the parts.", Worker{}))
	lines := must(p.Show(Look{})).Lines
	if len(lines) != 1 || !lines[0].Stated || lines[0].Label != "Stated connection" {
		t.Fatal(lines)
	}
}

func TestRefreshKeepsRequestedConnection(t *testing.T) {
	p := holding(t, map[string]string{"a/run.js": "", "b/lib.js": ""})
	p.converseWith = says(pairMap[:len(pairMap)-1] + `,"links":[{"from":"a","to":"b","label":"sends reports"}]}`)
	finished(t, p.CreateWith(t.Context(), "Show how A sends reports to B.", Worker{}))
	p.converseWith = says(pairMap)
	finished(t, p.CreateWith(t.Context(), "", Worker{}))
	lines := must(p.Show(Look{})).Lines
	if len(lines) != 1 || !lines[0].Stated || lines[0].Label != "sends reports" {
		t.Fatal(lines)
	}
}

func TestMissingRequestedConnection(t *testing.T) {
	p := holding(t, map[string]string{"a/run.js": "", "b/lib.js": ""})
	p.converseWith = says(pairMap)
	finished(t, p.CreateWith(t.Context(), "", Worker{}))
	for _, answer := range []string{pairMap, pairMap[:len(pairMap)-1] + `,"links":[]}`} {
		p.converseWith = says(answer)
		var notes string
		for e := range p.CreateWith(t.Context(), "Show how A sends reports to B.", Worker{}) {
			notes += e.Text
		}
		if !strings.Contains(notes, "The engine supplied no connections") {
			t.Fatal(notes)
		}
	}
}

func TestReviseKeepsConnectionsUnlessReplaced(t *testing.T) {
	p := holding(t, map[string]string{"a/run.js": "", "b/lib.js": ""})
	p.converseWith = says(pairMap[:len(pairMap)-1] + `,"links":[{"from":"a","to":"b","label":"sends reports"}]}`)
	finished(t, p.CreateWith(t.Context(), "Show how A sends reports to B.", Worker{}))
	renamed := strings.Replace(pairMap, `"A"`, `"Reports"`, 1)
	p.converseWith = says(renamed)
	finished(t, p.CreateWith(t.Context(), "Rename A to Reports.", Worker{}))
	if lines := must(p.Show(Look{})).Lines; len(lines) != 1 || !lines[0].Stated || lines[0].Label != "sends reports" {
		t.Fatal(lines)
	}
	p.converseWith = says(renamed[:len(renamed)-1] + `,"links":[]}`)
	finished(t, p.CreateWith(t.Context(), "Remove the reports connection.", Worker{}))
	if lines := must(p.Show(Look{})).Lines; len(lines) != 0 {
		t.Fatal(lines)
	}
}

// piecesShop is a small shop with its map, in which few descriptions use the user's words.
func piecesShop(t *testing.T) *Project {
	t.Helper()
	return shopFrom(t, "testdata/pieces.json")
}

func shopFrom(t *testing.T, file string) *Project {
	t.Helper()
	var shop struct {
		Files map[string]string
		Map   json.RawMessage
	}
	if err := json.Unmarshal(must(os.ReadFile(file)), &shop); err != nil {
		t.Fatal(err)
	}
	p := holding(t, shop.Files)
	p.converseWith = says(string(shop.Map))
	finished(t, p.StudyWith(t.Context(), Worker{}))
	if _, _, err := p.ChooseTree(t.Context(), must(p.LastStudy()).Proposal.Choice); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestDiscountOffersPrice(t *testing.T) {
	p := piecesShop(t)
	s := must(p.SuggestBranch(t.Context(), "Give a 10 percent discount for ten or more pieces of one product", ""))
	if !slices.ContainsFunc(s.Choices, func(c Choice) bool { return c.ID == "pricing" }) {
		t.Fatalf("price is not among the places: %+v", s)
	}
	if s.No != "Not now" {
		t.Fatalf("the question cannot be left: %+v", s)
	}
	t.Log(s.Choices)
}

func TestCardHoldsOneSentence(t *testing.T) {
	p := piecesShop(t)
	order := `A stock note in site: a TypeScript function that adds "few left" after a name when fewer than 3 pieces are left. The function label in site/label.ts must call it; ask for that connection of your branch, do not write that file yourself.`
	must(p.GrowBranch(t.Context(), TreeBranch{Address: "site/stock_note_site", Does: order}))
	for _, f := range []string{"node.json", "index.ts"} {
		text := string(must(os.ReadFile(filepath.Join(p.folder, "site/stock_note_site", f))))
		if strings.Contains(text, "do not write") || !strings.Contains(text, "pieces are left") {
			t.Errorf("%s: %s", f, text)
		}
	}
}

func TestFirstSentence(t *testing.T) {
	for order, want := range map[string]string{
		"Takes orders":                                                     "Takes orders",
		"Takes orders. Do not touch the site.":                             "Takes orders.",
		"Reads site/label.ts and e.g. Markdown":                            "Reads site/label.ts and e.g. Markdown",
		"Speaks HTTP 1.1 only! Nothing else.":                              "Speaks HTTP 1.1 only!",
		"Says \"few left.\" The label calls it.":                           "Says \"few left.\"",
		"Rounds to 0.5 cents. then stops":                                  "Rounds to 0.5 cents. then stops",
		"1. Add a stock note. 2. Call it from label.ts.":                   "1. Add a stock note.",
		"Hi! Add a stock note. The label calls it.":                        "Hi! Add a stock note.",
		"Adds a stock note. site/label.ts must call it; do not write it.":  "Adds a stock note.",
		"Adds a stock note. label.ts must call it.":                        "Adds a stock note.",
		"Adds a stock note. `label` must call it.":                         "Adds a stock note.",
		"Adds a stock note. \"label\" must call it.":                       "Adds a stock note.",
		"Adds a stock note. (The label calls it.)":                         "Adds a stock note.",
		"Adds a stock note, e.g. (few left) or i.e. `none`. Nothing else.": "Adds a stock note, e.g. (few left) or i.e. `none`.",
	} {
		if got := tree.Sentence(order); got != want {
			t.Errorf("%q: %q", order, got)
		}
	}
}

func TestStatedUseInsidePackage(t *testing.T) {
	p := holding(t, map[string]string{"go.mod": "module shop\n", "main.go": "package main\nfunc main() { total() }", "price.go": "package main\nfunc total() {}"})
	p.converseWith = says(`{"title":"Shop","parts":[{"id":"start","name":"Start","files":["main.go"]},{"id":"price","name":"Price","files":["price.go"]}],"links":[{"from":"start","to":"price","label":"asks for the total"},{"from":"price","to":"start","label":"answers"}]}`)
	finished(t, p.CreateWith(t.Context(), "Show who asks whom.", Worker{}))
	lines := must(p.Map()).Lines
	if len(lines) != 2 {
		t.Fatal(lines)
	}
	for _, l := range lines {
		if inside := l.From == "start"; l.Package != inside || l.Stated == inside || inside && l.Label != "asks for the total (uses main.total inside the same package)" {
			t.Error(l)
		}
	}
}
