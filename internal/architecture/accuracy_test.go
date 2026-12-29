package architecture

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/architecture/files"
	"github.com/Zen1th53/marshal/internal/architecture/links"
)

func TestUnclaimedDocs(t *testing.T) {
	p := holding(t, map[string]string{"run.go": "package run", "docs/intro.md": "Guide"})
	p.converseWith = says(`{"title":"Run","parts":[{"id":"run","name":"Run","files":["run.go"]}]}`)
	finished(t, p.CreateWith(t.Context(), "", Worker{}))
	if m := must(p.Map()); len(m.Parts) != 1 {
		t.Fatal(m.Parts)
	}
}

func TestLocalModule(t *testing.T) {
	p := holding(t, map[string]string{"a/go.mod": "module example", "b/go.mod": "module example", "a/util/u.go": "package util", "b/util/u.go": "package util", "b/main.go": "package main\nimport _ \"example/util\"", "a/main.go": "package main\nimport _ \"example/util\""})
	p.converseWith = says(`{"title":"Examples","parts":[{"id":"a","name":"A","files":["a/"]},{"id":"b","name":"B","files":["b/"]}]}`)
	finished(t, p.CreateWith(t.Context(), "", Worker{}))
	if m := must(p.Map()); len(m.Lines) != 0 {
		t.Fatal(m.Lines)
	}
}

const pairMap = `{"title":"Pair","parts":[{"id":"a","name":"A","files":["a/"]},{"id":"b","name":"B","files":["b/"]}]}`

func TestFollowNewSource(t *testing.T) {
	p := holding(t, map[string]string{"a/run.js": "", "b/lib.js": ""})
	p.converseWith = says(pairMap)
	ctx := t.Context()
	finished(t, p.StudyWith(ctx, Worker{}))
	if _, _, err := p.ChooseTree(ctx, must(p.LastStudy()).Proposal.Choice); err != nil {
		t.Fatal(err)
	}
	written(t, p.folder, map[string]string{"a/retry.js": "import '../b/lib'"})
	if m := must(p.FollowTree(ctx)); len(m.Lines) != 1 || m.Lines[0].ID != "a>b" {
		t.Fatal(m)
	}
}

func TestMovedOwners(t *testing.T) {
	p := holding(t, map[string]string{"a/main.js": "import '../b/main'", "b/main.js": "", "a/sub.js": "", "b/sub.js": ""})
	p.converseWith = says(`{"title":"Pair","parts":[{"id":"a","name":"A","files":["a/"]},{"id":"b","name":"B","files":["b/"]},{"id":"x","parent":"a","name":"X","files":["a/sub.js"]},{"id":"y","parent":"b","name":"Y","files":["b/sub.js"]}]}`)
	ctx := t.Context()
	finished(t, p.CreateWith(ctx, "", Worker{}))
	m := must(p.Map())
	if err := p.Accept(m.Revision, m.Digest); err != nil {
		t.Fatal(err)
	}
	written(t, p.folder, map[string]string{"a/main.js": "", "a/sub.js": "import '../b/sub'"})
	if r := must(p.Conform(ctx, "")); len(r.Findings) != 2 {
		t.Fatal(r)
	}
}

func TestCorrectClaims(t *testing.T) {
	p := holding(t, map[string]string{"a/run.js": "", "b/lib.js": ""})
	p.converseWith = func(ctx context.Context, w Worker, q string) (<-chan Event, func(string, string) error) {
		if strings.Contains(q, "missing files") {
			return says(pairMap)(ctx, w, q)
		}
		return says(strings.Replace(pairMap, "b/", "b/*.js", 1))(ctx, w, q)
	}
	finished(t, p.CreateWith(t.Context(), "", Worker{}))
	if m := must(p.Map()); m.Parts[1].Name != "B" {
		t.Fatal(m.Parts)
	}
}

const nestedMap = `{"title":"Run","parts":[{"id":"job","name":"Job","parent":"run","files":["job.js"]},{"id":"run","name":"Run","files":["run.js"]}],"areas":[{"id":"work","name":"Work","parts":["run"]}]}`

func TestRenamedGroup(t *testing.T) {
	p := holding(t, map[string]string{"job.js": "", "run.js": ""})
	p.converseWith = says(strings.ReplaceAll(nestedMap, `"run"`, `"run_all"`))
	finished(t, p.CreateWith(t.Context(), "", Worker{}))
	m := must(p.Map())
	if len(m.Areas) != 1 || m.Parts[0].Parent != m.Areas[0].Parts[0] {
		t.Fatal(m)
	}
}

