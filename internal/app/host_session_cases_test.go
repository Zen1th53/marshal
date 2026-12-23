package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/sessiontest"
	"github.com/Zen1th53/marshal/internal/hostlog"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
)

// ownScript makes every provider of the table a stand-in with one script. The
// driver of the newest start comes back.
func ownScript(t *testing.T, script *sessiontest.Provider) (newest func() *hostChatDriver) {
	t.Helper()
	started := make(chan *hostChatDriver, 16)
	t.Cleanup(SetHostDriverForTest(func(string) chattransport.DriverFactory {
		return func(o chattransport.DriverOptions) (chattransport.SessionDriver, error) {
			d := &hostChatDriver{script: script, sent: map[string][]chattransport.Attachment{}}
			d.Driver = script.Driver(o)
			started <- d
			return d, nil
		}
	}))
	var last *hostChatDriver
	return func() *hostChatDriver {
		for {
			select {
			case last = <-started:
			default:
				return last
			}
		}
	}
}

// openOwnChat opens one of the owner's own conversations, as the table does it.
func openOwnChat(t *testing.T, h *servedHost, l HostLaunch, newest func() *hostChatDriver) *hostChat {
	t.Helper()
	l.Role, l.Provider, l.Binary = HostRoleSession, "claude", "/bin/claude"
	session, err := h.Sessions().Launch(t.Context(), l)
	if err != nil {
		t.Fatal(err)
	}
	return &hostChat{HostSession: session, t: t, host: h, driver: newest()}
}

func (c *hostChat) turn(id, reply string) {
	c.t.Helper()
	c.say(id)
	c.received(id)
	c.driver.Say(reply)
	c.driver.Finish()
	c.idle()
}

func TestOwnConversationGoesOnAfterAHostRestart(t *testing.T) {
	hostTestHome(t)
	root, script := diffTestRepo(t), sessiontest.NewProvider(chattransport.Capabilities{Resume: true})
	newest := ownScript(t, script)
	first := serveTestHost(t, root)
	chat := openOwnChat(t, first, HostLaunch{ID: "own"}, newest)
	chat.turn("one", "answer one")
	first.end()

	second := serveTestHost(t, root)
	reply, err := second.operation("", control.ListSessions{})
	if err != nil {
		t.Fatal(err)
	}
	if list := reply.Sessions.Sessions; len(list) != 1 || list[0].Session != "own" || !list[0].Own || list[0].Title != "text of one" {
		t.Fatalf("the list after the restart: %+v", list)
	}
	if _, err := second.operation("own", control.ResumeSession{}); err != nil {
		t.Fatal(err)
	}
	session, err := second.Sessions().Session("own")
	if err != nil {
		t.Fatal(err)
	}
	again := &hostChat{HostSession: session, t: t, host: second, driver: newest()}
	again.turn("two", "answer two")
	again.receivedAre("one", "two")
	if state := again.State().Conversation; state.Role != HostRoleSession || state.Generation != 2 || len(script.Launches()) != 2 {
		t.Errorf("%+v, started as %q", state, script.Launches())
	}
	if text := again.transcriptText(); !strings.Contains(text, "answer one") || !strings.Contains(text, "answer two") {
		t.Errorf("the transcript is %s", text)
	}
}

