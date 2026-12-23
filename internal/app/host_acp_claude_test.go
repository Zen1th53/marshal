package app

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/acp"
	"github.com/Zen1th53/marshal/internal/chattransport/acp/acptest"
	"github.com/Zen1th53/marshal/internal/chattransport/sessiontest"
	"github.com/Zen1th53/marshal/internal/hostlog"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// claudeBench has the stand-in for Claude Code's adapter, and a scripted driver
// for Marshal's own connection.
type claudeBench struct {
	t      *testing.T
	host   *servedHost
	agent  *acptest.Runner
	direct *sessiontest.Provider
	server string // the name of Marshal's tools in the launch

	signedOut bool // the adapter opens a session and reports that nobody is signed in
	env       []string
}

// Start is the runner of the stand-in, which also keeps the environment.
func (b *claudeBench) Start(ctx context.Context, binary, dir string, args, env []string) (chattransport.Process, error) {
	b.env = slices.Clone(env)
	p, err := b.agent.Start(ctx, binary, dir, args, env)
	if err != nil || !b.signedOut {
		return p, err
	}
	in, out := io.Pipe()
	go func() {
		for lines := bufio.NewScanner(p.Stdout()); lines.Scan(); {
			_, _ = io.WriteString(out, strings.Replace(lines.Text(), `"state":"authenticated"`, `"state":"unauthenticated"`, 1)+"\n")
		}
		_ = out.Close()
	}()
	return signedOutProcess{p, in}, nil
}

func (b *claudeBench) Output(ctx context.Context, binary string, args ...string) ([]byte, error) {
	return b.agent.Output(ctx, binary, args...)
}

type signedOutProcess struct {
	chattransport.Process
	out io.Reader
}

func (p signedOutProcess) Stdout() io.Reader { return p.out }

type standInAdapters struct {
	problem string
	blamed  *int // how often the version was called bad
}

func (standInAdapters) Wanted(string) bool { return true }

func (a standInAdapters) Adapter(context.Context, string, ACPAdapterWish) (*ACPAdapter, error) {
	if a.problem != "" {
		return nil, &ACPAdapterProblem{Line: a.problem}
	}
	return &ACPAdapter{Version: "0.119.2", Binary: "/bin/node", Command: []string{"index.js"}, Failed: func(error) string {
		if a.blamed != nil {
			*a.blamed++
		}
		return ""
	}}, nil
}

func newClaudeBench(t *testing.T, scenario string, chosen func() (on, set bool)) *claudeBench {
	t.Helper()
	hostTestHome(t)
	t.Setenv("XDG_CACHE_HOME", "") // Claude's limits are recorded below HOME
	s, err := acptest.Named(scenario)
	if err != nil {
		t.Fatal(err)
	}
	b := &claudeBench{t: t, agent: &acptest.Runner{Face: acptest.Claude, Scenarios: []acptest.Scenario{s}}, direct: sessiontest.NewProvider(allAbilities)}
	t.Cleanup(SetHostDriverForTest(func(string) chattransport.DriverFactory {
		return func(o chattransport.DriverOptions) (chattransport.SessionDriver, error) {
			return b.direct.Driver(o), nil
		}
	}))
	before, had := hostBridges["claude"]
	t.Cleanup(func() {
		if delete(hostBridges, "claude"); had {
			hostBridges["claude"] = before
		}
	})
	t.Cleanup(SetACPAdapters(SwitchClaudeOverACP(standInAdapters{}, chosen)))
	real := hostBridges["claude"].convert
	registerHostBridge("claude", hostBridge{anyVersion: hostBridges["claude"].anyVersion, convert: func(l HostLaunch) (bridgedLaunch, error) {
		made, err := real(l)
		b.server = l.server
		if scenario == "own-tool" {
			// The server has another name in each launch.
			b.agent.Scenarios[0].Turns[0].Steps[0].Tool.Server = l.server
		}
		if open := made.Open; open != nil {
			made.Open = func(o chattransport.DriverOptions) (chattransport.SessionDriver, error) {
				o.Runner = b
				return open(o)
			}
		}
		return made, err
	}})
	b.host = serveTestHost(t, diffTestRepo(t))
	return b
}

func switchedOn() (on, set bool) { return true, true }

// next lets the processes after the first one follow another scenario.
func (b *claudeBench) next(scenario string) {
	b.t.Helper()
	s, err := acptest.Named(scenario)
	if err != nil {
		b.t.Fatal(err)
	}
	b.agent.Scenarios = append(b.agent.Scenarios, s)
}

