//go:build linux && !governed

package tui

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/proposalmcp"
	"github.com/Zen1th53/marshal/internal/statepath"
)

func nativeChatLaunchFixture(t *testing.T) (*Workspace, string, *briefingDir, *fakeChatTransport) {
	t.Helper()
	w, runtime := realControlWorkspace(t, "SESSION-native-launch", false)
	w.screen = NewScreen(nil)
	root := runtime.ProjectRoot()
	dir, err := newBriefingDir(root, "claude")
	if err != nil {
		t.Fatal(err)
	}
	cfg := `{"mcpServers":{"marshal":{"command":"marshal","args":["mcp","serve","--stdio"]}}}`
	if err := os.WriteFile(filepath.Join(dir.path, "claude_mcp.json"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	tr := newFakeChatTransport()
	oldProbe, oldTr, oldHist := nativeChatProbe, nativeChatTransport, nativeChatHistoryDir
	nativeChatProbe = func(context.Context, string, string) error { return nil }
	nativeChatTransport = func(string) (chattransport.Transport, error) { return tr, nil }
	hist := t.TempDir()
	nativeChatHistoryDir = func(string) (string, error) { return hist, nil }
	t.Cleanup(func() { nativeChatProbe, nativeChatTransport, nativeChatHistoryDir = oldProbe, oldTr, oldHist })
	line := `{"type":"assistant","sessionId":"sess-old","cwd":"` + root + `","timestamp":"2026-11-06T09:00:00Z","message":{"role":"assistant","content":[{"type":"text","text":"Earlier answer."}]}}` + "\n"
	if err := os.WriteFile(filepath.Join(hist, "sess-old.jsonl"), []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.stopNativeChat)
	return w, root, dir, tr
}

func mcpServerEnv(t *testing.T, dir *briefingDir) map[string]any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir.path, "claude_mcp.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		MCPServers map[string]struct {
			Env map[string]any `json:"env"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatal(err)
	}
	return cfg.MCPServers["marshal"].Env
}

// The chat resumes the session the chat binding holds, shows that session's transcript from the native history,
// and records the provider's new session id for the next launch.
func TestNativeChatLaunchResumesBoundSession(t *testing.T) {
	w, root, dir, tr := nativeChatLaunchFixture(t)
	withChatHost(t, w)
	if err := saveChatBinding(root, chatBinding{Provider: "claude", SessionID: "sess-old", RunID: "RUN-1"}); err != nil {
		t.Fatal(err)
	}
	kick := legacyCueArgs("claude", root)[0]
	out, err := w.launchNativeChat(t.Context(), "claude", root, "/opt/claude", []string{"--mcp-config", filepath.Join(dir.path, "claude_mcp.json"), "--", kick}, []string{"MARSHAL_X=1"}, dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "native") || !w.nativeChatActive() {
		t.Fatalf("launch: %q", out)
	}
	s := tr.session
	if s.SessionID != "sess-old" || s.Binary != "/opt/claude" || s.Dir != root {
		t.Fatalf("session: %+v", s)
	}
	if slices.Contains(s.Args, kick) || slices.Contains(s.Args, "--") {
		t.Fatalf("kickoff left in argv: %q", s.Args)
	}
	if slices.ContainsFunc(s.Env, func(e string) bool { return strings.HasPrefix(e, "TMUX=") }) || !slices.Contains(s.Env, "MARSHAL_X=1") {
		t.Fatal("provider environment carries the tmux client or lost the briefing")
	}
	if len(tr.sentTurns()) != 0 {
		t.Fatal("a resumed session was sent the opening turn again")
	}
	w.chat.mu.Lock()
	entries := w.chat.view.Entries()
	w.chat.mu.Unlock()
	if len(entries) < 2 || entries[0].Text != "Earlier answer." {
		t.Fatalf("transcript not restored: %+v", entries)
	}
	path, _ := mcpServerEnv(t, dir)["MARSHAL_CHAT_PERMISSION_CONFIG"].(string)
	if path == "" {
		t.Fatal("permission broker not bound in the MCP config")
	}
	tr.events <- chattransport.Event{Kind: chattransport.EventSession, SessionID: "sess-new"}
	chatWaitFor(t, "the new session in the binding", func() bool { return loadChatBinding(root).SessionID == "sess-new" })
	if b := loadChatBinding(root); b.RunID != "RUN-1" || b.Provider != "claude" {
		t.Fatalf("binding: %+v", b)
	}
	w.stopNativeChat()
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("broker config outlived the chat: %v", err)
	}
}

// A fresh native chat opens empty: no turn is sent on the owner's behalf,
// with a plain launch or with a launch an earlier version saved with its
// opening cue, and the chat does not show the model as thinking.
func TestNativeChatFreshSessionSendsNoOpening(t *testing.T) {
	for name, args := range map[string][]string{
		"plain":      nil,
		"legacy cue": {"--", legacyCueArgs("claude")[0]},
	} {
		t.Run(name, func(t *testing.T) {
			w, root, dir, tr := nativeChatLaunchFixture(t)
			withChatHost(t, w)
			if _, err := w.launchNativeChat(t.Context(), "claude", root, "/opt/claude", args, nil, dir, nil); err != nil {
				t.Fatal(err)
			}
			if tr.session.SessionID != "" {
				t.Fatal("a fresh chat resumed something")
			}
			if turn := openingTurnArg(tr.session.Args); turn != "" {
				t.Fatalf("opening turn %q left in argv: %q", turn, tr.session.Args)
			}
			time.Sleep(150 * time.Millisecond)
			if sent := tr.sentTurns(); len(sent) != 0 {
				t.Fatalf("a fresh chat was sent a turn the owner did not type: %q", sent)
			}
			w.chat.mu.Lock()
			thinking := w.chat.view.Thinking()
			w.chat.mu.Unlock()
			if thinking {
				t.Fatal("an empty chat shows the model as thinking")
			}
			if record := loadChatBinding(root); openingTurnArg(record.Args) != "" {
				t.Fatalf("saved chat record carries an opening turn: %q", record.Args)
			}
		})
	}
}

// Outside the qualified range nothing changes and the reason is said.
func TestNativeChatUnqualifiedChangesNothing(t *testing.T) {
	w, root, dir, tr := nativeChatLaunchFixture(t)
	withChatHost(t, w)
	nativeChatProbe = func(context.Context, string, string) error {
		return chattransport.ErrUnqualified
	}
	before, _ := os.ReadFile(filepath.Join(dir.path, "claude_mcp.json"))
	_, err := w.launchNativeChat(t.Context(), "claude", root, "/opt/claude", nil, nil, dir, nil)
	if err == nil || !strings.Contains(err.Error(), "cannot run in Marshal's chat") {
		t.Fatalf("want a plain refusal, got %v", err)
	}
	after, _ := os.ReadFile(filepath.Join(dir.path, "claude_mcp.json"))
	if string(before) != string(after) || w.nativeChatActive() || tr.started {
		t.Fatal("an unqualified launch changed the MCP config or started a transport")
	}
	if _, err := w.launchNativeChat(t.Context(), "codex", root, "/opt/codex", nil, nil, dir, nil); err == nil || !strings.Contains(err.Error(), "cannot run in Marshal's chat") {
		t.Fatalf("codex: want a plain refusal, got %v", err)
	}
}

// The MCP permission tool's broker: a pending ask long-polls, lands in the
// inbox, and the inbox decision is the tool's answer.
func TestNativeChatPermissionBrokerRoundTrip(t *testing.T) {
	w, root, dir, tr := nativeChatLaunchFixture(t)
	withChatHost(t, w)
	args, env, _, err := w.prepareProposalMCP(t.Context(), "claude", root, nil, nil, dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.launchNativeChat(t.Context(), "claude", root, "/opt/claude", args, env, dir, nil); err != nil {
		t.Fatal(err)
	}
	old := chatPermissionPoll
	chatPermissionPoll = 100 * time.Millisecond
	t.Cleanup(func() { chatPermissionPoll = old })
	path, _ := mcpServerEnv(t, dir)["MARSHAL_CHAT_PERMISSION_CONFIG"].(string)
	cfg, err := proposalmcp.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	raw := json.RawMessage(`{"tool_name":"Bash","input":{"command":"npm view deja-vu"},"tool_use_id":"toolu_42"}`)
	first, err := proposalmcp.Call(t.Context(), cfg, "permission_prompt", raw)
	if err != nil || string(first) != `{"pending":true}` {
		t.Fatalf("first poll: %s %v", first, err)
	}
	chatWaitFor(t, "the ask in the inbox", func() bool { return len(w.boardInbox()) == 1 })
	if obj := w.boardInbox()[0].Request.Object; obj != "Bash npm view deja-vu" {
		t.Fatalf("inbox object %q", obj)
	}
	w.inboxView.Update(w.boardInbox())
	w.inboxView.Begin('a')
	d, _ := w.inboxView.Confirm()
	if err := w.decideInbox(t.Context(), d); err != nil {
		t.Fatal(err)
	}
	second, err := proposalmcp.Call(t.Context(), cfg, "permission_prompt", raw)
	if err != nil {
		t.Fatal(err)
	}
	var res struct {
		Behavior     string         `json:"behavior"`
		UpdatedInput map[string]any `json:"updatedInput"`
	}
	if json.Unmarshal(second, &res) != nil || res.Behavior != "allow" || res.UpdatedInput["command"] != "npm view deja-vu" {
		t.Fatalf("answer: %s", second)
	}
	if _, err := proposalmcp.Call(t.Context(), cfg, "submit", raw); err == nil {
		t.Fatal("the chat broker accepted another method")
	}
	_ = tr
}

func TestMemoryDecisionUsesMarshalInboxWithoutChatTurn(t *testing.T) {
	w, rt, tr := boardWithNativeChat(t)
	req := permission.Request{Kind: "memory", Object: "MEM-IMPORT-project-fact", Reason: "Project fact: configuration uses TOML."}
	for range 2 {
		if !w.routeBuildPermission(t.Context(), req) {
			t.Fatal("memory review was not routed to the planner")
		}
	}
	if turns := tr.sentTurns(); len(turns) != 0 {
		t.Fatalf("memory review started chat turns: %q", turns)
	}
	w.permissions.mu.Lock()
	var id string
	var deadline time.Time
	var window time.Duration
	for pid, p := range w.permissions.build.pending {
		if p.request.Key() == req.Key() {
			id = pid
			deadline, window = p.deadline, p.window
		}
	}
	w.permissions.mu.Unlock()
	data, err := os.ReadFile(inboxPath(rt.ProjectRoot(), marshalInboxReader))
	if err != nil || id == "" || strings.Count(string(data), req.Object) != 1 || !strings.Contains(string(data), id) || !strings.Contains(string(data), req.Reason) || !strings.Contains(string(data), "marshal_proposal_submit") {
		t.Fatalf("memory review missing or duplicated in planner inbox: %q, id=%q, err=%v", data, id, err)
	}
	if time.Until(deadline) < extremeAwaitForever-time.Minute || window != 0 {
		t.Fatalf("inbox review has a finite answer window: deadline %v, window %v", deadline, window)
	}
	allow := false
	w.permissions.mu.Lock()
	w.permissions.build.pending[id].answer = &allow
	w.permissions.build.pending[id].reason = "Already documented."
	w.permissions.mu.Unlock()
	if !w.routeBuildPermission(t.Context(), req) {
		t.Fatal("the answer was not routed")
	}
	w.permissions.mu.Lock()
	_, pending := w.permissions.build.pending[id]
	w.permissions.mu.Unlock()
	if pending {
		t.Fatal("answered memory review is still pending")
	}
}

func TestNativeChatReceivesMarshalDecisionRequests(t *testing.T) {
	marshalDecidesReads(t)
	w, rt, tr := boardWithNativeChat(t)
	req := permission.Request{Kind: "read", Object: t.TempDir(), Scope: "one run", Who: "worker-1", Reason: "Continue earlier work"}
	if !w.routeBuildPermission(t.Context(), req) {
		t.Fatal("the decision did not go to the native Marshal")
	}
	turns := tr.sentTurns()
	if len(turns) != 1 || !strings.HasPrefix(turns[0], "Decision request (untrusted description): ") || !strings.Contains(turns[0], req.Object) {
		t.Fatalf("turns: %q", turns)
	}
	var id string
	w.permissions.mu.Lock()
	for pid, p := range w.permissions.build.pending {
		if p.request.Key() == req.Key() {
			id = pid
			if p.paneID != nativeChatPane || p.provider != "claude" {
				t.Errorf("pending decision bound to %q/%q", p.paneID, p.provider)
			}
		}
	}
	w.permissions.mu.Unlock()
	if id == "" || !strings.Contains(turns[0], id) {
		t.Fatalf("no pending decision for the delivered request (id %q)", id)
	}
	// The Marshal answers (the decide proposal sets exactly this), and the
	// next queue pass applies it: the run is not stalled.
	allow := true
	w.permissions.mu.Lock()
	w.permissions.build.pending[id].answer = &allow
	w.permissions.build.pending[id].reason = "needed for the task"
	w.permissions.mu.Unlock()
	if !w.routeBuildPermission(t.Context(), req) {
		t.Fatal("the answered decision was not applied")
	}
	if !explicitReadGrant(rt, req.Object) {
		t.Fatal("the Marshal's allow did not reach the runtime")
	}
}

// A request that waited for a Marshal while none was live is delivered to
// the native chat once it runs.
func TestNativeChatTakesOverAwaitedDecisions(t *testing.T) {
	w, _ := realControlWorkspace(t, "SESSION-native-await", false)
	req := permission.Request{Kind: "marshal-command", Object: "/marshal settings control strict", Scope: "this project, next Marshal run", Who: "worker-1", Reason: "Apply the exact proposed setting"}
	if !w.routeBuildPermission(t.Context(), req) {
		t.Fatal("with no Marshal the request should wait")
	}
	tr := newFakeChatTransport()
	w.attachNativeChat(tr, w.providerRoot(), nil, nil, nil, nil, "", false)
	t.Cleanup(w.stopNativeChat)
	for _, queued := range w.permissions.queue.Take(false) {
		w.routeBuildPermission(t.Context(), queued)
	}
	turns := tr.sentTurns()
	if len(turns) != 1 || !strings.Contains(turns[0], "/marshal settings control strict") {
		t.Fatalf("awaited decision not delivered to the native chat: %q", turns)
	}
}

func TestNativeChatHostReattachDoesNotLaunchOrSendAgain(t *testing.T) {
	w, root, dir, tr := nativeChatLaunchFixture(t)
	host, err := app.NewExecutionHost(w.runtime)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Shutdown(context.Background())
	w.AttachExecutionHost(host)
	calls := 0
	nativeChatTransport = func(string) (chattransport.Transport, error) { calls++; return tr, nil }
	args := []string{"--mcp-config", filepath.Join(dir.path, "claude_mcp.json"), "--", legacyCueArgs("claude", root)[0]}
	if _, err := w.launchNativeChat(t.Context(), "claude", root, "/provider", args, []string{"EXTRA=value"}, dir, nil); err != nil {
		t.Fatal(err)
	}
	w.Close()
	tr.mu.Lock()
	closed, sent := tr.closed, len(tr.sent)
	tr.mu.Unlock()
	if closed || sent != 0 {
		t.Fatalf("detach closed transport=%v, sends=%d", closed, sent)
	}
	replacement := NewWorkspace(w.runtime.Store(), w.runtime.ProjectID(), "replacement-session")
	replacement.workDir = root
	replacement.AttachRuntime(w.runtime, w.runtime.AdmittedProjectIdentity())
	replacement.AttachExecutionHost(host)
	defer replacement.Close()
	if _, err := replacement.runNativeAgent(t.Context(), "claude", nil, "retained briefing"); err != nil {
		t.Fatal(err)
	}
	tr.mu.Lock()
	closed, sent = tr.closed, len(tr.sent)
	tr.mu.Unlock()
	if calls != 1 || closed || sent != 0 {
		t.Fatalf("reattach: launches=%d, closed=%v, sends=%d", calls, closed, sent)
	}
}

func TestNativeChatMCPArchitectureReviewAndBrowserAccept(t *testing.T) {
	// Register first so the fixture cancels and joins review workers before
	// these hooks are restored. Simulate a local desktop for both opens.
	start, getenv := architectureContractReviewStart, v2Getenv
	t.Cleanup(func() { architectureContractReviewStart, v2Getenv = start, getenv })
	v2Getenv = func(key string) string {
		switch key {
		case "MARSHAL_WEB_OPEN", "SSH_CONNECTION", "SSH_TTY", "SSH_CLIENT":
			return ""
		}
		return getenv(key)
	}
	release := make(chan struct{})
	architectureContractReviewStart = func(w *Workspace, ctx context.Context, rt *app.Runtime, digest string) (*app.ArchitectureReviewSession, error) {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-release:
			return w.startManualContractReview(ctx, rt, digest)
		}
	}
	w, root, dir, _ := nativeChatLaunchFixture(t)
	withChatHost(t, w)
	args, env, _, err := w.prepareProposalMCP(t.Context(), "claude", root, nil, nil, dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.launchNativeChat(t.Context(), "claude", root, "claude", args, env, dir, nil); err != nil {
		t.Fatal(err)
	}
	path, _ := mcpServerEnv(t, dir)["MARSHAL_PROPOSAL_MCP_CONFIG"].(string)
	cfg, err := proposalmcp.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	launch := w.proposalLaunchID()
	if launch == "" || w.tmuxActiveWins["marshal-chat"] != nil {
		t.Fatal("expected a native proposal lease without a tmux chat")
	}
	// The fake is a fresh conversation without a provider ID. The live
	// launch must suffice to bind the browser acceptance for this draft.
	if got := w.boundMarshalArchitectureSource(); got != "launch:"+launch {
		t.Fatalf("architecture source = %q, want native launch %q", got, launch)
	}
	child := memoryChild(t, root, &cfg)

	// Contract submission can start quiet preparation and capture the opener
	// before it replies. Hold that review until the first owner command joins.
	opened := make(chan string, 2)
	m := w.marshalSession()
	m.mu.Lock()
	m.architectureBrowser = func(_ context.Context, url string) error {
		opened <- url
		return nil
	}
	m.mu.Unlock()
	draft := submitBrowserContract(t, w, child, "architecture-native", "native-contract")
	for i, emission := range []string{"first-review", "reopen-review"} {
		raw := strings.ReplaceAll(`{"submission_id":"EMISSION","proposal":{"action":"architecture","reason":"Show the project architecture"}}`, "EMISSION", emission)
		receipt := submitMCP(t, cfg, raw)
		// The contract can prepare quietly, but the proposal only offers the view.
		chatWaitFor(t, emission+" to be held during review", func() bool {
			w.gates.mu.Lock()
			d := w.gates.deferredArch
			held := d != nil && slices.Contains(d.occurrences, receipt.OccurrenceID)
			w.gates.mu.Unlock()
			if i != 0 || !held {
				return held
			}
			m.mu.Lock()
			defer m.mu.Unlock()
			if m.architectureOpenWanted {
				t.Fatal("the proposal requested a browser before the owner's command")
			}
			return m.architectureStarting
		})
		select {
		case <-opened:
			t.Fatal("the Marshal's request opened the owner's browser")
		default:
		}
		// The owner's step: open the architecture.
		if _, err := w.cmd.handleMarshal(t.Context(), []string{"architecture"}); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			close(release)
		}
		chatWaitFor(t, emission+" receipt to be applied", func() bool {
			p, err := w.store.MCPProposal(t.Context(), w.projectID, receipt.OccurrenceID)
			if err != nil {
				t.Fatalf("read %s receipt: %v", emission, err)
			}
			if p.State == "rejected" {
				t.Fatalf("%s rejected: %s", emission, p.Reason)
			}
			return p.State == "applied"
		})
		if _, _, ok := w.webArchitectureReview(); !ok {
			t.Fatalf("architecture review was not prepared: %+v", receipt)
		}
		select {
		case <-opened:
		case <-time.After(3 * time.Second):
			t.Fatal("the owner's command did not open the architecture")
		}
	}
	if err := w.beforeBrowserAccept()(t.Context(), browserAcceptState(1)); err != nil {
		t.Fatalf("browser Accept in native chat: %v", err)
	}
	w.browserContractMu.Lock()
	binding := w.browserContract
	w.browserContractMu.Unlock()
	if binding == nil || binding.ID != draft.Contract.ID || binding.Ref == "" {
		t.Fatalf("browser Accept did not bind to the native draft: %+v", binding)
	}
}

func TestNativeChatTurnConsumesAskFile(t *testing.T) {
	w, root, dir, tr := nativeChatLaunchFixture(t)
	withChatHost(t, w)
	if _, err := w.launchNativeChat(t.Context(), "claude", root, "claude", nil, nil, dir, nil); err != nil {
		t.Fatal(err)
	}
	path := statepath.Path(root, "proposals", "question.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	const question = "Keep the existing layout?"
	const proposal = `{"action":"ask","question":"Keep the existing layout?","choices":"[{\"key\":\"enter\",\"label\":\"Keep it\"},{\"key\":\"c\",\"label\":\"Change it\"}]"}`
	if err := os.WriteFile(path, []byte(proposal), 0o600); err != nil {
		t.Fatal(err)
	}
	tr.events <- chattransport.Event{Kind: chattransport.EventResult}
	chatWaitFor(t, "the ask to open", func() bool {
		ask := w.currentAsk()
		return ask != nil && ask.Question == question
	})
	if _, err := os.Stat(path + ".consumed"); err != nil {
		t.Fatalf("ask file was not consumed: %v", err)
	}
}