func TestShowOwnFiles(t *testing.T) {
	p := holding(t, map[string]string{"job.js": "", "run.js": "import './job'"})
	p.converseWith = says(nestedMap)
	finished(t, p.CreateWith(t.Context(), "", Worker{}))
	d := must(p.Show(Look{Inside: "run"}))
	if len(d.Parts) != 2 || len(d.Lines) != 1 || d.Lines[0].From != "run" || d.Lines[0].To != "job" {
		t.Fatal(d)
	}
}

func TestStudyWithLog(t *testing.T) {
	p := holding(t, map[string]string{"run.js": "", "server.log": ""})
	p.converseWith = func(ctx context.Context, w Worker, q string) (<-chan Event, func(string, string) error) {
		written(t, p.folder, map[string]string{"server.log": "Ready"})
		return says(oneMap)(ctx, w, q)
	}
	finished(t, p.StudyWith(t.Context(), Worker{}))
}

func TestStudyWithoutDrawing(t *testing.T) {
	p := holding(t, map[string]string{"a/run.js": "", "b/lib.js": ""})
	p.converseWith = says("No drawing")
	last := lastOf(p.StudyWith(t.Context(), Worker{}))
	s, err := p.LastStudy()
	if err != nil || s.Proposal.Choice == "" || !must(p.OfferStudy()).Show || !strings.Contains(last.Text, "study") {
		t.Fatal(last, err)
	}
}

func TestSingleBranchStudy(t *testing.T) {
	p := holding(t, nil)
	ctx := t.Context()
	p.converseWith = says(`{"name":"Shop","does":"Runs.","language":"go","branches":[{"name":"orders","does":"Takes orders."}]}`)
	finished(t, p.PlanTreeWith(ctx, "Shop", Worker{}))
	must(p.StartTree(ctx))
	p.converseWith = says(oneMap)
	finished(t, p.StudyWith(ctx, Worker{}))
	x := must(p.LastStudy()).Proposal
	if x.Root != "src" || x.Choice != "Keep it a tree" {
		t.Fatal(x)
	}
	if _, _, err := p.ChooseTree(ctx, x.Choice); err != nil {
		t.Fatal(err)
	}
}

func TestCrownExistingRules(t *testing.T) {
	p := holding(t, map[string]string{"main.go": "package main", "TREE.md": "Existing rules"})
	ctx := t.Context()
	finished(t, p.StudyWith(ctx, Worker{}))
	if _, _, err := p.ChooseTree(ctx, must(p.LastStudy()).Proposal.Choice); err != nil {
		t.Fatal(err)
	}
	if string(must(os.ReadFile(p.folder+"/TREE.md"))) != "Existing rules" {
		t.Fatal("rules changed")
	}
}

func TestUnsupportedStudy(t *testing.T) {
	p := holding(t, map[string]string{"a/A.java": "class A {}", "b/B.java": "class B {}"})
	finished(t, p.StudyWith(t.Context(), Worker{}))
	x := must(p.LastStudy()).Proposal
	if x.Choice != "" || x.Leave == "" || !strings.Contains(x.Summary, ".java") || x.Shape == "tree" {
		t.Fatal(x)
	}
}

func TestStatedSelection(t *testing.T) {
	p := holding(t, map[string]string{"a/app.js": "", "b/server.go": "package server"})
	p.converseWith = says(pairMap[:len(pairMap)-1] + `,"lines":[{"from":"a","to":"b","label":"calls over HTTP"}]}`)
	ctx := t.Context()
	var progress string
	for e := range p.CreateWith(ctx, "", Worker{}) {
		progress += e.Text
	}
	m := must(p.Map())
	s := Selection{Kind: "area", Lines: []string{"a>b"}, Revision: m.Revision, Digest: m.Digest}
	if got := must(p.Point(ctx, s, "")); !strings.Contains(got.Text, "stated") || !strings.Contains(progress, "stated") {
		t.Fatal(got.Text, progress)
	}
}

func TestDrawImportLabel(t *testing.T) {
	p := holding(t, map[string]string{"a/run.go": "package a\nimport _ \"app/b\"", "b/lib.go": "package b", "go.mod": "module app"})
	p.converseWith = says(pairMap[:len(pairMap)-1] + `,"lines":[{"from":"a","to":"b","label":"sends email"}]}`)
	finished(t, p.CreateWith(t.Context(), "", Worker{}))
	l := must(p.Show(Look{})).Lines[0]
	if !strings.Contains(l.Label, "uses app/b") || !strings.Contains(l.Label, "sends email") {
		t.Fatal(l)
	}
	if result := ask(t, p.Tools("marshal"), "project_map", `{"part":"a"}`); !strings.Contains(result, "uses app/b") {
		t.Fatal(result)
	}
}

