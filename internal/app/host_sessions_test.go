package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/sessiontest"
	"github.com/Zen1th53/marshal/internal/hostlog"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/statepath"
)

// hostChatDriver is the scripted driver, which also keeps what came with each
// message and answers questions.
type hostChatDriver struct {
	*sessiontest.Driver
	script *sessiontest.Provider

	mu      sync.Mutex
	sent    map[string][]chattransport.Attachment
	answers [][]chattransport.Answer
}

func newHostChatDriver(caps chattransport.Capabilities) *hostChatDriver {
	return &hostChatDriver{script: sessiontest.NewProvider(caps), sent: map[string][]chattransport.Attachment{}}
}

func (d *hostChatDriver) factory() chattransport.DriverFactory {
	return func(o chattransport.DriverOptions) (chattransport.SessionDriver, error) {
		d.Driver = d.script.Driver(o)
		return d, nil
	}
}

func (d *hostChatDriver) Send(ctx context.Context, turn chattransport.Turn, how chattransport.Delivery) error {
	d.mu.Lock()
	d.sent[turn.ID] = how.Attachments
	d.mu.Unlock()
	return d.Driver.Send(ctx, turn, how)
}

func (d *hostChatDriver) Answer(_ context.Context, _ chattransport.PermissionAsk, answers []chattransport.Answer) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.answers = append(d.answers, answers)
	return nil
}

// hostChat is a conversation of a served host with the scripted provider.
type hostChat struct {
	*HostSession
	t      *testing.T
	host   *servedHost
	driver *hostChatDriver
}

func startHostChat(t *testing.T, h *servedHost, id string, caps chattransport.Capabilities) *hostChat {
	t.Helper()
	return openHostChat(t, h, id, newHostChatDriver(caps))
}

func openHostChat(t *testing.T, h *servedHost, id string, driver *hostChatDriver) *hostChat {
	t.Helper()
	session, err := h.Sessions().Open(t.Context(), HostSessionStart{ID: id, Provider: "fake", Driver: driver.factory()})
	if err != nil {
		t.Fatal(err)
	}
	return &hostChat{HostSession: session, t: t, host: h, driver: driver}
}

// reopen continues the conversation in another host, with the same provider.
func (c *hostChat) reopen(h *servedHost) *hostChat {
	c.t.Helper()
	return openHostChat(c.t, h, c.ID(), &hostChatDriver{script: c.driver.script, sent: map[string][]chattransport.Attachment{}})
}

func (c *hostChat) say(id string) {
	c.t.Helper()
	if _, err := c.Send(c.t.Context(), HostMessage{ID: id, Text: "text of " + id}); err != nil {
		c.t.Fatal(err)
	}
}

func (c *hostChat) until(what string, done func() bool) {
	c.t.Helper()
	for deadline := time.Now().Add(30 * time.Second); !done(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			c.t.Fatalf("%s: never; %+v", what, c.State())
		}
	}
}

func (c *hostChat) got() (ids []string) {
	for _, turn := range c.driver.script.Received() {
		ids = append(ids, turn.ID)
	}
	return ids
}

func (c *hostChat) received(id string) {
	c.t.Helper()
	c.until("the provider gets "+id, func() bool { return slices.Contains(c.got(), id) && c.receipt(id) != hostlog.MessageSending })
}

func (c *hostChat) receivedAre(ids ...string) {
	c.t.Helper()
	if got := c.got(); !slices.Equal(got, ids) {
		c.t.Errorf("the provider got %q, want %q", got, ids)
	}
}

func (c *hostChat) receipt(id string) hostlog.MessageState {
	r, err := c.journal.Receipt(context.Background(), id)
	if err != nil {
		return ""
	}
	return r.State
}

func (c *hostChat) idle() {
	c.t.Helper()
	c.until("the turn ends", func() bool { return !c.busy() })
}

func (c *hostChat) open() []hostlog.QueuedMessage {
	c.t.Helper()
	open, err := c.Queue().Open(c.t.Context())
	if err != nil {
		c.t.Fatal(err)
	}
	return open
}

func (c *hostChat) ask() HostAsk {
	c.t.Helper()
	c.until("a request arrives", func() bool { return len(c.Asks()) == 1 })
	return c.Asks()[0]
}

// transcriptText is what the transcript has, as it was saved.
func (c *hostChat) transcriptText() string {
	c.t.Helper()
	page, err := c.journal.ReadTranscript(c.t.Context(), hostlog.TranscriptCursor{Session: c.ID()}, 200)
	if err != nil {
		c.t.Fatal(err)
	}
	var text strings.Builder
	for _, r := range page.Records {
		text.Write(r.Payload)
		text.WriteByte('\n')
	}
	return text.String()
}

