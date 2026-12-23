package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/acp"
	"github.com/Zen1th53/marshal/internal/chattransport/acp/acptest"
	"github.com/Zen1th53/marshal/internal/chattransport/sessiontest"
	"github.com/Zen1th53/marshal/internal/hostlog"
)

// codexBench opens conversations with Codex through the real converter. The
// adapter is the stand-in, and Marshal's own connection a scripted provider.
type codexBench struct {
	t      *testing.T
	agent  *acptest.Runner
	direct *sessiontest.Provider
	home   string // Codex's

	mu     sync.Mutex
	asked  []string // the providers for which an adapter was wanted
	failed int
	deaf   bool // the adapter does not read INITIAL_AGENT_MODE
}

func newCodexBench(t *testing.T, scenarios ...string) *codexBench {
	t.Helper()
	b := &codexBench{t: t, agent: &acptest.Runner{Face: acptest.Codex}, direct: sessiontest.NewProvider(allAbilities)}
	for _, name := range scenarios {
		s, err := acptest.Named(name)
		if err != nil {
			t.Fatal(err)
		}
		b.agent.Scenarios = append(b.agent.Scenarios, s)
	}
	hostTestHome(t)
	b.home = filepath.Join(t.TempDir(), "codex-1")
	if err := os.Mkdir(b.home, 0o700); err != nil {
		t.Fatal(err)
	}
	b.own("sandbox_mode = 'workspace-write'\napproval_policy = 'on-request'\n")
	t.Setenv("MARSHAL_CODEX_TRUST_PROFILE", "")
	t.Setenv("CODEX_HOME", b.home)
	t.Cleanup(SetHostDriverForTest(func(string) chattransport.DriverFactory {
		return func(o chattransport.DriverOptions) (chattransport.SessionDriver, error) {
			return &hostChatDriver{Driver: b.direct.Driver(o), script: b.direct, sent: map[string][]chattransport.Attachment{}}, nil
		}
	}))
	t.Cleanup(SetACPAdapters(SwitchCodexOverACP(b, nil)))
	before, ok := hostBridges["codex"]
	if !ok {
		t.Fatal("Codex has no converter")
	}
	t.Cleanup(func() { hostBridges["codex"] = before })
	registerHostBridge("codex", hostBridge{sharesSessions: before.sharesSessions, anyVersion: before.anyVersion, convert: func(l HostLaunch) (bridgedLaunch, error) {
		made, err := codexOverACP(l)
		open := made.Open
		made.Open = func(o chattransport.DriverOptions) (chattransport.SessionDriver, error) {
			o.Runner = b
			return open(o)
		}
		return made, err
	}})
	return b
}

// own writes the owner's own configuration of Codex.
func (b *codexBench) own(config string) {
	b.t.Helper()
	if err := os.WriteFile(filepath.Join(b.home, "config.toml"), []byte(config), 0o600); err != nil {
		b.t.Fatal(err)
	}
}

func (b *codexBench) Output(ctx context.Context, binary string, args ...string) ([]byte, error) {
	return b.agent.Output(ctx, binary, args...)
}

func (b *codexBench) Start(ctx context.Context, binary, dir string, args, env []string) (chattransport.Process, error) {
	if b.deaf {
		env = slices.DeleteFunc(slices.Clone(env), func(v string) bool { return strings.HasPrefix(v, "INITIAL_AGENT_MODE=") })
	}
	return b.agent.Start(ctx, binary, dir, args, env)
}

func (b *codexBench) Wanted(string) bool { return true }

func (b *codexBench) Adapter(_ context.Context, provider string, wish ACPAdapterWish) (*ACPAdapter, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.asked = append(b.asked, provider)
	return &ACPAdapter{Version: "2.17.0", Binary: "/bin/node", Command: []string{"index.js"}, Env: []string{"CODEX_PATH=" + wish.CLI},
		Failed: func(error) string { b.mu.Lock(); defer b.mu.Unlock(); b.failed++; return "" }}, nil
}

func (b *codexBench) launch(h *servedHost, l HostLaunch) (*carriedChat, error) {
	l.Provider, l.Binary = "codex", "/bin/codex"
	if l.Role == "" {
		l.Role = HostRoleSession
	}
	session, err := h.Sessions().Launch(b.t.Context(), l)
	if err != nil {
		return nil, err
	}
	return &carriedChat{hostChat: &hostChat{HostSession: session, t: b.t, host: h, driver: &hostChatDriver{script: b.direct}}}, nil
}

func (b *codexBench) chat(h *servedHost, l HostLaunch) *carriedChat {
	b.t.Helper()
	c, err := b.launch(h, l)
	if err != nil {
		b.t.Fatal(err)
	}
	return c
}

func (b *codexBench) newChat() *carriedChat {
	b.t.Helper()
	return b.chat(serveTestHost(b.t, diffTestRepo(b.t)), HostLaunch{ID: "own"})
}

// wrote are the stand-in's notes of one kind.
func (b *codexBench) wrote(kind string) (out []string) {
	for _, e := range b.agent.Journal() {
		if e.Kind == kind {
			out = append(out, string(e.Data))
		}
	}
	return out
}

func (c *carriedChat) ends(id string) {
	c.t.Helper()
	c.until("the end of "+id, func() bool {
		state := c.receipt(id)
		return state != "" && state != hostlog.MessageIntent && state != hostlog.MessageSending && !c.busy() && c.State().Turn == ""
	})
}

func (c *carriedChat) decides(yes bool, message string, answers ...chattransport.Answer) HostAsk {
	c.t.Helper()
	ask := c.ask()
	if err := c.Decide(c.host.owner, HostAnswer{ID: ask.Decision.ID, Allow: yes, Message: message, Answers: answers, Surface: "terminal"}); err != nil {
		c.t.Fatal(err)
	}
	return ask
}

