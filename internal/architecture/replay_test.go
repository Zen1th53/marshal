package architecture

import (
	"context"
	"os"
	"strings"
	"testing"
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
	if len(m.Lines) != 1 || m.Lines[0].ID != "cli>hooks" {
		t.Fatal(m.Lines)
	}
	if err := p.Accept(m.Revision, m.Digest); err != nil {
		t.Fatal(err)
	}
	if r := must(p.Conform(ctx, "")); !r.Matches {
		t.Fatal(r.Findings)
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
