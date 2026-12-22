package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/sessiontest"
	"github.com/Zen1th53/marshal/internal/hostlog"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/statepath"
)

var crashCaps = chattransport.Capabilities{Resume: true, Permissions: true}

// loggedDriver writes to a file what its provider got, so that the test still
// knows it after the host was killed.
type loggedDriver struct {
	*hostChatDriver
	log  string
	step func(string)
}

func newLoggedDriver(log string, step func(string)) *loggedDriver {
	return &loggedDriver{hostChatDriver: newHostChatDriver(crashCaps), log: log, step: step}
}

func (d *loggedDriver) factory() chattransport.DriverFactory {
	return func(o chattransport.DriverOptions) (chattransport.SessionDriver, error) {
		d.Driver = d.script.Driver(o)
		return d, nil
	}
}

func (d *loggedDriver) write(line string) {
	f, err := os.OpenFile(d.log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err == nil {
		_, err = fmt.Fprintln(f, line)
		err = errors.Join(err, f.Close())
	}
	if err != nil {
		panic(err)
	}
}

func (d *loggedDriver) Start(ctx context.Context, s chattransport.Session) error {
	d.step("before launch")
	d.write("launch " + s.SessionID)
	err := d.hostChatDriver.Start(ctx, s)
	d.step("after launch")
	return err
}

func (d *loggedDriver) Send(ctx context.Context, turn chattransport.Turn, how chattransport.Delivery) error {
	err := d.hostChatDriver.Send(ctx, turn, how)
	if err == nil {
		d.write("got " + turn.ID)
	}
	return err
}

func logged(t *testing.T, log, what string) (lines []string) {
	t.Helper()
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(data)) {
		if rest, ok := strings.CutPrefix(strings.TrimSuffix(line, "\n"), what+" "); ok {
			lines = append(lines, rest)
		}
	}
	return lines
}

func recoverWith(d *loggedDriver) func(HostConversation) (HostSessionStart, error) {
	return func(HostConversation) (HostSessionStart, error) { return HostSessionStart{Driver: d.factory()}, nil }
}

const crashHostEnv = "MARSHAL_TEST_CRASH_HOST"

// TestCrashHostProcess is not a test. The tests below run it as a host that is
// killed.
func TestCrashHostProcess(t *testing.T) {
	args := strings.Split(os.Getenv(crashHostEnv), "|")
	if len(args) != 4 {
		t.Skip("only for the tests that kill a host")
	}
	role, at, root, log := args[0], args[1], args[2], args[3]
	step := func(name string) {
		if name == at {
			_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
			select {}
		}
	}
	h := serveTestHost(t, root)
	driver := newLoggedDriver(log, step)
	if role == "recover" {
		t.Fatalf("the host was not killed: %v", h.Sessions().Recover(t.Context(), recoverWith(driver)))
	}
	session, err := h.Sessions().Open(t.Context(), HostSessionStart{ID: "chat", Provider: "fake", Driver: driver.factory()})
	if err != nil {
		t.Fatal(err)
	}
	chat := &hostChat{HostSession: session, t: t, host: h, driver: driver.hostChatDriver}
	// The first message is on its way while the second one is saved. The host
	// dies only when both are, or the next one would have nothing to go on with.
	saved := make(chan struct{})
	whenSaved := func(name string) { <-saved; step(name) }
	chat.outbox.step, chat.queue.step = whenSaved, whenSaved
	for _, m := range []HostMessage{{ID: "one", Text: "text of one", Notice: role == "notice"}, {ID: "two", Text: "text of two"}} {
		if _, err := chat.Send(t.Context(), m); err != nil {
			t.Fatal(err)
		}
	}
	close(saved)
	chat.received("one")
	if at == "asked" {
		driver.Ask("call")
		chat.ask()
	}
	step("asked")
	step("answering")
	driver.Say("the answer")
	driver.Finish()
	time.Sleep(time.Minute)
	t.Fatal("the host was not killed")
}

func killHost(t *testing.T, role, at, root, log string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestCrashHostProcess$")
	cmd.Env = append(os.Environ(), crashHostEnv+"="+strings.Join([]string{role, at, root, log}, "|"))
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	var exit *exec.ExitError
	if ctx.Err() != nil || !errors.As(err, &exit) {
		t.Fatalf("the host was not killed at %q: %v\n%s", at, err, out.String())
	}
	if status, ok := exit.Sys().(syscall.WaitStatus); !ok || !status.Signaled() || status.Signal() != syscall.SIGKILL {
		t.Fatalf("the host was not killed at %q: %v\n%s", at, err, out.String())
	}
}