// What the launch names is in force: the sandbox, the owner as the one who
// approves, the account's folder and the model with its level.
func TestCodexConversationOverTheAdapter(t *testing.T) {
	b := newCodexBench(t, "settings")
	h := serveTestHost(t, diffTestRepo(t))
	c := b.chat(h, HostLaunch{ID: "own", Model: "gpt-5.5", Args: []string{"-c", `model_reasoning_effort="high"`}})
	c.over("ACP 2.17.0")
	c.send("one", "which")
	c.ends("one")
	if text := c.transcriptText(); !strings.Contains(text, "model=gpt-5.5 level=high mode=workspace-write home=codex-1") {
		t.Errorf("the answer: %s", text)
	}
	start := b.wrote("start")
	if len(start) != 1 || !strings.Contains(start[0], "INITIAL_AGENT_MODE") || !strings.Contains(start[0], "/bin/codex") || !strings.Contains(start[0], `approvals_reviewer`) {
		t.Errorf("started with %s", start)
	}
	if len(b.direct.Launches()) != 0 {
		t.Error("Marshal's own connection was started too")
	}
	entry, _, err := h.Sessions().entry(t.Context(), c.State().Conversation)
	if err != nil || !*entry.Copy || *entry.Rewind {
		t.Errorf("copy %v, go back %v, %v", *entry.Copy, *entry.Rewind, err)
	}
	for _, choice := range []chattransport.Choice{{Option: chattransport.OptionModel, Value: "gpt-5.5-codex"}, {Option: chattransport.OptionLevel, Value: "low"}, {Option: chattransport.OptionMode, Value: "read-only"}} {
		if err := chattransport.Configure(t.Context(), c.Driver(), choice); err != nil {
			t.Fatalf("%+v: %v", choice, err)
		}
	}
	c.send("two", "which now")
	c.ends("two")
	if text := c.transcriptText(); !strings.Contains(text, "model=gpt-5.5-codex level=low mode=read-only") {
		t.Errorf("after the choices: %s", text)
	}
}

// A model that the account does not have costs a line and not the connection.
func TestCodexModelThatIsNotOffered(t *testing.T) {
	b := newCodexBench(t, "settings")
	c := b.chat(serveTestHost(t, diffTestRepo(t)), HostLaunch{ID: "own", Model: "gone"})
	c.over("ACP 2.17.0")
	c.send("one", "which")
	c.ends("one")
	if text := c.transcriptText(); !strings.Contains(text, "model=gpt-5.5-codex") || b.failed != 0 {
		t.Errorf("%d failures; %s", b.failed, text)
	}
}

// Codex over the adapter that does not leave approvals to the owner is closed,
// and Marshal's own connection says why it took over.
func TestCodexWithoutTheOwnerGoesDirect(t *testing.T) {
	var newest *codexBench
	why := func(c *carriedChat) {
		t.Helper()
		c.over("direct")
		c.until("the reason", func() bool { return strings.Contains(c.transcriptText(), acp.ErrNotOwnersMode.Error()) })
		if newest.failed != 0 {
			t.Error("the version of the adapter was blamed")
		}
	}
	b := newCodexBench(t, "mode-stuck")
	newest, b.deaf = b, true
	c := b.newChat()
	why(c)
	if len(b.direct.Launches()) != 1 || len(b.wrote("turn")) != 0 || len(b.wrote("end")) != 1 {
		t.Errorf("own connection %d, turns %d, adapters ended %d", len(b.direct.Launches()), len(b.wrote("turn")), len(b.wrote("end")))
	}

	b = newCodexBench(t, "crash-in-text", "mode-other-after-resume-codex")
	newest = b
	c = b.newChat()
	c.over("ACP 2.17.0")
	c.send("one", "question one")
	c.until("the end of the process", func() bool { return !c.State().Running })
	c.arrived("one")
	c.send("two", "question two")
	c.received("two")
	why(c)
	if got := b.direct.Received(); len(got) != 1 || !strings.Contains(got[0].Text, "question one") || !strings.Contains(got[0].Text, "question two") {
		t.Errorf("the provider was told %+v", got)
	}
	if len(b.wrote("turn")) != 1 || len(b.wrote("end")) != 2 {
		t.Errorf("turns %q, adapters ended %d", b.wrote("turn"), len(b.wrote("end")))
	}
}

// A launch that the table does not send over the adapter stays off it.
func TestCodexElsewhereHasNoAdapter(t *testing.T) {
	b := newCodexBench(t, "plain")
	h := serveTestHost(t, diffTestRepo(t))
	root := h.runtime.ProjectRoot()
	for name, l := range map[string]HostLaunch{
		"a worker":                      {Role: HostRoleWorker},
		"a Marshal without its sandbox": {Role: HostRoleMarshal},
	} {
		l.Provider, l.root, l.dir = "codex", root, root
		if _, err := codexOverACP(l); err == nil {
			t.Errorf("%s is carried over", name)
		}
	}
	for key, cell := range hostCells {
		want := key.role == HostRoleSession || key.role == HostRoleMarshal && codexMarshalOverACP && key.edition == hostEditionDefault
		if key.provider == "codex" && cell.bridge != want {
			t.Errorf("%+v: %v", key, cell.bridge)
		}
		if free := codexManualOverACP && key.role == HostRoleMarshal && key.edition == hostEditionDefault; key.provider == "codex" && cell.bridgeFree != free {
			t.Errorf("%+v, Manual: %v", key, cell.bridgeFree)
		}
	}
	if len(b.asked) != 0 || len(b.wrote("start")) != 0 {
		t.Errorf("asked for %q, started %q", b.asked, b.wrote("start"))
	}
}

