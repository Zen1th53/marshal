package acp

import (
	"context"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/sessiontest"
)

func agy(t *testing.T, r chattransport.Runner, o AgyOptions) *Session {
	t.Helper()
	d, err := NewAgy(o, chattransport.DriverOptions{Runner: r})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d.(*Session)
}

// agyAgent greets like agy, which offers session/load as well.
func agyAgent() *scriptedAgent {
	a := newAgent(object{
		"loadSession": true, "sessionCapabilities": object{"resume": object{}, "close": object{}, "load": object{}},
		"_meta": object{"antigravity": object{"tier": true, "systemPrompt": object{"append": true}}},
	})
	a.cli, a.info = "1.5.10", object{"name": "Antigravity ACP Server", "version": "1.5.10"}
	return a
}

func TestAgyConforms(t *testing.T) {
	sessiontest.Run(t, func(t *testing.T, generation uint64) sessiontest.Subject {
		a := agyAgent()
		a.info = nil // the common rules start with nothing known
		t.Cleanup(func() {
			if t.Skipped() {
				t.Error("a rule was not checked")
			}
			if slices.Contains(a.methods(), "session/load") {
				t.Error("agy must never load a session")
			}
		})
		d, err := NewAgy(AgyOptions{Instructions: "Be brief."}, chattransport.DriverOptions{Runner: a, Generation: generation})
		if err != nil {
			t.Fatal(err)
		}
		return sessiontest.Subject{Driver: d, Session: launch(), Control: a}
	})
}

func TestAgyVersion(t *testing.T) {
	for _, c := range []struct {
		name, cli, greeting string
		processes           int
		ok                  bool
	}{
		{"tested", "1.5.10", "1.5.10", 1, true},
		{"first", "1.5.9", "1.5.9", 1, true},
		{"newer", "1.5.31", "1.5.31", 1, true},
		{"much newer", "2.0.0", "2.0.0", 1, true},
		{"too old", "1.5.8", "1.5.8", 0, false},
		{"only the greeting says it", "", "1.4.20", 1, false},
		{"unreadable", "agy", "", 1, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := agyAgent()
			a.cli, a.info = c.cli, object{"version": c.greeting}
			s := agy(t, a, AgyOptions{})
			err := s.Start(timeout(t, patience), launch())
			if n := len(a.Launches()); n != c.processes {
				t.Fatalf("%d processes", n)
			}
			if c.ok {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			refused(t, err, chattransport.ErrUnqualified)
			for _, part := range []string{c.greeting + " is too old", "1.5.9 or newer", "tested with 1.5.10", "agy update"} {
				if !strings.Contains(err.Error(), part) {
					t.Fatalf("%q does not say %q", err, part)
				}
			}
			if slices.Contains(a.methods(), "session/new") {
				t.Fatal("a session was opened")
			}
		})
	}
}

// agy forgets its settings with every process, but not its instructions.
func TestAgySetsEverythingAgain(t *testing.T) {
	a := agyAgent()
	a.options = synthOptions("m1", "low", "ask")
	a.extra = object{"_meta": object{"antigravity": object{"tier": object{"name": "Synthetic plan"}}}}
	server := MCPServer{Name: "marshal", Command: "/bin/marshal", Args: []string{"mcp"}}
	s := agy(t, a, AgyOptions{Instructions: "Be brief.", MCPServers: []MCPServer{server}, Choices: append(AgyChoices("m2-high"), chattransport.Choice{Option: chattransport.OptionMode, Value: "auto"})})
	ctx := timeout(t, patience)
	if err := s.Start(ctx, launch()); err != nil {
		t.Fatal(err)
	}
	set := func() {
		t.Helper()
		expect(t, s, " session")
		f := facts(t, s, "")
		if f.Model.Current != "m2" || f.Level.Current != "high" || f.Mode.Current != "auto" || f.Plan != "Synthetic plan" {
			t.Fatalf("%+v", f)
		}
	}
	set()
	if err := s.Resume(ctx, chattransport.SessionRef{ID: "saved"}); err != nil {
		t.Fatal(err)
	}
	expect(t, s, " exit agy exited: exit status 1 (error)")
	set()
	const option = "session/set_config_option"
	if got := a.methods(); !slices.Equal(got, []string{"initialize", "session/new", option, option, option, "initialize", "session/resume", option, option, option}) {
		t.Fatalf("Marshal sent %q", got)
	}
	servers := `"mcpServers":[{"name":"marshal","command":"/bin/marshal","args":["mcp"],"env":[]}]`
	sameJSON(t, a.params(t, "session/new"), `{"cwd":"/project",`+servers+`,"_meta":{"antigravity":{"systemPrompt":{"append":"Be brief."}}}}`)
	sameJSON(t, a.params(t, "session/resume"), `{"sessionId":"saved","cwd":"/project",`+servers+`}`)
}