func TestConversationOutlivesItsClient(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	driver := newHostChatDriver(chattransport.Capabilities{Resume: true})
	client, gone := context.WithCancel(t.Context())
	session, err := h.Sessions().Open(client, HostSessionStart{ID: "chat", Provider: "fake", Driver: driver.factory()})
	if err != nil {
		t.Fatal(err)
	}
	chat := &hostChat{HostSession: session, t: t, host: h, driver: driver}
	live := chat.Follow(client)
	if _, err := chat.Send(client, HostMessage{ID: "one", Text: "work"}); err != nil {
		t.Fatal(err)
	}
	if _, err := chat.Send(client, HostMessage{ID: "two", Text: "more work"}); err != nil {
		t.Fatal(err)
	}
	chat.received("one")
	gone()
	for range live { // it ends with its client
	}
	driver.Say("written while nobody looked")
	driver.Finish()
	chat.received("two") // the queue goes on as well
	driver.Finish()
	chat.idle()
	if text := chat.transcriptText(); !strings.Contains(text, "written while nobody looked") {
		t.Errorf("the transcript is %s", text)
	}
	if one, two := chat.receipt("one"), chat.receipt("two"); one != hostlog.MessageCompleted || two != hostlog.MessageCompleted {
		t.Errorf("receipts %s and %s", one, two)
	}
	// A second terminal gets the same process.
	if again, err := h.Sessions().Open(t.Context(), HostSessionStart{ID: "chat", Provider: "fake", Driver: driver.factory()}); err != nil || again != session || len(driver.script.Launches()) != 1 {
		t.Errorf("a second provider was started: %v %q", err, driver.script.Launches())
	}
	if _, err := h.Sessions().Open(t.Context(), HostSessionStart{ID: "chat", Provider: "other", Driver: driver.factory()}); !errors.Is(err, model.ErrConflict) {
		t.Errorf("another provider: %v", err)
	}
}

func TestJournalUsesTheEpochOfTheLiveCursor(t *testing.T) {
	hostTestHome(t)
	root := diffTestRepo(t)
	epoch := func() string {
		h := serveTestHost(t, root)
		defer h.end()
		chat := startHostChat(t, h, "chat", chattransport.Capabilities{Resume: true})
		events, err := h.Subscribe(t.Context(), control.Cursor{})
		if err != nil {
			t.Fatal(err)
		}
		defer events.Close()
		if _, err := chat.Send(t.Context(), HostMessage{ID: "m-" + h.hub.Cursor().HostEpoch, Text: "hello"}); err != nil {
			t.Fatal(err)
		}
		live := (<-events.Events()).Cursor.HostEpoch
		if journal, err := h.Sessions().Journal(t.Context()); err != nil || live == "" || journal.HostEpoch() != live {
			t.Errorf("the journal has another epoch than the live event %q: %v", live, err)
		}
		return live
	}
	if first, second := epoch(), epoch(); first == second {
		t.Error("two hosts have one epoch")
	}
}

func TestProviderThatEndedIsContinued(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	chat := startHostChat(t, h, "chat", chattransport.Capabilities{Resume: true, Permissions: true})
	chat.say("one")
	chat.received("one")
	chat.driver.Ask("call")
	ask := chat.ask()
	chat.driver.script.Fail(sessiontest.StepOutput, sessiontest.Crash)
	chat.driver.Say("lost")
	chat.until("the process ends", func() bool { return !chat.State().Running && !chat.busy() })
	chat.until("the request ends", func() bool { return len(chat.Asks()) == 0 })
	if err := chat.Decide(h.owner, HostAnswer{ID: ask.Decision.ID, Allow: true}); !errors.Is(err, hostlog.ErrDecisionEnded) {
		t.Errorf("an answer for a process that is gone: %v", err)
	}
	// Nobody knows what became of it, so nothing is sent before the owner says.
	chat.until("the message is uncertain", func() bool { return chat.receipt("one") == hostlog.MessageUncertain })
	chat.say("two")
	time.Sleep(50 * time.Millisecond)
	chat.receivedAre("one")
	if err := chat.Arrived(t.Context(), "one"); err != nil {
		t.Fatal(err)
	}
	chat.received("two")
	chat.receivedAre("one", "two")
	if state := chat.State(); state.Conversation.Generation != 2 || !state.Running || state.Turn != "two" {
		t.Errorf("state %+v", state)
	}
	if known := h.Sessions().Conversations(); len(known) != 1 || known[0].Generation != 2 {
		t.Errorf("recorded %+v", known)
	}
}

