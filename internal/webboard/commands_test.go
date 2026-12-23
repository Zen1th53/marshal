package webboard

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/Zen1th53/marshal/internal/store"
)

func TestCmdTokenCannotCrossTargetOrOp(t *testing.T) {
	h := newSettingsHarness(t)
	caps := []SettingCapability{
		{Op: "task/retry", Target: Target{Kind: "task", ID: "first"}, Revision: 1, RunID: "run", AttemptID: "attempt"},
		{Op: "task/skip", Target: Target{Kind: "task", ID: "first"}, Revision: 1, RunID: "run", AttemptID: "attempt"},
		{Op: "task/retry", Target: Target{Kind: "task", ID: "second"}, Revision: 1, RunID: "run", AttemptID: "attempt"},
	}
	h.s.settings.Load().Source = func() SettingsState {
		return SettingsState{ProjectID: "project", Fence: "session", Capabilities: append([]SettingCapability(nil), caps...)}
	}
	calls := 0
	h.s.sink = func(_ context.Context, a Action) Result {
		return a.Commit(func() Result {
			calls++
			if err := h.st.StartWebRequest(context.Background(), *a.Command, a.Command.AttemptID); err != nil {
				return Result{Status: "refused"}
			}
			_ = h.st.FinishWebRequest(context.Background(), *a.Command, store.WebReceipt{RequestID: a.Command.RequestID, Status: "applied", Code: "applied", Effects: []string{"run-command"}})
			return Result{Status: "done"}
		})
	}
	cap := h.s.settingsForFrame().Capabilities[0]
	req := actRequest{Action: "cmd", Token: cap.Token, Command: Command{RequestID: "00112233445566778899aabbccddeeff", ProjectID: "project", Target: cap.Target, Op: cap.Op, Revision: 1, RunID: "run", AttemptID: "attempt"}}
	for _, change := range []func(*actRequest){func(r *actRequest) { r.Target.ID = "second" }, func(r *actRequest) { r.Op = "task/skip" }, func(r *actRequest) { r.AttemptID = "replacement" }, func(r *actRequest) { r.RunID = "other" }} {
		bad := req
		bad.Preview = true
		change(&bad)
		if response := h.send(bad, "http://"+h.s.addr); response.Code != 409 {
			t.Fatalf("crossed binding: %d %s", response.Code, response.Body.String())
		}
	}
	req.Preview = true
	response := h.send(req, "http://"+h.s.addr)
	if response.Code != 200 {
		t.Fatal(response.Body.String())
	}
	var result struct {
		Confirmation Confirmation `json:"confirmation"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	req.Preview = false
	req.Confirmation = &result.Confirmation
	req.Token = h.s.settingsForFrame().Capabilities[0].Token
	bad := req
	bad.Payload.Reason = "different payload"
	if response = h.send(bad, "http://"+h.s.addr); response.Code != 409 {
		t.Fatal("confirmation accepted a different payload")
	}
	for range 2 {
		if response = h.send(req, "http://"+h.s.addr); response.Code != 200 {
			t.Fatal(response.Body.String())
		}
	}
	if calls != 1 {
		t.Fatalf("replayed effect %d times", calls)
	}
}

func TestRunCommandTargetBindsSelectedRun(t *testing.T) {
	ok := Command{Op: "run/stop-workers", Target: Target{Kind: "run", ID: "run"}, RunID: "run", AttemptID: "workers"}
	if !validCommandTarget(ok) || !validWorkPayload(ok) {
		t.Fatal("bound run control refused")
	}
	for _, change := range []func(*Command){
		func(c *Command) { c.RunID = "other" },
		func(c *Command) { c.AttemptID = "" },
		func(c *Command) { c.Op = "task/retry" },
		func(c *Command) { c.Payload.Provider = "codex" },
	} {
		bad := ok
		change(&bad)
		if validCommandTarget(bad) && validWorkPayload(bad) {
			t.Fatalf("crossed run binding accepted: %+v", bad)
		}
	}
}

func TestRunControlTokenIsBoundAndSingleUse(t *testing.T) {
	h := newSettingsHarness(t)
	caps := []SettingCapability{
		{Op: "run/pause", Target: Target{Kind: "run", ID: "run"}, RunID: "run", AttemptID: "plan"},
		{Op: "run/stop-workers", Target: Target{Kind: "run", ID: "run"}, RunID: "run", AttemptID: "workers"},
	}
	h.s.settings.Load().Source = func() SettingsState {
		return SettingsState{ProjectID: "project", Fence: "session", Capabilities: append([]SettingCapability(nil), caps...)}
	}
	calls := 0
	h.s.sink = func(_ context.Context, a Action) Result {
		return a.Commit(func() Result {
			calls++
			if err := h.st.StartWebRequest(context.Background(), *a.Command, a.Command.AttemptID); err != nil {
				return Result{Status: "refused"}
			}
			_ = h.st.FinishWebRequest(context.Background(), *a.Command, store.WebReceipt{RequestID: a.Command.RequestID, Status: "applied", Code: "applied", Effects: []string{"run-command"}})
			return Result{Status: "done"}
		})
	}
	cap := h.s.settingsForFrame().Capabilities[0]
	req := actRequest{Action: "cmd", Token: cap.Token, Command: Command{RequestID: "a0112233445566778899aabbccddeeff", ProjectID: "project", Target: cap.Target, Op: cap.Op, RunID: "run", AttemptID: "plan", Preview: true}}
	claims, _ := h.s.readClaims(cap.Token)
	claims.Expires = 1
	expired := req
	expired.Token = h.s.signClaims(claims)
	for _, bad := range []actRequest{expired, func() actRequest { r := req; r.Op = "run/stop-workers"; return r }(), func() actRequest { r := req; r.AttemptID = "changed-plan"; return r }()} {
		if response := h.send(bad, "http://"+h.s.addr); response.Code != 409 {
			t.Fatalf("unbound run control: %d %s", response.Code, response.Body.String())
		}
	}
	response := h.send(req, "http://"+h.s.addr)
	if response.Code != 200 {
		t.Fatal(response.Body.String())
	}
	var result struct {
		Confirmation Confirmation `json:"confirmation"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	req.Preview, req.Confirmation = false, &result.Confirmation
	req.Token = h.s.settingsForFrame().Capabilities[0].Token
	for range 2 {
		if response = h.send(req, "http://"+h.s.addr); response.Code != 200 {
			t.Fatal(response.Body.String())
		}
	}
	if calls != 1 {
		t.Fatalf("run control ran %d times", calls)
	}
}

// A team action names a provider, an opaque id or a fixed choice; a path,
// a command, a model or a credential-shaped value is refused before it is
// admitted.
func TestTeamCommandPayloadsCarryNoPath(t *testing.T) {
	cmd := func(op, id string, p SettingPayload) Command {
		return Command{Op: op, Target: Target{Kind: "team", ID: id}, AttemptID: "bound", Payload: p}
	}
	for _, c := range []Command{
		cmd("team/provider.choose", "claude", SettingPayload{Provider: "claude"}),
		cmd("team/provider.check", "claude", SettingPayload{Provider: "claude"}),
		cmd("team/provider.verify", "claude", SettingPayload{Provider: "claude"}),
		cmd("team/provider.route-around", "codex", SettingPayload{Provider: "codex"}),
		cmd("team/provider.signin.start", "agy", SettingPayload{Provider: "agy"}),
		cmd("team/session.import.request", "0123456789abcdef", SettingPayload{}),
		cmd("team/architecture.open", "architecture", SettingPayload{}),
		cmd("team/telemetry.choose", "telemetry", SettingPayload{Value: "off"}),
		cmd("team/architecture.sync", "architecture", SettingPayload{Value: "review"}),
		cmd("team/architecture.sync", "architecture", SettingPayload{Value: "allow"}),
	} {
		if !validCommandTarget(c) || !validTeamPayload(c) {
			t.Errorf("%s was refused", c.Op)
		}
	}
	for _, c := range []Command{
		cmd("team/session.import.request", "x", SettingPayload{Value: "/home/someone/.claude"}),
		cmd("team/session.import.request", "x", SettingPayload{Key: "path"}),
		cmd("team/provider.choose", "claude", SettingPayload{Provider: "codex"}),
		cmd("team/provider.check", "claude", SettingPayload{Provider: "codex"}),
		cmd("team/provider.verify", "claude", SettingPayload{Provider: "codex"}),
		cmd("team/provider.verify", "claude", SettingPayload{Provider: "claude", Model: "x"}),
		cmd("team/provider.signin.start", "agy", SettingPayload{Provider: "agy", Value: "token"}),
		cmd("team/architecture.open", "architecture", SettingPayload{Value: "http://127.0.0.1/?token=x"}),
		cmd("team/telemetry.choose", "telemetry", SettingPayload{Value: "maybe"}),
		cmd("team/architecture.sync", "architecture", SettingPayload{}),
		cmd("team/architecture.sync", "architecture", SettingPayload{Value: "api:store"}),
		cmd("team/architecture.sync", "architecture", SettingPayload{Value: "allow", Provider: "claude"}),
		cmd("team/unknown", "x", SettingPayload{}),
	} {
		if validTeamPayload(c) {
			t.Errorf("%s %+v was admitted", c.Op, c.Payload)
		}
	}
	if c := cmd("team/provider.verify", "claude", SettingPayload{Provider: "claude"}); true {
		c.RunID = "run"
		if validCommandTarget(c) {
			t.Error("a team action was bound to a run")
		}
		c.RunID, c.AttemptID = "", ""
		if validCommandTarget(c) {
			t.Error("a team action without the state it was offered for")
		}
	}
}

// A team action goes through the same token, preview and confirmation as
// every other command, bound to the state it was offered for and to its
// payload, and runs once.
func TestTeamActionTokenIsBoundAndSingleUse(t *testing.T) {
	h := newSettingsHarness(t)
	caps := []SettingCapability{
		{Op: "team/provider.verify", Target: Target{Kind: "team", ID: "claude"}, AttemptID: "state-a"},
		{Op: "team/architecture.open", Target: Target{Kind: "team", ID: "architecture"}, Revision: 0, AttemptID: "digest-a"},
	}
	h.s.settings.Load().Source = func() SettingsState {
		return SettingsState{ProjectID: "project", Fence: "session", Capabilities: append([]SettingCapability(nil), caps...)}
	}
	calls := 0
	h.s.sink = func(_ context.Context, a Action) Result {
		return a.Commit(func() Result {
			calls++
			if err := h.st.StartWebRequest(context.Background(), *a.Command, a.Command.AttemptID); err != nil {
				return Result{Status: "refused"}
			}
			_ = h.st.FinishWebRequest(context.Background(), *a.Command, store.WebReceipt{RequestID: a.Command.RequestID, Status: "applied", Code: "applied", Effects: []string{"provider-verify"}})
			return Result{Status: "done"}
		})
	}
	cap := h.s.settingsForFrame().Capabilities[0]
	req := actRequest{Action: "cmd", Token: cap.Token, Command: Command{RequestID: "b0112233445566778899aabbccddeeff", ProjectID: "project", Target: cap.Target, Op: cap.Op, AttemptID: "state-a", Payload: SettingPayload{Provider: "claude"}, Preview: true}}
	for _, bad := range []actRequest{
		func() actRequest { r := req; r.Op = "team/architecture.open"; return r }(),
		func() actRequest { r := req; r.AttemptID = "state-b"; return r }(),
		func() actRequest { r := req; r.Target.ID = "codex"; return r }(),
	} {
		if response := h.send(bad, "http://"+h.s.addr); response.Code != 409 && response.Code != 400 {
			t.Fatalf("unbound team action: %d %s", response.Code, response.Body.String())
		}
	}
	pathy := req
	pathy.Payload = SettingPayload{Provider: "claude", Value: "/home/someone"}
	if response := h.send(pathy, "http://"+h.s.addr); response.Code != 400 {
		t.Fatalf("a payload with a path: %d %s", response.Code, response.Body.String())
	}
	response := h.send(req, "http://"+h.s.addr)
	if response.Code != 200 {
		t.Fatal(response.Body.String())
	}
	var result struct {
		Confirmation Confirmation `json:"confirmation"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	req.Preview, req.Confirmation = false, &result.Confirmation
	req.Token = h.s.settingsForFrame().Capabilities[0].Token
	for range 2 {
		if response = h.send(req, "http://"+h.s.addr); response.Code != 200 {
			t.Fatal(response.Body.String())
		}
	}
	if calls != 1 {
		t.Fatalf("team action ran %d times", calls)
	}
}

// Every Manual run stage the Board offers must pass the /act admission switch,
// not only the planning stages: a Build or Deliver press reaches the owner's
// command sink instead of "This operation is not available."
func TestManualRunStagesPassActAdmission(t *testing.T) {
	for i, op := range []string{"manual/build", "manual/build.skip-tests", "manual/review", "manual/accept-unreviewed", "manual/merge", "manual/check", "manual/close"} {
		h := newSettingsHarness(t)
		caps := []SettingCapability{{Op: op, Target: Target{Kind: "run", ID: "run"}, Revision: 1, RunID: "run", AttemptID: "t1"}}
		h.s.settings.Load().Source = func() SettingsState {
			return SettingsState{ProjectID: "project", Fence: "session", Capabilities: append([]SettingCapability(nil), caps...)}
		}
		var got []string
		h.s.sink = func(_ context.Context, a Action) Result {
			return a.Commit(func() Result {
				got = append(got, a.Command.Op)
				if err := h.st.StartWebRequest(context.Background(), *a.Command, a.Command.AttemptID); err != nil {
					return Result{Status: "refused"}
				}
				_ = h.st.FinishWebRequest(context.Background(), *a.Command, store.WebReceipt{RequestID: a.Command.RequestID, Status: "applied", Code: "applied", Effects: []string{"manual-stage"}})
				return Result{Status: "done"}
			})
		}
		cap := h.s.settingsForFrame().Capabilities[0]
		req := actRequest{Action: "cmd", Token: cap.Token, Command: Command{RequestID: fmt.Sprintf("c%031x", i), ProjectID: "project", Target: cap.Target, Op: cap.Op, Revision: 1, RunID: "run", AttemptID: "t1", Preview: true}}
		response := h.send(req, "http://"+h.s.addr)
		if response.Code != 200 {
			t.Fatalf("%s preview: %d %s", op, response.Code, response.Body.String())
		}
		var result struct {
			Confirmation Confirmation `json:"confirmation"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		req.Preview, req.Confirmation = false, &result.Confirmation
		req.Token = h.s.settingsForFrame().Capabilities[0].Token
		if response = h.send(req, "http://"+h.s.addr); response.Code != 200 {
			t.Fatalf("%s apply: %d %s", op, response.Code, response.Body.String())
		}
		if len(got) != 1 || got[0] != op {
			t.Fatalf("%s reached the sink as %v", op, got)
		}
	}
}

func TestAttemptStopUsesItsSignedBindingWithoutConfirmation(t *testing.T) {
	for _, target := range []Target{{Kind: "task", ID: "docs"}, {Kind: "run", ID: "run"}} {
		t.Run(target.Kind, func(t *testing.T) {
			h := newSettingsHarness(t)
			cap := SettingCapability{Op: "task/stop", Target: target, RunID: "run", AttemptID: "first"}
			h.s.settings.Load().Source = func() SettingsState {
				return SettingsState{ProjectID: "project", Fence: "session", Capabilities: []SettingCapability{cap}}
			}
			h.s.sink = func(ctx context.Context, a Action) Result {
				return a.Commit(func() Result {
					if a.Command.AttemptID != "first" || a.Command.TargetKind != target.Kind || a.Command.Key != target.ID {
						t.Error("Stop was retargeted to a newer attempt")
					}
					if err := h.st.StartWebRequest(ctx, *a.Command, a.Command.AttemptID); err != nil {
						t.Error(err)
						return Result{Status: "refused"}
					}
					if err := h.st.FinishWebRequest(ctx, *a.Command, store.WebReceipt{RequestID: a.Command.RequestID, Status: "applied", Code: "applied"}); err != nil {
						t.Error(err)
						return Result{Status: "refused"}
					}
					return Result{Status: "done"}
				})
			}
			rendered := h.s.settingsForFrame().Capabilities[0]
			cap.AttemptID = "second"
			req := actRequest{Action: "cmd", Token: rendered.Token, Command: Command{
				RequestID: "00112233445566778899aabbccddeeff", Op: "task/stop", ProjectID: "project", Target: target, RunID: "run", AttemptID: "first",
			}}
			bad := req
			bad.AttemptID = cap.AttemptID
			if got := h.send(bad, "http://"+h.s.addr); got.Code != 409 {
				t.Fatalf("Stop token could be retargeted: %d %s", got.Code, got.Body.String())
			}
			if got := h.send(req, "http://"+h.s.addr); got.Code != 200 {
				t.Fatalf("Stop without confirmation: %d %s", got.Code, got.Body.String())
			}
		})
	}
}

func TestModelRestartBoundToChat(t *testing.T) {
	c := Command{Op: "settings/set", Target: Target{"setting", MarshalRestartKey}}
	if validCommandTarget(c) {
		t.Fatal("unbound restart")
	}
	c.AttemptID = "first"
	if !validCommandTarget(c) {
		t.Fatal("bound restart unavailable")
	}
	c.Target.ID = "marshal-choice"
	if validCommandTarget(c) {
		t.Fatal("ordinary save accepted a chat identity")
	}
}
