package webboard

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/board/vm"
)

func TestEncodeRunningFrame(t *testing.T) {
	b := fixtureRunning()
	b.Now = time.Date(2026, 11, 20, 19, 31, 5, 0, time.FixedZone("CET", 3600))
	body, err := encodeFrame(FromBoard(b))
	if err != nil {
		t.Fatal(err)
	}
	var f map[string]any
	if err := json.Unmarshal(body, &f); err != nil {
		t.Fatal(err)
	}
	if f["v"] != float64(1) || f["screen"] != "running" {
		t.Fatalf("v/screen: %v %v", f["v"], f["screen"])
	}
	if f["now"] != "2026-11-20T19:31:05.000+01:00" {
		t.Fatalf("now is not RFC 3339 with its zone: %v", f["now"])
	}
	top := f["top"].(map[string]any)
	if top["clock"] != "2026-11-20T19:31:00Z" || top["state"] != "RUNNING" || top["stateTone"] != "info" {
		t.Fatalf("top: %v", top)
	}
	lane := f["lanes"].(map[string]any)["items"].([]any)[0].(map[string]any)
	if lane["elapsedSec"] != float64(840) || lane["lastSignalSec"] != float64(8) || lane["selected"] != true {
		t.Fatalf("lane durations are not seconds: %v", lane)
	}
	plan := f["plan"].(map[string]any)
	if plan["etaSec"] != float64(2700) || len(plan["throughput"].([]any)) != 12 {
		t.Fatalf("plan: %v", plan)
	}
	if f["decision"] != nil || f["paused"] != nil {
		t.Fatal("a running frame carries no card")
	}
	ev := f["activity"].([]any)[2].(map[string]any)
	if ev["count"] != float64(3) || ev["last"] != "2026-11-20T19:29:00Z" {
		t.Fatalf("event: %v", ev)
	}
}

// An empty Board encodes every list as [], never null, and unknown times
// as "".
func TestEncodeEmptyBoard(t *testing.T) {
	body, err := encodeFrame(FromBoard(vm.Board{}))
	if err != nil {
		t.Fatal(err)
	}
	s := string(body)
	var fields map[string]any
	if err := json.Unmarshal(body, &fields); err != nil {
		t.Fatal(err)
	}
	if _, present := fields["currentRunId"]; present {
		t.Fatal("empty Board must omit currentRunId")
	}
	rest, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(rest), "null") != 3 { // decision, paused, waiting
		t.Fatalf("a list encodes as null: %s", s)
	}
	for _, want := range []string{`"tasks":[]`, `"workers":[]`, `"limits":[]`, `"activity":[]`, `"requests":[]`, `"keys":[]`, `"items":[]`, `"lines":[]`, `"stages":[]`, `"checks":[]`, `"defaults":[]`, `"now":""`, `"decision":null`, `"paused":null`, `"waiting":null`, `"approvals":[]`} {
		if !strings.Contains(s, want) {
			t.Errorf("empty frame lacks %s: %s", want, s)
		}
	}
}

// The architecture review link carries its private token, the owner's
// Accept: it never reaches the browser, nor do the collectors' refs.
func TestFrameCarriesNoTokenOrRefs(t *testing.T) {
	b := fixtureDecision()
	b.Activity = append(b.Activity, vm.Event{Kind: "arch", Text: "opened http://127.0.0.1:37667/?token=7964deadbeef462b"})
	b.Decision.Lines = append(b.Decision.Lines, vm.CardLine{Text: "see http://localhost:37667/?x=1&t=7964deadbeef462b now"})
	body, err := encodeFrame(FromBoard(b))
	if err != nil {
		t.Fatal(err)
	}
	s := string(body)
	for _, bad := range []string{"token=7", "t=7", "7964deadbeef", "secret-ref"} {
		if strings.Contains(s, bad) {
			t.Errorf("frame carries %q: %s", bad, s)
		}
	}
	if !strings.Contains(s, `"hasLink":true`) || !strings.Contains(s, `"noDisplay":true`) {
		t.Fatalf("the card does not say a link exists: %s", s)
	}
}

// excluded are the view model fields the browser never gets.
var excluded = map[string]bool{
	"Decision.Link":    true, // the architecture review URL with its token
	"Decision.Refs":    true, // collector ids
	"CardLine.Ref":     true,
	"Inbox.Refs":       true,
	"Inbox.BesideRefs": true, // BesideOpen carries what a press needs
	// The terminal home's own: the page is the Web Board.
	"Board.Web": true,
	// The terminal Run view's collapsed earlier runs; the browser gets the
	// summary line NowLine.EarlierRuns.
	"Board.EarlierRuns": true,
	// The terminal stop hint uses this flag. The browser receives Task.ManualAttempts.
	"Board.ManualAttemptRunning": true,
	// The original Marshal wire type omits this. Console maps it separately.
	"Marshal.LimitsStale": true,
	// The browser gets the notice as the last words of the block's text.
	"ThreadBlock.ReplyCut": true,
	// Home selection and row provenance only inform the projection.
	// These two sources project into the selected Attention only.
	"Board.OwnerTurn":           true,
	"Decision.Identity":         true,
	"DecisionIdentity.Revision": true,
	"Board.Home":                true,
	"Decision.MemoryRequest":    true,
	"Decision.UncountedGate":    true,
	"Inbox.Fallback":            true,
	// The delivery evidence is projected into Console.Run only.
	"NowLine.ManualDeliveryChecked": true,
	// Sent as ProviderLimits.Room and in the resets texts, both worked out
	// at the frame's own time. An account's id can be a path.
	"Board.Accounts": true,
	// The Console status has the speed to show, not the samples behind it.
	"Marshal.Rate":        true,
	"Marshal.RateSamples": true,
	// Sent as console.status.turn.
	"Marshal.Turn": true,
	// Sent as console.status.answer and console.status.repository.
	"Marshal.Answer":     true,
	"Board.Repo":         true,
	"ConsoleStatus.Repo": true,
	// Sent as the failed turn's Advice.
	"ThreadTurn.Failure": true,
}

// Every vm field is either sent (a wire field of the same name) or listed in
// excluded: a field added to the view model must be decided here.

