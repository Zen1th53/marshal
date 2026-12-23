//go:build linux

package tui

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/autolayer/cards"
	"github.com/Zen1th53/marshal/internal/marshal"
)

func TestAttentionEdges(t *testing.T) {
	now := time.Unix(100, 0)
	base := attnSnapshot{observed: true, runID: "R1"}
	cases := []struct {
		name        string
		prev, next  attnSnapshot
		title, body string
	}{
		{"first", attnSnapshot{}, attnSnapshot{runID: "R1", needsYou: true}, "", ""},
		{"new run", base, attnSnapshot{runID: "R2", needsYou: true, closed: true}, "", ""},
		{"attention", base, attnSnapshot{runID: "R1", needsYou: true}, "Marshal needs you", "The Marshal needs you. Open the Board."},
		{"closed", base, attnSnapshot{runID: "R1", closed: true}, "Run finished", "The run finished."},
		{"stopped", base, attnSnapshot{runID: "R1", stopped: true, stopNote: "failed"}, "Run stopped", "failed"},
		{"closed overrides stopped", base, attnSnapshot{runID: "R1", closed: true, stopped: true}, "Run finished", "The run finished."},
		{"steady", base, base, "", ""},
		{"cleared", attnSnapshot{observed: true, runID: "R1", needsYou: true, stopped: true}, base, "", ""},
		{"same stop", attnSnapshot{observed: true, runID: "R1", stopped: true, stopNote: "failed"}, attnSnapshot{runID: "R1", stopped: true, stopNote: "failed"}, "", ""},
		{"changed stop", attnSnapshot{observed: true, runID: "R1", stopped: true, stopNote: "old"}, attnSnapshot{runID: "R1", stopped: true, stopNote: "new"}, "Run stopped", "new"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			events := attentionEdges(c.prev, c.next, now)
			if c.title == "" {
				if len(events) != 0 {
					t.Fatal(events)
				}
				return
			}
			if len(events) != 1 || events[0].title != c.title || events[0].body != c.body {
				t.Fatal(events)
			}
		})
	}
	for _, kind := range []string{"attention", "stopped", "closed"} {
		prev := base
		prev.seen = map[string]time.Time{kind + ":R1": now}
		next := attnSnapshot{runID: "R1", needsYou: kind == "attention", stopped: kind == "stopped", closed: kind == "closed"}
		if got := len(attentionEdges(prev, next, now.Add(29*time.Second))); (got == 1) != (kind == "closed") {
			t.Fatalf("dedup %s: %d", kind, got)
		}
		if len(attentionEdges(prev, next, now.Add(30*time.Second))) != 1 {
			t.Fatal("edge not restored", kind)
		}
	}
}

func TestAttentionSnapshot(t *testing.T) {
	w, _ := boardWorkspace(t)
	p := newMarshalPanel("R1", "codex", fakeRun(), "")
	w.setMarshalPanel(p)
	// A live inbox request is not itself an owner gate or a waiting stop.
	if len(w.boardInbox()) == 0 {
		t.Fatal("fixture must have an inbox request")
	}
	if s := w.attentionNow(); s.needsYou || s.stopped || s.closed {
		t.Fatalf("inbox alone: %+v", s)
	}
	p.Board.Run.State = marshal.AwaitingUser
	p.Board.Run.Paused = "decision"
	if s := w.attentionNow(); !s.needsYou || s.stopped {
		t.Fatalf("waiting: %+v", s)
	}
	p.Board.Run.State = marshal.Dispatching
	p.Note, p.Stopped = "The run stopped unexpectedly.", true
	if s := w.attentionNow(); s.needsYou || !s.stopped || s.stopNote != "The run stopped unexpectedly." {
		t.Fatalf("stop: %+v", s)
	}
	p.Board.Run.State = marshal.Closed
	if s := w.attentionNow(); !s.closed || s.stopped {
		t.Fatalf("closed: %+v", s)
	}
	p.Note, p.Stopped = "", false
	p.Board.Run.State = marshal.Drafting
	p.Board.Run.Total = 1
	// A drafted plan is an owner gate only in the governed build; the
	// shipped Marshal approves its own plan.
	if s := w.attentionNow(); s.needsYou != ownerPlanGate {
		t.Fatalf("owner gate (ownerPlanGate=%v): %+v", ownerPlanGate, s)
	}
}