func TestAgyThatDropsInstructions(t *testing.T) {
	a := agyAgent()
	delete(a.caps, "_meta")
	refused(t, agy(t, a, AgyOptions{Instructions: "Be brief."}).Start(timeout(t, patience), launch()), chattransport.ErrUnqualified)
	if got := a.methods(); !slices.Equal(got, []string{"initialize"}) {
		t.Fatalf("Marshal sent %q", got)
	}
	// Without instructions there is nothing to lose, nor in a session that
	// already has them.
	if err := agy(t, a, AgyOptions{}).Start(timeout(t, patience), launch()); err != nil {
		t.Fatal(err)
	}
	saved := launch()
	saved.SessionID = "saved"
	if err := agy(t, a, AgyOptions{Instructions: "Be brief."}).Start(timeout(t, patience), saved); err != nil {
		t.Fatal(err)
	}
}

func TestAgyUnknownConversation(t *testing.T) {
	for name, change := range map[string]func(*scriptedAgent){
		"refused": func(a *scriptedAgent) {
			a.refuse["session/resume"] = &rpcError{Code: -32603, Message: "Failed to read session; load it with session/load"}
		},
		"another one": func(a *scriptedAgent) { a.other = "new-session" },
		"no resume":   func(a *scriptedAgent) { a.caps["sessionCapabilities"] = object{"load": object{}} },
	} {
		t.Run(name, func(t *testing.T) {
			a := agyAgent()
			change(a)
			s := agy(t, a, AgyOptions{})
			saved := launch()
			saved.SessionID = "gone"
			refused(t, s.Start(timeout(t, patience), saved), chattransport.ErrRefused)
			refused(t, s.Send(timeout(t, patience), chattransport.Turn{ID: "t1", Text: "x"}, chattransport.Delivery{}), chattransport.ErrNotRunning)
			if got := a.methods(); slices.Contains(got, "session/new") || slices.Contains(got, "session/load") {
				t.Fatalf("Marshal sent %q", got)
			}
		})
	}
}

func TestAgyRefusalEndsTheTurn(t *testing.T) {
	a := agyAgent()
	s := agy(t, a, AgyOptions{})
	ctx := timeout(t, patience)
	if err := s.Start(ctx, launch()); err != nil {
		t.Fatal(err)
	}
	expect(t, s, " session", " facts")
	asked := func(id string) chattransport.PermissionAsk {
		t.Helper()
		send(t, s, id)
		a.Ask("c" + id)
		return askOf(t, s, id+" tool_use c"+id+" Bash make check", id+" ask c"+id+" Bash make check")
	}
	decide := func(ask chattransport.PermissionAsk, allow bool) {
		t.Helper()
		if err := s.Decide(ctx, ask, chattransport.Decision{Allow: allow}); err != nil {
			t.Fatal(err)
		}
	}

	decide(asked("t1"), false)
	a.Finish()
	said := next(t, s)
	if e := said.Event; e == nil || e.Kind != chattransport.EventText || e.Text != "You refused; the turn ended." || e.IsError || e.MessageID == "" || said.Turn != "t1" {
		t.Fatalf("%+v", said)
	}
	if o := expect(t, s, "t1 result"); o.Event.IsError {
		t.Fatal("a refusal is not a failure of the turn")
	}

	// The next turn has nothing to do with it.
	send(t, s, "t2")
	a.Finish()
	expect(t, s, "t2 result")

	decide(asked("t3"), true)
	a.Finish()
	expect(t, s, "t3 result")

	// agy says something after all.
	decide(asked("t4"), false)
	a.current().update(a.chunk("Then not."))
	a.Finish()
	expect(t, s, "t4 text_delta m1 Then not.", "t4 text m1 Then not.", "t4 result")

	// The owner stopped the turn, which is what the result says.
	decide(asked("t5"), false)
	if err := s.Interrupt(ctx, "t5"); err != nil {
		t.Fatal(err)
	}
	a.current().finish(object{"stopReason": "cancelled"})
	expect(t, s, "t5 result interrupted (error)")
}

