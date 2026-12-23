//go:build !governed

package tui

import (
	"strings"
	"testing"
)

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
	if source, err := w.boundMarshalArchitectureBinding(); source != "" || err == nil {
		t.Fatalf("an old window is bound: %q %v", source, err)
	}
	if session := w.boundMarshalChatSession(); session != "" {
		t.Fatalf("an old window's proposals are trusted: %q", session)
	}
}