func TestMapLimits(t *testing.T) {
	p := holding(t, map[string]string{"bad.go": "package !", "old.java": "class Old {}"})
	var progress string
	for e := range p.CreateWith(t.Context(), "", Worker{}) {
		if e.Kind == KindProgress {
			progress = e.Text
		}
	}
	if !strings.Contains(progress, "bad.go") || !strings.Contains(progress, ".java") {
		t.Fatal(progress)
	}
}

func TestFollowLimits(t *testing.T) {
	p := holding(t, map[string]string{"src/node.json": `{"address":"","does":"Runs.","children":[]}`, "src/bad.go": "package !"})
	must(p.FollowTree(t.Context()))
	if why := must(p.History())[0].Why; !strings.Contains(why, "bad.go") {
		t.Fatal(why)
	}
}

func TestWholeWords(t *testing.T) {
	p := holding(t, map[string]string{"a/content.js": "", "b/lib.js": ""})
	p.converseWith = says(pairMap)
	finished(t, p.CreateWith(t.Context(), "", Worker{}))
	if s := must(p.SuggestBranch(t.Context(), "ten", "")); s.Father != "the root" {
		t.Fatal(s)
	}
}

func TestCloseChoices(t *testing.T) {
	p := holding(t, map[string]string{"a/run.js": "", "b/run.js": "", "c/run.js": "", "d/run.js": ""})
	p.converseWith = says(`{"title":"Run","parts":[{"id":"a","name":"Run scheduled jobs","files":["a/"]}]}`)
	ctx := t.Context()
	finished(t, p.CreateWith(ctx, "", Worker{}))
	if s := must(p.SuggestBranch(ctx, "run", "")); len(s.Choices) != 3 {
		t.Fatal(s)
	}
}

func TestClearWinner(t *testing.T) {
	p := holding(t, map[string]string{"a/run-scheduled-jobs.js": "", "b/run-logs.js": ""})
	p.converseWith = says(pairMap)
	ctx := t.Context()
	finished(t, p.CreateWith(ctx, "", Worker{}))
	if s := must(p.SuggestBranch(ctx, "run scheduled jobs", "")); s.Father != "A" {
		t.Fatal(s)
	}
}

// Code that is not read for imports is no failure: it is counted by its kind. Only a file whose
// imports were looked for and not all found is named.
func TestLimitInPlainWords(t *testing.T) {
	list := []files.File{{Path: "main.go", Source: true}, {Path: "lib.min.js", Source: true}, {Path: "look.css", Source: true}, {Path: "page.vue", Source: true}, {Path: "notes.md"}}
	for _, name := range []string{"check.sh", "build.sh", "a.html", "b.html", "c.html", "x.c", "y.rb"} {
		list = append(list, files.File{Path: name, Source: true})
	}
	for want, got := range map[string]string{
		"": mapLimit(list[:1], nil),
		"Lines are read from Go, JavaScript, TypeScript, Python, Vue and Svelte; 1 more code file is on the map too, without lines of its own (.min.js).":                             mapLimit(list[:5], nil),
		"Lines are read from Go, JavaScript, TypeScript, Python, Vue and Svelte; 8 more code files are on the map too, without lines of their own (.html, .sh, .c, .min.js, others).": mapLimit(list, nil),
		"Some imports could not be followed in a.js, b.js, c.js, d.js, e.js and 1 more.":                                                                                              mapLimit(nil, []links.Problem{{File: "f.js"}, {File: "a.js"}, {File: "b.js"}, {File: "a.js"}, {File: "c.js"}, {File: "d.js"}, {File: "e.js"}}),
	} {
		if got != want {
			t.Errorf("%q instead of %q", got, want)
		}
	}
}

func TestFilesOfAPart(t *testing.T) {
	p := holding(t, map[string]string{"job.js": "", "run.js": "import './job'"})
	if _, err := p.PartFiles("run", false); !errors.Is(err, ErrNoMap) {
		t.Fatal(err)
	}
	p.converseWith = says(nestedMap)
	finished(t, p.CreateWith(t.Context(), "", Worker{}))
	for own, want := range map[bool]string{false: "job.js run.js", true: "run.js"} {
		if got := strings.Join(must(p.PartFiles("run", own)), " "); got != want {
			t.Errorf("%s instead of %s", got, want)
		}
	}
}