func (b *claudeBench) chat(l HostLaunch) *hostChat {
	b.t.Helper()
	l.ID, l.Role, l.Provider, l.Binary = "own", HostRoleSession, "claude", "/bin/claude"
	session, err := b.host.Sessions().Launch(b.t.Context(), l)
	if err != nil {
		b.t.Fatal(err)
	}
	return &hostChat{HostSession: session, t: b.t, host: b.host}
}

func (c *hostChat) answers(ask HostAsk, yes bool, words string) {
	c.t.Helper()
	if err := c.Decide(c.host.owner, HostAnswer{ID: ask.Decision.ID, Allow: yes, Message: words}); err != nil {
		c.t.Fatal(err)
	}
}

func (b *claudeBench) wrote(kind string) (out []string) {
	for _, e := range b.agent.Journal() {
		if e.Kind == kind {
			out = append(out, string(e.Data))
		}
	}
	return out
}

func (b *claudeBench) turns(n int) []string {
	b.t.Helper()
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if turns := b.wrote("turn"); len(turns) >= n {
			return turns
		} else if time.Now().After(end) {
			b.t.Fatalf("%d turns began, want %d", len(turns), n)
		}
	}
}

// The adapter is used from the start, until the owner turns it off.
func TestClaudeOverACPUnlessTurnedOff(t *testing.T) {
	for name, c := range map[string]struct {
		on, set bool
		over    string
	}{"nobody chose": {over: "ACP 0.119.2"}, "off": {set: true, over: connectionDirect}, "on": {on: true, set: true, over: "ACP 0.119.2"}} {
		t.Run(name, func(t *testing.T) {
			b := newClaudeBench(t, "plain", func() (bool, bool) { return c.on, c.set })
			chat := b.chat(HostLaunch{})
			if got := chat.State().Conversation.Connection; got != c.over {
				t.Errorf("the connection is %q, want %q", got, c.over)
			}
			if adapter, direct := len(b.wrote("start")), len(b.direct.Launches()); adapter+direct != 1 || adapter == 1 != (c.over != connectionDirect) {
				t.Errorf("the adapter started %d times, Marshal's own connection %d times", adapter, direct)
			}
			if text := chat.transcriptText(); strings.Contains(text, "own connection") {
				t.Errorf("the owner reads about it: %s", text)
			}
		})
	}
}

// Without an adapter the conversation goes on over Marshal's own connection, and
// the owner reads why.
func TestClaudeFallsBackByItself(t *testing.T) {
	const why = "Claude Code is running on Marshal's own connection: this machine has no Node.js."
	b := newClaudeBench(t, "plain", func() (bool, bool) { return false, false })
	t.Cleanup(SetACPAdapters(claudeACPSwitch{standInAdapters{problem: why}, func() (bool, bool) { return false, false }}))
	chat := b.chat(HostLaunch{})
	if got := chat.State().Conversation.Connection; got != connectionDirect || !strings.Contains(chat.transcriptText(), why) {
		t.Errorf("the connection is %q, and the owner reads: %s", got, chat.transcriptText())
	}
}

// What Claude Code itself refuses says nothing about the version of the adapter.
func TestClaudeRefusalDoesNotBlameTheAdapter(t *testing.T) {
	blamed := 0
	b := newClaudeBench(t, "good-then-crash", switchedOn)
	b.next("session-gone")
	t.Cleanup(SetACPAdapters(claudeACPSwitch{standInAdapters{blamed: &blamed}, switchedOn}))
	chat := b.chat(HostLaunch{})
	chat.say("one")
	b.turns(1)
	chat.idle()
	chat.say("two")
	chat.until("the message is uncertain", func() bool { return chat.receipt("two") == hostlog.MessageUncertain })
	if err := chat.Arrived(t.Context(), "two"); err != nil {
		t.Fatal(err)
	}
	chat.say("three")
	chat.until("the message goes out", func() bool { return len(b.direct.Received()) == 1 })
	if blamed != 0 {
		t.Error("a session that Claude Code does not have made the version bad")
	}
	refused := func(err error) bool { return hostBridges["claude"].anyVersion(fmt.Errorf("start: %w", err)) }
	if !refused(chattransport.ErrNotOffered) || !refused(acp.ErrSessionGone) || refused(errors.New("the adapter ended")) {
		t.Error("the wrong refusals are kept from the version")
	}
}