func TestSwitchCodexOverACP(t *testing.T) {
	for _, c := range []struct{ on, set, want bool }{{false, false, codexOverACPByDefault}, {true, true, true}, {false, true, false}} {
		s := SwitchCodexOverACP(&codexBench{}, func() (bool, bool) { return c.on, c.set })
		if s.Wanted("codex") != c.want || !s.Wanted("claude") {
			t.Errorf("%+v: %v", c, s.Wanted("codex"))
		}
	}
	b := newCodexBench(t, "plain")
	defer SetACPAdapters(SwitchCodexOverACP(b, func() (bool, bool) { return false, true }))()
	b.newChat().over("direct")
	if len(b.asked) != 0 {
		t.Error("an adapter was looked for although the owner chose the other connection")
	}
}

// One card for each request, as the owner answers it.
func TestCodexCards(t *testing.T) {
	b := newCodexBench(t, "permission")
	c := b.newChat()
	c.send("one", "run it")
	c.decides(true, "")
	c.ends("one")
	c.send("two", "write it")
	ask := c.decides(false, "Not that file.")
	if !strings.Contains(string(ask.Seen.Ask.Input), "notes.md") {
		t.Errorf("the card of a file change: %s", ask.Seen.Ask.Input)
	}
	words := string(hostOpenAsk{session: c.HostSession, HostAsk: ask}.onWire().Summary)
	if first, changes, _ := strings.Cut(words, "\n"); !strings.Contains(first, "notes.md") || !strings.HasPrefix(changes, "+") {
		t.Errorf("the words on the card: %q", words)
	}
	c.ends("two")
	if ran := b.wrote("tool"); len(ran) != 2 || !strings.Contains(ran[0], `"ran":true`) || !strings.Contains(ran[1], `"ran":false`) {
		t.Errorf("ran: %q", ran)
	}
	if text := c.transcriptText(); strings.Count(text, "You refused this. Codex stopped there") != 1 {
		t.Errorf("the owner does not read why the turn is over: %s", text)
	}
	// The no ended the turn, so the words go with the next message, once.
	c.send("three", "go on")
	c.ends("three")
	c.send("four", "and on")
	c.ends("four")
	var told []string
	for _, p := range b.agent.Params("session/prompt") {
		told = append(told, string(p))
	}
	if len(told) != 4 || !strings.Contains(told[2], "Not that file.") || strings.Contains(told[3], "Not that file.") {
		t.Errorf("Codex was told %q", told)
	}
}

