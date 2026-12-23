package webboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/architecturereview"
	"github.com/Zen1th53/marshal/internal/architectureworkspace"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/projectcontext"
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

func showProposal(contract projectcontext.Contract, added string) map[string]any {
	components, connections := []map[string]any{}, []map[string]any{}
	for _, part := range contract.Components {
		c := map[string]any{"id": part.ID, "name": part.ID, "responsibility": part.Responsibility, "technology": "Go", "files": part.Paths}
		if part.ID == added {
			c["change"] = "new"
		}
		if part.ID == "tasks" && added != "" {
			c["change"] = "changed"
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
	return map[string]any{"title": contract.ID, "purpose": contract.Purpose, "components": components, "connections": connections, "constraints": contract.Invariants}
}

// showReview opens a real review of the proposal and records what its page
// and the Board read of it.
func showReview(g *showStage, v *showPlaceScene, proposal map[string]any, revision int64, blocked string) {
	t := g.t
	raw, err := json.Marshal(proposal)
	if err != nil {
		t.Fatal(err)
	}
	review, err := architecturereview.New(architecturereview.Config{
		Context: t.Context(), Project: demoProject, ArchitectureID: "architecture-tasklist",
		StateDir: filepath.Join(t.TempDir(), "review"), Proposal: raw, InitialRevision: revision,
		Manual: func() bool { return true }, AcceptBlocked: func() string { return blocked },
	})
	if err != nil {
		t.Fatal(err)
	}
	const token = "7964deadbeef462b7964deadbeef462b7964deadbeef462b7964deadbeef462b"
	server := httptest.NewServer(review.Handler(token))
	defer server.Close()
	v.Review = map[string]json.RawMessage{}
	for _, path := range []string{"/api/review", "/api/builders", "/api/design", "/api/history", "/api/conformance", "/api/workspace"} {
		q, _ := http.NewRequest(http.MethodGet, server.URL+path, nil)
		q.Header.Set("Authorization", "Bearer "+token)
		r, err := http.DefaultClient.Do(q)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(r.Body)
		_ = r.Body.Close()
		if r.StatusCode == http.StatusOK {
			v.Review[path] = body
		}
	}
	g.server.ConfigureArchitectureReview(func() (string, bool, bool) { return server.URL + "/?token=" + token, false, true }, func() {})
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
	first := showSeeded(t, accepted, accepted, nil)
	first.Baseline = drifted.Baseline
	g = showArchitectureBoard(t, "running", append(showNotes(first, 1), acceptedMap)...)
	g.board.Architecture = &vm.ArchitectureStatus{Revision: 1, Accepted: true}
	g.architecture(fixed(first), nil)
	all = append(all, showPlace(g, "architecture", "arch-accepted", "Architecture: accepted", showArchPath))

	// The code moved on: a second revision was accepted, one file is outside.
	second := next
	second.Revision = 2
	changed := showSeeded(t, accepted, second, []architectureworkspace.Finding{
		{ID: now + "-finding-1", Title: "api reads the store without tasks", Severity: "error", Status: "open", Evidence: "internal/api/api.go:14", Source: "architecture check", Part: "api"},
		{ID: now + "-finding-2", Title: "transfer has no test for an empty list", Severity: "warning", Status: "open", Evidence: "internal/transfer/transfer.go:8", Source: "review of T04", Part: "transfer"}})
	changed.Baseline, changed.Drift = drifted.Baseline, drifted.Drift
	changed.History = []architectureworkspace.SetRef{{Kind: "THEN", Revision: 1}}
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

	// Revision 2 is drafted and waits, once free to accept and once not.
	draft := next
	draft.Revision = 2
	for _, w := range []struct{ id, title, blocked string }{
		{"arch-waits", "Architecture: the draft waits for you", ""},
		{"arch-blocked", "Architecture: Accept is blocked", "The Marshal is still preparing the project summary."},
	} {
		comment := SettingCapability{Op: "run/architecture.comment", Target: Target{Kind: "run", ID: showRun}, RunID: showRun, Revision: 2, AttemptID: "attempt-1"}
		g = showArchitectureBoard(t, "decision", comment)
		g.board.Decision.Title, g.board.Decision.Summary, g.board.Decision.ChangedNote = "Accept architecture · rev 2", "11 parts · reminders", "2 parts change for reminders"
		g.board.Decision.Revision, g.board.Decision.SelfApproval = "architecture:tasklist:2", ""
		g.board.NowLine.FromYou = "review architecture revision 2"
		g.board.Architecture = &vm.ArchitectureStatus{Revision: 2}
		g.architecture(fixed(first), nil)
		v := showPlace(g, "architecture", w.id, w.title, showArchPath)
		showReview(g, v, showProposal(draft, "reminders"), 2, w.blocked)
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

func TestShowroomPlaces(t *testing.T) {
	out := os.Getenv("MARSHAL_SHOWROOM_OUT")
	if out == "" {
		t.Skip("MARSHAL_SHOWROOM_OUT names the folder to write to")
	}
	for _, scene := range showArchitectures(t) {
		data, err := json.Marshal(scene)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(out, "synthetic_"+scene.ID+".json"), append(data, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