func TestAttentionSettings(t *testing.T) {
	root := t.TempDir()
	path := attentionPath(root)
	if !attentionEnabled(root) {
		t.Fatal("missing should enable")
	}
	if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Fatal("read created directory")
	}
	for _, value := range []string{"off", "on"} {
		if err := saveAttention(root, value); err != nil {
			t.Fatal(err)
		}
		if attentionEnabled(root) != (value != "off") {
			t.Fatal(value)
		}
		info, _ := os.Stat(path)
		if info.Mode().Perm() != 0o600 {
			t.Fatal(info.Mode())
		}
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"anything", "", "ON"} {
		if err := saveAttention(root, value); err == nil || !strings.Contains(err.Error(), "on|off") {
			t.Fatalf("invalid value %q: %v", value, err)
		}
		after, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(before, after) {
			t.Fatalf("invalid value %q changed saved settings: %v", value, err)
		}
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if !attentionEnabled(root) {
		t.Fatal("unreadable file should enable")
	}
	if saveAttention("", "off") == nil {
		t.Fatal("empty root accepted")
	}
}

type attentionRecorder struct {
	bells    int
	messages chan [2]string
}

func (n *attentionRecorder) Bell() error { n.bells++; return nil }
func (n *attentionRecorder) Notify(_ context.Context, title, body string) error {
	n.messages <- [2]string{title, body}
	return nil
}
func TestAttentionDelivery(t *testing.T) {
	w, _ := boardWorkspace(t)
	p := newMarshalPanel("R1", "codex", fakeRun(), "")
	w.setMarshalPanel(p)
	n := &attentionRecorder{messages: make(chan [2]string, 10)}
	now := time.Unix(100, 0)
	w.attn.notifier = n
	w.attn.now = func() time.Time { return now }
	ctx := context.Background()
	w.attentionPoll(ctx)
	p.Board.Run.State = marshal.AwaitingUser
	w.attentionPoll(ctx)
	select {
	case m := <-n.messages:
		if m[0] != "Marshal needs you" || (m[1] != "The Marshal needs you. Open the Board." && !strings.Contains(m[1], " wait")) {
			t.Fatal(m)
		}
	case <-time.After(time.Second):
		t.Fatal("no notification")
	}
	if n.bells != 1 {
		t.Fatal(n.bells)
	}
	p.Board.Run.State = marshal.Dispatching
	w.attentionPoll(ctx)
	p.Board.Run.State = marshal.AwaitingUser
	w.attentionPoll(ctx)
	if n.bells != 1 {
		t.Fatal("dedup did not use fake clock")
	}
	now = now.Add(30 * time.Second)
	p.Board.Run.State = marshal.Dispatching
	w.attentionPoll(ctx)
	p.Board.Run.State = marshal.AwaitingUser
	w.attentionPoll(ctx)
	if n.bells != 2 {
		t.Fatal("dedup did not expire")
	}
	select {
	case <-n.messages:
	case <-time.After(time.Second):
		t.Fatal("no second notification")
	}
	w.notifyCommand([]string{"off"})
	p.Board.Run.State = marshal.Closed
	w.attentionPoll(ctx)
	if n.bells != 2 {
		t.Fatal("off rang")
	}
	select {
	case m := <-n.messages:
		t.Fatalf("off delivered: %v", m)
	default:
	}
	w.notifyCommand([]string{"status"})
	notes := w.noteList()
	if len(notes) == 0 || !strings.Contains(notes[0].Text, "off for this project (") || !strings.Contains(notes[0].Text, attentionPath(w.providerRoot())) {
		t.Fatal(notes)
	}
	w.notifyCommand([]string{"on"})
	if !attentionEnabled(w.providerRoot()) {
		t.Fatal("on failed")
	}
}