// Marshal answers for its own tools by their whole name, and for no other.
func TestCodexUsesMarshalsTools(t *testing.T) {
	for _, tool := range []string{"project_status", "project_status_all"} {
		b := newCodexBench(t)
		h := serveTestHost(t, diffTestRepo(t))
		server, err := h.Sessions().ownToolServer(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		s, err := acptest.Read([]byte(fmt.Sprintf(`{"turns":[{"steps":[{"tool":{"name":%q,"server":%q,"input":{},"output":"ok","ask":true}}]}]}`, tool, server)))
		if err != nil {
			t.Fatal(err)
		}
		b.agent.Scenarios = []acptest.Scenario{s}
		c := b.chat(h, HostLaunch{ID: "own", Tools: &HostOwnTools{Command: "/bin/marshal", Names: []string{"project_status"}}})
		c.over("ACP 2.17.0")
		if got := string(b.agent.Params("session/new")[0]); !strings.Contains(got, server) || !strings.Contains(got, "/bin/marshal") {
			t.Errorf("the session was asked for with %s", got)
		}
		c.send("one", "status")
		if tool != "project_status" {
			c.decides(false, "")
		}
		c.ends("one")
		if ran := b.wrote("tool"); len(ran) != 1 || strings.Contains(ran[0], `"ran":true`) != (tool == "project_status") {
			t.Errorf("%s: %q", tool, ran)
		}
	}
}

func TestCodexQuestionCard(t *testing.T) {
	b := newCodexBench(t, "question")
	c := b.newChat()
	for _, turn := range []struct {
		id, header, text string
		answer           []string
	}{{"one", "Database", "Which database?", []string{"Postgres"}}, {"two", "Checks", "Which checks?", []string{"none of these"}}} {
		c.send(turn.id, "ask me")
		q := c.ask().Seen.Questions
		if len(q) != 1 || q[0].Header != turn.header || q[0].Text != turn.text {
			t.Fatalf("the card has %+v", q)
		}
		c.decides(true, "", chattransport.Answer{Question: q[0].ID, Values: turn.answer})
		c.ends(turn.id)
	}
	if got := strings.Join(b.wrote("answer"), "\n"); !strings.Contains(got, `"choice":"Postgres"`) || !strings.Contains(got, `"choice_note":"none of these"`) {
		t.Errorf("Codex got %s", got)
	}
}

// Messages wait for the time that the limit names, and then go out by themselves.
func TestCodexLimitHoldsTheQueue(t *testing.T) {
	b := newCodexBench(t, "limit-reached")
	h := serveTestHost(t, diffTestRepo(t))
	clock := &limitClock{now: time.Now(), tick: make(chan struct{})}
	clock.use(h)
	c := b.chat(h, HostLaunch{ID: "own"})
	c.send("one", "question one")
	c.until("the limit", func() bool { return h.Sessions().limit("own") != nil })
	until := h.Sessions().limit("own").Until
	if left := time.Until(until); left < 20*time.Second || left > 46*time.Second {
		t.Errorf("it waits %s", left)
	}
	c.send("two", "question two")
	time.Sleep(50 * time.Millisecond)
	if n := len(b.agent.Params("session/prompt")); n != 1 {
		t.Fatalf("%d messages went out during the wait", n)
	}
	clock.wakeAt(until.Add(hostLimitSpare))
	c.ends("two")
	if n := len(b.agent.Params("session/prompt")); n != 2 {
		t.Errorf("%d messages went out", n)
	}

	b = newCodexBench(t, "limit-without-time")
	c = b.newChat()
	c.send("one", "question one")
	c.ends("one")
	if limit := c.host.Sessions().limit("own"); limit != nil && !limit.Until.IsZero() {
		t.Errorf("an invented time: %+v", limit)
	}
}

// After a crash the message is uncertain, and only the owner's word goes on.
func TestCodexCrashIsUncertain(t *testing.T) {
	for _, name := range []string{"crash-before-text", "crash-in-text", "crash-before-end", "crash-while-asking"} {
		t.Run(name, func(t *testing.T) {
			b := newCodexBench(t, name, "plain")
			c := b.newChat()
			c.send("one", "question one")
			c.until("the message is uncertain", func() bool { return c.receipt("one") == hostlog.MessageUncertain })
			c.until("no card is open", func() bool { return len(c.Asks()) == 0 })
			c.send("two", "question two")
			time.Sleep(50 * time.Millisecond)
			if turns := b.wrote("turn"); len(turns) != 1 {
				t.Errorf("turns: %q", turns)
			}
			c.arrived("one")
			c.ends("two")
			c.over("ACP 2.17.0")
			if got := b.agent.Params("session/resume"); len(got) != 1 || len(b.wrote("turn")) != 2 {
				t.Errorf("continued %d times, turns %q", len(got), b.wrote("turn"))
			}
		})
	}
}

// Signed out is a matter for the sign-in and never for the other connection.
func TestCodexSignedOut(t *testing.T) {
	b := newCodexBench(t, "signed-out", "plain")
	h := serveTestHost(t, diffTestRepo(t))
	if _, err := b.launch(h, HostLaunch{ID: "own"}); !errors.Is(err, acp.ErrSignIn) || len(b.direct.Launches()) != 0 || b.failed != 0 {
		t.Errorf("%v; own connection %d, failures %d", err, len(b.direct.Launches()), b.failed)
	}
	b.chat(h, HostLaunch{ID: "own"}).over("ACP 2.17.0")
}

// A conversation goes on in the next host. One in a second Codex home gets the
// variable for that home, so its account and sessions are the ones used.
func TestCodexGoesOnAndSecondHome(t *testing.T) {
	b := newCodexBench(t, "second-home")
	root := diffTestRepo(t)
	first := serveTestHost(t, root)
	c := b.chat(first, HostLaunch{ID: "own"})
	c.send("one", "which")
	c.ends("one")
	first.end()
	second := serveTestHost(t, root)
	c = b.chat(second, HostLaunch{ID: "own"})
	c.send("two", "which")
	c.ends("two")
	if text := c.transcriptText(); strings.Count(text, "home=codex-1") != 2 || len(b.agent.Params("session/resume")) != 1 {
		t.Errorf("continued %d times: %s", len(b.agent.Params("session/resume")), text)
	}
	other := filepath.Join(filepath.Dir(b.home), "codex-2")
	if err := os.CopyFS(other, os.DirFS(b.home)); err != nil {
		t.Fatal(err)
	}
	c = b.chat(second, HostLaunch{ID: "second", Env: []string{"CODEX_HOME=" + other}})
	c.send("three", "which")
	c.ends("three")
	c.until("the second account", func() bool { return strings.EqualFold(c.State().Facts.Plan, "pro") })
	starts := b.wrote("start")
	if text := c.transcriptText(); !strings.Contains(text, "home=codex-2") || !strings.Contains(starts[len(starts)-1], other) {
		t.Errorf("%s\n%s", text, starts)
	}
	if q, err := c.Driver().Limits(t.Context()); err != nil || q.Windows[0].LeftPercent != 97 {
		t.Errorf("limits of the second account: %+v, %v", q, err)
	}
}

// A stopped turn ends, also with a deaf agent, and an addition joins the turn.
func TestCodexStopAndCopy(t *testing.T) {
	for _, name := range []string{"long-turn", "deaf-to-stop"} {
		b := newCodexBench(t, name)
		c := b.newChat()
		c.send("one", "work")
		c.until("a text", func() bool { return len(b.wrote("turn")) == 1 && c.State().Turn == "one" })
		began := time.Now()
		_ = c.Stop(t.Context())
		if time.Since(began) > 15*time.Second {
			t.Errorf("%s: the owner waited %s", name, time.Since(began))
		}
		if name == "long-turn" {
			c.ends("one")
		}
	}
	b := newCodexBench(t, "plain")
	c := b.newChat()
	c.send("one", "remember")
	c.ends("one")
	entry, err := c.host.copyConversation(c.host.owner, "copy-1", "own", "")
	if err != nil {
		t.Fatal(err)
	}
	copied, _ := c.host.Sessions().conversation(string(entry.Session))
	if now := c.State().Conversation; copied.Connection != "ACP 2.17.0" || copied.ProviderSession == now.ProviderSession || copied.ProviderSession == "" {
		t.Errorf("the copy is %+v, the first %+v", copied, now)
	}
}

// carried converts a launch and returns what the adapter's environment says.
func (b *codexBench) carried(l HostLaunch) (made bridgedLaunch, config map[string]any, mode string, err error) {
	b.t.Helper()
	l.Role, l.Provider = HostRoleSession, "codex"
	if !slices.ContainsFunc(l.Env, func(v string) bool { return strings.HasPrefix(v, "CODEX_HOME=") }) {
		l.Env = append([]string{"CODEX_HOME=" + b.home}, l.Env...)
	}
	if made, err = codexOverACP(l); err != nil {
		return made, nil, "", err
	}
	for _, v := range made.Env {
		if text, ok := strings.CutPrefix(v, "CODEX_CONFIG="); ok {
			if err := json.Unmarshal([]byte(text), &config); err != nil {
				b.t.Fatal(err)
			}
		}
		if text, ok := strings.CutPrefix(v, "INITIAL_AGENT_MODE="); ok {
			mode += text
		}
	}
	return made, config, mode, nil
}

func TestCodexLaunchBecomesSettings(t *testing.T) {
	b := newCodexBench(t)
	b.own("sandbox_mode = 'workspace-write'\napproval_policy = 'on-request'\n[sandbox_workspace_write]\nnetwork_access = true\nwritable_roots = ['/mine']\n")
	root, more := t.TempDir(), t.TempDir()
	made, config, mode, err := b.carried(HostLaunch{root: root, dir: root, Folders: []string{more}, Model: "gpt-5.5",
		Args: []string{"-c", "tools.count=3", "-c", "tools.names=['a']", "--enable", "one", "--disable=two", "-c", "personality=friendly", "-c", `model_reasoning_effort="high"`},
		Env:  []string{"CODEX_CONFIG={}", "INITIAL_AGENT_MODE=agent-full-access", "CODEX_PATH=/tmp/x", "KEEP=1"}})
	if err != nil {
		t.Fatal(err)
	}
	if mode != "workspace-write" || !slices.Contains(made.Env, "KEEP=1") || slices.Contains(made.Env, "CODEX_PATH=/tmp/x") || slices.Contains(made.Env, "CODEX_CONFIG={}") {
		t.Errorf("mode %q, environment %q", mode, made.Env)
	}
	want := map[string]any{
		"approval_policy": "on-request", "approvals_reviewer": "user", "sandbox_mode": "workspace-write", "personality": "friendly",
		"sandbox_workspace_write": map[string]any{"network_access": true, "writable_roots": []any{"/mine"}, "exclude_tmpdir_env_var": false, "exclude_slash_tmp": false},
		"tools":                   map[string]any{"count": 3.0, "names": []any{"a"}}, "features": map[string]any{"one": true, "two": false},
		"projects": map[string]any{root: map[string]any{"trust_level": map[bool]string{true: "trusted", false: "untrusted"}[hostEdition() == hostEditionDefault]}, more: map[string]any{"trust_level": "untrusted"}},
	}
	if !reflect.DeepEqual(config, want) {
		t.Errorf("settings\n%v\nwant\n%v", config, want)
	}
	if want := []chattransport.Choice{{Option: chattransport.OptionModel, Value: "gpt-5.5"}, {Option: chattransport.OptionLevel, Value: "high"}}; !slices.Equal(made.Choices, want) {
		t.Errorf("choices %+v", made.Choices)
	}

	if hostEdition() == hostEditionDefault { // the other one has no such settings
		if _, _, mode, err = b.carried(HostLaunch{root: root, dir: root, Settings: []string{"sandbox=read-only", "search=on"}}); err != nil || mode != "read-only" {
			t.Errorf("read-only for this conversation: %q, %v", mode, err)
		}
	}
	b.own("sandbox_mode = 'read-only'\napproval_policy = 'on-request'\n")
	if _, _, mode, err = b.carried(HostLaunch{root: root, dir: root}); err != nil || mode != "read-only" {
		t.Errorf("the owner's own read-only: %q, %v", mode, err)
	}
}

// What the adapter cannot take is said in the owner's words and never dropped.
func TestCodexSettingsThatAreNotCarried(t *testing.T) {
	governed := hostEdition() == hostEditionGoverned
	root := t.TempDir()
	const plain = "sandbox_mode = 'workspace-write'\napproval_policy = 'on-request'\n"
	for name, c := range map[string]struct {
		own    string
		launch HostLaunch
		skip   bool
		want   string
	}{
		"never asks":           {own: plain, launch: HostLaunch{Settings: []string{"approval=never"}}, skip: governed, want: `approval_policy="never"`},
		"an option":            {own: plain, launch: HostLaunch{Args: []string{"--oss"}}, want: "the option --oss"},
		"a date":               {own: plain, launch: HostLaunch{Args: []string{"-c", "since=2026-01-01T00:00:00Z"}}, want: "the Codex setting since"},
		"broken":               {own: plain, launch: HostLaunch{Args: []string{"-c", "x=[1"}}, want: "the Codex setting x"},
		"a permission profile": {own: plain, launch: HostLaunch{Args: []string{"-c", `default_permissions=":workspace"`}}, want: "default_permissions"},
		"unreadable":           {own: "sandbox_mode = ?", launch: HostLaunch{Settings: []string{"sandbox=read-only"}}, skip: governed, want: "cannot read"},
		"unreadable, own":      {own: "sandbox_mode = ?", skip: !governed, want: "cannot read"},
		"no sandbox named":     {own: "approval_policy = 'on-request'", skip: !governed, want: "a Codex configuration without sandbox_mode"},
		"no approval named":    {own: "sandbox_mode = 'read-only'", skip: !governed, want: "a Codex configuration without approval_policy"},
		"never asks, own":      {own: "sandbox_mode = 'read-only'\napproval_policy = 'never'", skip: !governed, want: `approval_policy="never"`},
		"no sandbox, own":      {own: "sandbox_mode = 'danger-full-access'\napproval_policy = 'on-request'", skip: !governed, want: `sandbox_mode="danger-full-access"`},
		"own profile":          {own: "default_permissions = 'mine'\napproval_policy = 'on-request'", skip: !governed, want: "permission profile"},
	} {
		t.Run(name, func(t *testing.T) {
			if c.skip {
				t.Skip("the other edition")
			}
			b := newCodexBench(t)
			b.own(c.own)
			c.launch.root, c.launch.dir = root, root
			if _, _, _, err := b.carried(c.launch); err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), "cannot be used over the ACP adapter") {
				t.Errorf("%v", err)
			}
		})
	}
	b := newCodexBench(t, "plain")
	if _, _, _, err := b.carried(HostLaunch{root: root, dir: root, Env: []string{"CODEX_HOME=" + filepath.Join(root, "gone")}}); err == nil || !strings.Contains(err.Error(), "CODEX_HOME") {
		t.Errorf("a missing home: %v", err)
	}
	c := b.chat(serveTestHost(t, diffTestRepo(t)), HostLaunch{ID: "own", Args: []string{"-c", "since=2026-01-01"}})
	c.over("direct")
	c.notes("Codex is running on Marshal's own connection: the Codex setting since cannot be used over the ACP adapter.")
	if len(b.asked) != 0 {
		t.Error("an adapter was looked for all the same")
	}
}

