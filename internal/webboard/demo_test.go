package webboard

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/architecturereview"
	"github.com/Zen1th53/marshal/internal/architectureworkspace"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/buildversion"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/projectcontext"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/store"
)

// TestDemo serves a fixture Board so the page can be looked at without a
// live run. It runs only when asked:
//
//	MARSHAL_WEBBOARD_DEMO=running go test ./internal/webboard -run TestDemo -v -timeout 0
//
// then open http://127.0.0.1:8765/?t=demo (screens: running, ready,
// planning, decision, paused, finished, bare (a decision the page does not
// offer); MARSHAL_WEBBOARD_DEMO_ADDR changes the
// address). The lanes tick while the Board is open. Actions update the
// demo and use a temporary settings and receipt store. Ctrl+C stops it.
func TestDemo(t *testing.T) {
	name := os.Getenv("MARSHAL_WEBBOARD_DEMO")
	if name == "" {
		t.Skip("set MARSHAL_WEBBOARD_DEMO=running|ready|planning|decision|paused|finished|bare to serve the demo")
	}
	if _, ok := fixture(name); !ok {
		t.Fatalf("no fixture %q", name)
	}
	addr := os.Getenv("MARSHAL_WEBBOARD_DEMO_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8765"
	}
	ctx, stop := signal.NotifyContext(t.Context(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	d := newDemo(t, name)
	s, err := start(addr, "demo", d.source, d.act)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	d.configure(t, s)
	link, _ := s.Link()
	t.Logf("Web Board demo (%s): %s", name, link)
	<-ctx.Done()
}

func newDemo(t *testing.T, name string) *demo {
	t.Helper()
	ctx := t.Context()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "demo.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := st.InitProject(ctx, model.Project{ID: demoProject, Repository: demoProject, DefaultBranch: "main", PackVersion: "v1"}); err != nil {
		t.Fatal(err)
	}
	accepted, generated, view, err := fixtureArchitecture()
	if err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	return &demo{
		began: began, base: demoBoard(name, began), store: st,
		contract: accepted, generated: generated, view: view,
		review: func(c projectcontext.Contract) (string, error) { return openDemoReview(t, c) },
	}
}

func (d *demo) configure(t *testing.T, s *Server) {
	t.Helper()
	s.ConfigureArchitecture(func(context.Context) (architectureworkspace.Snapshot, error) {
		d.mu.Lock()
		defer d.mu.Unlock()
		current := d.view
		if d.drafted {
			drift := *current.Drift
			drift.Revision = nil
			current.Drift = &drift
		}
		return current, nil
	})
	s.ConfigureMemory(fixtureMemory(d.began))
	s.ConfigureDetails(DetailsSource{
		Scope:   func(context.Context) string { return fixtureDetails(d.source()).Scope },
		Details: func(context.Context) RunDetails { return fixtureDetails(d.source()) },
		Diff: func(_ context.Context, subject, cursor string) (DiffPart, error) {
			if subject != "T01@5fbd542" || cursor != "" || d.source().Top.Run == "" {
				return DiffPart{}, ErrStaleDetails
			}
			return DiffPart{Text: fixtureTaskDiff}, nil
		},
	})
	if err := s.ConfigureSettings(SettingsConfig{Store: d.store, Source: d.settings}); err != nil {
		t.Fatal(err)
	}
}

func newDemoReview(t *testing.T, contract projectcontext.Contract) (*architecturereview.Review, error) {
	components := make([]map[string]any, 0, len(contract.Components))
	for _, part := range contract.Components {
		components = append(components, map[string]any{"id": part.ID, "name": part.ID, "responsibility": part.Responsibility, "technology": "", "files": part.Paths})
	}
	connections := []map[string]any{}
	for _, edge := range projectcontext.ContractConnections(contract) {
		connections = append(connections, map[string]any{"id": edge.ID(), "source": edge.From, "target": edge.To, "label": edge.Imports, "protocol": edge.Protocol})
	}
	proposal, err := json.Marshal(map[string]any{"title": contract.ID, "purpose": contract.Purpose, "components": components, "connections": connections, "constraints": contract.Invariants})
	if err != nil {
		return nil, err
	}
	return architecturereview.New(architecturereview.Config{
		Context: t.Context(), Project: demoProject, ArchitectureID: "architecture-tasklist",
		StateDir: filepath.Join(t.TempDir(), "review"), Proposal: proposal, InitialRevision: contract.Revision,
		AcceptBlocked: func() string { return "Open a live project to accept an architecture." },
	})
}

func openDemoReview(t *testing.T, contract projectcontext.Contract) (string, error) {
	review, err := newDemoReview(t, contract)
	if err != nil {
		return "", err
	}
	token, err := randomToken(32)
	if err != nil {
		return "", err
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	server := &http.Server{Handler: review.Handler(token), ReadHeaderTimeout: 5 * time.Second}
	t.Cleanup(func() { _ = server.Close() })
	go func() { _ = server.Serve(ln) }()
	return "http://" + ln.Addr().String() + "/?token=" + token, nil
}

func TestDemoBoard(t *testing.T) {
	d := newDemo(t, "running")
	s := &Server{addr: "127.0.0.1:8765", port: "8765", token: "demo", source: d.source, sink: d.act, ctx: t.Context(), actKey: []byte("demo test key")}
	d.configure(t, s)
	read := func(t *testing.T, path string, dst any) {
		t.Helper()
		q := httptest.NewRequest(http.MethodGet, "http://"+s.addr+path, nil)
		q.Header.Set("Authorization", "Bearer "+s.token)
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, q)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
		if err := json.Unmarshal(w.Body.Bytes(), dst); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("board", func(t *testing.T) {
		var frame Frame
		read(t, "/api/board", &frame)
		if frame.Top.Version != buildversion.Version || frame.Top.Project != "tasklist" || frame.Mode.EffectiveTier == "" || len(frame.Settings.Rows) == 0 {
			t.Fatalf("demo frame missing current build, project, mode or settings: %+v %+v", frame.Top, frame.Mode)
		}
	})
	t.Run("architecture", func(t *testing.T) {
		var arch architectureworkspace.Snapshot
		read(t, "/api/architecture", &arch)
		if n := len(arch.Parts); n < 8 || n > 12 || len(arch.Layouts) == 0 || len(arch.Connections) < 7 || arch.Drift == nil || arch.Drift.Revision == nil {
			t.Fatalf("demo architecture missing parts, dependencies or revision offer: %+v", arch)
		}
		for id, part := range arch.Parts {
			if !part.Compiled || part.SourceFiles < 1 {
				t.Errorf("%s has no compiled source files", id)
			}
		}
	})
	t.Run("memory", func(t *testing.T) {
		var list MemoryList
		read(t, "/api/memory?view=awaiting", &list)
		if list.Counts.Confirmed < 2 || list.Counts.AwaitingConfirmation != 1 || len(list.Entries) != 1 {
			t.Fatalf("unexpected demo memory: %+v", list)
		}
		var record MemoryRecord
		read(t, "/api/memory/record?id="+list.Entries[0].ID, &record)
		if record.Body == "" || record.Authority != "agent" {
			t.Fatalf("unexpected awaiting record: %+v", record)
		}
	})
	t.Run("details", func(t *testing.T) {
		var details DetailsReply
		read(t, "/api/details", &details)
		tasks := make(map[string]TaskEvidence)
		for _, task := range details.Tasks {
			tasks[task.Task] = task
		}
		if tasks["T01"].Verdict != string(marshal.VerdictAccept) || tasks["T01"].DiffID == "" || tasks["T04"].Verdict != string(marshal.VerdictReturn) || len(tasks["T04"].Reasons) == 0 {
			t.Fatalf("demo reviews missing approval, diff or return reasons: %+v", tasks)
		}
		var diff DiffReply
		read(t, "/api/details/page?id="+tasks["T01"].DiffID, &diff)
		if !strings.Contains(diff.Text, "diff --git") || !strings.Contains(diff.Text, "\n+") {
			t.Fatalf("expected a unified diff, got %q", diff.Text)
		}
	})
	apply := func(t *testing.T, op, target string, payload SettingPayload) Frame {
		t.Helper()
		capability := func() (Frame, SettingCapability) {
			t.Helper()
			var frame Frame
			read(t, "/api/board", &frame)
			if frame.SettingsActions != nil {
				for _, cap := range frame.SettingsActions.Capabilities {
					if cap.Op == op && cap.Target.ID == target {
						return frame, cap
					}
				}
			}
			t.Fatalf("no capability for %s on %s", op, target)
			return Frame{}, SettingCapability{}
		}
		h := settingsHarness{s: s}
		frame, cap := capability()
		id := cardDigest(op) + "12345678"
		req := actRequest{Action: "cmd", Token: cap.Token, Command: Command{
			RequestID: id, ProjectID: frame.SettingsActions.ProjectID, Op: cap.Op, Target: cap.Target,
			Revision: cap.Revision, RunID: cap.RunID, AttemptID: cap.AttemptID, Payload: payload, Preview: true,
		}}
		origin := "http://" + s.addr
		w := h.send(req, origin)
		var preview struct{ Confirmation Confirmation }
		if err := json.Unmarshal(w.Body.Bytes(), &preview); w.Code != http.StatusOK || err != nil || preview.Confirmation.Nonce == "" {
			t.Fatalf("preview: %d %s", w.Code, w.Body.String())
		}
		_, cap = capability()
		req.Token, req.Preview, req.Confirmation = cap.Token, false, &preview.Confirmation
		w = h.send(req, origin)
		var receipt store.WebReceipt
		if err := json.Unmarshal(w.Body.Bytes(), &receipt); w.Code != http.StatusOK || err != nil || receipt.Status != "applied" {
			t.Fatalf("receipt: %d %s", w.Code, w.Body.String())
		}
		read(t, "/api/board", &frame)
		return frame
	}
	t.Run("named retry", func(t *testing.T) {
		frame := apply(t, "task/retry", "T12", SettingPayload{})
		for _, task := range frame.Tasks {
			if task.ID == "T12" && task.State == "building" {
				return
			}
		}
		t.Fatal("the confirmed retry did not reschedule T12")
	})
	t.Run("settings change", func(t *testing.T) {
		frame := apply(t, "settings/set", "rework-limit", SettingPayload{Key: "rework-limit", Value: "4"})
		for _, row := range frame.Settings.Rows {
			if row.Key == "rework-limit" && row.Value == "4" && frame.Settings.Revision == 1 {
				return
			}
		}
		t.Fatal("the confirmed change was not reflected in Settings")
	})
	t.Run("generated revision", func(t *testing.T) {
		frame := apply(t, "team/architecture.sync", "architecture", SettingPayload{Value: "review"})
		var arch architectureworkspace.Snapshot
		read(t, "/api/architecture", &arch)
		if frame.Decision == nil || frame.Decision.Revision != "architecture:tasklist:2" ||
			arch.Drift.Revision != nil || len(arch.Parts) != 10 {
			t.Fatal("the draft should be ready to review while the accepted diagram still shows revision 1")
		}
		choice := "architecture.open"
		token := frame.Act.Tokens[ChoiceToken(choice, "")]
		if token == "" {
			t.Fatal("missing named architecture choice")
		}
		d.review = func(contract projectcontext.Contract) (string, error) {
			if contract.Revision != 2 {
				return "", fmt.Errorf("review opened revision %d", contract.Revision)
			}
			if _, err := newDemoReview(t, contract); err != nil {
				t.Error(err)
				return "", err
			}
			return "http://127.0.0.1:8766/?token=demo-review", nil
		}
		h := settingsHarness{s: s}
		w := h.send(actRequest{Action: "decide", Card: frame.Act.Card, Choice: choice, CardRevision: frame.Decision.Revision, Token: token}, "http://"+s.addr)
		var result Result
		if err := json.Unmarshal(w.Body.Bytes(), &result); w.Code != http.StatusOK || err != nil || result.Status != "done" || result.Link == "" {
			t.Fatalf("open named architecture review: %d %s", w.Code, w.Body.String())
		}
	})
}

const (
	demoProject = "tasklist"
	demoRun     = "shared-lists"
)

type demo struct {
	mu                  sync.Mutex
	began               time.Time
	base                vm.Board
	notes               []vm.Event
	store               *store.Store
	review              func(projectcontext.Contract) (string, error)
	contract, generated projectcontext.Contract
	view                architectureworkspace.Snapshot
	drafted             bool
}

func demoBoard(name string, began time.Time) vm.Board {
	b, _ := fixture(name)
	b.Top.WorkMode = "auto"
	b.System.UpdateAvailable = ""
	shift := began.Sub(b.Top.Clock)
	for i := range b.Limits {
		for j := range b.Limits[i].Rows {
			row := &b.Limits[i].Rows[j]
			for _, when := range []*time.Time{&row.ObservedAt, &row.ResetsAt} {
				if !when.IsZero() {
					*when = when.Add(shift)
				}
			}
		}
	}
	if !b.MarshalSays.At.IsZero() {
		b.MarshalSays.At = b.MarshalSays.At.Add(shift)
	}
	for i := range b.Activity {
		event := &b.Activity[i]
		event.At = event.At.Add(shift)
		if !event.Last.IsZero() {
			event.Last = event.Last.Add(shift)
		}
	}
	return b
}

func (d *demo) source() vm.Board {
	d.mu.Lock()
	b := d.base
	b.Activity = append(slices.Clone(d.notes), b.Activity...)
	d.mu.Unlock()

	now := time.Now()
	b.Now, b.Top.Clock = now, now
	run := now.Sub(d.began).Truncate(time.Second)
	b.Lanes.Items = slices.Clone(b.Lanes.Items)
	for i := range b.Lanes.Items {
		lane := &b.Lanes.Items[i]
		lane.Elapsed += run
		if !lane.Stale {
			lane.LastSignal = time.Duration(int(run/time.Second)%(5+i)) * time.Second
		} else {
			lane.LastSignal += run
		}
	}
	active, limit := b.Top.Workers, 12
	b.Mode = vm.Mode{Edition: "default", Entitlement: "active", RequestStatus: "approved", Delegation: new(true),
		ExecutionEnabled: new(true), EffectiveTier: string(marshal.Ultra), PlanParallel: new(true)}
	if b.Top.Run != "" {
		b.Mode.RecordedRunTier, b.Mode.Active, b.Mode.EffectiveCap = string(marshal.Ultra), &active, &limit
	}
	rec := d.settingsRecord()
	b.Settings = settingscatalog.Snapshot{Revision: rec.Revision, Rows: settingscatalog.Rows(rec.Value, rec.Revision)}
	return b
}

func (d *demo) settingsRecord() store.MarshalRecord[marshal.Settings] {
	rec, err := d.store.GetMarshalSettings(context.Background(), demoProject)
	if err != nil {
		panic(err)
	}
	return rec
}

func (d *demo) settings() SettingsState {
	d.mu.Lock()
	defer d.mu.Unlock()
	rec := d.settingsRecord()
	state := SettingsState{ProjectID: demoProject, Fence: "demo", Capabilities: []SettingCapability{
		{Target: Target{Kind: "setting", ID: "rework-limit"}, Op: "settings/set", Revision: rec.Revision},
	}}
	for _, task := range d.base.Tasks {
		if task.ID == "T12" && task.State == "waiting" {
			state.Capabilities = append(state.Capabilities, SettingCapability{Target: Target{Kind: "task", ID: task.ID}, Op: "task/retry", RunID: demoRun, Revision: 1, AttemptID: "T12-first"})
		}
	}
	if d.base.Top.State == "RUNNING" && d.base.Top.Workers > 0 {
		state.Capabilities = append(state.Capabilities, SettingCapability{Target: Target{Kind: "run", ID: demoRun}, Op: "run/stop-workers", RunID: demoRun, Revision: 1, AttemptID: "initial-workers"})
	}
	if d.base.Top.Run != "" && !d.drafted {
		state.Capabilities = append(state.Capabilities, SettingCapability{Target: Target{Kind: "team", ID: "architecture"}, Op: "team/architecture.sync", Revision: d.contract.Revision, AttemptID: d.contract.Compiled.Snapshot})
	}
	return state
}

func (d *demo) act(ctx context.Context, a Action) Result {
	switch a.Kind {
	case "cmd":
		return a.Commit(func() Result { return d.command(ctx, *a.Command) })
	case "say":
		d.mu.Lock()
		defer d.mu.Unlock()
		d.note("From the web: a message to the Marshal.")
		return Result{Status: "sent", Text: "Sent to the Marshal."}
	case "decide":
		return d.choose(a)
	default:
		return Result{Status: "refused", Text: "That action is unavailable."}
	}
}

func (d *demo) note(text string) {
	d.notes = append([]vm.Event{{At: time.Now(), Kind: "you", Text: text, Tone: vm.ToneInfo}}, d.notes...)
}

func (d *demo) choose(action Action) Result {
	d.mu.Lock()
	defer d.mu.Unlock()
	switch action.Choice {
	case "pause/continue":
		d.base = demoBoard("running", d.began)
		d.note("Moved T06 and T09 to claude.")
		return Result{Status: "done", Text: "Moved T06 and T09 to claude. The run resumed."}
	case "pause/wait":
		return Result{Status: "done", Text: "The run will wait for the limit to reset."}
	case "pause/details":
		return Result{Status: "done", Text: "The two workers reached the Gemini usage limit."}
	case "pause/stop":
		d.base.Paused, d.base.Top.State, d.base.Top.StateTone = nil, "STOPPED", vm.ToneMuted
		d.note("Stopped the run. Work was kept.")
		return Result{Status: "done", Text: "Stopped the run. Work was kept."}
	case "architecture.open":
		if d.base.Decision == nil || action.Revision != d.base.Decision.Revision {
			return Result{Status: "stale", Text: "The architecture revision changed. Open it again from the Board."}
		}
		contract := d.contract
		if d.drafted {
			contract = d.generated
		}
		link, err := d.review(contract)
		if err != nil {
			return Result{Status: "refused", Text: "The architecture map could not be opened."}
		}
		return Result{Status: "done", Text: "The architecture map is ready.", Link: link}
	case "card/dismiss":
		d.base.Decision = nil
		return Result{Status: "done", Text: "Dismissed the card."}
	default:
		return Result{Status: "refused", Text: "That choice is unavailable."}
	}
}

func (d *demo) command(ctx context.Context, intent store.WebIntent) Result {
	if intent.Op == "settings/set" {
		if _, err := d.store.ApplyWebSetting(ctx, intent); err != nil {
			return Result{Status: "refused", Text: "The setting could not be saved."}
		}
		return Result{Status: "done"}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.store.StartWebRequest(ctx, intent, intent.AttemptID); err != nil {
		return Result{Status: "refused"}
	}
	next, drafted := d.base, d.drafted
	var text string
	switch intent.Op {
	case "task/retry":
		next.Tasks = slices.Clone(next.Tasks)
		for i := range next.Tasks {
			if next.Tasks[i].ID == intent.Key {
				next.Tasks[i].State, next.Tasks[i].Note = "building", ""
			}
		}
		next.Plan.Active++
		next.Plan.Waiting--
		text = "T12 starts again in a fresh session."
	case "run/stop-workers":
		next.Lanes.Items, next.Top.Workers = nil, 0
		next.NowLine.Work = "Workers stopped"
		text = "Stopped the workers. The run is still open."
	case "team/architecture.sync":
		drafted = true
		card := *fixtureDecision().Decision
		card.Title = fmt.Sprintf("Review architecture revision %d", d.generated.Revision)
		card.Summary, card.ChangedNote = "Adds the reminders package from the code.", "The accepted architecture is still revision 1."
		card.Revision = fmt.Sprintf("architecture:tasklist:%d", d.generated.Revision)
		card.Nodes, card.Links = nil, nil
		next.Decision = &card
		text = "The draft is ready to review from Home."
	default:
		return Result{Status: "refused"}
	}
	receipt := store.WebReceipt{RequestID: intent.RequestID, Status: "applied", Code: "applied", Revision: intent.Revision, Result: text}
	if err := d.store.FinishWebRequest(ctx, intent, receipt); err != nil {
		return Result{Status: "refused"}
	}
	d.base, d.drafted = next, drafted
	d.note(text)
	return Result{Status: "done"}
}