func TestFrameMapsEveryField(t *testing.T) {
	pairs := map[reflect.Type]reflect.Type{
		reflect.TypeOf(vm.TaskProgress{}):     reflect.TypeOf(TaskProgress{}),
		reflect.TypeOf(vm.Console{}):          reflect.TypeOf(Console{}),
		reflect.TypeOf(vm.DecisionIdentity{}): reflect.TypeOf(Attention{}),
		reflect.TypeOf(vm.Attention{}):        reflect.TypeOf(Attention{}),
		reflect.TypeOf(vm.ConsoleStatus{}):    reflect.TypeOf(ConsoleStatus{}),
		reflect.TypeOf(vm.TurnTime{}):         reflect.TypeOf(TurnStatus{}),
		reflect.TypeOf(vm.LimitsStatus{}):     reflect.TypeOf(LimitsStatus{}),
		reflect.TypeOf(vm.ResetsStatus{}):     reflect.TypeOf(ResetsStatus{}),
		reflect.TypeOf(vm.ResetsBeside{}):     reflect.TypeOf(ResetsBeside{}),
		// These fields use the view model types on the wire.
		reflect.TypeOf(vm.LimitReset{}):         reflect.TypeOf(vm.LimitReset{}),
		reflect.TypeOf(vm.Thread{}):             reflect.TypeOf(Thread{}),
		reflect.TypeOf(vm.ThreadTurn{}):         reflect.TypeOf(ThreadTurn{}),
		reflect.TypeOf(vm.ThreadBlock{}):        reflect.TypeOf(ThreadBlock{}),
		reflect.TypeOf(vm.TurnFigures{}):        reflect.TypeOf(vm.TurnFigures{}),
		reflect.TypeOf(vm.BlockDetail{}):        reflect.TypeOf(vm.BlockDetail{}),
		reflect.TypeOf(vm.ReviewWait{}):         reflect.TypeOf(vm.ReviewWait{}),
		reflect.TypeOf(vm.ArchitectureStatus{}): reflect.TypeOf(vm.ArchitectureStatus{}),
		reflect.TypeOf(vm.Board{}):              reflect.TypeOf(Frame{}), reflect.TypeOf(vm.TopBar{}): reflect.TypeOf(TopBar{}),
		reflect.TypeOf(vm.NowLine{}): reflect.TypeOf(NowLine{}), reflect.TypeOf(vm.Marshal{}): reflect.TypeOf(Marshal{}),
		reflect.TypeOf(vm.Stage{}): reflect.TypeOf(Stage{}), reflect.TypeOf(vm.Plan{}): reflect.TypeOf(Plan{}),
		reflect.TypeOf(vm.Lane{}): reflect.TypeOf(Lane{}), reflect.TypeOf(vm.Lanes{}): reflect.TypeOf(Lanes{}),
		reflect.TypeOf(vm.Task{}): reflect.TypeOf(Task{}), reflect.TypeOf(vm.Worker{}): reflect.TypeOf(Worker{}),
		reflect.TypeOf(vm.Inbox{}): reflect.TypeOf(Inbox{}), reflect.TypeOf(vm.Event{}): reflect.TypeOf(Event{}),
		reflect.TypeOf(vm.Step{}): reflect.TypeOf(Step{}), reflect.TypeOf(vm.Steps{}): reflect.TypeOf(Steps{}),
		reflect.TypeOf(vm.Request{}): reflect.TypeOf(Request{}), reflect.TypeOf(vm.Chat{}): reflect.TypeOf(Chat{}),
		reflect.TypeOf(vm.Check{}): reflect.TypeOf(Check{}), reflect.TypeOf(vm.Readiness{}): reflect.TypeOf(Readiness{}),
		reflect.TypeOf(vm.Node{}): reflect.TypeOf(Node{}), reflect.TypeOf(vm.Decision{}): reflect.TypeOf(Decision{}),
		reflect.TypeOf(vm.CardLine{}): reflect.TypeOf(CardLine{}), reflect.TypeOf(vm.Link{}): reflect.TypeOf(Link{}),
		reflect.TypeOf(vm.PausedTask{}): reflect.TypeOf(PausedTask{}), reflect.TypeOf(vm.Paused{}): reflect.TypeOf(Paused{}),
		reflect.TypeOf(vm.Key{}):            reflect.TypeOf(Key{}),
		reflect.TypeOf(vm.ProviderLimits{}): reflect.TypeOf(ProviderLimits{}), reflect.TypeOf(vm.LimitRow{}): reflect.TypeOf(LimitRow{}),
		reflect.TypeOf(vm.ProviderFacts{}): reflect.TypeOf(ProviderFacts{}),
		reflect.TypeOf(vm.Space{}):         reflect.TypeOf(Space{}),
		reflect.TypeOf(vm.Gauge{}):         reflect.TypeOf(Gauge{}),
		reflect.TypeOf(vm.Notice{}):        reflect.TypeOf(Notice{}),
		reflect.TypeOf(vm.System{}):        reflect.TypeOf(System{}), reflect.TypeOf(vm.MarshalSays{}): reflect.TypeOf(MarshalSays{}),
		reflect.TypeOf(vm.Signal{}): reflect.TypeOf(Signal{}), reflect.TypeOf(vm.Waiting{}): reflect.TypeOf(Waiting{}),
		reflect.TypeOf(vm.Approval{}): reflect.TypeOf(Approval{}),
		reflect.TypeOf(vm.Choice{}):   reflect.TypeOf(Choice{}), reflect.TypeOf(vm.PlanPreview{}): reflect.TypeOf(PlanPreview{}),
		reflect.TypeOf(vm.PlanTask{}): reflect.TypeOf(PlanTask{}),
	}
	seen := map[reflect.Type]bool{}
	var walk func(reflect.Type)
	walk = func(v reflect.Type) {
		for v.Kind() == reflect.Pointer || v.Kind() == reflect.Slice || v.Kind() == reflect.Array {
			v = v.Elem()
		}
		if v.Kind() != reflect.Struct || v.PkgPath() != reflect.TypeOf(vm.Board{}).PkgPath() || seen[v] {
			return
		}
		seen[v] = true
		wire, ok := pairs[v]
		if !ok {
			t.Errorf("vm.%s has no wire type", v.Name())
			return
		}
		for i := 0; i < v.NumField(); i++ {
			f := v.Field(i)
			name := v.Name() + "." + f.Name
			if excluded[name] {
				if _, sent := wire.FieldByName(f.Name); sent {
					t.Errorf("%s is excluded but sent", name)
				}
				continue
			}
			if _, sent := wire.FieldByName(f.Name); !sent {
				t.Errorf("%s is neither sent nor excluded", name)
			}
			walk(f.Type)
		}
	}
	walk(reflect.TypeOf(vm.Board{}))
	walk(reflect.TypeOf(vm.DecisionIdentity{}))
	walk(reflect.TypeOf(vm.Console{}))
	walk(reflect.TypeOf(vm.Thread{}))
}

