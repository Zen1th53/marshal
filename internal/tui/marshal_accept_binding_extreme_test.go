//go:build !governed

package tui

import (
	"os/exec"
	"strings"
	"testing"
)

// The Marshal chat started from inside a Claude Code session must not inherit
// that session's markers: with CLAUDE_CODE_CHILD_SESSION Claude Code saves no
// transcript, the chat's conversation ID is never captured, and the browser
// Accept is refused for a live chat.
func TestMarshalChatCommandDropsLaunchingClaudeSession(t *testing.T) {
	for _, k := range []string{"CLAUDECODE", "CLAUDE_CODE_CHILD_SESSION", "CLAUDE_CODE_SESSION_ID", "CLAUDE_CODE_MESSAGING_SOCKET", "CLAUDE_CODE_MESSAGING_TOKEN", "TMUX", "TMUX_PANE"} {
		t.Setenv(k, "inherited")
	}
	t.Setenv("MARSHAL_KEEP_ME", "kept")
	envBin, err := exec.LookPath("env")
	if err != nil {
		t.Skip("no env binary")
	}
	cmd := marshalChatCommand(envBin, nil)
	out, err := exec.Command(cmd[0], cmd[1:]...).Output()
	if err != nil {
		t.Fatal(err)
	}
	got := string(out)
	for _, line := range strings.Split(got, "\n") {
		if strings.HasSuffix(line, "=inherited") {
			t.Fatalf("Marshal chat inherits %s", line)
		}
	}
	if !strings.Contains(got, "MARSHAL_KEEP_ME=kept") {
		t.Fatalf("unrelated environment dropped: %s", got)
	}
}

// boundChatFixture is a running Marshal chat whose provider has not named the
// conversation yet, holding the live launch "L1".
func boundChatFixture() (*Workspace, *chatDouble, *proposalMCPLease) {
	dir := &briefingDir{}
	w := &Workspace{}
	c := holdChat(w, "claude", "", dir)
	l := &proposalMCPLease{id: "L1", provider: "claude", dir: dir, active: true, native: true}
	w.proposalMCP.leases = map[*briefingDir]*proposalMCPLease{dir: l}
	w.proposalMCP.active = l
	return w, c, l
}

func TestBoundMarshalArchitectureSourceUsesLiveLaunch(t *testing.T) {
	w, c, _ := boundChatFixture()
	if got := w.boundMarshalArchitectureSource(); got != "launch:L1" {
		t.Fatalf("live leased chat without a named conversation: %q", got)
	}
	// File-dropped proposals keep needing a named conversation.
	if got := w.boundMarshalChatSession(); got != "" {
		t.Fatalf("file proposals trusted on the launch alone: %q", got)
	}
	c.setSession("conv-1")
	if got := w.boundMarshalArchitectureSource(); got != "conv-1" {
		t.Fatalf("named conversation not preferred: %q", got)
	}
}

func TestBoundMarshalArchitectureRefusalsSayWhatIsMissing(t *testing.T) {
	const unbound = "neither a conversation ID nor a live proposal connection"
	cases := []struct {
		name string
		set  func(w *Workspace, l *proposalMCPLease)
		want string
	}{
		{"no chat", func(w *Workspace, _ *proposalMCPLease) { w.chat.tr = nil }, "The Marshal chat is not running."},
		{"ended", func(w *Workspace, _ *proposalMCPLease) { w.chat.status = "exited: signal" }, "The Marshal chat has ended."},
		{"no launch", func(_ *Workspace, l *proposalMCPLease) { l.active = false }, unbound},
		{"replaced launch", func(w *Workspace, _ *proposalMCPLease) {
			w.proposalMCP.active = &proposalMCPLease{id: "L0", provider: "claude", dir: &briefingDir{}, active: true, native: true}
		}, unbound},
		{"replaced chat", func(w *Workspace, _ *proposalMCPLease) { w.chat.dir = &briefingDir{} }, unbound},
		{"another provider", func(w *Workspace, _ *proposalMCPLease) { w.chat.provider = "codex" }, unbound},
	}
	for _, c := range cases {
		w, _, l := boundChatFixture()
		c.set(w, l)
		source, err := w.boundMarshalArchitectureBinding()
		if source != "" || err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%s: %q %v", c.name, source, err)
		}
	}
}

// An earlier version's chat window never holds a launch: only the chat Marshal
// launched itself can propose or accept.
func TestAChatWindowOfAnEarlierVersionIsNotBound(t *testing.T) {
	w := &Workspace{}
	w.tmuxActiveWins = map[string]*activeTmuxAgent{"marshal-chat": {id: "marshal-chat", role: "marshal-chat", provider: "claude", state: "working", sessionID: "conv-1"}}
	if source, err := w.boundMarshalArchitectureBinding(); source != "" || err == nil {
		t.Fatalf("an old window is bound: %q %v", source, err)
	}
	if session := w.boundMarshalChatSession(); session != "" {
		t.Fatalf("an old window's proposals are trusted: %q", session)
	}
}