// A box of an older drawing may name a part that is gone. That is said as Show says it, and an
// empty list is never passed off as the part's files.
func TestFilesOfAGonePart(t *testing.T) {
	p := holding(t, map[string]string{"job.js": "", "run.js": ""})
	p.converseWith = says(nestedMap)
	finished(t, p.CreateWith(t.Context(), "", Worker{}))
	_, shown := p.Show(Look{Inside: "gone"})
	for _, own := range []bool{false, true} {
		if names, err := p.PartFiles("gone", own); err == nil || err.Error() != shown.Error() {
			t.Error(own, names, err)
		}
	}
}

// Endings written in capitals are not read, so the sentence must not count such a file under a
// kind that it names as read.
func TestLimitCapitalEndings(t *testing.T) {
	got := mapLimit([]files.File{{Path: "main.go", Source: true}, {Path: "App.JS", Source: true}, {Path: "Old.JAVA", Source: true}, {Path: "lib.MIN.js", Source: true}}, nil) // the last one is read
	if want := "Lines are read from Go, JavaScript, TypeScript, Python, Vue and Svelte; 2 more code files are on the map too, without lines of their own (.JS, .java)."; got != want {
		t.Errorf("%q instead of %q", got, want)
	}
}

// Where no file has lines, the others are not "more" of them.
func TestLimitNothingRead(t *testing.T) {
	got := mapLimit([]files.File{{Path: "A.java", Source: true}, {Path: "B.java", Source: true}, {Path: "look.css", Source: true}}, nil)
	if want := "Lines are read from Go, JavaScript, TypeScript, Python, Vue and Svelte; 2 code files are on the map without lines of their own (.java)."; got != want {
		t.Errorf("%q instead of %q", got, want)
	}
}

// A part with no files of its own answers with an empty list, not with none at all, which a page
// would receive as null.
func TestOwnFilesOfAnEmptyPart(t *testing.T) {
	p := holding(t, map[string]string{"job.js": ""})
	p.converseWith = says(`{"title":"Run","parts":[{"id":"run","name":"Run"},{"id":"job","name":"Job","parent":"run","files":["job.js"]}]}`)
	finished(t, p.CreateWith(t.Context(), "", Worker{}))
	if names := must(p.PartFiles("run", true)); names == nil || len(names) != 0 {
		t.Fatalf("%#v", names)
	}
}

// The number on every box of every level is the number of names that are answered for it, also
// when inner parts are listed before their fathers.
func TestFilesAsCountedOnBoxes(t *testing.T) {
	p := holding(t, map[string]string{"a.js": "", "b.js": "import './a'", "c.js": "import './b'", "d.js": ""})
	p.converseWith = says(`{"title":"Deep","parts":[{"id":"low","name":"Low","parent":"mid","files":["a.js"]},{"id":"mid","name":"Mid","parent":"top","files":["b.js"]},{"id":"top","name":"Top","files":["c.js"]},{"id":"side","name":"Side","files":["d.js"]}]}`)
	finished(t, p.CreateWith(t.Context(), "", Worker{}))
	itself := 0
	for _, inside := range []string{"", "top", "mid", "low"} {
		for _, box := range must(p.Show(Look{Inside: inside})).Parts {
			own := box.ID == inside // the box of the part's own files
			if own {
				itself++
			}
			if names := must(p.PartFiles(box.ID, own)); len(names) != box.Files {
				t.Error(inside, box.ID, box.Files, names)
			}
		}
	}
	if itself != 2 {
		t.Error("boxes of own files:", itself)
	}
	if got := strings.Join(must(p.PartFiles("", false)), " "); got != "a.js b.js c.js d.js" {
		t.Error(got)
	}
}

// Both sentences at once, from a drawn map and from a followed tree. A settings file of a read
// language that cannot be read is named as well.
func TestBothLimits(t *testing.T) {
	check := func(why string) {
		t.Helper()
		for _, want := range []string{"Some imports could not be followed in bad.go, go.mod. ", "1 more code file is on the map too, without lines of its own (.java)."} {
			if !strings.Contains(why, want) {
				t.Errorf("%q is missing from %q", want, why)
			}
		}
	}
	all := map[string]string{"bad.go": "package !", "old.java": "class Old {}", "go.mod": "module app\nreplace app/x\n"}
	p := holding(t, all)
	finished(t, p.CreateWith(t.Context(), "", Worker{}))
	check(must(p.History())[0].Why)
	all["node.json"] = `{"address":"","does":"Runs.","children":[]}`
	p = holding(t, all)
	must(p.FollowTree(t.Context()))
	check(must(p.History())[0].Why)
}