func frameKey(t *testing.T, b vm.Board) []byte {
	t.Helper()
	s := Server{ctx: t.Context(), source: func() vm.Board { return b }}
	_, key, _, err := s.encodeCurrentFrame(0)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

// A clock tick alone is no change; a lane's second is.
func TestChangeKeyIgnoresClock(t *testing.T) {
	a, b := fixtureRunning(), fixtureRunning()
	b.Now, b.Top.Clock = b.Now.Add(time.Minute), b.Top.Clock.Add(time.Minute)
	ka := frameKey(t, a)
	kb := frameKey(t, b)
	if string(ka) != string(kb) {
		t.Fatal("a clock tick changed the frame key")
	}
	b.Lanes.Items[0].Elapsed += time.Second
	kb = frameKey(t, b)
	if string(ka) == string(kb) {
		t.Fatal("a lane's elapsed second did not change the frame key")
	}
}

// The limit rows reach the browser with their dates in full (RFC 3339 with
// the zone), -1 for a limit not reported and the rows that decide the state.
func TestEncodeLimits(t *testing.T) {
	zone := time.FixedZone("CET", 3600)
	b := vm.Board{Limits: []vm.ProviderLimits{
		{Provider: "agy", Model: "gemini-4-argon-high", State: vm.LimitUsable, Rows: []vm.LimitRow{
			{Family: "Claude and GPT", Window: "weekly", PercentLeft: 0, ResetsAt: time.Date(2026, 11, 26, 9, 32, 0, 0, zone), ObservedAt: time.Date(2026, 11, 21, 19, 37, 0, 0, zone), Source: "agy /usage"},
			{Family: "Gemini 4 Argon", Window: "weekly", PercentLeft: 99, ResetsAt: time.Date(2026, 11, 24, 23, 48, 0, 0, time.UTC), Source: "agy /usage", Drives: true},
		}},
		{Provider: "claude", State: vm.LimitUsable, Rows: []vm.LimitRow{{PercentLeft: -1, Source: "not reported by the CLI"}}},
		{Provider: "opencode", State: vm.LimitNotChecked},
	}}
	body, err := encodeFrame(FromBoard(b))
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Limits []map[string]any `json:"limits"`
	}
	if err := json.Unmarshal(body, &f); err != nil {
		t.Fatal(err)
	}
	if len(f.Limits) != 3 || f.Limits[0]["state"] != "usable" || f.Limits[0]["model"] != "gemini-4-argon-high" {
		t.Fatalf("limits: %v", f.Limits)
	}
	rows := f.Limits[0]["rows"].([]any)
	spent, argon := rows[0].(map[string]any), rows[1].(map[string]any)
	if spent["resetsAt"] != "2026-11-26T09:32:00+01:00" || spent["observedAt"] != "2026-11-21T19:37:00+01:00" || spent["percentLeft"] != float64(0) || spent["drives"] != false {
		t.Fatalf("spent row: %v", spent)
	}
	if argon["family"] != "Gemini 4 Argon" || argon["window"] != "weekly" || argon["resetsAt"] != "2026-11-24T23:48:00Z" || argon["drives"] != true {
		t.Fatalf("argon row: %v", argon)
	}
	claude := f.Limits[1]["rows"].([]any)[0].(map[string]any)
	if claude["percentLeft"] != float64(-1) || claude["source"] != "not reported by the CLI" || claude["resetsAt"] != "" {
		t.Fatalf("not reported row: %v", claude)
	}
	if rows, ok := f.Limits[2]["rows"].([]any); !ok || len(rows) != 0 {
		t.Fatalf("a provider with no rows encodes rows as []: %v", f.Limits[2])
	}
}

// Each account's label, plan and masked email reach the page, and which one
// dispatch uses; a provider with one account sends none of them.
func TestEncodeLimitsAccountIdentity(t *testing.T) {
	b := vm.Board{Limits: []vm.ProviderLimits{
		{Provider: "codex", Label: "~/.codex", Plan: "Plus", Email: "d…@example.com", Dispatch: true},
		{Provider: "codex", Account: "~/.codex-2", Label: "~/.codex-2", Plan: "Team", Email: "dev…@example.com"},
		{Provider: "opencode"},
	}}
	body, err := encodeFrame(FromBoard(b))
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Limits []map[string]any `json:"limits"`
	}
	if err := json.Unmarshal(body, &f); err != nil {
		t.Fatal(err)
	}
	if len(f.Limits) != 3 {
		t.Fatalf("limits: %v", f.Limits)
	}
	main, extra, bare := f.Limits[0], f.Limits[1], f.Limits[2]
	if main["label"] != "~/.codex" || main["plan"] != "Plus" || main["email"] != "d…@example.com" || main["dispatch"] != true {
		t.Fatalf("dispatch account: %v", main)
	}
	if extra["label"] != "~/.codex-2" || extra["plan"] != "Team" || extra["email"] != "dev…@example.com" || extra["account"] != "~/.codex-2" {
		t.Fatalf("extra account: %v", extra)
	}
	if _, ok := extra["dispatch"]; ok {
		t.Fatalf("an extra account says dispatch: %v", extra)
	}
	for _, key := range []string{"label", "plan", "email", "dispatch"} {
		if _, ok := bare[key]; ok {
			t.Fatalf("empty %s was sent: %v", key, bare)
		}
	}
}

// The Marshal's last turn reaches the page scrubbed and capped; whether it
// asks the owner something comes from the Board's From-you line only.
func TestFrameMarshalSays(t *testing.T) {
	f := FromBoard(fixtureRunning())
	if !f.NowLine.ChatAsked || f.NowLine.FromYou != vm.ChatAskedLine {
		t.Fatalf("chat asked: %+v", f.NowLine)
	}
	if m := f.MarshalSays; m.Truncated || m.Answered || m.At != "2026-11-20T19:27:00Z" || !strings.HasPrefix(m.Text, "T02 came back") {
		t.Fatalf("running: %+v", m)
	}
	if m := FromBoard(vm.Board{}).MarshalSays; m.Text != "" || m.At != "" {
		t.Fatalf("nothing said: %+v", m)
	}
	key := "sk-ant-api03-" + strings.Repeat("Zx9Qw3Er7Ty", 6)
	gh := "ghp_" + strings.Repeat("aB3dE5fG7h", 4)
	b := vm.Board{MarshalSays: vm.MarshalSays{Text: "Use " + key + " and " + gh + " to sign in. Done."}}
	body, err := encodeFrame(FromBoard(b))
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{key, gh, "Zx9Qw3Er7Ty", "aB3dE5fG7h"} {
		if strings.Contains(string(body), bad) {
			t.Errorf("a secret reached the frame: %q", bad)
		}
	}
	long := strings.Repeat("ünïcode words ", 200) + "\nAll good?"
	m := FromBoard(vm.Board{MarshalSays: vm.MarshalSays{Text: long}}).MarshalSays
	if !m.Truncated || len([]rune(m.Text)) != SaysMax+1 || !strings.HasSuffix(m.Text, "…") {
		t.Fatalf("cap: truncated=%v len=%d", m.Truncated, len([]rune(m.Text)))
	}
}