func TestClaudeSwitchLeavesOthersAlone(t *testing.T) {
	s := claudeACPSwitch{standInAdapters{}, func() (bool, bool) { return false, true }}
	if s.Wanted("claude") || !s.Wanted("codex") {
		t.Errorf("claude %v, codex %v", s.Wanted("claude"), s.Wanted("codex"))
	}
}

// The adapter runs the owner's own Claude Code, without the services of the
// account, in the mode that asks and not in Fable.
func TestClaudeLaunchOverACP(t *testing.T) {
	b := newClaudeBench(t, "model-not-named", switchedOn)
	chat := b.chat(HostLaunch{Env: []string{"HOME=/home/x", "CLAUDE_CODE_EXECUTABLE=/other", "ENABLE_CLAUDEAI_MCP_SERVERS=true"}})
	chat.say("one")
	turn := b.turns(1)[0]
	for _, want := range []string{`"mode":"default"`, `"model":"opus"`} {
		if !strings.Contains(turn, want) {
			t.Errorf("%s is not in %s", want, turn)
		}
	}
	start := b.wrote("start")[0]
	for _, want := range []string{`"CLAUDE_CODE_EXECUTABLE":"/bin/claude"`, `"ENABLE_CLAUDEAI_MCP_SERVERS":"false"`} {
		if !strings.Contains(start, want) {
			t.Errorf("%s is not in %s", want, start)
		}
	}
	var opened struct {
		Meta struct {
			Claude struct {
				Options struct {
					Strict   bool `json:"strictMcpConfig"`
					Settings struct {
						Permissions struct {
							Deny []string `json:"deny"`
						} `json:"permissions"`
					} `json:"settings"`
				} `json:"options"`
			} `json:"claudeCode"`
		} `json:"_meta"`
	}
	if err := json.Unmarshal(b.agent.Params("session/new")[0], &opened); err != nil {
		t.Fatal(err)
	}
	options := opened.Meta.Claude.Options
	if want := append(marshal.ClaudeRootDenyRules(), marshal.ClaudeOperatorDenyRules()...); options.Strict || len(want) == 0 || !slices.Equal(options.Settings.Permissions.Deny, want) {
		t.Errorf("the servers of the project and the owner stay out: %v; forbidden: %q", options.Strict, options.Settings.Permissions.Deny)
	}
	if n := len(b.agent.Params("authenticate")); n != 0 {
		t.Error("Marshal signs in by itself")
	}
	chat.idle()
}

func TestClaudeModelOverACP(t *testing.T) {
	for name, l := range map[string]HostLaunch{"saved": {Model: "fable"}, "an option": {Args: []string{"--model", "fable"}}, "joined": {Args: []string{"--model=fable"}}} {
		t.Run(name, func(t *testing.T) {
			b := newClaudeBench(t, "settings", switchedOn)
			chat := b.chat(l)
			chat.say("one")
			if turn := b.turns(1)[0]; !strings.Contains(turn, `"model":"fable"`) {
				t.Errorf("the owner named Fable: %s", turn)
			}
			chat.idle()
		})
	}
}

// What the owner chooses in the conversation holds in the next process too.
func TestClaudeChoiceOfTheOwnerHoldsOverACP(t *testing.T) {
	b := newClaudeBench(t, "crash-before-text", switchedOn)
	b.next("settings")
	chat := b.chat(HostLaunch{})
	if err := chattransport.Configure(t.Context(), chat.Driver(), chattransport.Choice{Option: chattransport.OptionModel, Value: "fable"}); err != nil {
		t.Fatal(err)
	}
	chat.say("one")
	b.turns(1)
	chat.until("the process ends", func() bool { return !chat.State().Running })
	if n := len(b.wrote("turn")); n != 1 {
		t.Errorf("the cut message went out %d times", n)
	}
	if err := chat.Arrived(t.Context(), "one"); err != nil {
		t.Fatal(err)
	}
	chat.say("two")
	if turn := b.turns(2)[1]; !strings.Contains(turn, `"model":"fable"`) || !strings.Contains(turn, `"mode":"default"`) {
		t.Errorf("after the crash: %s", turn)
	}
	chat.idle()
}