func TestAttentionBell(t *testing.T) {
	var out bytes.Buffer
	n := &desktopNotifier{terminal: NewTerminal(strings.NewReader(""), &out)}
	if err := n.Bell(); err != nil || out.String() != "\a" {
		t.Fatalf("bell %q %v", out.String(), err)
	}
}

// attentionMissing is a machine without a tool for desktop notices.
type attentionMissing struct{ asked chan struct{} }

func (n *attentionMissing) Bell() error { return nil }
func (n *attentionMissing) Notify(context.Context, string, string) error {
	n.asked <- struct{}{}
	return &app.MissingNotifierError{Card: cards.Card{Name: "notify-send", Command: "sudo apt install libnotify-bin"}}
}

// Over SSH and without a display no tool could show a notice, so none is
// offered. Another failure is told there too.
func TestNoNoticeToolIsOfferedWhereNoneWouldHelp(t *testing.T) {
	for name, env := range map[string]map[string]string{
		"ssh": {"DISPLAY": ":0", "SSH_CONNECTION": "192.0.2.1 1 192.0.2.2 22"}, "no display": {}, "desktop": {"DISPLAY": ":0"},
	} {
		t.Run(name, func(t *testing.T) {
			displaySeams(t, "linux", env)
			w, _ := boardWorkspace(t)
			told := func(kind string, err error) bool {
				before := len(w.noteList())
				w.attentionFailure(kind, err)
				return len(w.noteList()) > before
			}
			if offered := told("desktop", (&attentionMissing{asked: make(chan struct{}, 1)}).Notify(t.Context(), "", "")); offered != (name == "desktop") {
				t.Errorf("the tool is offered: %v", offered)
			}
			if !told("bell", errors.New("synthetic")) {
				t.Error("a real failure is not told")
			}
		})
	}
}

func TestAttentionMissingToolIsOneNote(t *testing.T) {
	displaySeams(t, "linux", map[string]string{"DISPLAY": ":0"}) // without a display no such note comes
	w, _ := boardWorkspace(t)
	p := newMarshalPanel("R1", "codex", fakeRun(), "")
	w.setMarshalPanel(p)
	n := &attentionMissing{asked: make(chan struct{}, 10)}
	now := time.Unix(100, 0)
	w.attn.notifier = n
	w.attn.now = func() time.Time { return now }
	ctx := context.Background()
	needOwner := func() {
		now = now.Add(time.Minute)
		p.Board.Run.State = marshal.Dispatching
		w.attentionPoll(ctx)
		p.Board.Run.State = marshal.AwaitingUser
		w.attentionPoll(ctx)
	}
	aboutNotices := func() (found []boardNote) {
		for _, note := range w.noteList() {
			if strings.HasPrefix(note.Text, "Desktop notices") {
				found = append(found, note)
			}
		}
		return found
	}

	w.attentionPoll(ctx)
	w.notifyCommand([]string{"off"})
	needOwner()
	if len(n.asked) != 0 || len(aboutNotices()) != 0 {
		t.Fatalf("notices are off, yet asked %d times, notes %+v", len(n.asked), aboutNotices())
	}

	w.notifyCommand([]string{"on"})
	for range 2 {
		needOwner()
		select {
		case <-n.asked:
		case <-time.After(5 * time.Second):
			t.Fatal("no notice was tried")
		}
	}
	deadline := time.Now().Add(5 * time.Second)
	for len(aboutNotices()) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	// Later notices on the same machine say nothing more.
	w.attentionFailure("desktop", n.Notify(ctx, "", ""))
	notes := aboutNotices()
	if len(notes) != 1 || notes[0].Err {
		t.Fatalf("notes %+v", notes)
	}
	// The line on the Board itself carries the command, not only the opened note.
	if line := noteActivityText(notes[0].Text); !strings.Contains(line, "sudo apt install libnotify-bin") {
		t.Fatalf("Activity shows %q", line)
	}
}