func onlyConversation(t *testing.T, h *servedHost) HostConversation {
	t.Helper()
	all := h.Sessions().Conversations()
	if len(all) != 1 {
		t.Fatalf("conversations %+v", all)
	}
	return all[0]
}

// A real host process is killed in each state of a message. The next host shows
// the truth before anybody joins, continues the provider once and sends nothing
// again that may have arrived.
func TestHostKilledInEachMessageState(t *testing.T) {
	for _, c := range []struct {
		role, at string
		settled  hostlog.MessageState // of the first message
		shown    string               // the last thing the transcript says of its turn
		arrived  int                  // how often it had arrived at the kill
	}{
		{"chat", "taken", hostlog.MessageIntent, "", 0},
		{"chat", "claimed", hostlog.MessageUncertain, "", 0},
		{"chat", "sent", hostlog.MessageUncertain, `"interrupted"`, 1},
		{"chat", "answering", hostlog.MessageUncertain, `"interrupted"`, 1},
		{"chat", "asked", hostlog.MessageUncertain, `"interrupted"`, 1},
		{"chat", "completed", hostlog.MessageCompleted, `"result"`, 1},
		{"notice", "sent", hostlog.MessageInterrupted, "", 1},
	} {
		t.Run(c.role+" "+c.at, func(t *testing.T) {
			hostTestHome(t)
			root, log := diffTestRepo(t), filepath.Join(t.TempDir(), "log")
			killHost(t, c.role, c.at, root, log)

			h := serveTestHost(t, root)
			s := h.Sessions()
			if got := onlyConversation(t, h); got.Recovery.State != HostRecoveryLost || got.Recovery.Reason == "" {
				t.Errorf("before it is continued: %+v", got.Recovery)
			}
			journal, err := s.Journal(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if r, err := journal.Receipt(t.Context(), "one"); err != nil || r.State != c.settled {
				t.Errorf("the message is %q, want %q: %v", r.State, c.settled, err)
			}
			if m, err := journal.Queued(t.Context(), "chat", "two"); err != nil || m.State != hostlog.MessageIntent {
				t.Fatalf("the waiting message is %q: %v", m.State, err)
			}
			page, err := journal.ReadTranscript(t.Context(), hostlog.TranscriptCursor{Session: "chat"}, 100)
			if err != nil {
				t.Fatal(err)
			}
			last := ""
			for _, r := range page.Records {
				if r.Turn == "one" {
					last = string(r.Payload)
				}
			}
			if (c.shown == "") != (last == "") || !strings.Contains(last, c.shown) {
				t.Errorf("the transcript ends the turn with %q, want %s", last, c.shown)
			}
			if c.at == "asked" {
				d := closedRequest(t, journal)
				if err := decideClosed(h, d); !errors.Is(err, hostlog.ErrDecisionEnded) {
					t.Errorf("an answer for a provider that is gone: %v", err)
				}
			}

			driver := newLoggedDriver(log, func(string) {})
			for range 2 {
				if err := s.Recover(t.Context(), recoverWith(driver)); err != nil {
					t.Fatal(err)
				}
			}
			if launches := logged(t, log, "launch"); !slices.Equal(launches, []string{"", "fake-session-1"}) {
				t.Errorf("launches %q", launches)
			}
			session, err := s.Session("chat")
			if err != nil {
				t.Fatal(err)
			}
			chat := &hostChat{HostSession: session, t: t, host: h, driver: driver.hostChatDriver}
			if state := chat.State(); !state.Running || state.Conversation.Recovery != (HostRecovery{}) {
				t.Errorf("after it was continued: %+v", state)
			}
			if c.settled == hostlog.MessageUncertain {
				// The queue waits for the owner's word, and it counts once.
				chat.Wake()
				time.Sleep(100 * time.Millisecond)
				chat.receivedAre()
				if err := chat.Arrived(t.Context(), "one"); err != nil {
					t.Fatal(err)
				}
				_ = chat.Arrived(t.Context(), "one")
			}
			if c.settled == hostlog.MessageIntent {
				chat.received("one")
				driver.Finish()
			}
			chat.received("two")
			driver.Finish()
			chat.idle()
			got := logged(t, log, "got")
			want := c.arrived
			if c.settled == hostlog.MessageIntent {
				want = 1
			}
			count := func(id string) (n int) {
				for _, one := range got {
					if one == id {
						n++
					}
				}
				return n
			}
			if count("one") != want || count("two") != 1 || len(got) != want+1 {
				t.Errorf("the provider got %q in all", got)
			}
		})
	}
}

func closedRequest(t *testing.T, journal *hostlog.Store) string {
	t.Helper()
	page, err := journal.Read(t.Context(), hostlog.Cursor{Session: "chat"}, 1000)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range page.Records {
		if r.Kind == hostlog.RecordDecisionClosed && strings.Contains(string(r.Payload), `"ended"`) {
			_, id, _ := strings.Cut(string(r.Payload), `"id":"`)
			id, _, _ = strings.Cut(id, `"`)
			return id
		}
	}
	t.Fatal("nobody recorded that the request can no longer be answered")
	return ""
}

func decideClosed(h *servedHost, id string) error {
	d, err := h.Sessions().Decisions().log.Get(h.t.Context(), id)
	if err != nil {
		return err
	}
	_, err = h.Sessions().Decisions().Answer(h.owner, SessionDecisionAnswer{ID: id, Shown: d.DecisionBinding, Choice: SessionDecisionAllow, Surface: "terminal"})
	return err
}

// The host is killed while it continues a conversation, before and after the
// provider was launched. The attempt counts in both cases.
func TestHostKilledDuringRecoveryDoesNotContinueTwice(t *testing.T) {
	for at, launched := range map[string][]string{
		"before launch": {""},
		"after launch":  {"", "fake-session-1"},
	} {
		t.Run(at, func(t *testing.T) {
			hostTestHome(t)
			root, log := diffTestRepo(t), filepath.Join(t.TempDir(), "log")
			killHost(t, "chat", "answering", root, log)
			killHost(t, "recover", at, root, log)

			h := serveTestHost(t, root)
			s := h.Sessions()
			driver := newLoggedDriver(log, func(string) {})
			if got := onlyConversation(t, h); got.Recovery.State != HostRecoveryCutOff || !got.Recovery.Stopped() {
				t.Errorf("recovery %+v", got.Recovery)
			}
			if err := s.Recover(t.Context(), recoverWith(driver)); err != nil {
				t.Error(err)
			}
			start := HostSessionStart{ID: "chat", Provider: "fake", Driver: driver.factory()}
			if _, err := s.Open(t.Context(), start); !errors.Is(err, ErrNotContinued) || !errors.Is(err, model.ErrUnavailable) {
				t.Errorf("it was opened again: %v", err)
			}
			if _, err := s.Session("chat"); !errors.Is(err, ErrNotContinued) {
				t.Errorf("a client reads: %v", err)
			}
			if launches := logged(t, log, "launch"); !slices.Equal(launches, launched) {
				t.Errorf("launches %q, want %q", launches, launched)
			}
			// The owner can want it all the same.
			start.Again = true
			if _, err := s.Open(t.Context(), start); err != nil {
				t.Fatal(err)
			}
			if launches := logged(t, log, "launch"); !slices.Equal(launches, append(launched, "fake-session-1")) {
				t.Errorf("launches %q", launches)
			}
			if got := onlyConversation(t, h); got.Recovery != (HostRecovery{}) {
				t.Errorf("recovery %+v", got.Recovery)
			}
			if got := logged(t, log, "got"); !slices.Equal(got, []string{"one"}) {
				t.Errorf("the provider got %q", got)
			}
		})
	}
}

// leaveCrashed ends a host in an orderly way and then writes into its journal
// that it died with the conversations open.
func leaveCrashed(t *testing.T, h *servedHost, more func(*hostlog.Store), ids ...string) {
	t.Helper()
	path, project := statepath.Path(h.runtime.ProjectRoot(), hostlog.FileName), h.runtime.ProjectIdentity()
	h.end()
	journal, err := hostlog.Open(t.Context(), path, hostlog.Options{Project: project})
	if err != nil {
		t.Fatal(err)
	}
	defer journal.Close()
	for _, id := range ids {
		for _, state := range []hostlog.CheckpointState{hostlog.CheckpointStarting, hostlog.CheckpointRunning} {
			if _, _, err := journal.SaveCheckpoint(t.Context(), id, 1, state, ""); err != nil {
				t.Fatal(err)
			}
		}
	}
	if more != nil {
		more(journal)
	}
}

func finishTurnOf(c *hostChat, id string) {
	c.say(id)
	c.received(id)
	c.driver.Say("the answer to " + id)
	c.driver.Finish()
	c.idle()
}

func TestRefusedContinuationKeepsTheHistory(t *testing.T) {
	for name, refuse := range map[string]func(*hostChatDriver) HostSessionStart{
		"it says no": func(d *hostChatDriver) HostSessionStart {
			d.script.Fail(sessiontest.StepStart, sessiontest.Refuse)
			return HostSessionStart{Driver: d.factory()}
		},
		"it ends at once": func(d *hostChatDriver) HostSessionStart {
			return HostSessionStart{Driver: func(o chattransport.DriverOptions) (chattransport.SessionDriver, error) {
				d.Driver = d.script.Driver(o)
				return &silentStart{hostChatDriver: d, events: make(chan chattransport.Observation, 4), generation: o.Generation}, nil
			}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			hostTestHome(t)
			root := diffTestRepo(t)
			h := serveTestHost(t, root)
			chat := startHostChat(t, h, "chat", crashCaps)
			finishTurnOf(chat, "one")
			leaveCrashed(t, h, nil, "chat")

			h = serveTestHost(t, root)
			s := h.Sessions()
			next := newHostChatDriver(crashCaps)
			err := s.Recover(t.Context(), func(HostConversation) (HostSessionStart, error) { return refuse(next), nil })
			if name == "it says no" && !errors.Is(err, ErrNotContinued) {
				t.Errorf("recover: %v", err)
			}
			chat.until("the refusal is known", func() bool { return onlyConversation(t, h).Recovery.State == HostRecoveryRefused })
			if got := onlyConversation(t, h).Recovery; !got.Stopped() || got.Reason == "" {
				t.Errorf("recovery %+v", got)
			}
			journal, err := s.Journal(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			page, err := ReadSessionTranscript(t.Context(), journal, hostlog.TranscriptCursor{Session: "chat"}, 100)
			if err != nil || !slices.ContainsFunc(page.Records, func(r SessionTranscriptRecord) bool { return r.Event.Text == "the answer to one" }) {
				t.Errorf("the history is %+v, %v", page.Records, err)
			}
			// A new conversation starts beside it.
			fresh := newHostChatDriver(crashCaps)
			if _, err := s.Open(t.Context(), HostSessionStart{Provider: "fake", Driver: fresh.factory()}); err != nil {
				t.Fatal(err)
			}
			h.end()

			// It is remembered, so the next host does not try by itself either.
			h = serveTestHost(t, root)
			if err := h.Sessions().Recover(t.Context(), func(c HostConversation) (HostSessionStart, error) {
				return HostSessionStart{}, fmt.Errorf("%s was tried", c.ID)
			}); err != nil {
				t.Error(err)
			}
			if _, err := h.Sessions().Open(t.Context(), HostSessionStart{ID: "chat", Provider: "fake", Driver: fresh.factory()}); !errors.Is(err, ErrNotContinued) {
				t.Errorf("open: %v", err)
			}
			again := newHostChatDriver(crashCaps)
			if _, err := h.Sessions().Open(t.Context(), HostSessionStart{ID: "chat", Provider: "fake", Driver: again.factory(), Again: true}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// silentStart is a provider whose program starts and then ends without a word
// about its session.
type silentStart struct {
	*hostChatDriver
	events     chan chattransport.Observation
	generation uint64
}

func (d *silentStart) Start(context.Context, chattransport.Session) error {
	d.events <- chattransport.Observation{Generation: d.generation, Event: &chattransport.Event{Kind: chattransport.EventExit, Text: "no such session", IsError: true}}
	return nil
}
func (d *silentStart) Events() <-chan chattransport.Observation { return d.events }
func (d *silentStart) Close() error {
	err := d.hostChatDriver.Close()
	close(d.events)
	return err
}

// Only what ran at the crash is continued, and one conversation that cannot be
// read does not keep the others back.
func TestRecoveryTakesEachConversationForItself(t *testing.T) {
	hostTestHome(t)
	root := diffTestRepo(t)
	h := serveTestHost(t, root)
	for _, id := range []string{"broken", "closed", "good", "nameless"} {
		finishTurnOf(startHostChat(t, h, id, crashCaps), id+"-1")
	}
	revision, tree, err := h.Sessions().PresentWork(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Sessions().Decisions().AskOwner(t.Context(), SessionDecisionRequest{ID: "plan", Session: "good", Revision: revision, Tree: tree,
		Subject: []byte("a plan"), Choices: []string{"yes", "no"}, Question: "Is the plan right?"}); err != nil {
		t.Fatal(err)
	}
	leaveCrashed(t, h, func(journal *hostlog.Store) {
		if _, err := journal.AppendTranscript(t.Context(), "broken", hostlog.TranscriptEntry{Entry: hostlog.Entry{Kind: "strange"}, Shown: true}); err != nil {
			t.Fatal(err)
		}
		if _, err := journal.Append(t.Context(), hostSessionIndex, hostlog.Entry{Kind: hostSessionKind,
			Payload: hostlog.Payload(`{"id":"nameless","provider":"fake","generation":9}`)}); err != nil {
			t.Fatal(err)
		}
	}, "broken", "good", "nameless")

	h = serveTestHost(t, root)
	s := h.Sessions()
	if len(h.told) != 1 || !strings.Contains(h.told[0], "broken") {
		t.Errorf("the owner reads %q", h.told)
	}
	if pending, err := s.Decisions().Pending(t.Context(), ""); err != nil || len(pending) != 1 || pending[0].ID != "plan" {
		t.Errorf("Marshal's own question: %+v, %v", pending, err)
	}
	var tried []string
	err = s.Recover(t.Context(), func(c HostConversation) (HostSessionStart, error) {
		tried = append(tried, c.ID)
		return HostSessionStart{Driver: newHostChatDriver(crashCaps).factory()}, nil
	})
	slices.Sort(tried)
	if !slices.Equal(tried, []string{"good", "nameless"}) {
		t.Errorf("tried %q", tried)
	}
	// A fresh provider session under an old history would forget it silently.
	if !errors.Is(err, ErrNotContinued) || !strings.Contains(err.Error(), "nameless") || strings.Contains(err.Error(), "good") {
		t.Errorf("recover: %v", err)
	}
	states := map[string]HostRecoveryState{}
	for _, c := range s.Conversations() {
		states[c.ID] = c.Recovery.State
	}
	if states["broken"] != HostRecoveryUnreadable || states["closed"] != HostRecoveryNone || states["good"] != HostRecoveryNone || states["nameless"] != HostRecoveryRefused {
		t.Errorf("states %v", states)
	}
	if session, err := s.Session("good"); err != nil || !session.State().Running {
		t.Errorf("the good one does not run: %v", err)
	}
	if _, err := s.Open(t.Context(), HostSessionStart{ID: "broken", Provider: "fake", Driver: newHostChatDriver(crashCaps).factory()}); err == nil {
		t.Error("a conversation that is not settled was started")
	}
}

// A start that was not possible, such as with a signed-out provider, is no attempt.
func TestRecoveryWithoutADriverCanBeRepeated(t *testing.T) {
	hostTestHome(t)
	root := diffTestRepo(t)
	h := serveTestHost(t, root)
	finishTurnOf(startHostChat(t, h, "chat", crashCaps), "one")
	leaveCrashed(t, h, nil, "chat")
	h = serveTestHost(t, root)
	signedOut := errors.New("signed out")
	if err := h.Sessions().Recover(t.Context(), func(HostConversation) (HostSessionStart, error) { return HostSessionStart{}, signedOut }); !errors.Is(err, signedOut) {
		t.Error(err)
	}
	driver := newHostChatDriver(crashCaps)
	if err := h.Sessions().Recover(t.Context(), func(HostConversation) (HostSessionStart, error) {
		return HostSessionStart{Driver: driver.factory()}, nil
	}); err != nil {
		t.Fatal(err)
	}
	if launches := driver.script.Launches(); !slices.Equal(launches, []string{"fake-session-1"}) {
		t.Errorf("launches %q", launches)
	}
	if err := (*HostSessions)(nil).Recover(t.Context(), nil); err != nil {
		t.Errorf("a host without conversations: %v", err)
	}
}
