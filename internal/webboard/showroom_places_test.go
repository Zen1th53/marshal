package webboard

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/architecturereview"
	"github.com/Zen1th53/marshal/internal/architectureworkspace"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/projectcontext"
	"github.com/Zen1th53/marshal/internal/reportbuild"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

// The showroom's scenes of the views that read more than the frame:
// Architecture, Memory, Activity, Team and the problem report. What a view
// reads is recorded from the real server too, by its address.
//
//	MARSHAL_SHOWROOM_OUT=page/showroom/states go test -run TestShowroomPlaces ./internal/webboard
type showPlaceScene struct {
	*showScene
	// View is the part of the page the scene opens.
	View string `json:"view"`
	// Reads holds the server's answers by address.
	Reads map[string]showRead `json:"reads,omitempty"`
	// Review is what the review page reads from its own server, by address.
	Review map[string]json.RawMessage `json:"review,omitempty"`
}

type showRead struct {
	Code int             `json:"code"`
	Body json.RawMessage `json:"body,omitempty"`
}

func (v *showPlaceScene) read(g *showStage, path string) {
	g.t.Helper()
	r := get(g.t, g.server, "GET", path, "", g.server.token)
	defer r.Body.Close()
	body, err := io.ReadAll(r.Body)
	if err != nil {
		g.t.Fatal(err)
	}
	entry := showRead{Code: r.StatusCode}
	if json.Valid(body) {
		entry.Body = json.RawMessage(strings.TrimSpace(string(body)))
	} else if len(body) > 0 {
		entry.Body, _ = json.Marshal(string(body))
	}
	if v.Reads == nil {
		v.Reads = map[string]showRead{}
	}
	v.Reads[path] = entry
}

func showPlace(g *showStage, view, id, title string, paths ...string) *showPlaceScene {
	g.begin("Views", id, title)
	out := &showPlaceScene{showScene: g.scene, View: view}
	for _, path := range paths {
		out.read(g, path)
	}
	return out
}

// showArchitectureBoard is a Manual run whose work goes on.
func showArchitectureBoard(t *testing.T, name string, caps ...SettingCapability) *showStage {
	b := demoBoard(name, time.Now())
	b.System = vm.System{CPUPct: 22, MemPct: 48, DiskPct: 58, TempC: 51}
	g := newShowStage(t, b, "manual")
	g.board.NowLine.ChatAsked = false
	g.caps = append(g.caps, caps...)
	return g
}