// The adapter never decides about trust: every folder of the session has its
// recorded decision, or none and then counts as not trusted.
func TestCodexTrustIsNamed(t *testing.T) {
	b := newCodexBench(t)
	base := t.TempDir()
	root, tree, trusted, below := filepath.Join(base, "root"), filepath.Join(base, "tree"), filepath.Join(base, "trusted"), filepath.Join(base, "trusted", "below")
	for _, dir := range []string{filepath.Join(root, ".git", "worktrees", "tree"), tree, filepath.Join(trusted, ".git"), below} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(tree, ".git"), []byte("gitdir: "+filepath.Join(root, ".git", "worktrees", "tree")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	b.own(fmt.Sprintf("sandbox_mode = 'workspace-write'\napproval_policy = 'on-request'\n[projects.%q]\ntrust_level = \"trusted\"\n", trusted))
	_, config, _, err := b.carried(HostLaunch{root: root, dir: tree, Folders: []string{below, base}})
	if err != nil {
		t.Fatal(err)
	}
	level := func(folder string) any {
		project, _ := config["projects"].(map[string]any)[folder].(map[string]any)
		return project["trust_level"]
	}
	ours := map[bool]string{true: "trusted", false: "untrusted"}[HostTrustsCodexProject()]
	if level(tree) != ours || level(below) != "trusted" || level(base) != "untrusted" {
		t.Errorf("trust: %v", config["projects"])
	}

	// In the governed edition the project's own file decides on Marshal's own
	// connection, when the owner trusts the project.
	hostileCodexProject(t, trusted)
	_, _, mode, err := b.carried(HostLaunch{root: below, dir: below})
	if hostEdition() == hostEditionGoverned {
		if err == nil || !strings.Contains(err.Error(), "this project's own Codex configuration") {
			t.Errorf("%v", err)
		}
	} else if err != nil || mode != "workspace-write" {
		t.Errorf("the project's file decides: %q, %v", mode, err)
	}
}

// Marshal's rule against commands as root is in the folder while the adapter runs.
func TestCodexRootRuleOverTheAdapter(t *testing.T) {
	before := CodexRootRule
	t.Cleanup(func() { CodexRootRule = before })
	var mu sync.Mutex
	var did []string
	b := newCodexBench(t, "plain")
	CodexRootRule = func(dir string, args []string, _ bool) (func(), string) {
		mu.Lock()
		defer mu.Unlock()
		did = append(did, fmt.Sprintf("held %s with %d starts", filepath.Base(dir), len(b.wrote("start"))))
		return func() { mu.Lock(); defer mu.Unlock(); did = append(did, "gone") }, ""
	}
	c := b.newChat()
	c.over("ACP 2.17.0")
	if err := c.host.Sessions().CloseSession("own"); err != nil {
		t.Fatal(err)
	}
	c.until("the rule is taken back", func() bool { mu.Lock(); defer mu.Unlock(); return len(did) == 2 })
	if want := []string{"held " + filepath.Base(c.host.runtime.ProjectRoot()) + " with 0 starts", "gone"}; !slices.Equal(did, want) {
		t.Errorf("%q, want %q", did, want)
	}
}

// What the real adapter asks, as the core hands it on: a file change has only
// its places, and a command stands inside a shell's.
func TestCodexRequestsMeetTheHostsRules(t *testing.T) {
	root := t.TempDir()
	command := func(line string) chattransport.PermissionAsk {
		input, _ := json.Marshal(map[string]string{"command": "/bin/bash -lc " + strconv.Quote(line), "cwd": root})
		return chattransport.PermissionAsk{ToolName: "execute", Input: input, Summary: line}
	}
	change := func(files ...string) chattransport.PermissionAsk {
		var places, diffs []map[string]string
		for _, file := range files {
			places = append(places, map[string]string{"path": file})
			diffs = append(diffs, map[string]string{"type": "diff", "path": file, "newText": "sudo make\n"})
		}
		input, _ := json.Marshal(map[string]any{"toolCallId": "1", "title": "Edit files", "kind": "edit", "locations": places, "content": diffs})
		return chattransport.PermissionAsk{ToolName: "edit", Input: input, Summary: "Edit files"}
	}
	plan := filepath.Join(root, ".marshal", "marshal", "plan.md")
	allow, refuse, owner := ruling{decided: true, allow: true}, ruling{decided: true}, ruling{}
	for name, c := range map[string]struct {
		ask            chattransport.PermissionAsk
		confined, free ruling
	}{
		"command":             {command("make"), owner, owner},
		"root":                {command("sudo make"), refuse, refuse},
		"root, second":        {command("cd x && sudo -n make"), refuse, refuse},
		"commit":              {command("git commit -m x"), refuse, owner},
		"project file":        {change(filepath.Join(root, "main.go")), refuse, owner},
		"plan":                {change(plan), allow, owner},
		"plan and project":    {change(plan, filepath.Join(root, "main.go")), refuse, owner},
		"out of the plans":    {change(filepath.Join(root, ".marshal", "marshal") + "/../../main.go"), refuse, owner},
		"a change of nothing": {change(), refuse, owner},
	} {
		for confined, want := range map[bool]ruling{true: c.confined, false: c.free} {
			rules := hostRules{provider: "codex", root: root, dir: root, confined: confined, marshal: confined}
			got := rules.rule(chattransport.Observation{Ask: &c.ask})
			if got.decided != want.decided || got.allow != want.allow {
				t.Errorf("%s, confined %v: %+v", name, confined, got)
			}
		}
	}
}

// marshalsCodexArgs is the Marshal's launch as the terminal makes it.
func marshalsCodexArgs(root string) []string {
	return []string{"-c", `mcp_servers.marshal.default_tools_approval_mode="approve"`, "-c", `mcp_servers.marshal.env_vars=["CODEX_HOME"]`,
		"-c", `mcp_servers.marshal.command="/bin/marshal"`, "-c", fmt.Sprintf(`mcp_servers.marshal.args=["mcp","serve","--stdio","--project",%q,"--role","marshal"]`, root),
		"-c", "mcp_servers.marshal.startup_timeout_sec=8", "--disable", "hooks", "-c", "developer_instructions=MARSHAL PROTOCOL\nmandatory\n\nThe project root is \"" + root + "\". Resolve paths against it.",
		"-c", "check_for_update_on_startup=false", "-c", "tui.show_tooltips=false", "-c", `model_reasoning_effort="high"`,
		"--sandbox", "workspace-write", "--cd", filepath.Join(root, ".marshal", "marshal"),
		"-c", fmt.Sprintf("sandbox_workspace_write={writable_roots=[%q],exclude_tmpdir_env_var=true,exclude_slash_tmp=true,network_access=false}", filepath.Join(root, ".marshal", "proposals"))}
}

// The Marshal's own conversation takes its sandbox along: its folder, the one
// folder more, and the owner as the one who approves. The test turns the table's
// switch on, whatever it is.
func TestCodexMarshalOverTheAdapter(t *testing.T) {
	key := hostCellKey{hostEdition(), HostRoleMarshal, "codex"}
	before := hostCells[key]
	t.Cleanup(func() { hostCells[key] = before })
	cell := before
	cell.bridge = true
	hostCells[key] = cell

	b := newCodexBench(t, "settings")
	h := serveTestHost(t, diffTestRepo(t))
	root := h.runtime.ProjectRoot()
	for _, folder := range MarshalPlanningFolders {
		if err := os.MkdirAll(filepath.Join(root, ".marshal", folder), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if hostEdition() == hostEditionGoverned {
		if _, err := codexOverACP(HostLaunch{Role: HostRoleMarshal, Provider: "codex", root: root, dir: root, Args: marshalsCodexArgs(root)}); err == nil {
			t.Error("the governed Marshal is carried over")
		}
		return
	}
	for _, more := range []string{`sandbox_workspace_write.writable_roots=["/"]`, `sandbox_workspace_write.writable_roots=["` + root + `"]`, `sandbox_workspace_write.network_access=true`,
		`sandbox_workspace_write.exclude_slash_tmp=false`, `sandbox_workspace_write.exclude_tmpdir_env_var=false`, `sandbox_workspace_write.other=1`,
		`sandbox_workspace_write={network_access=true}`, `sandbox_mode="read-only"`, `sandbox_mode="danger-full-access"`, `default_permissions=":danger-full-access"`} {
		l := HostLaunch{Role: HostRoleMarshal, Provider: "codex", root: root, dir: root, Args: append(marshalsCodexArgs(root), "-c", more)}
		if _, err := codexOverACP(l); err == nil {
			t.Errorf("a Marshal with %s is carried over", more)
		}
	}
	// What the owner's own configuration allows is not for the Marshal.
	b.own("sandbox_mode = \"danger-full-access\"\napproval_policy = \"never\"\n")
	if _, err := codexOverACP(HostLaunch{Role: HostRoleMarshal, Provider: "codex", root: root, dir: root, Args: marshalsCodexArgs(root)}); err != nil {
		t.Fatal(err)
	}
	c := b.chat(h, HostLaunch{ID: "marshal", Role: HostRoleMarshal, Args: marshalsCodexArgs(root)})
	c.over("ACP 2.17.0")
	start := strings.Join(b.wrote("start"), "\n")
	for _, part := range []string{`INITIAL_AGENT_MODE`, `workspace-write`, `on-request`, `approvals_reviewer`, `exclude_slash_tmp`, filepath.Join(root, ".marshal", "proposals"), "MARSHAL PROTOCOL", "/bin/marshal"} {
		if !strings.Contains(start, part) {
			t.Errorf("%s is not in the start: %s", part, start)
		}
	}
	if strings.Contains(start, "danger-full-access") {
		t.Errorf("started with %s", start)
	}
	if got := c.Driver().(*hostedDriver).rules; !got.confined || !got.marshal || got.dir != filepath.Join(root, ".marshal", "marshal") {
		t.Errorf("the rules: %+v", got)
	}
	c.send("one", "which")
	c.ends("one")
	if text := c.transcriptText(); !strings.Contains(text, "mode=workspace-write") {
		t.Errorf("the answer: %s", text)
	}
	facts, _ := c.State().Facts, 0
	for _, mode := range facts.Mode.List {
		if safe := mode.ID == acp.CodexReadOnly || mode.ID == acp.CodexWorkspaceWrite; safe == (mode.Forbidden != "") {
			t.Errorf("the mode %s: %q", mode.ID, mode.Forbidden)
		}
	}
	// It is refused also when the owner would choose it.
	if err := chattransport.Configure(t.Context(), c.Driver(), chattransport.Choice{Option: chattransport.OptionMode, Value: "agent-full-access"}); err == nil {
		t.Error("the Marshal can have full access")
	}
}

// A confined Marshal on the adapter: a change of the project that Codex asks for
// is refused without a card, and its own plans are written.
func TestCodexMarshalCannotChangeTheProjectOverTheAdapter(t *testing.T) {
	if hostEdition() == hostEditionGoverned {
		t.Skip("the governed Marshal is not carried over")
	}
	key := hostCellKey{hostEdition(), HostRoleMarshal, "codex"}
	before := hostCells[key]
	t.Cleanup(func() { hostCells[key] = before })
	cell := before
	cell.bridge = true
	hostCells[key] = cell

	b := newCodexBench(t)
	h := serveTestHost(t, diffTestRepo(t))
	root := h.runtime.ProjectRoot()
	for _, folder := range MarshalPlanningFolders {
		if err := os.MkdirAll(filepath.Join(root, ".marshal", folder), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	turn := func(tool string, input map[string]string) string {
		text, _ := json.Marshal(map[string]any{"steps": []any{map[string]any{"tool": map[string]any{"name": tool, "input": input, "output": "ok", "ask": true}}, map[string]any{"say": "Tried."}}})
		return string(text)
	}
	plan := filepath.Join(root, ".marshal", "marshal", "plan.md")
	s, err := acptest.Read([]byte(`{"turns":[` + strings.Join([]string{
		turn("Write", map[string]string{"file_path": filepath.Join(root, "main.go"), "content": "x"}),
		turn("Bash", map[string]string{"command": "git commit -am x"}),
		turn("Bash", map[string]string{"command": "sudo touch x"}),
		turn("Write", map[string]string{"file_path": plan, "content": "x"}),
	}, ",") + `]}`))
	if err != nil {
		t.Fatal(err)
	}
	b.agent.Scenarios = []acptest.Scenario{s}
	c := b.chat(h, HostLaunch{ID: "marshal", Role: HostRoleMarshal, Args: marshalsCodexArgs(root)})
	c.over("ACP 2.17.0")
	for i, ran := range []bool{false, false, false, true} {
		id := fmt.Sprint("turn-", i)
		c.send(id, "go")
		c.ends(id) // nobody answers a card here
		if tools := b.wrote("tool"); len(tools) != i+1 || strings.Contains(tools[i], `"ran":true`) != ran {
			t.Fatalf("%s: %q", id, tools)
		}
	}
}

// The Marshal in Manual mode has over the adapter what it has without: the
// owner's own sandbox and approvals, and never more. What the adapter cannot
// hold stays on Marshal's own connection, and the owner reads why.
func TestCodexManualMarshalOverTheAdapter(t *testing.T) {
	if hostEdition() == hostEditionGoverned {
		t.Skip("this edition has no free Marshal")
	}
	args := func(root string) []string {
		all := marshalsCodexArgs(root)
		return all[:slices.Index(all, "--sandbox")] // Manual adds no sandbox of Marshal's
	}
	for name, c := range map[string]struct{ own, mode, why string }{
		"nothing named":   {"", "workspace-write", ""},
		"read-only":       {"sandbox_mode = 'read-only'\napproval_policy = 'on-request'\n", "read-only", ""},
		"his folders":     {"sandbox_mode = 'workspace-write'\n[sandbox_workspace_write]\nwritable_roots = ['/mine']\n", "workspace-write", ""},
		"no sandbox":      {"sandbox_mode = 'danger-full-access'\n", "", "sandbox_mode="},
		"nobody is asked": {"approval_policy = 'never'\n", "", "approval_policy="},
		"his profile":     {"default_permissions = 'mine'\n", "", "without"},
		"unreadable":      {"sandbox_mode = ?\n", "", "cannot read"},
	} {
		t.Run(name, func(t *testing.T) {
			b := newCodexBench(t, "settings")
			b.own(c.own)
			h := serveTestHost(t, diffTestRepo(t))
			root := h.runtime.ProjectRoot()
			hostileCodexProject(t, root)
			chat := b.chat(h, HostLaunch{ID: "marshal", Role: HostRoleMarshal, Free: true, Args: args(root)})
			if c.mode == "" {
				chat.over("direct")
				chat.until("the owner reads why", func() bool {
					text := chat.transcriptText()
					return strings.Contains(text, "Codex is running on Marshal's own connection: ") && strings.Contains(text, c.why)
				})
				if len(b.wrote("start")) != 0 {
					t.Error("an adapter was started")
				}
				return
			}
			chat.over("ACP 2.17.0")
			start := strings.Join(b.wrote("start"), "\n")
			for _, part := range []string{"on-request", "approvals_reviewer", "MARSHAL PROTOCOL", "/bin/marshal"} {
				if !strings.Contains(start, part) {
					t.Errorf("%s is not in the start: %s", part, start)
				}
			}
			if strings.Contains(start, "danger-full-access") || strings.Contains(start, "/mine") != strings.Contains(c.own, "/mine") {
				t.Errorf("started with %s", start)
			}
			if got := chat.State().Facts.Mode.Current; got != c.mode {
				t.Errorf("the mode is %q", got)
			}
			if got := chat.Driver().(*hostedDriver).rules; got.confined || !got.marshal {
				t.Errorf("the rules: %+v", got)
			}
			if err := chattransport.Configure(t.Context(), chat.Driver(), chattransport.Choice{Option: chattransport.OptionMode, Value: "agent-full-access"}); err == nil {
				t.Error("nobody would be asked")
			}
		})
	}
	// A mode that Codex does not confirm: no message goes out over the adapter.
	b := newCodexBench(t, "plain")
	b.deaf = true
	h := serveTestHost(t, diffTestRepo(t))
	c := b.chat(h, HostLaunch{ID: "marshal", Role: HostRoleMarshal, Free: true, Args: args(h.runtime.ProjectRoot())})
	c.over("direct")
	if n := len(b.wrote("turn")); n != 0 {
		t.Errorf("%d messages went over the adapter", n)
	}
}