// Another agent goes on by itself after a no.
func TestRefusalLineIsOnlyForAgentsThatNeedIt(t *testing.T) {
	a := newAgent(canNone)
	s := start(t, a)
	send(t, s, "t1")
	a.Ask("c1")
	ask := askOf(t, s, " session", "t1 tool_use c1 Bash make check", "t1 ask c1 Bash make check")
	if err := s.Decide(timeout(t, patience), ask, chattransport.Decision{}); err != nil {
		t.Fatal(err)
	}
	a.Finish()
	expect(t, s, "t1 result")
}

func TestAgyNames(t *testing.T) {
	pick := func(model, level string) []chattransport.Choice {
		out := []chattransport.Choice{{Option: chattransport.OptionModel, Value: model}}
		if level != "" {
			out = append(out, chattransport.Choice{Option: chattransport.OptionLevel, Value: level})
		}
		return out
	}
	for name, want := range map[string][]chattransport.Choice{
		"":                             nil,
		"gemini-4-neon-high":           pick("gemini-4-neon", "high"),
		"gemini-4-neon-xhigh":          pick("gemini-4-neon", "xhigh"),
		"gemini-4-neon":                pick("gemini-4-neon", ""),
		"gemini-pro-orchestrator-neon": pick("gemini-pro-orchestrator-neon", ""),
	} {
		if got := AgyChoices(name); !slices.Equal(got, want) {
			t.Errorf("%q: %v", name, got)
		}
	}
	if got := AgyToolName("standin", "echo_word"); got != "mcp_standin_echo_word" {
		t.Error(got)
	}
	all := AgyNotReported(chattransport.Facts{})
	for _, part := range []string{"the limits of the account, the account, the name of its plan", "tool servers", "to-do list", "thinking text", "going back"} {
		if !strings.Contains(all, part) {
			t.Errorf("%q does not say %q", all, part)
		}
	}
	some := AgyNotReported(chattransport.Facts{Account: "a…@b", Plan: "Gold", Steps: []chattransport.Step{}, Servers: []chattransport.ToolServer{}})
	if want := "agy does not report the limits of the account. It does not always send its thinking text, and it does not offer going back to an earlier message."; some != want {
		t.Errorf("%q", some)
	}
}

// The version is asked once. The greeting names it at every start anyway.
func TestAgyVersionIsAskedOnce(t *testing.T) {
	a := agyAgent()
	runner := &countingRunner{scriptedAgent: a}
	s := agy(t, runner, AgyOptions{})
	if err := s.Start(timeout(t, patience), launch()); err != nil {
		t.Fatal(err)
	}
	if err := s.Resume(timeout(t, patience), chattransport.SessionRef{ID: "saved"}); err != nil {
		t.Fatal(err)
	}
	if n := runner.asked.Load(); n != 1 {
		t.Fatalf("asked %d times", n)
	}
}

type countingRunner struct {
	*scriptedAgent
	asked atomic.Int32
}

func (r *countingRunner) Output(ctx context.Context, binary string, args ...string) ([]byte, error) {
	r.asked.Add(1)
	return r.scriptedAgent.Output(ctx, binary, args...)
}