func showSeeded(t *testing.T, first, second projectcontext.Contract, findings []architectureworkspace.Finding) architectureworkspace.Snapshot {
	t.Helper()
	var records architectureworkspace.Records
	records.Seed(first)
	records.Revision = 1
	if second.Revision > first.Revision {
		records.Seed(second)
		records.Revision = 2
	}
	view, err := architectureworkspace.Project(second, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range findings {
		e, ok := records.Resolve(f.Part)
		if !ok {
			t.Fatalf("no part %q", f.Part)
		}
		f.Part, f.Anchors = "", []string{e.ID}
		if f, err = records.Observe(f); err != nil {
			t.Fatal(err)
		}
		records.Findings[f.ID] = f
	}
	view = records.Overlay(view)
	return view
}

func (g *showStage) architecture(read ArchitectureSource, older map[string]architectureworkspace.Snapshot) {
	g.server.ConfigureArchitecture(read, func(_ context.Context, kind string, revision int64) (architectureworkspace.Snapshot, error) {
		view, ok := older[fmt.Sprintf("%s:%d", kind, revision)]
		if !ok {
			return view, errors.New("no such revision")
		}
		view.ReadOnly, view.Selected = true, &architectureworkspace.SetRef{Kind: kind, Revision: revision}
		return view, nil
	})
}

// showProposal is a revision as its review reads it: every part with its
// change and, where it changed, what it was before.
func showProposal(contract projectcontext.Contract, added string) map[string]any {
	components, connections := []map[string]any{}, []map[string]any{}
	for _, part := range contract.Components {
		c := map[string]any{"id": part.ID, "name": part.ID, "responsibility": part.Responsibility, "technology": "Go", "files": part.Paths}
		if part.ID == added {
			c["change"] = "new"
		}
		if part.ID == "tasks" && added != "" {
			before := map[string]any{"id": part.ID, "name": part.ID, "responsibility": part.Responsibility, "technology": "Go", "files": part.Paths}
			c["change"], c["before"] = "changed", before
			c["responsibility"] = "Validate task titles, completion and the date a task is due."
		}
		components = append(components, c)
	}
	for _, edge := range projectcontext.ContractConnections(contract) {
		connections = append(connections, map[string]any{"id": edge.ID(), "source": edge.From, "target": edge.To, "label": edge.Imports, "protocol": edge.Protocol})
	}
	if added != "" {
		connections = append(connections, map[string]any{"id": "server-" + added, "source": "server", "target": added, "label": "starts the daily run", "protocol": "call", "change": "new"},
			map[string]any{"id": added + "-tasks", "source": added, "target": "tasks", "label": "asks which tasks are late", "protocol": "call", "change": "new"})
	}
	return map[string]any{"title": contract.ID, "purpose": contract.Purpose, "components": components, "connections": connections, "constraints": contract.Invariants,
		"base_revision": contract.Revision - 1, "source_contract": map[string]any{"id": contract.ID, "revision": contract.Revision, "digest": fmt.Sprintf("synthetic-%d", contract.Revision)}}
}

// showAsk is one request of the owner in a recorded review, and what came back.
type showAsk struct {
	kind, id, request, text, status, reply string
	questions                              []string
}

// showReviewing is what a recorded review holds beside its draft.
type showReviewing struct {
	proposal, before map[string]any // the revision, and the accepted one it stands on
	revision         int64
	blocked          string
	asks             []showAsk
	readOnly         bool // the accepted architecture, opened to be read
}

// showCode is the code the parts are drawn from.
func showCode(t *testing.T) string {
	root := t.TempDir()
	const module = "example.invalid/tasklist/internal/"
	for name, text := range map[string]string{
		"go.mod":                           "module example.invalid/tasklist\n\ngo 1.26\n",
		"internal/server/server.go":        "package server\n\nimport (\n\t\"" + module + "api\"\n\t\"" + module + "web\"\n)\n\n// Start serves the routes.\nfunc Start() []string { return append(api.Routes(), web.Pages...) }\n",
		"internal/api/routes.go":           "package api\n\nimport \"" + module + "tasks\"\n\n// Routes lists the addresses.\nfunc Routes() []string { return []string{tasks.Rules(), readBody()} }\n",
		"internal/api/body.go":             "package api\n\nfunc readBody() string { return \"body\" }\n",
		"internal/web/pages.go":            "package web\n\n// Pages are the lists and the task forms.\nvar Pages = []string{\"lists\", \"tasks\"}\n",
		"internal/tasks/tasks.go":          "// Package tasks holds what a task is.\npackage tasks\n\nimport (\n\t\"" + module + "tasks/due\"\n\t\"" + module + "tasks/title\"\n)\n\n// Rules checks a task.\nfunc Rules() string { return title.Check() + due.Late() }\n",
		"internal/tasks/title/title.go":    "// Package title checks the words of a task.\npackage title\n\nfunc Check() string { return clean() }\n",
		"internal/tasks/title/clean.go":    "package title\n\nfunc clean() string { return \"title\" }\n",
		"internal/tasks/due/due.go":        "// Package due reads and compares dates.\npackage due\n\nimport \"" + module + "tasks/due/calendar\"\n\nfunc Late() string { return calendar.Today() }\n",
		"internal/tasks/due/parse.go":      "package due\n\nfunc parse(day string) string { return day }\n",
		"internal/tasks/due/calendar/c.go": "// Package calendar knows the day of the owner.\npackage calendar\n\nfunc Today() string { return \"today\" }\n",
		"internal/store/store.go":          "package store\n\nfunc Open() string { return migrate() }\n",
		"internal/store/migrate.go":        "package store\n\nfunc migrate() string { return \"tables\" }\n",
	} {
		file := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func showJSON(t *testing.T, value any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// showReview opens a real review of the proposal, asks it what the scene's
// owner asked, and records what its page and the Board read of it.
func showReview(g *showStage, v *showPlaceScene, w showReviewing) {
	t := g.t
	raw := showJSON(t, w.proposal)
	answers := map[string]showAsk{}
	for _, ask := range w.asks {
		answers[ask.text] = ask
	}
	config := architecturereview.Config{
		Context: t.Context(), Project: demoProject, ArchitectureID: "architecture-tasklist",
		StateDir: filepath.Join(t.TempDir(), "review"), Proposal: raw, InitialRevision: w.revision, ReadOnly: w.readOnly,
		Manual: func() bool { return len(w.asks) == 0 }, AcceptBlocked: func() string { return w.blocked },
		CodeRoot: showCode(t),
		Builders: func(context.Context) []architecturereview.BuilderOption {
			return []architecturereview.BuilderOption{
				{ID: "claude", Glyph: "✳", Available: true, Limit: "5 h window: 62 % left"}, {ID: "codex", Glyph: "⬡", Available: true, Limit: "week: 41 % left"},
				{ID: "agy", Glyph: "◆", Available: true}, {ID: "opencode", Glyph: "●", Reason: "not signed in"},
			}
		},
		Design: func(context.Context) (json.RawMessage, error) {
			return showJSON(t, map[string]any{
				"brief": map[string]any{"provider": "claude", "text": "Every morning at nine the owner gets one message with the tasks that are late.\n\nThe reminder part asks tasks for them; it never reads the store itself. A day without late tasks sends nothing."},
				"findings": []any{
					map[string]any{"provider": "codex", "text": "Nine o'clock of the server is not nine o'clock of the owner. Keep the time zone with the list."},
					map[string]any{"provider": "agy", "text": "Two runs on one morning would send the message twice."}},
				"resolutions": []any{map[string]any{"text": "The time zone is kept with the list and read before each run."}, map[string]any{"text": "The day of the last message is saved, so a second run sends nothing."}},
			}), nil
		},
		Feedback: func(_ context.Context, raw json.RawMessage) (json.RawMessage, error) {
			var asked map[string]any
			if err := json.Unmarshal(raw, &asked); err != nil {
				return nil, err
			}
			ask := answers[asked["request"].(string)]
			if ask.status == "failed" {
				return nil, errors.New("the provider did not answer in ten minutes")
			}
			return json.Marshal(map[string]any{"status": ask.status, "reply": ask.reply, "questions": append([]string{}, ask.questions...), "architecture": asked["architecture"], "provider": "claude", "session_id": "synthetic"})
		},
	}
	if w.before != nil {
		statuses := []any{}
		for _, part := range w.before["components"].([]map[string]any) {
			status := "built"
			switch part["id"] {
			case "api":
				status = "differs from the architecture"
			case "transfer":
				status = "not built"
			}
			statuses = append(statuses, map[string]any{"id": part["id"], "status": status})
		}
		config.Conformance = func(context.Context) (json.RawMessage, error) {
			return json.Marshal(map[string]any{"present": true, "revision": 1, "digest": "synthetic-1", "commit": "5fbd542", "components": statuses})
		}
		config.History = func(_ context.Context, revision int64) (json.RawMessage, error) {
			about := map[string]any{"revision": 1, "date": "2026-11-19", "goal": "Keep and share task lists", "run": "run-0001", "accepted_by": "you"}
			if revision == 0 {
				return json.Marshal(map[string]any{"revisions": []any{about}})
			}
			if revision != 1 {
				return nil, fmt.Errorf("no accepted architecture revision %d in the available history", revision)
			}
			layouts, err := architecturereview.GenericLayouts(showJSON(t, w.before))
			if err != nil {
				return nil, err
			}
			about["base_revision"], about["architecture"], about["ui"], about["layouts"], about["read_only"] = 0, w.before, map[string]any{}, layouts, true
			return json.Marshal(about)
		}
	}
	review, err := architecturereview.New(config)
	if err != nil {
		t.Fatal(err)
	}
	const token = "7964deadbeef462b7964deadbeef462b7964deadbeef462b7964deadbeef462b"
	server := httptest.NewServer(review.Handler(token))
	defer server.Close()
	call := func(method, path string, body []byte) (int, json.RawMessage) {
		q, _ := http.NewRequest(method, server.URL+path, bytes.NewReader(body))
		q.Header.Set("Authorization", "Bearer "+token)
		r, err := http.DefaultClient.Do(q)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		answer, _ := io.ReadAll(r.Body)
		return r.StatusCode, answer
	}
	state := func() map[string]any {
		var out map[string]any
		_, body := call(http.MethodGet, "/api/review", nil)
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	act := func(fields map[string]any) {
		now := state()
		for _, key := range []string{"protocol_version", "revision", "digest", "ui_digest", "language"} {
			fields[key] = now[key]
		}
		if code, body := call(http.MethodPost, "/api/review", showJSON(t, fields)); code != http.StatusOK {
			t.Fatalf("%v: %d %s", fields, code, body)
		}
	}
	for _, ask := range w.asks {
		diagram, version := "", any(nil)
		for id, layout := range state()["layouts"].(map[string]any) {
			if diagram == "" || id == "overview" {
				diagram, version = id, layout.(map[string]any)["version"]
			}
		}
		act(map[string]any{"action": "submit", "request_type": ask.request, "comment": ask.text,
			"target": map[string]any{"kind": ask.kind, "id": ask.id, "diagram_id": diagram, "layout_version": version}})
		for wait := 0; ; wait++ {
			list := state()["comments"].([]any)
			if status := list[len(list)-1].(map[string]any)["status"]; status != "queued" && status != "running" {
				if status != ask.status {
					t.Fatalf("%q ended %v: %v", ask.text, status, list[len(list)-1])
				}
				break
			}
			if wait > 500 {
				t.Fatalf("%q was not answered", ask.text)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	if len(w.asks) > 0 {
		act(map[string]any{"action": "builder", "component_id": "tasks", "builder": "codex"})
	}
	v.Review = map[string]json.RawMessage{}
	keep := func(path string) json.RawMessage {
		code, body := call(http.MethodGet, path, nil)
		if code == http.StatusOK {
			v.Review[path] = bytes.TrimSpace(body)
			return body
		}
		return nil
	}
	for _, path := range []string{"/api/review", "/api/builders", "/api/design", "/api/history", "/api/history?revision=1", "/api/conformance", "/api/workspace"} {
		keep(path)
	}
	for _, part := range w.proposal["components"].([]map[string]any) {
		for next := []string{""}; len(next) > 0; next = next[1:] {
			path := "/api/codeview?part=" + part["id"].(string)
			if next[0] != "" {
				path += "&dir=" + url.QueryEscape(next[0])
			}
			var view architecturereview.CodeView
			if json.Unmarshal(keep(path), &view) != nil {
				continue
			}
			for _, dir := range view.Drill {
				next = append(next, dir)
			}
		}
	}
	configure := func() {
		g.server.ConfigureArchitectureReview(func() (string, bool, bool) { return server.URL + "/?token=" + token, w.readOnly, true }, func() {})
	}
	// The accepted map opens its review with a press of the owner; until then
	// the frame does not speak of one.
	if w.readOnly {
		configure()
		v.read(g, "/api/architecture/review")
		return
	}
	configure()
	g.snap("")
	g.scene.Steps = g.scene.Steps[len(g.scene.Steps)-1:]
	g.scene.Steps[0].At = 0
	// The last frame is taken whole.
	g.last = nil
	g.scene.Steps = nil
	g.snap("")
	g.scene.Steps[0].At = 0
	v.read(g, "/api/architecture/review")
}

const showArchPath = "/api/architecture"

func showArchitectures(t *testing.T) []*showPlaceScene {
	accepted, next, drifted, err := fixtureArchitecture()
	if err != nil {
		t.Fatal(err)
	}
	pending := func(context.Context) (architectureworkspace.Snapshot, error) {
		return architectureworkspace.Snapshot{}, projectcontext.ErrReviewPending
	}
	fixed := func(view architectureworkspace.Snapshot) ArchitectureSource {
		return func(context.Context) (architectureworkspace.Snapshot, error) { return view, nil }
	}
	for i := range next.Components {
		if part := &next.Components[i]; part.ID == "internal-reminders" {
			part.ID, part.Responsibility = "reminders", "Say each morning which tasks are late."
			part.PlannedDependencies = []string{"tasks"}
		}
	}
	var all []*showPlaceScene
	const now = "synthetic"

	// Nothing accepted, nothing drafted.
	g := showArchitectureBoard(t, "ready", SettingCapability{Op: "manual/architecture", Target: Target{Kind: "run", ID: showRun}, RunID: showRun, Revision: 1, AttemptID: "attempt-1"})
	g.architecture(pending, nil)
	all = append(all, showPlace(g, "architecture", "arch-none", "Architecture: none yet", showArchPath))

	// The Marshal drafts the first one.
	g = showArchitectureBoard(t, "planning")
	g.board.Plan.Stages = []vm.Stage{{Name: "goal", State: "done"}, {Name: "reqs", State: "done"}, {Name: "design", State: "done"},
		{Name: "arch", State: "current", Note: "Drafting revision 1 · 40s"}, {Name: "tasks"}, {Name: "build"}, {Name: "review"}, {Name: "merge"}}
	g.board.NowLine.Marshal, g.board.NowLine.FromYou = "claude Opus · architecture · 40s", "nothing"
	g.board.Steps.Items = []vm.Step{{At: g.at(), Kind: "draft", Text: "architecture revision 1"}, {At: g.at().Add(-20 * time.Second), Kind: "read", Text: "requirements.md · design.md"}}
	g.architecture(pending, nil)
	all = append(all, showPlace(g, "architecture", "arch-drawing", "Architecture: being drawn", showArchPath))

	// Revision 1 is accepted.
	acceptedMap := SettingCapability{Op: "team/architecture.open", Target: Target{Kind: "team", ID: "architecture"}, Revision: 1, AttemptID: accepted.Compiled.Snapshot}
	described := accepted
	described.Logic = []projectcontext.Lifecycle{
		{ID: "share-a-list", Component: "sharing", Source: "internal/sharing/sharing.go",
			Steps: []projectcontext.LifecycleStep{
				{ID: "invite", Label: "Invite a member", Kind: "step", Lane: "Owner", Order: 0},
				{ID: "ask", Label: "Open the link", Kind: "step", Lane: "Member", Order: 1},
				{ID: "check", Label: "Check the link", Kind: "step", Lane: "Server", Order: 2},
				{ID: "member", Label: "List is shared", Kind: "state", Lane: "Server", Order: 3}},
			Transitions: []projectcontext.LifecycleEdge{{ID: "sent", From: "invite", To: "ask"}, {ID: "opened", From: "ask", To: "check"}, {ID: "valid", From: "check", To: "member", Guard: "link is valid"}}},
		{ID: "task-states", Component: "tasks", Source: "internal/tasks/tasks.go",
			Steps: []projectcontext.LifecycleStep{
				{ID: "open", Label: "Open", Kind: "state", Lane: "Task", Order: 0},
				{ID: "late", Label: "Late", Kind: "state", Lane: "Task", Order: 1},
				{ID: "done", Label: "Done", Kind: "state", Lane: "Task", Order: 2}},
			Transitions: []projectcontext.LifecycleEdge{{ID: "due", From: "open", To: "late", Guard: "due date passed"}, {ID: "finish", From: "late", To: "done", Guard: "ticked"}}},
	}
	// Helper to attach realistic access letters, test files, coverage, evidence and functions.
	enrich := func(view *architectureworkspace.Snapshot, withAllFuncStates bool) {
		access := map[string]string{
			"server--api": "X", "server--web": "R", "api--tasks": "RW", "api--lists": "RW",
			"api--session": "R", "tasks--store": "RW", "tasks--history": "W",
			"lists--store": "RW", "lists--sharing": "R", "history--store": "W",
			"transfer--tasks": "R", "transfer--lists": "RW", "reminders--tasks": "R",
		}
		for id, c := range view.Connections {
			if a := access[id]; a != "" {
				c.Access = a
				view.Connections[id] = c
			}
		}
		testFiles := map[string][]string{
			"api":      {"internal/api/api.go", "internal/api/api_test.go"},
			"tasks":    {"internal/tasks/tasks.go", "internal/tasks/tasks_test.go"},
			"store":    {"internal/store/store.go", "internal/store/store_test.go"},
			"sharing":  {"internal/sharing/sharing.go", "internal/sharing/sharing_test.go"},
			"transfer": {"internal/transfer/transfer.go", "internal/transfer/transfer_test.go"},
		}
		for id, files := range testFiles {
			if p, ok := view.Parts[id]; ok {
				p.Files = files
				view.Parts[id] = p
			}
		}
		view.Evidence = []architectureworkspace.EvidenceRef{
			{ID: "ev-imports", Source: "archconform", Digest: "8c3a9f2b41e07d6c91a4"},
			{ID: "ev-tests", Source: "go test ./...", Digest: "5d12e8a409fb3c1147e2"},
		}
		view.Coverage = []architectureworkspace.Coverage{
			{Scope: "imports", Status: "observed", Evidence: []string{"ev-imports"}},
			{Scope: "tests", Status: "partial", Evidence: []string{"ev-tests"}},
			{Scope: "runtime", Status: "unknown"},
		}
		view.Functions = map[string][]architectureworkspace.Capability{
			"api":      {{ID: "fn-list", Name: "List and filter tasks", Status: "works", Component: "api"}, {ID: "fn-edit", Name: "Update task status", Status: "works", Component: "api"}},
			"tasks":    {{ID: "fn-due", Name: "Flag overdue tasks", Status: "works", Component: "tasks"}},
			"sharing":  {{ID: "fn-link", Name: "Share a list by link", Status: "partial", Component: "sharing"}},
			"transfer": {{ID: "fn-csv", Name: "Import CSV task list", Status: "stub", Component: "transfer"}},
		}
		if withAllFuncStates {
			view.Functions["history"] = []architectureworkspace.Capability{{ID: "fn-purge", Name: "Purge old history entries", Status: "dead", Component: "history"}}
			view.Functions[""] = []architectureworkspace.Capability{{ID: "fn-offline", Name: "Offline sync queue", Status: "unknown", Component: ""}}
		}
	}

	first := showSeeded(t, described, described, nil)
	first.Baseline = drifted.Baseline
	enrich(&first, false)
	g = showArchitectureBoard(t, "running", append(showNotes(first, 1), acceptedMap)...)
	g.board.Architecture = &vm.ArchitectureStatus{Revision: 1, Accepted: true}
	g.architecture(fixed(first), nil)
	read := showPlace(g, "architecture", "arch-accepted", "Architecture: accepted", showArchPath)
	showReview(g, read, showReviewing{proposal: showProposal(accepted, ""), before: showProposal(accepted, ""), revision: 1, readOnly: true})
	all = append(all, read)

	// The code moved on: a second revision was accepted, one file is outside.
	second := next
	second.Revision = 2
	second.Logic = described.Logic
	changed := showSeeded(t, accepted, second, []architectureworkspace.Finding{
		{ID: now + "-finding-1", Kind: "conformance", Title: "api reads the store without tasks", Severity: "error", Status: "open", Evidence: "internal/api/api.go:14", Source: "architecture check", Part: "api",
			Provenance: []architectureworkspace.Provenance{{Task: "T04", Reviewer: "codex", Commit: "b4cd06a", Delivery: "head"}}},
		{ID: now + "-finding-2", Kind: "mismatch", Title: "transfer has no test for an empty list", Severity: "warning", Status: "open", Evidence: "internal/transfer/transfer.go:8", Source: "review of T04", Part: "transfer",
			Provenance: []architectureworkspace.Provenance{{Task: "T04", Reviewer: "agy", Commit: "b4cd06a", Delivery: "review"}}},
		{ID: now + "-finding-3", Kind: "note", Title: "session token TTL is undocumented", Severity: "info", Status: "planned", Evidence: "internal/session/session.go:5", Source: "review of T02", Part: "session"},
		{ID: now + "-finding-4", Kind: "conformance", Title: "history wrote directly to lists", Severity: "error", Status: "fixed", Evidence: "fixed in commit 4a91f02", Source: "architecture check", Part: "history"},
	})
	changed.Baseline = drifted.Baseline
	if drifted.Drift != nil {
		d := *drifted.Drift
		d.Sync = 1
		changed.Drift = &d
	}
	changed.History = []architectureworkspace.SetRef{{Kind: "THEN", Revision: 1}}
	enrich(&changed, true)
	for id, part := range changed.Parts {
		if e, ok := changed.Records.Resolve(id); ok && e.ChangedRevision == 2 {
			part.Change = &architectureworkspace.PartChange{Revision: 2, Goal: "Remind people of late tasks"}
			changed.Parts[id] = part
		}
	}
	acceptedMap.Revision = 2
	sync := SettingCapability{Op: "team/architecture.sync", Target: Target{Kind: "team", ID: "architecture"}, Revision: 2, AttemptID: accepted.Compiled.Snapshot}
	g = showArchitectureBoard(t, "running", append(showNotes(changed, 2), acceptedMap, sync)...)
	for id := range changed.Records.Findings {
		g.caps = append(g.caps, SettingCapability{Op: "architecture/finding.status", Target: Target{Kind: "architecture-element", ID: id}, Revision: 2})
	}
	g.board.Architecture = &vm.ArchitectureStatus{Revision: 2, Accepted: true}
	g.architecture(fixed(changed), map[string]architectureworkspace.Snapshot{"THEN:1": first})
	all = append(all, showPlace(g, "architecture", "arch-changed", "Architecture: changed since accepted", showArchPath, showArchPath+"?kind=THEN&revision=1"))

	// Dedicated rich workspace for functions, coverage, access letters and multi-severity filters.
	fnView := showSeeded(t, described, described, []architectureworkspace.Finding{
		{ID: now + "-fn-1", Kind: "conformance", Title: "api calls store directly in export route", Severity: "error", Status: "open", Evidence: "internal/api/api.go:42", Source: "architecture check", Part: "api"},
		{ID: now + "-fn-2", Kind: "mismatch", Title: "sharing link expiry lacks boundary test", Severity: "warning", Status: "fixing", Evidence: "internal/sharing/sharing.go:19", Source: "review of T03", Part: "sharing"},
		{ID: now + "-fn-3", Kind: "note", Title: "transfer CSV delimiter defaults to comma", Severity: "info", Status: "open", Evidence: "internal/transfer/transfer.go:12", Source: "review of T04", Part: "transfer"},
		{ID: now + "-fn-5", Kind: "mismatch", Title: "tasks writes to the store without a transaction", Severity: "warning", Status: "open", Evidence: "internal/tasks/tasks.go:9", Source: "review of T04", Part: "tasks--store"},
		{ID: now + "-fn-4", Kind: "conformance", Title: "store schema migration verified", Severity: "warning", Status: "verified", Evidence: "verified by TestStoreMigrate", Source: "architecture check", Part: "store"},
	})
	fnView.Baseline = drifted.Baseline
	fnView.Drift = &architectureworkspace.Drift{
		State: architectureworkspace.DriftPartial, Commit: "5fbd542", Reason: "No import violation found in the checked commit.",
		Grouping: &architectureworkspace.Grouping{Parts: 10, LargestPart: "api", LargestShare: 18, CrossingShare: 72, DirectoryUses: 14},
	}
	enrich(&fnView, true)
	g = showArchitectureBoard(t, "running", append(showNotes(fnView, 1), acceptedMap)...)
	for id := range fnView.Records.Findings {
		g.caps = append(g.caps, SettingCapability{Op: "architecture/finding.status", Target: Target{Kind: "architecture-element", ID: id}, Revision: 1})
	}
	g.board.Architecture = &vm.ArchitectureStatus{Revision: 1, Accepted: true}
	g.architecture(fixed(fnView), nil)
	all = append(all, showPlace(g, "architecture", "arch-functions", "Architecture: functions, coverage & filters", showArchPath))

	// Dedicated revision comparison scene: revision 2 vs THEN:1 (with purpose & part changes).
	cmpNow := changed
	if tp, ok := cmpNow.Parts["tasks"]; ok {
		tp.Purpose = "Validate task titles, completion and overdue reminders."
		cmpNow.Parts["tasks"] = tp
	}
	cmpNow.Drift = nil
	g = showArchitectureBoard(t, "running", append(showNotes(cmpNow, 2), acceptedMap)...)
	g.board.Architecture = &vm.ArchitectureStatus{Revision: 2, Accepted: true}
	g.architecture(fixed(cmpNow), map[string]architectureworkspace.Snapshot{"THEN:1": first})
	all = append(all, showPlace(g, "architecture", "arch-compare", "Architecture: history & revision comparison", showArchPath, showArchPath+"?kind=THEN&revision=1"))

	// Revision 2 is drafted and waits, once free to accept, once with review comments & builders, and once blocked.
	draft := next
	draft.Revision = 2
	for _, w := range []struct {
		id, title string
		review    showReviewing
	}{
		{"arch-waits", "Architecture: the draft waits for you", showReviewing{}},
		{"arch-review-comments", "Architecture: your requests on the draft", showReviewing{asks: []showAsk{
			{"component", "reminders", "comment", "Which time zone does the reminder use?", "answered", "The one of the owner of the list. It is read before each run.", nil},
			{"connection", "server-reminders", "comment", "What happens when the server was off at nine?", "failed", "", nil},
			{"component", "tasks", "change", "Offer the late tasks as one question instead of reading every task.", "needs_clarification", "One thing decides how this is drawn.", []string{"Should a task that is done but was late be left out?"}},
		}}},
		{"arch-blocked", "Architecture: Accept is blocked", showReviewing{blocked: "The Marshal is still preparing the project summary."}},
	} {
		comment := SettingCapability{Op: "run/architecture.comment", Target: Target{Kind: "run", ID: showRun}, RunID: showRun, Revision: 2, AttemptID: "attempt-1"}
		g = showArchitectureBoard(t, "decision", comment)
		g.board.Decision.Title, g.board.Decision.Summary, g.board.Decision.ChangedNote = "Accept architecture · rev 2", "11 parts · reminders", "2 parts change for reminders"
		g.board.Decision.Revision, g.board.Decision.SelfApproval = "architecture:tasklist:2", ""
		g.board.NowLine.FromYou = "review architecture revision 2"
		g.board.Architecture = &vm.ArchitectureStatus{Revision: 2}
		g.architecture(fixed(first), nil)
		v := showPlace(g, "architecture", w.id, w.title, showArchPath)
		w.review.proposal, w.review.before, w.review.revision = showProposal(draft, "reminders"), showProposal(accepted, ""), 2
		showReview(g, v, w.review)
		all = append(all, v)
	}

	// A product of more than two hundred parts.
	large := showLargeContract()
	view := showSeeded(t, large, large, nil)
	g = showArchitectureBoard(t, "running", acceptedMap)
	g.board.Architecture = &vm.ArchitectureStatus{Revision: 1, Accepted: true}
	g.architecture(fixed(view), nil)
	all = append(all, showPlace(g, "architecture", "arch-large", "Architecture: more than 200 parts", showArchPath))

	g = showArchitectureBoard(t, "running", acceptedMap)
	g.board.Architecture = &vm.ArchitectureStatus{Revision: 1, Accepted: true}
	g.architecture(func(context.Context) (architectureworkspace.Snapshot, error) {
		return architectureworkspace.Snapshot{}, errors.New("unreadable")
	}, nil)
	return append(all, showPlace(g, "architecture", "arch-failed", "Architecture: it could not be read", showArchPath))
}

// showMemories is a memory in use: two records wait, one is proposed, and two
// are not used any more.
func showMemories(now time.Time) MemorySource {
	type entry struct{ id, title, category, lifecycle, who, body, source string }
	const operator = "operator"
	var records []MemoryRecord
	for i, e := range []entry{
		{"31", "Reminders go out at eight in the morning", "decision", "durable", "claude", "The daily reminder is sent at 08:00 in the time zone of the list's owner. Nobody gets more than one a day.", "T07"},
		{"30", "Import never overwrites a task", "requirement", "durable", "codex", "A list that is imported twice adds only the tasks that are new. What a person changed by hand stays.", "review of T04"},
		{"29", "Check the page on a phone before hand-in", "preference", "candidate", "agy", "The last two hand-ins looked right on a wide screen and were cramped on a phone.", "review of T05"},
		{"24", "Use SQLite for local storage", "decision", "durable", operator, "Store tasks and lists in SQLite. Provide CSV export so owners can take a copy.", ""},
		{"23", "One program, no services", "decision", "verified", operator, "The app is one file that starts by itself. No database server, no queue, no container is needed to run it.", ""},
		{"22", "Keep private lists private", "requirement", "durable", operator, "Only list members can see or change tasks in a shared list.", ""},
		{"21", "Every change can be undone for a day", "requirement", "verified", operator, "Deleting a task or a list keeps it for 24 hours. The page offers to bring it back.", ""},
		{"20", "It opens in under a second", "requirement", "durable", operator, "The first page shows its tasks within one second on an old laptop, with a thousand tasks in the list.", ""},
		{"19", "Show completed tasks last", "preference", "durable", operator, "Keep completed tasks below open tasks in shared lists so the next action is easy to find.", ""},
		{"18", "Short titles, plain words", "preference", "durable", operator, "Use short task titles. Put the extra context in the task notes. No abbreviations on the page.", ""},
		{"15", "The store is the only part that writes files", "architecture", "durable", operator, "Every other part asks the store. The check of the architecture looks for it.", ""},
		{"12", "Sharing by link is finished", "done", "verified", operator, "Tasks T03 and T08 are merged. A link can be taken back.", ""},
		{"9", "The old export used semicolons", "note", "durable", operator, "Lists that were exported before October open wrongly in some programs.", ""},
		{"7", "Send reminders by mail", "decision", "tombstoned", operator, "Reminders are sent by mail.", ""},
		{"5", "Keep tasks in one JSON file", "decision", "superseded", operator, "Tasks are kept in tasks.json.", ""},
	} {
		r := MemoryRecord{MemoryEntry: MemoryEntry{ID: "MEM-TASKLIST-" + e.id, Title: e.title, Category: e.category, Kind: e.category, Lifecycle: e.lifecycle,
			Authority: string(model.AuthorityAgent), Scope: "project", Revision: 1, SourceKind: "live_mcp", Snippet: e.body, BodyBytes: len(e.body),
			UpdatedAt: now.Add(-time.Duration(7+i*i*190) * time.Minute), Actions: []string{}}, Body: e.body, Provider: e.who, SourceReference: e.source}
		r.ContentDigest = fmt.Sprintf("%x", sha256.Sum256([]byte(e.body)))
		r.ObservedAt, r.CreatedAt = r.UpdatedAt.Add(-3*time.Minute), r.UpdatedAt.Add(-3*time.Minute)
		if e.who == operator {
			r.Provider, r.SourceKind, r.Authority, r.ConfirmedBy = "", "owner", operator, "owner"
		} else {
			r.RunID, r.EvidenceCount, r.HeadCommit, r.BranchName = showRun, 2, "5fbd542", "main"
		}
		switch e.lifecycle {
		case "candidate":
			r.Actions = []string{"confirm", "edit", "reject"}
		case "durable", "verified":
			r.Actions = []string{"edit", "tombstone"}
			if e.who != operator {
				r.Actions = []string{"confirm", "edit", "tombstone"}
			}
		case "tombstoned":
			r.TombstoneReason = "It is no longer true"
		case "superseded":
			r.SupersededBy = []string{"MEM-TASKLIST-24"}
		}
		if e.id == "24" {
			r.Supersedes = []string{"MEM-TASKLIST-5"}
		}
		if e.lifecycle == "verified" {
			at := r.UpdatedAt.Add(time.Minute)
			r.LastVerifiedAt = &at
		}
		if len(r.Actions) > 0 && e.who == operator && (e.category == "decision" || e.category == "requirement" || e.category == "preference") {
			r.Mandatory, r.MandatoryClass = true, e.category
		}
		records = append(records, r)
	}
	return MemorySource{
		List: func(context.Context, MemoryQuery) (MemoryList, error) {
			out := MemoryList{Counts: MemoryCounts{ProjectID: "tasklist", SchemaVersion: 2, Healthy: true, ByLifecycle: map[string]int{}, ByAuthority: map[string]int{}, ByCategory: map[string]int{},
				Mandatory: MemoryMandatory{RecordCap: projectcontext.MaximumRequiredMemoryRefs, ByteCap: projectcontext.MaximumPacketBytes}}}
			c := &out.Counts
			for _, r := range records {
				out.Entries = append(out.Entries, r.MemoryEntry)
				c.Total++
				c.ByLifecycle[r.Lifecycle]++
				c.ByAuthority[r.Authority]++
				if len(r.Actions) == 0 {
					continue
				}
				c.ByCategory[r.Category]++
				switch {
				case r.Lifecycle == "candidate":
					c.Candidates++
				case r.ConfirmedBy == "":
					c.AwaitingConfirmation++
				default:
					c.Confirmed++
				}
				if r.Mandatory {
					c.Mandatory.Records++
					c.Mandatory.Bytes += r.BodyBytes
				}
			}
			c.Mandatory.Percent = max(c.Mandatory.Records*100/c.Mandatory.RecordCap, c.Mandatory.Bytes*100/c.Mandatory.ByteCap)
			return out, nil
		},
		Record: func(_ context.Context, id string) (MemoryRecord, error) {
			for _, r := range records {
				if r.ID == id {
					return r, nil
				}
			}
			return MemoryRecord{}, model.ErrNotFound
		},
	}
}

const showMemoryPath = "/api/memory?view=all&limit=50"

func showMemoryScenes(t *testing.T) []*showPlaceScene {
	stage := func() *showStage {
		g := showArchitectureBoard(t, "running")
		for _, op := range MemoryOps {
			g.caps = append(g.caps, SettingCapability{Op: op, Target: Target{Kind: "memory", ID: "project"}})
		}
		return g
	}
	g := stage()
	g.server.ConfigureMemory(showMemories(g.at()))
	full := showPlace(g, "memory", "memory", "Memory: two wait for you", showMemoryPath)
	var list MemoryList
	if err := json.Unmarshal(full.Reads[showMemoryPath].Body, &list); err != nil || len(list.Entries) == 0 {
		t.Fatal("no memory was recorded", err)
	}
	for _, e := range list.Entries {
		full.read(g, "/api/memory/record?id="+e.ID)
	}
	g = stage()
	g.server.ConfigureMemory(MemorySource{List: func(context.Context, MemoryQuery) (MemoryList, error) {
		return MemoryList{Counts: MemoryCounts{Healthy: true, ByCategory: map[string]int{}}}, nil
	}})
	empty := showPlace(g, "memory", "memory-empty", "Memory: nothing yet", showMemoryPath)
	g = stage()
	g.server.ConfigureMemory(MemorySource{List: func(context.Context, MemoryQuery) (MemoryList, error) {
		return MemoryList{}, errors.New("unreadable")
	}})
	failed := showPlace(g, "memory", "memory-failed", "Memory: it could not be read", showMemoryPath)
	wait := showPlace(stage(), "memory", "memory-loading", "Memory: being read")
	wait.Reads = map[string]showRead{showMemoryPath: {}}
	return []*showPlaceScene{full, wait, empty, failed}
}

func showNotes(view architectureworkspace.Snapshot, revision int64) []SettingCapability {
	var caps []SettingCapability
	for id, e := range view.Records.Elements {
		if e.Kind == "block" && !e.Tombstone {
			caps = append(caps, SettingCapability{Op: "architecture/note.add", Target: Target{Kind: "architecture-element", ID: id}, Revision: revision})
		}
	}
	return caps
}

// showLargeContract is a made-up shop: fourteen areas with many parts each.
func showLargeContract() projectcontext.Contract {
	areas := []struct {
		id, purpose string
		uses        []string
		parts       string
	}{
		{"storefront", "Pages a customer sees.", []string{"gateway", "design"}, "home search category product cart checkout account orders wishlist reviews returns help landing banner"},
		{"backoffice", "Pages the staff works in.", []string{"gateway", "design"}, "dashboard catalogue stock prices campaigns refunds staff audit exports tickets"},
		{"design", "Shared page elements.", nil, "tokens buttons forms tables dialogs icons charts layout motion"},
		{"gateway", "Every request comes in here.", []string{"identity", "orders", "catalogue", "search", "platform"}, "router limits sessions uploads webhooks versions errors tracing"},
		{"identity", "Who somebody is and what they may do.", []string{"storage", "platform"}, "accounts passwords passkeys tokens roles consent devices recovery invites teams"},
		{"catalogue", "What is sold.", []string{"storage", "platform"}, "products variants categories attributes media prices taxes bundles suppliers translations availability"},
		{"search", "Find a product.", []string{"catalogue", "storage"}, "index query ranking synonyms suggestions filters language popularity rebuild"},
		{"orders", "From the cart to the parcel.", []string{"payments", "stock", "storage", "messages"}, "carts checkout totals discounts vouchers splits changes cancellations returns history invoices numbering"},
		{"payments", "Take and return money.", []string{"storage", "platform"}, "cards wallets transfers instalments refunds disputes payouts ledger reconciliation fraud receipts"},
		{"stock", "What lies where.", []string{"storage", "messages"}, "warehouses reservations movements counting reorder suppliers batches transfers forecasts"},
		{"shipping", "Bring it to the door.", []string{"orders", "messages", "storage"}, "carriers labels rates tracking pickup zones packing customs returns"},
		{"messages", "Write to people.", []string{"platform", "storage"}, "mail push texts templates schedules preferences delivery bounces digests"},
		{"reports", "Figures for the owners.", []string{"storage"}, "sales margins cohorts funnels stockouts exports schedules sharing"},
		{"platform", "What every service stands on.", []string{"storage"}, "config secrets logging metrics jobs events locks flags clock health retries cache"},
		{"storage", "Keep everything.", nil, "database migrations blobs queues backups archive replicas encryption cleanup"},
	}
	c := projectcontext.Contract{FormatVersion: 1, ID: "shop", Revision: 1, Purpose: "Sell things.",
		Project: projectcontext.ProjectBinding{CanonicalID: "shop", StorageID: "shop"}}
	names := map[string][]string{}
	for _, a := range areas {
		names[a.id] = strings.Fields(a.parts)
	}
	for _, a := range areas {
		var uses []string
		uses = append(uses, a.uses...)
		c.Components = append(c.Components, projectcontext.Component{ID: a.id, Responsibility: a.purpose, Paths: []string{a.id}, Dependencies: uses})
		for i, name := range names[a.id] {
			for _, half := range []string{"", "-store"} {
				if half != "" && i%2 == 1 {
					continue
				}
				part := projectcontext.Component{ID: a.id + "-" + name + half, Parent: a.id, Responsibility: "The " + name + " of " + a.id + ".", Paths: []string{a.id + "/" + name + half}}
				if half == "" {
					if i%2 == 0 {
						part.Dependencies = append(part.Dependencies, a.id+"-"+name+"-store")
					}
					if i > 0 && i%3 != 0 {
						part.Dependencies = append(part.Dependencies, a.id+"-"+names[a.id][i/3])
					}
				}
				c.Components = append(c.Components, part)
			}
		}
	}
	return c
}

func (v *viewStage) place(view, id, title string) *showPlaceScene {
	return &showPlaceScene{showScene: v.view(view, id, title).showScene, View: view}
}

// showActivity is a morning of work: events, the Marshal's own steps and what
// it asked.
func showActivity(t *testing.T) *viewStage {
	v := showWork(t)
	at := func(ago time.Duration) time.Time { return v.began.Add(-ago) }
	v.board.Activity = []vm.Event{ // newest first
		{ID: "e12", At: at(70 * time.Second), Last: at(70 * time.Second), Kind: "review", Task: "T06", Text: "Claude reads “Remind me one day before”", Tone: vm.ToneInfo},
		{ID: "e11", At: at(3 * time.Minute), Last: at(3 * time.Minute), Kind: "signal", Task: "T06", Text: "Antigravity handed in “Remind me one day before”", Detail: "2 files, 58 lines added", Tone: vm.ToneOK},
		{ID: "e10", At: at(16 * time.Minute), Last: at(5 * time.Minute), Kind: "signal", Task: "T03", Text: "Codex ran npm test: 1 of 34 failed", Detail: "list_test.js: a done task is not late\nexpected false, got true", Tone: vm.ToneBad, Count: 3},
		{ID: "e9", At: at(17 * time.Minute), Last: at(17 * time.Minute), Kind: "review", Task: "T03", Text: "Claude sent “Show late tasks first” back", Detail: "A task that is done but late is still shown first.", Tone: vm.ToneWarn},
		{ID: "e8", At: at(34 * time.Minute), Last: at(34 * time.Minute), Kind: "merge", Task: "T02", Text: "“Say when a task is late” is on your branch", Tone: vm.ToneOK},
		{ID: "e7", At: at(38 * time.Minute), Last: at(38 * time.Minute), Kind: "merge", Task: "T01", Text: "“Save a due date with a task” is on your branch", Tone: vm.ToneOK},
		{ID: "e6", At: at(42 * time.Minute), Last: at(42 * time.Minute), Kind: "plan", Text: "You accepted a plan with 8 tasks", Tone: vm.ToneInfo},
		{ID: "e5", At: at(66 * time.Minute), Last: at(66 * time.Minute), Kind: "arch", Text: "You accepted revision 1 of the architecture", Tone: vm.ToneOK},
		{ID: "e4", At: at(67 * time.Minute), Last: at(67 * time.Minute), Kind: "note", Text: "Marshal decision requested: decision-8a8d3f0c91b2e4d7a6c5 project-contract tasklist", Tone: vm.ToneInfo},
		{ID: "e2", At: at(26 * time.Hour), Last: at(26 * time.Hour), Kind: "merge", Text: "“Share a list by link” is on your branch", Tone: vm.ToneOK},
		{ID: "e1", At: at(27 * time.Hour), Last: at(27 * time.Hour), Kind: "memory", Text: "You confirmed “Keep private lists private”", Tone: vm.ToneOK},
	}
	v.board.Steps = vm.Steps{Model: "opus-5.6", Quiet: 42 * time.Second, Items: []vm.Step{
		{At: at(41 * time.Minute), Kind: "assign", Text: "T01 to Claude"},
		{At: at(43 * time.Minute), Kind: "draft", Text: "a plan with 8 tasks"},
		{At: at(47 * time.Minute), Kind: "read", Text: "tasks/task.go and tasks/store.go"},
	}}
	v.board.Requests = []vm.Request{
		{Sent: at(42*time.Minute + 20*time.Second), What: "three workers at the same time", Answer: "allow", Latency: 5 * time.Second, Tone: vm.ToneOK},
		{Sent: at(65 * time.Minute), What: "memory import", Answer: "decline", Latency: 4 * time.Second},
	}
	v.board.Chat = vm.Chat{Bound: true, InputClear: true, InputKnown: true, Answered: 2, Restarts: 1, ReboundAt: at(68 * time.Minute)}
	return v
}

func showActivities(t *testing.T) []*showPlaceScene {
	v := showActivity(t)
	full := v.place("activity", "activity", "Activity: new things arrive")
	for i, e := range []vm.Event{
		{Kind: "signal", Task: "T04", Text: "Claude ran npm test: 36 passed", Tone: vm.ToneOK},
		{Kind: "review", Task: "T06", Text: "Claude accepted “Remind me one day before”", Detail: "The reminder comes once, and a changed date moves it.", Tone: vm.ToneOK},
		{Kind: "signal", Task: "T05", Text: "Codex has been quiet for 2 minutes", Tone: vm.ToneWarn},
	} {
		v.after(2600, func() {
			e.ID, e.At, e.Last = fmt.Sprintf("n%d", i+1), v.at(), v.at()
			v.board.Activity = append([]vm.Event{e}, v.board.Activity...)
		})
	}

	v = showActivity(t)
	at := func(ago time.Duration) time.Time { return v.began.Add(-ago) }
	v.board.Activity = append([]vm.Event{
		{ID: "x2", At: at(40 * time.Second), Last: at(40 * time.Second), Kind: "error", Text: "The Marshal's chat ended by itself", Detail: "exit status 1", Tone: vm.ToneBad},
		{ID: "x1", At: at(2 * time.Minute), Last: at(2 * time.Minute), Kind: "signal", Task: "T05", Text: "Codex stopped: its weekly limit is used up", Tone: vm.ToneBad},
	}, v.board.Activity...)
	v.board.Requests = append([]vm.Request{{Sent: at(50 * time.Second), What: "give T05 to Claude", Answer: "pending", Tone: vm.ToneWarn}}, v.board.Requests...)
	v.board.Marshal.ChatBound = false
	v.board.Chat = vm.Chat{Stage: "failed", Error: "the program ended", Restarts: 2, Resent: 1, ReboundAt: at(9 * time.Minute)}
	trouble := v.place("activity", "activity-trouble", "Activity: the chat stopped")

	v = showWork(t)
	v.board.Tasks, v.board.Lanes, v.board.Activity, v.board.Steps, v.board.Requests, v.board.Top.Run, v.board.CurrentRunID, v.caps = nil, vm.Lanes{}, nil, vm.Steps{}, nil, "", "", nil
	v.board.Plan, v.board.Top.Workers, v.board.Top.Reviewing, v.board.Top.State = vm.Plan{}, 0, 0, "READY"
	return []*showPlaceScene{full, trouble, v.place("activity", "activity-empty", "Activity: nothing happened yet")}
}

// showTeam is the work of showWork with every engine's figures.
func showTeam(t *testing.T) *viewStage {
	v, limits := showWork(t), showLimits(t)
	v.board.Limits, v.board.Workers = limits.board.Limits, limits.board.Workers
	v.board.Limits[2], v.board.Limits = v.board.Limits[3], append(v.board.Limits[:2:2], v.board.Limits[3:]...)
	v.board.Limits[1].OnlyAccount = true
	v.board.Chat = vm.Chat{Bound: true, InputClear: true, InputKnown: true}
	v.board.Ready = vm.Readiness{Ready: 5, Total: 5, Checked: v.began.Add(-9 * time.Minute), Checks: []vm.Check{
		{Mark: "ok", Label: "Marshal", Text: "claude · Opus 5.6 · signed in", Tag: "in use"},
		{Mark: "ok", Label: "Workers", Text: "claude, codex and agy can build", Tag: "ready"},
		{Mark: "ok", Label: "Platform", Text: "workers can run here", Tag: "ready"},
		{Mark: "ok", Label: "Repo", Text: "clean · due-dates", Tag: "ready"},
		{Mark: "ok", Label: "Browser", Text: "links open by themselves", Tag: "ready"},
	}, Defaults: [][2]string{{"workers", "claude 2 · codex 1 · agy 1"}, {"fallback", "codex"}, {"review", "other provider"}, {"approval", "you: architecture and merge"}}}
	v.caps = append(v.caps, limits.caps...)
	return v
}

func showTeams(t *testing.T) []*showPlaceScene {
	v := showTeam(t)
	v.caps = append(v.caps, showCap("team/session.import.request", "team", "0123456789abcdef"), showCap("team/session.import.request", "team", "fedcba9876543210"))
	full := v.place("team", "team", "Team: two build, one reviews")
	// What the server should say about an earlier session: see "about".
	for i := range full.Steps {
		if raw := full.Steps[i].Frame["settingsActions"]; raw != nil {
			var actions map[string]any
			if err := json.Unmarshal(raw, &actions); err != nil {
				t.Fatal(err)
			}
			for _, c := range actions["capabilities"].([]any) {
				c := c.(map[string]any)
				switch c["target"].(map[string]any)["id"] {
				case "0123456789abcdef":
					c["about"] = map[string]any{"provider": "claude", "sessions": 14, "last": v.began.Add(-20 * time.Hour)}
				case "fedcba9876543210":
					c["about"] = map[string]any{"provider": "codex", "sessions": 3, "last": v.began.Add(-9 * 24 * time.Hour)}
				}
			}
			full.Steps[i].Frame["settingsActions"], _ = json.Marshal(actions)
		}
	}

	v = showTeam(t)
	claude, codex := &v.board.Limits[0], &v.board.Limits[1]
	claude.Rows = []vm.LimitRow{v.window("5h", 14, 65*time.Minute, true), v.window("weekly", 52, 3*24*time.Hour, false)}
	codex.State, codex.Reason = vm.LimitOut, "its weekly limit is used up"
	codex.Rows = []vm.LimitRow{v.window("5h", 44, 3*time.Hour, false), v.window("weekly", 0, 53*time.Hour, true)}
	v.board.Limits = v.board.Limits[:2]
	v.board.Workers[2].SignedIn, v.board.Workers[2].Facts, v.board.Workers[2].Tag = false, nil, "not signed in"
	v.board.Lanes.Items[1].Stale, v.board.Lanes.Items[1].LastSignal = true, 3*time.Minute
	v.board.Marshal.ChatBound, v.board.Marshal.InUse, v.board.Marshal.ContextPct = false, false, 88
	v.board.Marshal.Doing = "waiting for your next order"
	v.board.Marshal.Limit5hPct, v.board.Marshal.WeeklyPct = 14, 52
	v.board.Chat = vm.Chat{InputKnown: true}
	v.board.Ready.Ready = 3
	v.board.Ready.Checks[1] = vm.Check{Mark: "warn", Label: "Workers", Text: "agy is installed but not signed in", Tag: "action"}
	v.board.Ready.Checks[3] = vm.Check{Mark: "bad", Label: "Repo", Text: "the disk is full, nothing can be saved", Tag: "action"}
	v.caps = slices.DeleteFunc(v.caps, func(c SettingCapability) bool { return c.Op == "team/provider.verify" && c.Target.ID == "codex" })
	v.caps = append(v.caps, showProvider("team/provider.signin.start", "agy"), showProvider("team/provider.route-around", "codex"))
	trouble := v.place("team", "team-trouble", "Team: one is out, one needs you, one is quiet")

	v = showTeam(t)
	v.board.Limits, v.board.Workers, v.board.Marshal, v.board.Lanes, v.board.Ready, v.caps = nil, nil, vm.Marshal{}, vm.Lanes{}, vm.Readiness{}, nil
	return []*showPlaceScene{full, trouble, v.place("team", "team-empty", "Team: no engine found")}
}

// showReports hold what the report form reads. The showroom itself answers
// Preview and Submit.
func showReports(t *testing.T) []*showPlaceScene {
	keep := func(s *showPlaceScene, path string, code int, body any) {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		if s.Reads == nil {
			s.Reads = map[string]showRead{}
		}
		s.Reads[path] = showRead{Code: code, Body: raw}
	}
	scene := func(view, id, title string, past ...reportbuild.ProblemOutcome) *showPlaceScene {
		v := showWork(t)
		crash, counts := showCap("team/crash-reports.choose", "team", "crash-reports"), showCap("team/telemetry.choose", "team", "telemetry")
		crash.Values, counts.Values = []string{"always", "never", "ask"}, []string{"keep", "off"}
		v.caps = append(v.caps, crash, counts)
		choice := settingscatalog.Row{Key: settingscatalog.CrashReportsKey, Value: settingscatalog.CrashReportsAsk}
		if len(past) > 0 {
			choice.Value, choice.NotDelivered = settingscatalog.CrashReportsAlways, "MR-JKLMNPQR"
		}
		v.board.Settings.Rows = append(slices.Clone(v.board.Settings.Rows), choice)
		s := v.place(view, id, title)
		for i := range past {
			past[i].At = v.began.Add(-time.Duration(3+i*50) * time.Hour).Format(time.RFC3339)
		}
		keep(s, "/api/report/results", http.StatusOK, map[string]any{"results": append([]reportbuild.ProblemOutcome{}, past...)})
		view_ := ReportView{ID: "MR-ABCDEFGH", FileName: "marshal-report-MR-ABCDEFGH.md", Public: true, Issue: "https://github.com/Zen1th53/marshal/issues/new?title=Problem",
			Summary: []ReportField{{"Marshal", "1.1.0 (default)"}, {"System", "darwin/arm64"}, {"Mode", "Manual"}, {"Engines", "Claude 2.1.212 · Codex 0.148.0 · Antigravity 1.9.3"}, {"Last error", "none"}},
			Check:   []string{"A folder name in line 14 may say who you are"},
			Text:    "# Marshal problem report MR-ABCDEFGH\n\n- Marshal 1.1.0 (default)\n- darwin/arm64\n- Mode: Manual\n\n## Engines\n\n- Claude 2.1.212, signed in\n- Codex 0.148.0, signed in\n- Antigravity 1.9.3, signed in\n\n## Last events\n\n- npm test failed 3 times in <project>/web\n- the chat was restarted once\n"}
		if !validReportView(view_) {
			t.Fatal("the report of the showroom is not one the page is given")
		}
		keep(s, "/api/report", http.StatusOK, view_)
		return s
	}
	sent := reportbuild.ProblemOutcome{ID: "MR-QRSTUVWX", State: reportbuild.ProblemStateSent, Line: "Sent — MR-QRSTUVWX"}
	saved := reportbuild.ProblemOutcome{ID: "MR-JKLMNPQR", State: reportbuild.ProblemStateSaved, Queued: true, Line: "Saved on this computer, not sent (offline) — MR-JKLMNPQR"}
	failed := scene("report", "report-failed", "Report: Marshal cannot prepare it")
	keep(failed, "/api/report/results", http.StatusServiceUnavailable, map[string]any{"text": "Not available."})
	keep(failed, "/api/report", http.StatusServiceUnavailable, map[string]any{"text": "The report could not be built; run marshal report in a terminal."})
	return []*showPlaceScene{scene("report", "report", "Report: a new one"),
		scene("report/MR-ABCDEFGH", "report-failure", "Report: about one failure"),
		scene("report", "report-kept", "Report: earlier ones, and this computer is offline", saved, sent), failed}
}

func TestShowroomPlaces(t *testing.T) {
	out := os.Getenv("MARSHAL_SHOWROOM_OUT")
	if out == "" {
		t.Skip("MARSHAL_SHOWROOM_OUT names the folder to write to")
	}
	for _, scene := range slices.Concat(showArchitectures(t), showMemoryScenes(t), showActivities(t), showTeams(t), showReports(t)) {
		data, err := json.Marshal(scene)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(out, "synthetic_"+scene.ID+".json"), append(data, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