// Every limit row reaches the browser with its reset and reading times,
// "not reported" as -1 and the rows that drive the state; the host figures
// go too.
func TestFrameCarriesLimitsAndSystem(t *testing.T) {
	f := FromBoard(fixtureRunning())
	claude := f.Limits[0]
	if claude.Provider != "claude" || len(claude.Rows) != 3 || claude.State != "usable" || !claude.Rows[0].Drives {
		t.Fatalf("claude limits: %+v", claude)
	}
	wk := claude.Rows[1]
	if wk.Family != "" || wk.Window != "weekly" || wk.PercentLeft != 71 || wk.ResetsAt != "2026-11-24T09:00:00Z" ||
		wk.ObservedAt != "2026-11-20T19:29:00Z" || wk.Source != "claude /usage" || wk.Drives {
		t.Fatalf("limit row: %+v", wk)
	}
	if agy := f.Limits[1].Rows[1]; agy.PercentLeft != -1 || agy.ResetsAt != "" {
		t.Fatalf("an unreported window: %+v", agy)
	}
	if s := f.System; s.CPUPct != 64 || s.TempC != 83 || !s.ThermalGuard || s.ThermalCap != 6 || s.UpdateAvailable != "v0.3.9" || s.MCPFailed {
		t.Fatalf("system: %+v", s)
	}
	body, err := encodeFrame(FromBoard(fixtureRunning()))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"limits":[{"provider":"claude","model":"sonnet","state":"usable"`, `"window":"5h","percentLeft":58`, `"system":{"cpuPct":64`} {
		if !strings.Contains(string(body), want) {
			t.Errorf("frame lacks %s", want)
		}
	}
	// A board with no limits sends an empty list, never null.
	if f := FromBoard(fixtureReady()); f.Limits == nil || len(f.Limits) != 0 {
		t.Fatalf("ready limits: %#v", f.Limits)
	}
}

// An approval reaches the page with its times and age, and a secret in its
// reason never does; the reason is capped.
func TestApprovalFrameIncludesAgeAndRedactsReason(t *testing.T) {
	now := time.Date(2026, 3, 2, 12, 0, 0, 0, time.UTC)
	secret := "sk-" + "proj-" + strings.Repeat("abcdef1234567890", 3)
	b := vm.Board{Now: now, Approvals: []vm.Approval{
		{ID: "ap-1", TaskID: "T02", Awaiting: "owner", CreatedAt: now.Add(-3 * time.Minute), ExpiresAt: now.Add(7 * time.Minute),
			Status: "requested", Reason: "push to origin with key " + secret + " " + strings.Repeat("x", 400),
			Command: "/approve execution:ap-1", Actions: []vm.Key{{Key: "/approve execution:ap-1", Label: "approve"}},
			Waiting: &vm.Waiting{Code: vm.WaitAuthority, Label: "approval ap-1 awaits the owner", BlockerID: "ap-1", Source: "approval", Inspect: "/approve execution:ap-1", RetryAt: now.Add(7 * time.Minute)}},
		{ID: "ap-0", TaskID: "T01", Awaiting: "owner", CreatedAt: now.Add(-20 * time.Minute), Status: "expired",
			Waiting: &vm.Waiting{Code: vm.WaitExpiry, Label: "expired: cannot be answered", Source: "approval", Inspect: "Inbox"}},
	}}
	body, err := encodeFrame(FromBoard(b))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), secret) || strings.Contains(string(body), "abcdef1234567890abcdef") {
		t.Fatalf("frame carries the secret: %s", body)
	}
	var f Frame
	if err := json.Unmarshal(body, &f); err != nil {
		t.Fatal(err)
	}
	if len(f.Approvals) != 2 {
		t.Fatalf("approvals = %+v", f.Approvals)
	}
	a := f.Approvals[0]
	if a.ID != "ap-1" || a.TaskID != "T02" || a.Awaiting != "owner" || a.Status != "requested" || a.AgeSec != 180 ||
		a.CreatedAt != "2026-03-02T11:57:00Z" || a.ExpiresAt != "2026-03-02T12:07:00Z" || len(a.Actions) != 1 {
		t.Fatalf("approval = %+v", a)
	}
	if a.Waiting == nil || a.Waiting.Code != vm.WaitAuthority || a.Waiting.BlockerID != "ap-1" || a.Waiting.RetryAt != "2026-03-02T12:07:00Z" {
		t.Fatalf("approval wait = %+v", a.Waiting)
	}
	if n := len([]rune(a.Reason)); n > ReasonMax+1 || !strings.HasPrefix(a.Reason, "push to origin") {
		t.Fatalf("reason = %q (%d runes)", a.Reason, n)
	}
	if x := f.Approvals[1]; x.Status != "expired" || len(x.Actions) != 0 || x.AgeSec != 1200 || x.ExpiresAt != "" {
		t.Fatalf("expired approval = %+v", x)
	}
	// The change key has no clock: an approval's age alone pushes no frame.
	later := b
	later.Now = now.Add(time.Minute)
	ka := frameKey(t, b)
	kb := frameKey(t, later)
	if string(ka) != string(kb) {
		t.Fatal("an approval's age changed the frame key")
	}
}

// A worker Marshal cannot verify is said to be unverifiable, never exited
// or dead on the wire.
func TestUnverifiableWorkerNeverRendersDead(t *testing.T) {
	now := time.Date(2026, 3, 2, 12, 0, 0, 0, time.UTC)
	b := vm.Board{Now: now, Lanes: vm.Lanes{Items: []vm.Lane{
		{Name: "claude-1", Task: "T01", Step: "unverified", Process: "unverifiable", LastSignal: 20 * time.Second,
			Signal:  vm.Signal{At: now.Add(-20 * time.Second), State: vm.SignalUnverifiable, Label: "cannot verify: the process is in another namespace"},
			Waiting: &vm.Waiting{Code: vm.WaitSignal, Label: "cannot verify: the process is in another namespace", BlockerID: "claude-1", Source: "heartbeat", Inspect: "/marshal status"}},
		{Name: "claude-2", Task: "T02", Step: "no worker", LastSignal: 5 * time.Minute, Stale: true,
			Signal: vm.Signal{At: now.Add(-5 * time.Minute), State: vm.SignalStale, Label: "no heartbeat for 5m: cannot verify the worker, it may still run"}},
	}}}
	body, err := encodeFrame(FromBoard(b))
	if err != nil {
		t.Fatal(err)
	}
	var f Frame
	if err := json.Unmarshal(body, &f); err != nil {
		t.Fatal(err)
	}
	for _, l := range f.Lanes.Items {
		if l.Signal.State == vm.SignalExited || !strings.Contains(l.Signal.Label, "cannot verify") || l.Signal.At == "" {
			t.Errorf("lane %s signal = %+v", l.Name, l.Signal)
		}
	}
	if w := f.Lanes.Items[0].Waiting; w == nil || w.Code != vm.WaitSignal || w.Source != "heartbeat" || w.Inspect == "" {
		t.Errorf("unverifiable lane wait = %+v", w)
	}
	for _, bad := range []string{"dead", "exited"} {
		if strings.Contains(strings.ToLower(string(body)), bad) {
			t.Errorf("frame says %q: %s", bad, body)
		}
	}
}

// retained are the wire fields the page does not draw. Each one stays on
// the wire for readers of earlier pages and for the terminal-equivalent
// state it names, so none is removed until its replacement is on the page
// and no consumer reads it.
var retained = map[string]string{
	"Marshal.limit5hResets":        "the standalone status line advances planner usage on the shared clock",
	"Marshal.weeklyResets":         "the standalone status line advances weekly planner usage independently",
	"Frame.console":                "optional shared Console projection",
	"Frame.currentRunId":           "the Console's Tasks and Reviews read it to ask for the displayed run's evidence; omitted when unknown",
	"Console.mode":                 "active work mode for Console",
	"Event.branch":                 "drawn by console-logs.js: the branch of the line's task",
	"Console.run":                  "run outcome for Console",
	"Console.attention":            "primary item for Console",
	"Console.status":               "known status facts for Console",
	"Attention.runId":              "scope for the current review",
	"Attention.taskId":             "task named by the primary item",
	"Attention.attemptId":          "discard late evidence for a previous attempt",
	"Attention.resultId":           "match the reviewed hand-in in run details",
	"Inbox.beside":                 "drawn by console-attention.js: the waiting cards that have no inbox line",
	"Attention.remaining":          "other pending items when the count is known",
	"ConsoleStatus.coreCopyNotice": "nonblocking changed project copy notice for Console",
	"ConsoleStatus.limitsStale":    "freshness of the Marshal's limits for Console",

	// The status line draws its own limits text until it reads these.
	"ConsoleStatus.rate":          "model speed for the Console status line",
	"TurnStatus.startedAt":        "the standalone status line counts the running turn from it",
	"TurnStatus.endedAt":          "stops the turn time in the standalone status line",
	"TurnStatus.firstWords":       "how long the first words took, beside the turn time",
	"LimitsStatus.medium":         "limits text without reset times, for a narrower line",
	"LimitsStatus.short":          "the tighter window alone, for the narrowest line",
	"LimitsStatus.timed":          "whether the full limits text has a reset time, which picks the resets text",
	"LimitsStatus.reset5h":        "moves the 5-hour countdown in the full limits text",
	"LimitsStatus.resetWk":        "moves the weekly countdown in the full limits text",
	"ResetsStatus.medium":         "who resets next without the time of day",
	"ResetsStatus.short":          "who resets next at the narrowest width",
	"ResetsStatus.besideLimits":   "who resets next beside a limits text that has the time",
	"ResetsBeside.medium":         "that text without the time of day",
	"ResetsBeside.short":          "that text at the narrowest width",
	"Lane.rate":                   "speed of the lane's last finished task",
	"ProviderLimits.resetCredits": "limit resets left to use, for the Limits page",
	"ProviderLimits.usageAllowed": "the provider's own word on ordinary use, behind an unknown room",
	"AccountRoom.returnsAt":       "when a limited account is back, for the Limits page",
	"AccountRoom.resetsNext":      "which of several accounts is back first, for the Limits page",

	"Frame.thread":                       "optional conversation snapshot pending an authorized replay source",
	"Thread.resync":                      "warn the conversation view about gaps in replay",
	"ConversationUsage.inputTokens":      "the token split of the status line",
	"ConversationUsage.cacheReadTokens":  "the token split of the status line",
	"ConversationUsage.cacheWriteTokens": "the token split of the status line",
	"Thread.turns":                       "ordered rows for the optional conversation view",
	"ThreadTurn.cut":                     "why an answer ends in the middle, in the conversation view",
	"ThreadTurn.advice":                  "what the owner can do about a cut answer, in the conversation view",
	"ThreadTurn.after":                   "where another provider went on and what it was told, in the conversation view",
	"ThreadTurn.fromMarshal":             "no message of the owner started the turn, so the conversation view draws none",
	"ThreadTurn.blocks":                  "ordered text and tool rows for the optional conversation view",
	"Frame.firstUse":                     "optional readiness card pending browser integration",
	"FirstUse.engines":                   "current dispatch readiness for the first-use card",
	"FirstUse.guidance":                  "optional verified guidance for the first-use card",
	"SetupGuidance.copyCommand":          "copy target for the first-use card",

	"ConsoleStatus.repository": "drawn by console-status.js in the branch element",
	"StatusBranch.added":       "drawn by console-status.js in the branch element",
	"StatusBranch.pullRequest": "drawn by console-status.js in the branch element",

	// The page draws these as its conversation view moves to the host.
	"Frame.conversation":                  "what the host knows about the conversation, for the page's queue, status line and pickers",
	"Conversation.oldest":                 "where earlier pages of the conversation go on",
	"Conversation.queue":                  "messages that wait or whose fate is not settled",
	"QueueLimit.until":                    "when the limit resets that waiting messages wait for",
	"QueuedMessage.held":                  "a message that waits for the owner",
	"QueuedMessage.fromMarshal":           "a notice that the owner did not write",
	"QueuedMessage.repeats":               "which message this one repeats",
	"QueuedMessage.repeatedBy":            "which message repeats this one",
	"QueuedMessage.shortened":             "the whole text has to be read before it is changed",
	"ConversationFacts.generation":        "which provider process the facts are from",
	"ConversationFacts.cliVersion":        "version of the provider's program",
	"ConversationFacts.conversationId":    "the provider's own ID of the conversation",
	"ConversationFacts.todo":              "the provider's to-do list",
	"ConversationFacts.commands":          "the provider's commands for the composer",
	"ConversationChoices.current":         "the present model, level or mode",
	"ConversationChoices.chosenBy":        "whether the owner chose it",
	"ConversationChoice.forbidden":        "why Marshal does not allow an option",
	"ConversationContext.used":            "how full the conversation's memory is",
	"ConversationFacts.usage":             "what the last answer took",
	"ConversationUsage.outputTokens":      "length of the last answer",
	"ConversationUsage.modelTime":         "time of the last answer",
	"ConversationFacts.helpers":           "the provider's sub-agents",
	"ConversationFacts.toolServers":       "the provider's tool servers",
	"ConversationToolHost.connected":      "whether a tool server answers",
	"ConversationTurn.startedAt":          "start of the newest turn",
	"ConversationTurn.firstWordsAt":       "when its answer began",
	"ConversationFacts.signals":           "what the host wants the owner to see",
	"ConversationWarning.reading":         "the measured value behind a warning",
	"ConversationWarning.suggestion":      "what to do about a warning",
	"ConversationSignals.readsLimits":     "whether limits may be read",
	"ConversationSignals.outsideEdits":    "settings files changed outside Marshal",
	"ConversationSignals.codexCard":       "the question about a used-up Codex account",
	"ConversationCodexCard.openedAt":      "age of that question",
	"ConversationAbilities.steer":         "whether the provider offers it here",
	"ConversationAbilities.permission":    "whether the provider offers it here",
	"ConversationAbilities.question":      "whether the provider offers it here",
	"ConversationAbilities.copy":          "whether the provider offers it here",
	"ConversationAbilities.compact":       "whether the provider offers it here",
	"ConversationAbilities.pictures":      "whether the provider offers it here",
	"ConversationAbilities.embeddedFiles": "whether the provider offers it here",

	"SettingCapability.about":    "read by console-team.js: whose earlier sessions these are",
	"SessionsAbout.sessions":     "read by console-team.js: how many earlier sessions there are",
	"Frame.projectNotice":        "a sentence that a page confirms with ack-project-notice once it showed it",
	"EngineReadiness.required":   "drawn by console-first.js, which names required programs apart from engines",
	"TopBar.clock":               "the page keeps its own clock",
	"Lane.stale":                 "the page derives staleness from lastSignal",
	"Lane.modelWaitSec":          "waiting is told by Lane.waiting",
	"Waiting.blockerId":          "an opaque id; the text names the blocker",
	"Worker.leftPct":             "quota windows are drawn from Limits, but earlier pages read this",
	"Approval.createdAt":         "the page orders by expiry",
	"Approval.destination":       "the From you card replaced the approvals list that displayed the destination",
	"Approval.command":           "the page shows the approval's reason, not its command line",
	"Space.used":                 "the Host view draws it (console-health.js)",
	"Decision.binding":           "sent back through the action tokens, never drawn",
	"Decision.hasLink":           "the review opens from the Architecture page",
	"Decision.noDisplay":         "the review opens from the Architecture page",
	"Link.both":                  "drawn as a two-way arrow only where links are listed",
	"ReviewInfo.readOnly":        "the Architecture section reads it from GET /api/architecture/review until the page draws the frame field",
	"Plan.goal":                  "the Console's automation line draws it (console-auto.js)",
	"Plan.reworked":              "counts return events; Home and Work count sent-back tasks from the task rows, as the Work filter does, and earlier pages read this",
	"NowLine.notDeliveredBranch": "notDelivered says it in full; earlier pages read this",

	"Marshal.contextUsed":        "drawn by console-status.js in the detail of the context element",
	"System.diskPct":             "the Host view draws it (console-health.js)",
	"TaskProgress.built":         "the status line counts the tasks that are done",
	"ConversationHelper.call":    "which tool call started a helper",
	"Decision.corner":            "it names the terminal's own keys",
	"Frame.marshalModelRule":     "the pages that drew it are gone and no section draws it yet",
	"Frame.commandWaits":         "the pages that drew it are gone and no section draws it yet",
	"TopBar.stateTone":           "the pages that drew it are gone and no section draws it yet",
	"TopBar.built":               "the pages that drew it are gone and no section draws it yet",
	"TopBar.providerHomeNotice":  "the pages that drew it are gone and no section draws it yet",
	"NowLine.manualDelivered":    "the pages that drew it are gone and no section draws it yet",
	"NowLine.fromYouOK":          "the pages that drew it are gone and no section draws it yet",
	"Stage.reviewReady":          "the pages that drew it are gone and no section draws it yet",
	"Plan.etaSec":                "the pages that drew it are gone and no section draws it yet",
	"Plan.throughput":            "the pages that drew it are gone and no section draws it yet",
	"Plan.mergedPerHr":           "the pages that drew it are gone and no section draws it yet",
	"Plan.tokensKnown":           "the pages that drew it are gone and no section draws it yet",
	"Worker.tagTone":             "the pages that drew it are gone and no section draws it yet",
	"Worker.firstRun":            "the pages that drew it are gone and no section draws it yet",
	"Approval.ageSec":            "the pages that drew it are gone and no section draws it yet",
	"LimitRow.durationSec":       "the pages that drew it are gone and no section draws it yet",
	"ProviderLimits.onlyAccount": "the pages that drew it are gone and no section draws it yet",
	"Readiness.sessionLabel":     "the pages that drew it are gone and no section draws it yet",
}

// A field sent to the browser is drawn by the page or listed in retained
// with its reason; a retained field is still on the wire. An empty startup
// frame and a frame from before the field existed both decode and encode.
func TestWireFieldDispositionsAndConsumerCompatibility(t *testing.T) {
	// The page is app.js and the module of each part.
	files, err := filepath.Glob("page/*.js")
	if err != nil || len(files) == 0 {
		t.Fatal(files, err)
	}
	var js []byte
	for _, file := range files {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		js = append(js, b...)
	}
	drawn := func(name string) bool { return strings.Contains(string(js), "."+name) }
	seen := map[reflect.Type]bool{}
	onWire := map[string]bool{}
	var walk func(reflect.Type)
	walk = func(v reflect.Type) {
		for v.Kind() == reflect.Pointer || v.Kind() == reflect.Slice || v.Kind() == reflect.Array {
			v = v.Elem()
		}
		if v.Kind() != reflect.Struct || seen[v] || v.PkgPath() != reflect.TypeOf(Frame{}).PkgPath() {
			return
		}
		seen[v] = true
		for i := 0; i < v.NumField(); i++ {
			f := v.Field(i)
			name := strings.Split(f.Tag.Get("json"), ",")[0]
			if name == "" || name == "-" {
				continue
			}
			key := v.Name() + "." + name
			onWire[key] = true
			if why, ok := retained[key]; ok {
				if why == "" {
					t.Errorf("%s is retained without a reason", key)
				}
			} else if !drawn(name) {
				t.Errorf("%s is sent but neither drawn by the page nor listed as retained", key)
			}
			walk(f.Type)
		}
	}
	walk(reflect.TypeOf(Frame{}))
	for key := range retained {
		if !onWire[key] {
			t.Errorf("%s is listed as retained but is no longer on the wire", key)
		}
	}

	// The fields the page now draws are on an empty startup frame.
	body, err := encodeFrame(FromBoard(vm.Board{}))
	if err != nil {
		t.Fatal(err)
	}
	var startup map[string]any
	if err := json.Unmarshal(body, &startup); err != nil {
		t.Fatal(err)
	}
	for _, path := range [][]string{{"marshal", "contextUsed"}, {"marshal", "inputKnown"}, {"chat", "stage"}, {"workers"}, {"approvals"}, {"inbox"}, {"ready", "actions"}} {
		var at any = startup
		for _, k := range path {
			m, ok := at.(map[string]any)
			if !ok {
				t.Fatalf("startup frame has no %v", path)
			}
			if at, ok = m[k]; !ok {
				t.Fatalf("startup frame has no %v", path)
			}
		}
		if at == nil {
			t.Fatalf("startup frame carries null at %v", path)
		}
	}
	if startup["decision"] != nil || startup["paused"] != nil {
		t.Fatal("an empty Board carries a card")
	}

	// A frame from before these fields existed still decodes, and what is
	// missing reads as unknown rather than as a value.
	var old Frame
	older := `{"v":1,"screen":"home","marshal":{"provider":"codex","contextPct":40},"chat":{"bound":true},"paused":{"title":"Paused"},"decision":{"kind":"plan","title":"Plan"},"workers":[{"provider":"codex"}]}`
	if err := json.Unmarshal([]byte(older), &old); err != nil {
		t.Fatal(err)
	}
	if old.Thread != nil || old.Marshal.ContextUsed != 0 || old.Marshal.InputKnown || old.Chat.Stage != "" || old.Paused.Kind != "" || len(old.Decision.Links) != 0 || old.Workers[0].LeftPct != 0 {
		t.Fatalf("an old frame decodes to values: %+v", old)
	}
}

// A window reaches the page as 5h, wk or 30d, never as a long count of
// minutes (an older report stored "43200m").
func TestEncodeLimitsWindowWords(t *testing.T) {
	b := vm.Board{Limits: []vm.ProviderLimits{{Provider: "codex", State: vm.LimitUsable, Rows: []vm.LimitRow{
		{Window: "43200m", PercentLeft: 40}, {Window: "300m", PercentLeft: 50}, {Window: "5h", PercentLeft: 60},
	}}}}
	rows := FromBoard(b).Limits[0].Rows
	for i, want := range []string{"30d", "5h", "5h"} {
		if rows[i].Window != want {
			t.Fatalf("row %d window %q, want %q", i, rows[i].Window, want)
		}
	}
}

func TestFrameCarriesTaskAndLaneWorkerChoice(t *testing.T) {
	frame := FromBoard(vm.Board{
		Tasks: []vm.Task{{ID: "T1", Writer: "codex", Model: "gpt-6.2-sol", Effort: "high", Provider: "retry in 5s"}},
		Lanes: vm.Lanes{Items: []vm.Lane{{Name: "codex-1", Provider: "codex", Model: "gpt-6.2-sol", Effort: "high"}}},
	})
	task, lane := frame.Tasks[0], frame.Lanes.Items[0]
	if task.Writer != "codex" || task.Model != "gpt-6.2-sol" || task.Effort != "high" || task.Provider != "retry in 5s" {
		t.Fatalf("task = %+v", task)
	}
	if lane.Provider != "codex" || lane.Model != "gpt-6.2-sol" || lane.Effort != "high" {
		t.Fatalf("lane = %+v", lane)
	}
}

func TestFramePlannerResetBounds(t *testing.T) {
	b := fixtureRunning()
	last := time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC)
	b.Marshal.Limit5hPct, b.Marshal.WeeklyPct = 11, 22
	b.Marshal.Limit5hResets = []vm.LimitReset{{At: last, PercentLeft: 44}, {At: last.Add(time.Second), PercentLeft: 100}}
	b.Marshal.WeeklyResets = []vm.LimitReset{{At: time.Unix(b.Now.UnixMilli(), 0), PercentLeft: 100}}
	body, _, err := encodeFrameKeyed(FromBoard(b))
	if err != nil {
		t.Fatal(err)
	}
	b.Marshal.Limit5hResets = b.Marshal.Limit5hResets[:1]
	b.Marshal.WeeklyResets = nil
	want, err := encodeFrame(FromBoard(b))
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != string(want) || !strings.Contains(string(body), "9999-12-31T23:59:59Z") {
		t.Fatal("invalid planner deadlines changed the encoded frame")
	}
}

func TestFramePlannerResets(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	b := vm.Board{Marshal: vm.Marshal{
		Limit5hPct: 10, WeeklyPct: 80,
		Limit5hResets: []vm.LimitReset{{At: now.Add(time.Minute), PercentLeft: 100}},
		WeeklyResets:  []vm.LimitReset{{At: now.Add(time.Hour), PercentLeft: 100}},
	}}
	body, err := encodeFrame(FromBoard(b))
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{
		`"limit5hResets":[{"at":"2026-01-01T12:01:00Z","percentLeft":100}]`,
		`"weeklyResets":[{"at":"2026-01-01T13:00:00Z","percentLeft":100}]`,
	} {
		if !strings.Contains(string(body), field) {
			t.Errorf("missing %s", field)
		}
	}
}

func TestFrameNamesTheConnection(t *testing.T) {
	f := FromBoard(vm.Board{Marshal: vm.Marshal{Provider: "codex", Connection: "direct"}})
	if f.Marshal.Connection != "direct" {
		t.Fatalf("%+v", f.Marshal)
	}
}

// The mode the owner chose before this connection reaches the page.
func TestFrameNamesTheKeptMode(t *testing.T) {
	c := conversationForFrame(ThreadSource{Conversation: "chat", Facts: &control.SessionFacts{KeptMode: "read-only"}})
	if c == nil || c.Facts == nil || c.Facts.KeptMode != "read-only" {
		t.Fatalf("%+v", c)
	}
}

func TestConsoleFrame(t *testing.T) {
	b := vm.Board{
		Top:      vm.TopBar{WorkMode: "manual", Inbox: 3, Built: 2, Failed: 1},
		Decision: &vm.Decision{Kind: "ask"},
		Plan:     vm.Plan{Total: 4, TokensKnown: true, Tokens: 900},
		Marshal:  vm.Marshal{ContextWindow: 100, ContextPct: 0, ContextUsed: 12, LimitsStale: true},
		System:   vm.System{ThermalGuard: true},
	}
	body, err := encodeFrame(FromBoard(b))
	if err != nil {
		t.Fatal(err)
	}
	var f Frame
	if err := json.Unmarshal(body, &f); err != nil {
		t.Fatal(err)
	}
	c := f.Console
	if f.V != 1 || c == nil || c.Mode != "manual" || c.Run != "needs-you" ||
		c.Attention == nil || c.Attention.Kind != "decision" || c.Attention.Remaining == nil || *c.Attention.Remaining != 2 {
		t.Fatalf("unexpected Console projection: %+v", c)
	}
	s := c.Status
	if s.Tasks == nil || *s.Tasks != (TaskProgress{Total: 4, Built: 2, Failed: 1}) || s.ContextPct == nil || *s.ContextPct != 0 ||
		s.Tokens == nil || *s.Tokens != 12 || f.Plan.Tokens != 900 || !s.LimitsStale || !s.ThermalGuard {
		t.Fatalf("lost status facts: %+v", s)
	}
	if FromBoard(vm.Board{}).Console != nil {
		t.Fatal("empty board has Console data")
	}
	var old Frame
	if err := json.Unmarshal([]byte(`{"v":1}`), &old); err != nil || old.Console != nil {
		t.Fatal("missing Console data must remain absent")
	}
}

func TestConsoleFrameDeliveryEvidence(t *testing.T) {
	b := vm.Board{NowLine: vm.NowLine{ManualDelivered: true, Work: "1 task · delivered · final check passed"}}
	if c := FromBoard(b).Console; c == nil || c.Run != "done-unchecked" {
		t.Fatalf("display text supplied evidence: %+v", c)
	}
	b.NowLine.ManualDeliveryChecked = true
	b.NowLine.Work += " · 1 active"
	body, err := encodeFrame(FromBoard(b))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `"run":"done-checked"`) || strings.Contains(string(body), "manualDeliveryChecked") {
		t.Fatal("expected only the projected delivery outcome")
	}
}

func TestConsoleFrameRemaining(t *testing.T) {
	b := vm.Board{Approvals: []vm.Approval{{Awaiting: "owner", Status: "requested"}}}
	for _, tc := range []struct {
		inbox int
		want  string
	}{
		{0, `{"kind":"approval","remaining":0}`},
		{2, `{"kind":"approval"}`},
	} {
		b.Inbox.Count = tc.inbox
		c := FromBoard(b).Console
		if c == nil {
			t.Fatal("missing Console")
		}
		body, err := json.Marshal(c.Attention)
		if err != nil || string(body) != tc.want {
			t.Fatalf("inbox %d: got %s, %v, want %s", tc.inbox, body, err, tc.want)
		}
	}
}

func TestConsoleFrameExcludesPrivateValues(t *testing.T) {
	b := vm.Board{
		Top: vm.TopBar{WorkMode: "private-mode", Project: "/private/work", Run: "private-run"},
		Decision: &vm.Decision{Kind: "private-kind", Binding: "private-binding", Revision: "private-revision",
			Refs: []string{"private-ref"}, Link: "/review?token=private-link", Title: "private-title"},
		Inbox:   vm.Inbox{Refs: []string{"private-inbox"}},
		Marshal: vm.Marshal{Provider: "private-provider", Model: "private-model"},
		Limits:  []vm.ProviderLimits{{Account: "private-account", Email: "private-email", Label: "private-label"}},
		NowLine: vm.NowLine{DeliveryBranch: "private-branch", FromYou: "private-message"},
	}
	body, err := json.Marshal(FromBoard(b).Console)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != `{"run":"needs-you","attention":{"kind":"decision","remaining":0},"status":{}}` {
		t.Fatal("unexpected fields or private data in Console")
	}
}

func TestConsoleFrameHomeFacts(t *testing.T) {
	b := vm.Board{Top: vm.TopBar{State: "CHECKING", WorkMode: "auto"}, Screen: vm.ScreenReady}
	for _, tc := range []struct {
		home vm.HomeFacts
		run  string
	}{
		{vm.HomeFacts{}, ""},
		{vm.HomeFacts{AwaitingUser: true}, "paused"},
		{vm.HomeFacts{AwaitingUser: true, QuotaPause: true}, "limit-paused"},
		{vm.HomeFacts{OwnerGoalSent: true}, "planning"},
		{vm.HomeFacts{AwaitingUser: true, RuntimeLimit: true}, "limit-paused"},
	} {
		b.Home = tc.home
		c := FromBoard(b).Console
		if c == nil || c.Run != tc.run || c.Attention != nil {
			t.Fatalf("unexpected Console: %+v", c)
		}
		body, err := json.Marshal(c)
		if err != nil || tc.run == "" && strings.Contains(string(body), `"run"`) {
			t.Fatalf("unexpected Console wire: %s, %v", body, err)
		}
		b.Top.State, b.Screen = "RUNNING", vm.ScreenRunning
	}
	b = vm.Board{Top: vm.TopBar{State: "PLANNING"}, NowLine: vm.NowLine{NotDeliveredBranch: "work"}, Decision: &vm.Decision{Kind: "plan"}, Inbox: vm.Inbox{Count: 2}, Home: vm.HomeFacts{PlanDuplicates: 1}}
	c := FromBoard(b).Console
	if c == nil || c.Run != "planning" || c.Attention == nil || c.Attention.Remaining == nil || *c.Attention.Remaining != 0 {
		t.Fatalf("unexpected plan projection: %+v", c)
	}
	b = vm.Board{Top: vm.TopBar{State: "YOUR TURN", WorkMode: "auto"}, Screen: vm.ScreenDecision, Decision: &vm.Decision{Kind: "ask", AnswerPending: true}, Inbox: vm.Inbox{Count: 1}, Home: vm.HomeFacts{AnswerPending: true, StateAside: "RUNNING"}}
	if c = FromBoard(b).Console; c == nil || c.Run != "working" || c.Attention != nil {
		t.Fatalf("unexpected saved answer projection: %+v", c)
	}
	b = vm.Board{Top: vm.TopBar{State: "PLANNING", WorkMode: "auto"}, Decision: &vm.Decision{Kind: "plan", UncountedGate: true}, Home: vm.HomeFacts{SentGate: true, DecisionOutsideInbox: true}}
	if c = FromBoard(b).Console; c == nil || c.Run != "planning" || c.Attention != nil {
		t.Fatalf("unexpected sent gate projection: %+v", c)
	}
}

func TestConsoleCoreCopyWire(t *testing.T) {
	b := vm.Board{Top: vm.TopBar{WorkMode: "auto", State: "READY"}}
	encode := func() string {
		t.Helper()
		body, err := encodeFrame(FromBoard(b))
		if err != nil {
			t.Fatal(err)
		}
		return string(body)
	}
	plain := encode()
	if strings.Contains(plain, "coreCopyNotice") {
		t.Fatal("absent notice was sent")
	}
	for _, file := range []vm.CoreCopy{"", "SKILL.md", "user/CAPABILITIES.yaml", "PACK-VERSION.yaml\nextra", "capabilities.yaml"} {
		b.Home.ChangedCoreCopy = &file
		if encode() != plain {
			t.Fatal("unrecognized copy changed the wire frame")
		}
	}
	b.Home.ChangedCoreCopy = new(vm.CoreCapabilities)
	const notice = "CAPABILITIES.yaml was changed outside Marshal; Marshal uses its own copy"
	body := encode()
	if strings.Count(body, notice) != 1 || !strings.Contains(body, `"status":{"coreCopyNotice":"`+notice+`"}`) {
		t.Fatal("expected one changed-copy notice in status")
	}
	if c := FromBoard(b).Console; c.Run != "ready" || c.Attention != nil {
		t.Fatalf("notice blocked the run: %+v", c)
	}
}

func TestConsoleFrameObligationCounts(t *testing.T) {
	b := vm.Board{Decision: &vm.Decision{Kind: "guard"}, Inbox: vm.Inbox{Count: 2, Lines: []string{"question", "alert"}}}
	for _, tc := range []struct {
		home vm.HomeFacts
		want string
	}{
		{vm.HomeFacts{UnknownOverlap: true}, `{"kind":"decision"}`},
		{vm.HomeFacts{}, `{"kind":"decision","remaining":1}`},
		{vm.HomeFacts{OtherDecisions: 1}, `{"kind":"decision","remaining":2}`},
		{vm.HomeFacts{OtherDecisions: 1, UnknownOverlap: true}, `{"kind":"decision"}`},
		{vm.HomeFacts{AnswerPending: true, AnswerInLines: true}, `{"kind":"decision","remaining":0}`},
	} {
		b.Home = tc.home
		c := FromBoard(b).Console
		if c == nil {
			t.Fatal("missing Console")
		}
		body, err := json.Marshal(c.Attention)
		if err != nil || string(body) != tc.want {
			t.Fatalf("facts %+v: got %s, %v, want %s", tc.home, body, err, tc.want)
		}
	}
}