// A request is a card. Neither time nor another message answers it, and the
// owner's words with a No arrive with the next message, once.
func TestClaudePermissionOverACPIsTheOwners(t *testing.T) {
	b := newClaudeBench(t, "permission", switchedOn)
	chat := b.chat(HostLaunch{})
	chat.say("one")
	ask := chat.ask()
	chat.say("while-it-waits")
	time.Sleep(300 * time.Millisecond)
	if ran := b.wrote("tool"); len(ran) != 0 || len(chat.Asks()) != 1 {
		t.Fatalf("without the owner: ran %q, cards %d", ran, len(chat.Asks()))
	}
	if err := chat.Decide(t.Context(), HostAnswer{ID: ask.Decision.ID, Allow: true}); err == nil {
		t.Fatal("somebody else than the owner answered")
	}
	chat.answers(ask, false, "use the other target")
	turns := b.turns(2)
	if ran := b.wrote("tool"); len(ran) != 1 || !strings.Contains(ran[0], `"ran":false`) {
		t.Errorf("after the No: %q", ran)
	}
	if n := strings.Count(strings.Join(b.agentPrompts(), "\n"), "use the other target"); n != 1 || !strings.Contains(turns[1], "use the other target") {
		t.Errorf("the owner's words came %d times: %s", n, turns[1])
	}
	chat.answers(chat.ask(), true, "")
	chat.idle()
	if ran := b.wrote("tool"); len(ran) != 2 || !strings.Contains(ran[1], `"ran":true`) || !strings.Contains(ran[1], `"allow-once"`) {
		t.Errorf("after the Yes: %q", ran)
	}
}

func (b *claudeBench) agentPrompts() (out []string) {
	for _, p := range b.agent.Params("session/prompt") {
		out = append(out, string(p))
	}
	return out
}

// Marshal's own tools reach the chat and need no card. The same name on another
// server needs one.
func TestClaudeOwnToolsOverACP(t *testing.T) {
	for name, tools := range map[string][]string{"Marshal's own": {"project_status"}, "not one of them": {"other"}} {
		t.Run(name, func(t *testing.T) {
			b := newClaudeBench(t, "own-tool", switchedOn)
			chat := b.chat(HostLaunch{Tools: &HostOwnTools{Command: "/bin/marshal", Args: []string{"mcp"}, Names: tools}})
			chat.say("one")
			if tools[0] == "other" {
				chat.answers(chat.ask(), false, "")
			}
			chat.idle()
			b.turns(1)
			chat.until("the tool is settled", func() bool { return len(b.wrote("tool")) == 1 })
			if ran := b.wrote("tool")[0]; strings.Contains(ran, `"ran":true`) != (tools[0] != "other") {
				t.Errorf("the tool: %s", ran)
			}
			if sent := string(b.agent.Params("session/new")[0]); !strings.Contains(sent, `"command":"/bin/marshal"`) || !strings.Contains(sent, `"name":"`+b.server+`"`) {
				t.Errorf("the session has no server of Marshal: %s", sent)
			}
		})
	}
}

// Stop ends the turn and takes its card away; nothing runs afterwards.
func TestClaudeStopOverACP(t *testing.T) {
	b := newClaudeBench(t, "permission", switchedOn)
	chat := b.chat(HostLaunch{})
	chat.say("one")
	ask := chat.ask()
	if err := chat.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	chat.idle()
	if err := chat.Decide(b.host.owner, HostAnswer{ID: ask.Decision.ID, Allow: true}); err == nil || len(chat.Asks()) != 0 {
		t.Errorf("a Yes after Stop was taken: %v", err)
	}
	if ran := strings.Join(b.wrote("tool"), "\n"); strings.Contains(ran, `"ran":true`) {
		t.Errorf("ran after Stop: %s", ran)
	}
	if len(b.agent.Params("session/cancel")) == 0 {
		t.Error("Claude Code was not told to stop")
	}
}