// A provider that ends right after each start is not started over and over.
func TestProviderThatCannotStartIsTriedOnce(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	chat := startHostChat(t, h, "chat", chattransport.Capabilities{Resume: true})
	chat.driver.script.Fail(sessiontest.StepOutput, sessiontest.Crash)
	chat.driver.Say("lost")
	chat.until("the process ends", func() bool { return !chat.State().Running })
	for range 5 {
		chat.driver.script.Fail(sessiontest.StepResume, sessiontest.Refuse)
	}
	chat.say("one")
	chat.until("the reason is known", func() bool { return chat.State().Trouble != "" })
	for range 3 {
		chat.Wake()
	}
	time.Sleep(50 * time.Millisecond)
	if open := chat.open(); len(open) != 1 || open[0].State != hostlog.MessageIntent {
		t.Errorf("waiting: %+v", open)
	}
	chat.receivedAre()
	if generation := h.Sessions().Conversations()[0].Generation; generation != 2 {
		t.Errorf("%d starts were recorded", generation)
	}
}

func TestStopHoldsMessagesAndNotices(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	chat := startHostChat(t, h, "chat", chattransport.Capabilities{Resume: true, Interrupt: true})
	chat.say("one")
	chat.received("one")
	chat.say("two")
	if err := chat.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	chat.idle()
	if _, err := chat.Send(t.Context(), HostMessage{ID: "notice", Text: "a worker is done", Notice: true}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	chat.receivedAre("one")
	// What the owner writes after the stop goes out, and the notice with it.
	chat.say("three")
	chat.until("a message goes out", func() bool { return len(chat.got()) == 2 })
	chat.driver.Finish()
	chat.until("the next one goes out", func() bool { return len(chat.got()) == 3 })
	chat.driver.Finish()
	chat.idle()
	if got := chat.got(); slices.Contains(got, "two") {
		t.Fatalf("a held message was sent: %q", got)
	}
	if err := chat.Continue(t.Context()); err != nil {
		t.Fatal(err)
	}
	chat.received("two")
}

// Nobody can answer a request that is not recorded, so the provider gets a no.
func TestRequestThatCannotBeRecordedIsRefused(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	chat := startHostChat(t, h, "chat", chattransport.Capabilities{Permissions: true})
	broken, err := hostlog.Open(t.Context(), filepath.Join(t.TempDir(), hostlog.FileName), hostlog.Options{Project: h.runtime.ProjectIdentity()})
	if err != nil {
		t.Fatal(err)
	}
	s := h.Sessions()
	decisions, err := h.runtime.NewHostSessionDecisions(h.owner, broken, s.facts)
	if err != nil {
		t.Fatal(err)
	}
	if err := broken.Close(); err != nil {
		t.Fatal(err)
	}
	chat.say("one")
	chat.received("one")
	s.mu.Lock()
	working := s.decisions
	s.decisions = decisions
	s.mu.Unlock()
	answer := chat.driver.Ask("call")
	select {
	case got := <-answer:
		if got.Allow || got.Message == "" {
			t.Errorf("the provider got %+v", got)
		}
	case <-time.After(30 * time.Second):
		t.Error("the provider waits without an end")
	}
	s.mu.Lock()
	s.decisions = working
	s.mu.Unlock()
	if len(chat.Asks()) != 0 || chat.State().Trouble == "" {
		t.Errorf("state %+v", chat.State())
	}
}

func hostedCommand(h *servedHost, request, session string, op control.Operation) control.Command {
	return control.Command{RequestID: request, IdempotencyKey: request, ProjectID: h.runtime.ProjectIdentity(), TargetID: session, Operation: op}
}

func TestChatSendUsesTheJournal(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	chat := startHostChat(t, h, "chat", chattransport.Capabilities{Pictures: true})
	pictures := h.Sessions().Pictures()
	first, second, foreign := putPicture(t, pictures, "chat"), putPicture(t, pictures, "chat"), putPicture(t, pictures, "other")
	send := control.ChatSend{Session: "chat", TurnID: "one", Text: "look at these", Attachments: first + "," + second}

	for name, bad := range map[string]struct {
		ctx     context.Context
		command control.Command
		want    error
	}{
		"not the owner":        {t.Context(), hostedCommand(h, "r0", "chat", send), authz.ErrDenied},
		"another target":       {h.owner, hostedCommand(h, "r0", "elsewhere", send), model.ErrInvalid},
		"unknown conversation": {h.owner, hostedCommand(h, "r0", "none", control.ChatSend{Session: "none", TurnID: "one", Text: "x"}), model.ErrNotFound},
		"another provider":     {h.owner, hostedCommand(h, "r0", "chat", control.ChatSend{Session: "chat", Provider: "claude", TurnID: "one", Text: "x"}), model.ErrConflict},
		"foreign picture":      {h.owner, hostedCommand(h, "r0", "chat", control.ChatSend{Session: "chat", TurnID: "one", Text: "x", Attachments: foreign}), model.ErrInvalid},
		"no picture":           {h.owner, hostedCommand(h, "r0", "chat", control.ChatSend{Session: "chat", TurnID: "one", Text: "x", Attachments: "../state.db"}), model.ErrInvalid},
		"too many":             {h.owner, hostedCommand(h, "r0", "chat", control.ChatSend{Session: "chat", TurnID: "one", Text: "x", Attachments: strings.Repeat(first+",", 8) + first}), model.ErrInvalid},
		"a chat without them":  {h.owner, hostedCommand(h, "r0", "launch", control.ChatSend{Launch: "launch", TurnID: "one", Text: "x", Attachments: first}), model.ErrInvalid},
	} {
		if _, err := h.Submit(bad.ctx, bad.command); !errors.Is(err, bad.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(chat.open()) != 0 {
		t.Fatalf("a refused message waits: %+v", chat.open())
	}

	receipt, err := h.Submit(h.owner, hostedCommand(h, "r1", "chat", send))
	if err != nil || receipt.State != control.Accepted {
		t.Fatalf("%+v %v", receipt, err)
	}
	chat.received("one")
	chat.driver.mu.Lock()
	sent := chat.driver.sent["one"]
	chat.driver.mu.Unlock()
	if len(sent) != 2 || !sent[0].Picture() || len(sent[0].Data) == 0 {
		t.Errorf("the provider got %d pictures", len(sent))
	}
	other := send
	other.Text = "something else"
	if _, err := h.Submit(h.owner, hostedCommand(h, "r1", "chat", other)); !errors.Is(err, model.ErrConflict) {
		t.Errorf("the same request with another text: %v", err)
	}
	if _, err := h.Submit(h.owner, hostedCommand(h, "r2", "chat", other)); !errors.Is(err, model.ErrConflict) {
		t.Errorf("the same message with another text: %v", err)
	}
	chat.driver.Finish()
	chat.idle()
	// Another request for the same message has no second effect.
	for _, request := range []string{"r1", "r3"} {
		if receipt, err := h.Submit(h.owner, hostedCommand(h, request, "chat", send)); err != nil || receipt.State != control.Completed {
			t.Errorf("%s: %+v %v", request, receipt, err)
		}
	}
	if receipt, err := h.Receipt(t.Context(), "r3"); err != nil || receipt.State != control.Completed {
		t.Errorf("receipt %+v %v", receipt, err)
	}
	chat.receivedAre("one")
	chat.until("the pictures are removed", func() bool { return pictures.Check("chat", []string{first}) != nil })
}

func TestPictureThatIsGoneKeepsItsMessage(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	chat := startHostChat(t, h, "chat", chattransport.Capabilities{Pictures: true})
	picture := putPicture(t, h.Sessions().Pictures(), "chat")
	chat.say("one")
	chat.received("one")
	if _, err := chat.Send(t.Context(), HostMessage{ID: "two", Text: "with a picture", Pictures: []string{picture}}); err != nil {
		t.Fatal(err)
	}
	if err := h.Sessions().Pictures().Remove("chat", picture); err != nil {
		t.Fatal(err)
	}
	chat.driver.Finish()
	chat.until("the message is refused", func() bool {
		open := chat.open()
		return len(open) == 1 && open[0].State == hostlog.MessageRefused && string(open[0].Text) == "with a picture"
	})
	chat.receivedAre("one")
}

func TestChatDecideAnswersARecordedRequest(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	chat := startHostChat(t, h, "chat", chattransport.Capabilities{Permissions: true})
	chat.say("one")
	chat.received("one")
	answer := chat.driver.Ask("call")
	ask := chat.ask()
	decide := control.ChatDecide{Session: "chat", AskID: ask.Decision.ID, ToolName: "Bash", Input: `{ "command": "make check" }`, Allow: true}
	changed := decide
	changed.Input = `{"command":"make install"}`
	if _, err := h.Submit(h.owner, hostedCommand(h, "r1", "chat", changed)); !errors.Is(err, model.ErrConflict) {
		t.Errorf("a yes for another command: %v", err)
	}
	if _, err := h.Submit(t.Context(), hostedCommand(h, "r2", "chat", decide)); !errors.Is(err, authz.ErrDenied) {
		t.Errorf("a yes of somebody else: %v", err)
	}
	if receipt, err := h.Submit(h.owner, hostedCommand(h, "r3", "chat", decide)); err != nil || receipt.State != control.Completed {
		t.Fatalf("%+v %v", receipt, err)
	}
	if got := <-answer; !got.Allow {
		t.Errorf("the provider got %+v", got)
	}
	if _, err := h.Submit(h.owner, hostedCommand(h, "r4", "chat", decide)); !errors.Is(err, model.ErrConflict) {
		t.Errorf("a second answer: %v", err)
	}

	// A question takes answers that fit, and they are not kept.
	question := chattransport.Question{ID: "q", Text: "Which token?", FreeText: true, Secret: true}
	chat.see(chattransport.Observation{Generation: 1, Turn: "one", Call: "call-2", Questions: []chattransport.Question{question},
		Ask: &chattransport.PermissionAsk{ID: "ask-q", Provider: "fake", ToolName: "AskUserQuestion", Input: json.RawMessage(`{"q":1}`)}})
	ask = chat.ask()
	reply := func(request, message string) error {
		_, err := h.Submit(h.owner, hostedCommand(h, request, "chat", control.ChatDecide{Session: "chat", AskID: ask.Decision.ID, Allow: true, Message: message}))
		return err
	}
	if err := reply("r5", "yes"); !errors.Is(err, model.ErrInvalid) {
		t.Errorf("an answer that is no list: %v", err)
	}
	if err := reply("r6", `[]`); !errors.Is(err, model.ErrInvalid) {
		t.Errorf("no answer: %v", err)
	}
	if err := reply("r7", `[{"Question":"q","Values":["my-own-words"]}]`); err != nil {
		t.Fatal(err)
	}
	chat.driver.mu.Lock()
	answers := chat.driver.answers
	chat.driver.mu.Unlock()
	if len(answers) != 1 || answers[0][0].Values[0] != "my-own-words" {
		t.Errorf("the provider got %+v", answers)
	}
	if d, err := h.Sessions().Decisions().log.Get(t.Context(), ask.Decision.ID); err != nil || strings.Contains(string(d.Message), "my-own-words") {
		t.Errorf("the answer was kept: %s %v", d.Message, err)
	}
}

func TestSlowFollowerLosesOldEvents(t *testing.T) {
	c := &HostSession{followers: map[*hostFollower]struct{}{}}
	live := c.Follow(t.Context())
	for i := range hostFollowEvents + 10 {
		c.mu.Lock()
		// Every other one is a part of a text, which comes again whole.
		kind := chattransport.EventToolUse
		if i%2 == 1 {
			kind = chattransport.EventTextDelta
		}
		c.tellLocked(chattransport.Observation{Generation: uint64(i), Event: &chattransport.Event{Kind: kind}})
		c.mu.Unlock()
	}
	total, steps, last := 0, 0, uint64(0)
	for range hostFollowEvents {
		step := <-live
		total += 1 + step.Skipped
		steps += step.SkippedSteps
		last = step.Generation
	}
	if total != hostFollowEvents+10 || last != hostFollowEvents+9 || steps != 5 {
		t.Errorf("%d events are accounted for, the last is %d, %d steps are missing", total, last, steps)
	}
}

func TestProjectTreeDigestFollowsTheFiles(t *testing.T) {
	root := diffTestRepo(t)
	seen := map[string]string{}
	step := func(name string, change func()) string {
		t.Helper()
		change()
		digest, err := projectTreeDigest(t.Context(), root)
		if err != nil {
			t.Fatal(err)
		}
		if before, ok := seen[digest]; ok {
			t.Errorf("%s looks like %s", name, before)
		}
		seen[digest] = name
		return digest
	}
	step("the commit", func() {})
	step("a change", func() { diffTestWrite(t, root, "tracked", "changed\n") })
	step("a new file", func() { diffTestWrite(t, root, "new", "one\n") })
	step("another content", func() { diffTestWrite(t, root, "new", "two\n") })
	digest := step("a program", func() {
		if err := os.Chmod(filepath.Join(root, "new"), 0o700); err != nil {
			t.Fatal(err)
		}
	})
	if err := os.MkdirAll(statepath.Path(root), 0o700); err != nil {
		t.Fatal(err)
	}
	diffTestWrite(t, root, statepath.DirName+"/state", "Marshal's own\n")
	if after, err := projectTreeDigest(t.Context(), root); err != nil || after != digest {
		t.Errorf("Marshal's own files count as work: %v", err)
	}
}