// Whichever way the owner's conversation came to a task, no worker starts there
// while it is open. Another task is not held.
func TestTakenOverTaskIsHeldByItsConversation(t *testing.T) {
	task, other := marshal.Task{PlanTaskID: "order-1"}, marshal.Task{PlanTaskID: "order-2"}
	for name, reach := range map[string]func(t *testing.T, h *servedHost, root string, newest func() *hostChatDriver) *servedHost{
		"a folder given with --add-dir": func(t *testing.T, h *servedHost, _ string, newest func() *hostChatDriver) *servedHost {
			inside := filepath.Join(h.runtime.Marshal().taskFolderOf("run", task).Folders[0], "internal")
			if err := os.MkdirAll(inside, 0o700); err != nil {
				t.Fatal(err)
			}
			openOwnChat(t, h, HostLaunch{ID: "own", Folders: []string{inside}}, newest)
			return h
		},
		"opened again after a host restart": func(t *testing.T, h *servedHost, root string, newest func() *hostChatDriver) *servedHost {
			openOwnChat(t, h, HostLaunch{ID: "own", RunID: "run", TaskID: "order-1"}, newest).turn("one", "looked")
			h.end()
			h = serveTestHost(t, root)
			if _, err := h.operation("own", control.ResumeSession{}); err != nil {
				t.Fatal(err)
			}
			return h
		},
		"a copy of the conversation": func(t *testing.T, h *servedHost, _ string, newest func() *hostChatDriver) *servedHost {
			chat := openOwnChat(t, h, HostLaunch{ID: "own", RunID: "run", TaskID: "order-1"}, newest)
			chat.turn("one", "looked")
			// Right after a turn the host looks for the next message, and refuses
			// a copy for that moment.
			var err error
			chat.until("a copy that is not refused as busy", func() bool {
				_, err = h.operation("own", control.CopySession{})
				return !errors.Is(err, model.ErrConflict)
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := h.operation("own", control.EndSession{}); err != nil {
				t.Fatal(err)
			}
			return h
		},
	} {
		t.Run(name, func(t *testing.T) {
			hostTestHome(t)
			root := diffTestRepo(t)
			newest := ownScript(t, sessiontest.NewProvider(chattransport.Capabilities{Resume: true, Fork: true}))
			h := reach(t, serveTestHost(t, root), root, newest)
			service := h.runtime.Marshal()
			_, err := service.claimTask("run", task)
			if refused, ok := errors.AsType[*DispatchAdmissionError](err); !ok || refused.Admission.Code != AdmissionOwnerConversation {
				t.Errorf("a worker may start on the task: %v", err)
			}
			release, err := service.claimTask("run", other)
			if err != nil {
				t.Fatalf("another task is held too: %v", err)
			}
			release()

			// Marshal has the task back when the owner ends the conversation.
			for _, c := range h.Sessions().Conversations() {
				if _, err := h.Sessions().Session(c.ID); err == nil {
					if _, err := h.operation(c.ID, control.EndSession{}); err != nil {
						t.Fatal(err)
					}
				}
			}
			if release, err = service.claimTask("run", task); err != nil {
				t.Fatalf("still held after the end: %v", err)
			}
			defer release()
			if _, err := h.Sessions().Launch(t.Context(), HostLaunch{ID: "late", Role: HostRoleSession, Provider: "claude", Binary: "/bin/claude", RunID: "run", TaskID: "order-1"}); !errors.Is(err, model.ErrConflict) {
				t.Errorf("a conversation opened beside a starting worker: %v", err)
			}
		})
	}
}

func TestEndIsRefusedWhileTheAgentWorksAndForTheMarshal(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	newest := ownScript(t, sessiontest.NewProvider(chattransport.Capabilities{Resume: true}))
	chat := openOwnChat(t, h, HostLaunch{ID: "own"}, newest)
	chat.say("one")
	chat.received("one")
	chat.refuses(control.EndSession{}, model.ErrConflict, "still works on a message")
	chat.driver.Finish()
	chat.idle()
	if _, err := h.operation("own", control.EndSession{}); err != nil {
		t.Errorf("after the answer: %v", err)
	}
	if _, err := h.Sessions().Session("own"); err == nil {
		t.Error("it is still open")
	}

	view, _, err := h.LaunchNativeChat(t.Context(), marshalTestLaunch(t, newHostChatDriver(chattransport.Capabilities{}).factory()))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.operation(view.ConversationID(), control.EndSession{}); !errors.Is(err, model.ErrInvalid) || !strings.Contains(err.Error(), "conversation of your own") {
		t.Errorf("the Marshal's conversation: %v", err)
	}
	if _, err := h.Sessions().Session(view.ConversationID()); err != nil {
		t.Errorf("the Marshal's conversation was closed: %v", err)
	}
}

func TestChatWorkModeIsTheOneOfTheStart(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	launch := marshalTestLaunch(t, newHostChatDriver(chattransport.Capabilities{Resume: true}).factory())
	launch.WorkMode = "auto"
	if _, fresh, err := h.LaunchNativeChat(t.Context(), launch); err != nil || !fresh {
		t.Fatalf("fresh %v, %v", fresh, err)
	}
	launch.WorkMode = "manual"
	if _, fresh, err := h.LaunchNativeChat(t.Context(), launch); err != nil || fresh {
		t.Fatalf("the second terminal: fresh %v, %v", fresh, err)
	}
	if got := h.NativeTransport().ChatWorkMode(); got != "auto" {
		t.Errorf("a terminal that joined changed the work mode to %q", got)
	}
	if err := h.NativeTransport().StopNativeChat(); err != nil {
		t.Fatal(err)
	}
	if got := h.NativeTransport().ChatWorkMode(); got != "" {
		t.Errorf("a closed conversation has the work mode %q", got)
	}
}

// A request is named by the provider. A name that the journal does not take must
// not leave the provider waiting for an answer that nobody can give.
func TestRequestWithAnOddNameGetsAnAnswer(t *testing.T) {
	for name, call := range map[string]string{"a space": "call 1", "not ASCII": "käll", "too long": strings.Repeat("c", 300)} {
		t.Run(name, func(t *testing.T) {
			hostTestHome(t)
			h := serveTestHost(t, diffTestRepo(t))
			chat := startHostChat(t, h, "chat", chattransport.Capabilities{Permissions: true})
			chat.say("one")
			chat.received("one")
			answer := chat.driver.Ask(call)
			for deadline := time.After(30 * time.Second); ; {
				select {
				case got := <-answer:
					if !got.Allow && got.Message == "" {
						t.Error("the call was refused without a reason")
					}
				case <-deadline:
					t.Fatal("the provider waits without an end")
				case <-time.After(5 * time.Millisecond):
					// Shown to the owner, so he can answer it.
					asks := chat.Asks()
					if len(asks) == 0 {
						continue
					}
					if err := chat.Decide(h.owner, HostAnswer{ID: asks[0].Decision.ID, Allow: true}); err != nil {
						t.Fatal(err)
					}
					if got := <-answer; !got.Allow {
						t.Errorf("the owner's yes arrived as %+v", got)
					}
				}
				break
			}
			chat.driver.Say("went on")
			chat.driver.Finish()
			chat.idle()
			if text := chat.transcriptText(); chat.receipt("one") != hostlog.MessageCompleted || !strings.Contains(text, "went on") {
				t.Errorf("the turn did not go on: %s, %s", chat.receipt("one"), text)
			}
		})
	}
}

// One of Marshal's own questions counts for the files and the plan it was asked
// about, as the host reads them from the real project.
func TestAnswerIsRefusedAfterTheProjectChanged(t *testing.T) {
	for name, change := range map[string]func(t *testing.T, h *servedHost, root string){
		"a file": func(t *testing.T, _ *servedHost, root string) {
			if err := os.WriteFile(filepath.Join(root, "new.txt"), []byte("changed\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		},
		"the plan": func(t *testing.T, h *servedHost, _ string) {
			service := h.runtime.Marshal()
			if _, err := service.Store.SetMarshalRun(t.Context(), service.ProjectID, "run", marshal.Run{PlanID: "another-plan", PlanVersion: 1, State: marshal.Approved, Settings: marshal.DefaultSettings()}, 0); err != nil {
				t.Fatal(err)
			}
		},
		"": nil,
	} {
		t.Run(name, func(t *testing.T) {
			hostTestHome(t)
			root := diffTestRepo(t)
			h := serveTestHost(t, root)
			s := h.Sessions()
			startHostChat(t, h, "chat", chattransport.Capabilities{})
			revision, tree, err := s.PresentWork(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			s.mu.Lock()
			decisions := s.decisions
			s.mu.Unlock()
			d, err := decisions.AskOwner(t.Context(), SessionDecisionRequest{ID: "question", Session: "chat", Revision: revision, Tree: tree,
				Subject: []byte("the plan"), Question: "Start this plan?", Choices: []string{"approve", "reject"}})
			if err != nil {
				t.Fatal(err)
			}
			if change != nil {
				change(t, h, root)
			}
			_, err = decisions.Answer(h.owner, shownIn("terminal", "approve", d))
			if change == nil && err != nil {
				t.Errorf("nothing changed, and yet: %v", err)
			}
			if change != nil && !errors.Is(err, hostlog.ErrDecisionStale) {
				t.Errorf("an answer about something else was taken: %v", err)
			}
		})
	}
}

// A message that the last agent got cannot be the place to go back to: this one
// never heard it.
func TestGoingBackToACarriedMessageIsRefused(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	var asked, conversation string
	open := func() *hostChat {
		t.Helper()
		if err := h.NativeTransport().StopNativeChat(); err != nil {
			t.Fatal(err)
		}
		driver := newHostChatDriver(chattransport.Capabilities{Resume: true, Fork: true})
		launch := marshalTestLaunch(t, func(o chattransport.DriverOptions) (chattransport.SessionDriver, error) {
			_, err := driver.factory()(o)
			return backDriver{driver, &asked}, err
		})
		launch.Conversation = conversation
		view, _, err := h.LaunchNativeChat(t.Context(), launch)
		if err != nil {
			t.Fatal(err)
		}
		conversation = view.ConversationID()
		return &hostChat{HostSession: view.Conversation(), t: t, host: h, driver: driver}
	}
	open().turn("one", "answer one")
	next := open()
	next.turn("two", "answer two")
	next.until("the end of the last turn is saved", func() bool {
		_, err := h.operation(next.ID(), control.RewindSession{Turn: "one"})
		return !errors.Is(err, model.ErrConflict)
	})
	next.refuses(control.RewindSession{Turn: "one"}, model.ErrInvalid, "before this agent took over")
	if asked != "" {
		t.Errorf("the provider was asked to go back to %q", asked)
	}
}

// A copy that stopped half way is no conversation. The same request ends it.
func TestInterruptedCopyIsFinishedByTheSameRequest(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	newest := ownScript(t, sessiontest.NewProvider(chattransport.Capabilities{Resume: true, Fork: true}))
	chat := openOwnChat(t, h, HostLaunch{ID: "own"}, newest)
	chat.turn("one", "answer one")
	chat.turn("two", "answer two")
	s := h.Sessions()
	shown, err := s.shown(t.Context(), "own")
	if err != nil || len(shown) < 4 {
		t.Fatalf("%d records, %v", len(shown), err)
	}
	made := requestedConversation("copy")
	if err := s.show(t.Context(), made, shown[:3]); err != nil {
		t.Fatal(err)
	}
	ids := func() (ids []string) {
		reply, err := h.operation("", control.ListSessions{})
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range reply.Sessions.Sessions {
			ids = append(ids, string(e.Session))
		}
		slices.Sort(ids)
		return ids
	}
	if got := ids(); !slices.Equal(got, []string{"own"}) {
		t.Fatalf("half a copy is in the list: %q", got)
	}
	for range 2 {
		if entry, err := h.copyConversation(t.Context(), "copy", "own", ""); err != nil || string(entry.Session) != made {
			t.Fatalf("%+v %v", entry, err)
		}
	}
	if got := ids(); !slices.Equal(got, []string{made, "own"}) {
		t.Errorf("the list has %q", got)
	}
	copied, err := s.shown(t.Context(), made)
	// What this conversation says itself comes after the copied part.
	if err != nil || len(copied) < len(shown) {
		t.Fatalf("%d records of %d, %v", len(copied), len(shown), err)
	}
	if more := copied[len(shown):]; slices.ContainsFunc(more, func(r hostlog.TranscriptRecord) bool { return r.Turn != "" }) {
		t.Errorf("a turn was copied twice: %+v", more)
	}
	for i := range shown {
		// The copy says when each record was said, not when it was copied.
		want, err := transcriptPayloadAt(shown[i])
		if err != nil || !strings.Contains(string(want), `"at":`) || string(copied[i].Payload) != string(want) {
			t.Errorf("record %d is %s, want %s (%v)", i, copied[i].Payload, want, err)
		}
	}
}

// forkCut is a provider whose copy is made, and then its host is stopped.
type forkCut struct {
	*hostChatDriver
	after func()
}

func (d forkCut) Fork(ctx context.Context, ref chattransport.SessionRef) (chattransport.SessionRef, error) {
	made, err := d.hostChatDriver.Fork(ctx, ref)
	d.after()
	return made, err
}

func TestCopyCutOffAfterTheProviderMadeIt(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	script := sessiontest.NewProvider(chattransport.Capabilities{Resume: true, Fork: true})
	cut, stop := context.WithCancel(t.Context())
	var driver *hostChatDriver
	t.Cleanup(SetHostDriverForTest(func(string) chattransport.DriverFactory {
		return func(o chattransport.DriverOptions) (chattransport.SessionDriver, error) {
			driver = &hostChatDriver{script: script, sent: map[string][]chattransport.Attachment{}}
			driver.Driver = script.Driver(o)
			return forkCut{driver, stop}, nil
		}
	}))
	chat := openOwnChat(t, h, HostLaunch{ID: "own"}, func() *hostChatDriver { return driver })
	chat.turn("one", "answer one")
	// Right after a turn the host looks for the next message, and refuses a copy
	// for that moment.
	var entry *control.SessionEntry
	var err error
	copyWith := func(ctx context.Context) {
		t.Helper()
		chat.until("a copy that is not refused as busy", func() bool {
			entry, err = h.copyConversation(ctx, "copy", "own", "")
			return !errors.Is(err, model.ErrConflict)
		})
	}
	copyWith(cut)
	if err == nil || cut.Err() == nil {
		t.Fatalf("the copy was not cut off after the provider made it: %+v, %v", entry, err)
	}
	if list := h.Sessions().Conversations(); len(list) != 1 {
		t.Fatalf("half a copy counts: %+v", list)
	}
	if copyWith(t.Context()); err != nil {
		t.Fatal(err)
	}
	if list := h.Sessions().Conversations(); len(list) != 2 || string(entry.Session) != requestedConversation("copy") {
		t.Errorf("%+v, %+v", entry, list)
	}
}

// countingProvider tells its model with the text "model:x", and what a turn
// used, but not how long its model worked.
type countingProvider struct {
	*hostChatDriver
	out chan chattransport.Observation
}

func (d *countingProvider) Events() <-chan chattransport.Observation { return d.out }

func newCountingProvider(d *hostChatDriver) *countingProvider {
	c := &countingProvider{hostChatDriver: d, out: make(chan chattransport.Observation)}
	in := d.Events()
	go func() {
		defer close(c.out)
		for o := range in {
			if o.Event != nil && strings.HasPrefix(o.Event.Text, "model:") {
				o.Turn, o.Event = "", &chattransport.Event{Kind: chattransport.EventSession, Model: strings.TrimPrefix(o.Event.Text, "model:")}
			}
			if o.Usage != nil {
				o.Usage = &chattransport.Usage{OutputTokens: o.Usage.OutputTokens}
			}
			c.out <- o
		}
	}()
	return c
}

// Codex and agy count the tokens of a turn and do not say how long the model
// worked. Another model in the middle of the conversation is marked.
func TestTokensWithoutAModelTimeAndAChangedModel(t *testing.T) {
	for _, provider := range []string{"codex", "agy"} {
		t.Run(provider, func(t *testing.T) {
			hostTestHome(t)
			t.Setenv("CODEX_HOME", t.TempDir())
			h := serveTestHost(t, diffTestRepo(t))
			driver := newHostChatDriver(chattransport.Capabilities{Resume: true})
			t.Cleanup(SetHostDriverForTest(func(string) chattransport.DriverFactory {
				return func(o chattransport.DriverOptions) (chattransport.SessionDriver, error) {
					driver.Driver = driver.script.Driver(o)
					return newCountingProvider(driver), nil
				}
			}))
			session, err := h.Sessions().Launch(t.Context(), HostLaunch{ID: "own", Role: HostRoleSession, Provider: provider, Binary: "/bin/" + provider})
			if err != nil {
				t.Fatal(err)
			}
			chat := &hostChat{HostSession: session, t: t, host: h, driver: driver}
			for _, turn := range []struct{ id, model string }{{"one", "small"}, {"two", "small"}, {"three", "large"}} {
				chat.say(turn.id)
				chat.received(turn.id)
				driver.Say("model:" + turn.model)
				driver.Say("an answer")
				driver.FinishUsing(50, 2000)
				chat.idle()
			}
			reply, err := h.operation("own", control.ReadJournal{})
			if err != nil {
				t.Fatal(err)
			}
			results, changed := 0, []string{}
			for _, r := range reply.Journal.Records {
				if r.OtherModel {
					changed = append(changed, string(r.Detail))
				}
				if r.Kind != "result" {
					continue
				}
				results++
				if r.Usage == nil || r.Usage.OutputTokens == nil || *r.Usage.OutputTokens != 50 || r.Usage.ModelTime != nil {
					t.Errorf("a turn has the usage %+v", r.Usage)
				}
			}
			// The stand-in names a model of its own at the start.
			if want := []string{"The model changed: fake → small", "The model changed: small → large"}; results != 3 || !slices.Equal(changed, want) {
				t.Errorf("%d results, models %q", results, changed)
			}
			if used := chat.facts().Usage; used == nil || used.OutputTokens == nil || *used.OutputTokens != 50 || used.ModelTime != nil {
				t.Errorf("the present usage is %+v", used)
			}
		})
	}
}

// Records of an earlier version have fewer fields. They are read, and what they
// do not say stays unknown.
func TestTranscriptOfAnEarlierVersionIsRead(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	chat := startHostChat(t, h, "chat", chattransport.Capabilities{Resume: true})
	old := func(kind, payload string) hostlog.TranscriptEntry {
		return hostlog.TranscriptEntry{Shown: true, Entry: hostlog.Entry{Generation: 1, Turn: "old", Kind: kind, Payload: hostlog.Payload(payload)}}
	}
	if _, err := chat.journal.AppendTranscript(t.Context(), "chat",
		old(transcriptTurnKind, `{"turn":"old","state":"running","text":"an old message"}`),
		old(transcriptEventKind, `{"turn":"old","event":"session","model":"small"}`),
		old(transcriptEventKind, `{"turn":"old","event":"text","message":"m","text":"an old answer"}`),
		old(transcriptEventKind, `{"turn":"old","event":"result"}`),
	); err != nil {
		t.Fatal(err)
	}
	reply, err := h.operation("chat", control.ReadJournal{})
	if err != nil {
		t.Fatal(err)
	}
	var said []string
	for _, r := range reply.Journal.Records {
		if r.Text != "" {
			said = append(said, string(r.Text))
		}
		if r.Usage != nil || r.OtherModel || r.FirstWordsMs != nil || r.Engine != "" || r.Note != "" {
			t.Errorf("made up: %+v", r)
		}
	}
	if strings.Join(said, "|") != "an old message|an old answer" {
		t.Errorf("the records say %q", said)
	}
	chat.turn("new", "a new answer")
	if text := chat.transcriptText(); !strings.Contains(text, "an old answer") || !strings.Contains(text, "a new answer") {
		t.Errorf("the transcript is %s", text)
	}
}

// The owner chose another provider for the Marshal while no host ran. The new
// one does not take over the old one's conversation, it goes on with its content.
func TestMarshalWithAnotherProviderAfterAHostRestart(t *testing.T) {
	hostTestHome(t)
	t.Setenv("CODEX_HOME", t.TempDir())
	root := diffTestRepo(t)
	open := func(h *servedHost, provider, conversation string) *hostChat {
		t.Helper()
		driver := newHostChatDriver(chattransport.Capabilities{Resume: true})
		launch := marshalTestLaunch(t, driver.factory())
		launch.Provider, launch.Args, launch.Conversation = provider, preparedArgs(provider, root, HostRoleMarshal, hostEdition() == hostEditionGoverned, false), conversation
		view, fresh, err := h.LaunchNativeChat(t.Context(), launch)
		if err != nil || !fresh {
			t.Fatalf("%s: fresh %v, %v", provider, fresh, err)
		}
		return &hostChat{HostSession: view.Conversation(), t: t, host: h, driver: driver}
	}
	first := serveTestHost(t, root)
	claude := open(first, "claude", "")
	claude.turn("one", "answer one")
	first.end()

	codex := open(serveTestHost(t, root), "codex", claude.ID())
	if codex.ID() == claude.ID() {
		t.Fatal("Codex got into Claude's conversation")
	}
	codex.turn("two", "answer two")
	if got := codex.driver.script.Received()[0].Text; !strings.Contains(got, "answer one") || !strings.Contains(got, "text of two") {
		t.Errorf("Codex got %q", got)
	}
	if text := codex.transcriptText(); !strings.Contains(text, "answer one") {
		t.Errorf("the owner does not see the earlier turns: %s", text)
	}
}

// Nobody worked when the work mode changed: nothing was cut off, so nothing in
// the conversation says so.
func TestModeChangeOfAnIdleChatLeavesNoMark(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	driver := newHostChatDriver(chattransport.Capabilities{Resume: true})
	view, _, err := h.LaunchNativeChat(t.Context(), marshalTestLaunch(t, driver.factory()))
	if err != nil {
		t.Fatal(err)
	}
	chat := &hostChat{HostSession: view.Conversation(), t: t, host: h, driver: driver}
	chat.turn("one", "a whole answer")
	if cut, err := h.NativeTransport().StopNativeChatForMode("manual"); err != nil || cut {
		t.Fatalf("cut %v, %v", cut, err)
	}
	page, err := ReadSessionTranscript(t.Context(), chat.journal, hostlog.TranscriptCursor{Session: chat.ID()}, 200)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range page.Records {
		if r.State == TranscriptInterrupted || r.CutBy != "" {
			t.Errorf("marked as cut off: %+v", r)
		}
	}
}