func TestClaudeSettingsForACP(t *testing.T) {
	convert := func(l HostLaunch) (bridgedLaunch, error) {
		l.Role, l.Binary, l.server = HostRoleSession, "/bin/claude", "marshal"
		return claudeOverACP(l)
	}
	for option, l := range map[string]HostLaunch{
		"the option --chrome": {Args: []string{"--chrome"}}, "the option --mcp-config": {Args: []string{"--mcp-config", "{}"}},
		"the option --dangerously-skip-permissions": {Args: []string{"--dangerously-skip-permissions"}},
		"the permission mode bypassPermissions":     {Args: []string{"--permission-mode", "bypassPermissions"}},
		"the permission mode auto":                  {Args: []string{"--permission-mode=auto"}},
		"a message in the launch options":           {Args: []string{"hello"}},
		"the launch setting chrome=on":              {Settings: []string{"chrome=on"}},
		"has no value":                              {Args: []string{"--model"}},
	} {
		if _, err := convert(l); err == nil || !strings.Contains(err.Error(), option) {
			t.Errorf("%q: %v", option, err)
		}
	}
	made, err := convert(HostLaunch{Args: []string{"--strict-mcp-config", "--effort", "high", "--permission-mode", "plan", "--add-dir", "/more", "--append-system-prompt", "Plan first."},
		Tools: &HostOwnTools{Names: []string{"plan"}}})
	if err != nil {
		t.Fatal(err)
	}
	if want := []chattransport.Choice{{Option: chattransport.OptionLevel, Value: "high"}}; !slices.Equal(made.Choices, want) {
		t.Errorf("choices: %v", made.Choices)
	}
	if !slices.Equal(made.OwnTools, []string{"mcp__marshal__plan"}) {
		t.Errorf("own tools: %q", made.OwnTools)
	}
	o := acp.ClaudeOptions{Instructions: "First."}
	if err := claudeArgsOverACP(&o, []string{"--permission-mode", "plan", "--add-dir=/more", "--append-system-prompt", "Second."}); err != nil {
		t.Fatal(err)
	}
	if o.OnlyMCPServers {
		t.Error("nobody asked to leave the other servers out")
	}
	if err := claudeArgsOverACP(&o, []string{"--strict-mcp-config"}); err != nil || !o.OnlyMCPServers {
		t.Errorf("--strict-mcp-config is lost: %v", err)
	}
	if o.Mode != "plan" || !slices.Equal(o.Folders, []string{"/more"}) || o.Instructions != "First.\n\nSecond." {
		t.Errorf("the options became %+v", o)
	}

	// The readable thinking is as on Marshal's own connection.
	hostTestHome(t)
	const readable = "CLAUDE_CODE_THINKING_DISPLAY=summarized"
	if made, _ := convert(HostLaunch{}); !slices.Contains(made.Env, readable) {
		t.Errorf("the environment: %q", made.Env)
	}
	if made, _ := convert(HostLaunch{Env: []string{"CLAUDE_CODE_THINKING_DISPLAY=omitted"}}); slices.Contains(made.Env, readable) {
		t.Errorf("the owner's own choice is changed: %q", made.Env)
	}
}

// The Marshal's own chat may run no command. What takes the tools away over the
// adapter is not proved, so that chat does not go there.
func TestMarshalsOwnChatStaysOffACP(t *testing.T) {
	if _, err := claudeOverACP(HostLaunch{Role: HostRoleMarshal, Provider: "claude"}); err == nil {
		t.Error("the Marshal's own chat would use the adapter")
	}
	for key, cell := range hostCells {
		if key.provider == "claude" && key.role != HostRoleSession && cell.bridge {
			t.Errorf("%+v has a bridge", key)
		}
	}
}

// A message whose turn was cut may have arrived, so it does not go out again by
// itself, and nothing passes it.
func TestClaudeCrashOverACPIsUncertain(t *testing.T) {
	for _, name := range []string{"crash-before-text", "crash-in-text", "crash-before-end", "crash-while-asking"} {
		t.Run(name, func(t *testing.T) {
			b := newClaudeBench(t, name, switchedOn)
			b.next("plain")
			chat := b.chat(HostLaunch{})
			chat.say("one")
			chat.until("the message is uncertain", func() bool { return chat.receipt("one") == hostlog.MessageUncertain })
			chat.until("no card is open", func() bool { return len(chat.Asks()) == 0 })
			chat.say("two")
			time.Sleep(100 * time.Millisecond)
			if turns := b.wrote("turn"); len(turns) != 1 {
				t.Errorf("turns: %q", turns)
			}
			if err := chat.Arrived(t.Context(), "one"); err != nil {
				t.Fatal(err)
			}
			b.turns(2)
			chat.idle()
			if n := len(b.agent.Params("session/resume")); n != 1 || len(b.wrote("turn")) != 2 {
				t.Errorf("continued %d times, turns %q", n, b.wrote("turn"))
			}
		})
	}
}

// Messages wait for the end of a limit that has one.
func TestClaudeLimitOverACPHoldsTheQueue(t *testing.T) {
	b := newClaudeBench(t, "limit-reached", switchedOn)
	clock := &limitClock{now: time.Now(), tick: make(chan struct{})}
	clock.use(b.host)
	chat := b.chat(HostLaunch{})
	chat.say("one")
	limit := func() *HostLimit { return b.host.Sessions().limit("own") }
	chat.until("the limit", func() bool { return limit() != nil })
	until := limit().Until
	if left := time.Until(until); left < 20*time.Second || left > 46*time.Second {
		t.Errorf("it waits %s", left)
	}
	chat.say("two")
	time.Sleep(100 * time.Millisecond)
	if n := len(b.wrote("turn")); n != 1 {
		t.Fatalf("%d messages went out during the wait", n)
	}
	clock.wakeAt(until.Add(hostLimitSpare))
	b.turns(2)
	chat.idle()
}

func TestClaudeLimitWithoutATimeOverACP(t *testing.T) {
	b := newClaudeBench(t, "limit-without-time", switchedOn)
	chat := b.chat(HostLaunch{})
	chat.say("one")
	b.turns(1)
	chat.idle()
	if limit := b.host.Sessions().limit("own"); limit != nil && !limit.Until.IsZero() {
		t.Errorf("an invented time: %+v", limit)
	}
}

// Without a sign-in the owner has to sign in. Marshal's own connection is no way
// round it.
func TestClaudeSignedOutOverACP(t *testing.T) {
	for name, scenario := range map[string]string{"no session": "signed-out", "a session that answers nothing": "plain"} {
		t.Run(name, func(t *testing.T) {
			b := newClaudeBench(t, scenario, switchedOn)
			b.next("plain")
			b.signedOut = scenario == "plain"
			b.staysSignedOut()
			b.signedOut = false
			b.next("plain")
			if got := b.chat(HostLaunch{}).State().Conversation.Connection; got != "ACP 0.119.2" {
				t.Errorf("after the sign-in: %q", got)
			}
		})
	}
}

func (b *claudeBench) staysSignedOut() {
	b.t.Helper()
	l := HostLaunch{ID: "own", Role: HostRoleSession, Provider: "claude", Binary: "/bin/claude"}
	if _, err := b.host.Sessions().Launch(b.t.Context(), l); !errors.Is(err, acp.ErrSignIn) || len(b.direct.Launches()) != 0 {
		b.t.Errorf("%v; Marshal's own connection started %d times", err, len(b.direct.Launches()))
	}
}

// A conversation that is opened with a click names no program and no
// environment. The adapter still gets the installed Claude Code, and all that
// Claude Code needs to find its sign-in.
func TestClaudeOverACPFromAClick(t *testing.T) {
	b := newClaudeBench(t, "plain", switchedOn)
	bin := t.TempDir()
	program := filepath.Join(bin, "claude")
	if err := os.WriteFile(program, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	path := bin + string(os.PathListSeparator) + os.Getenv("PATH")
	t.Setenv("PATH", path)
	if _, err := b.host.Sessions().Launch(t.Context(), HostLaunch{ID: "own", Role: HostRoleSession, Provider: "claude"}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"HOME=" + os.Getenv("HOME"), "PATH=" + path, "CLAUDE_CODE_EXECUTABLE=" + program} {
		if !slices.Contains(b.env, want) {
			t.Errorf("the adapter does not get %s", want)
		}
	}
	if _, err := claudeOverACP(HostLaunch{Role: HostRoleSession}); err == nil {
		t.Error("without a program the adapter would use one of its own")
	}
}

// When Claude Code no longer knows the session, the conversation goes on with
// what Marshal kept of it, and the owner reads why the connection changed.
func TestClaudeLostSessionOverACP(t *testing.T) {
	b := newClaudeBench(t, "good-then-crash", switchedOn)
	b.next("session-gone")
	chat := b.chat(HostLaunch{})
	chat.say("one")
	b.turns(1)
	chat.idle()
	chat.say("two")
	chat.until("the message is uncertain", func() bool { return chat.receipt("two") == hostlog.MessageUncertain })
	if err := chat.Arrived(t.Context(), "two"); err != nil {
		t.Fatal(err)
	}
	chat.say("three")
	chat.until("the message goes out", func() bool { return len(b.direct.Received()) == 1 })
	got := b.direct.Received()[0].Text
	if !strings.Contains(got, "text of one") || !strings.Contains(got, "text of three") {
		t.Errorf("the next session was told: %s", got)
	}
	if text := chat.transcriptText(); !strings.Contains(text, "own connection") {
		t.Errorf("the owner does not read why: %s", text)
	}
}
