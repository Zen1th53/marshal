package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/sessiontest"
	"github.com/Zen1th53/marshal/internal/hostlog"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/statepath"
)

var allAbilities = chattransport.Capabilities{Steer: true, Interrupt: true, Permissions: true, Resume: true, Pictures: true}

// hostedFake says what it offers as soon as it runs, and counts the choices.
type hostedFake struct {
	*hostChatDriver
	offers  chattransport.Facts
	made    atomic.Int32
	stopped atomic.Int32
	before  func(chattransport.Turn) // runs just before a message arrives
}

func (d *hostedFake) Start(ctx context.Context, s chattransport.Session) error {
	err := d.hostChatDriver.Start(ctx, s)
	d.Report(d.offers)
	return err
}

func (d *hostedFake) Resume(ctx context.Context, ref chattransport.SessionRef) error {
	err := d.hostChatDriver.Resume(ctx, ref)
	d.Report(d.offers)
	return err
}

func (d *hostedFake) Configure(ctx context.Context, c chattransport.Choice) error {
	d.made.Add(1)
	return d.hostChatDriver.Configure(ctx, c)
}

func (d *hostedFake) Interrupt(ctx context.Context, turn chattransport.TurnID) error {
	d.stopped.Add(1)
	return d.hostChatDriver.Interrupt(ctx, turn)
}

func (d *hostedFake) Send(ctx context.Context, turn chattransport.Turn, how chattransport.Delivery) error {
	if d.before != nil {
		d.before(turn)
	}
	return d.hostChatDriver.Send(ctx, turn, how)
}

func someOffers() chattransport.Facts {
	return chattransport.Facts{
		Commands: []chattransport.ProviderCommand{{Name: "compact", Description: "shorten"}, {Name: "/not/a/name"}},
		Model:    chattransport.ModelFacts{Current: "small", List: []chattransport.ModelOption{{ID: "small", Name: "Small"}, {ID: "large", Name: "Large"}}, ChosenBy: chattransport.ChosenByDefault},
		Level:    chattransport.LevelFacts{Current: "low", List: []string{"low", "high"}},
		Mode: chattransport.ModeFacts{Current: "default", List: []chattransport.ModeOption{
			{ID: "default", Name: "Ask"}, {ID: "plan", Name: "Plan"}, {ID: "auto", Name: "Auto"}}},
	}
}

func openHosted(t *testing.T, h *servedHost, id string, script *sessiontest.Provider, offers chattransport.Facts, rules hostRules) (*hostChat, *hostedFake) {
	t.Helper()
	fake := &hostedFake{hostChatDriver: &hostChatDriver{script: script, sent: map[string][]chattransport.Attachment{}}, offers: offers}
	saved, err := h.Sessions().savedChoices(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	files, err := projectMessageFiles(h.runtime.ProjectRoot())
	if err != nil {
		t.Fatal(err)
	}
	session, err := h.Sessions().Open(t.Context(), HostSessionStart{ID: id, Provider: "fake", Driver: func(o chattransport.DriverOptions) (chattransport.SessionDriver, error) {
		fake.Driver = script.Driver(o)
		return newHostedDriver(fake, o.Generation, hostedOptions{rules: rules, files: files, saved: saved,
			session: func() *HostSession { c, _ := h.Sessions().Session(id); return c }}), nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	return &hostChat{HostSession: session, t: t, host: h, driver: fake.hostChatDriver}, fake
}

func startHosted(t *testing.T, caps chattransport.Capabilities) (*hostChat, *hostedFake) {
	t.Helper()
	hostTestHome(t)
	return openHosted(t, serveTestHost(t, diffTestRepo(t)), "chat", sessiontest.NewProvider(caps), someOffers(), hostRules{})
}

// twice asks for the same thing two times, as two terminals or a lost reply do.
func twice(t *testing.T, chat *hostChat, op control.SessionOperation) (control.SessionReply, error) {
	t.Helper()
	command := control.SessionCommand{RequestID: "request-" + strings.ReplaceAll(op.Name(), "/", "-"), ProjectID: chat.host.runtime.ProjectIdentity(), Session: chat.ID(), Operation: op}
	first, err := chat.host.SessionOperation(chat.host.owner, command)
	again, errAgain := chat.host.SessionOperation(chat.host.owner, command)
	if (err == nil) != (errAgain == nil) || err != nil && err.Error() != errAgain.Error() || first.State != again.State {
		t.Errorf("%s asked twice: %+v %v, then %+v %v", op.Name(), first, err, again, errAgain)
	}
	return first, err
}

func (c *hostChat) refuses(op control.SessionOperation, kind error, says string) {
	c.t.Helper()
	if _, err := c.host.operation(c.ID(), op); !errors.Is(err, kind) || !strings.Contains(err.Error(), says) {
		c.t.Errorf("%s: %v; want %v with %q", op.Name(), err, kind, says)
	}
}

func (c *hostChat) facts() *control.SessionFacts {
	c.t.Helper()
	reply, err := c.host.operation(c.ID(), control.ReadFacts{})
	if err != nil {
		c.t.Fatal(err)
	}
	return reply.Facts
}

func note(f *control.SessionFacts, rule string) string {
	for _, w := range f.Signals.Warnings {
		if string(w.Rule) == rule {
			return string(w.Reason)
		}
	}
	return ""
}

func TestHostedDriverConforms(t *testing.T) {
	for name, caps := range map[string]chattransport.Capabilities{
		"everything":       {Steer: true, Interrupt: true, Permissions: true, Resume: true, Fork: true, Limits: true},
		"nothing optional": {},
	} {
		t.Run(name, func(t *testing.T) {
			sessiontest.Run(t, func(_ *testing.T, generation uint64) sessiontest.Subject {
				p := sessiontest.NewProvider(caps)
				inner := p.Driver(chattransport.DriverOptions{Generation: generation})
				return sessiontest.Subject{Driver: newHostedDriver(inner, generation, hostedOptions{}), Control: hostedControl{inner, p}}
			})
		})
	}
}

type hostedControl struct {
	*sessiontest.Driver
	script *sessiontest.Provider
}

func (c hostedControl) CrashAt(step sessiontest.Step) { c.script.Fail(step, sessiontest.Crash) }
func (c hostedControl) Launches() []string            { return c.script.Launches() }
func (c hostedControl) Received() (texts []string) {
	for _, turn := range c.script.Received() {
		texts = append(texts, turn.Text)
	}
	return texts
}

func TestChooseModelLevelAndMode(t *testing.T) {
	chat, fake := startHosted(t, allAbilities)
	for i, c := range []struct {
		op      control.SessionOperation
		choices func(*control.SessionFacts) control.Choices
		value   control.Ref
	}{
		{control.ChooseModel{Model: "large"}, func(f *control.SessionFacts) control.Choices { return f.Model }, "large"},
		{control.ChooseLevel{Level: "high"}, func(f *control.SessionFacts) control.Choices { return f.Level }, "high"},
		{control.ChooseMode{Mode: "plan"}, func(f *control.SessionFacts) control.Choices { return f.Mode }, "plan"},
	} {
		reply, err := twice(t, chat, c.op)
		if err != nil {
			t.Fatal(err)
		}
		if got := c.choices(reply.Facts); got.Current != c.value || got.ChosenBy != control.ChosenByOwner {
			t.Errorf("%s: %+v", c.op.Name(), got)
		}
		if made := int(fake.made.Load()); made != i+1 {
			t.Errorf("%s was set %d times", c.op.Name(), made-i)
		}
	}
	chat.refuses(control.ChooseModel{Model: "huge"}, model.ErrInvalid, "not offered")
	chat.refuses(control.ChooseLevel{Level: "max"}, model.ErrInvalid, "not offered")
	chat.refuses(control.ChooseMode{Mode: "other"}, model.ErrInvalid, "not offered")
	if f := chat.facts(); f.Model.Current != "large" || f.Level.Current != "high" || f.Mode.Current != "plan" {
		t.Errorf("a refusal changed something: %+v", f)
	}
	if _, err := chat.host.operation("none", control.ChooseModel{Model: "large"}); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("another conversation: %v", err)
	}
}

func TestModeRestartKeepsOwnerLevel(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	launch := marshalTestLaunch(t, func(o chattransport.DriverOptions) (chattransport.SessionDriver, error) {
		d := newHostChatDriver(allAbilities)
		d.Driver = d.script.Driver(o)
		offers := someOffers()
		offers.Level.Current = "high"
		return &hostedFake{hostChatDriver: d, offers: offers}, nil
	})
	launch.WorkMode = "manual"
	first, _, err := h.LaunchNativeChat(t.Context(), launch)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.operation(first.ConversationID(), control.ChooseLevel{Level: "low"}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.NativeTransport().StopNativeChatForMode("auto"); err != nil {
		t.Fatal(err)
	}
	launch.WorkMode = "auto"
	next, _, err := h.LaunchNativeChat(t.Context(), launch)
	if err != nil {
		t.Fatal(err)
	}
	reply, err := h.operation(next.ConversationID(), control.ReadFacts{})
	if err != nil {
		t.Fatal(err)
	}
	if level := reply.Facts.Level; level.Current != "low" || level.ChosenBy != control.ChosenByOwner {
		t.Fatalf("level after restart: %+v", level)
	}
}

// A new process of the provider forgets everything, so it is told again.
func TestChoicesHoldInEachProcess(t *testing.T) {
	chat, fake := startHosted(t, allAbilities)
	for _, op := range []control.SessionOperation{control.ChooseModel{Model: "large"}, control.ChooseMode{Mode: "plan"}} {
		if _, err := chat.host.operation("chat", op); err != nil {
			t.Fatal(err)
		}
	}
	chat.driver.script.Fail(sessiontest.StepSend, sessiontest.Crash)
	chat.say("one")
	chat.until("the provider ends", func() bool { return !chat.State().Running })
	if err := chat.host.Sessions().CloseSession("chat"); err != nil {
		t.Fatal(err)
	}
	made := fake.made.Load()
	root, script := chat.host.runtime.ProjectRoot(), chat.driver.script
	chat.host.end()

	h := serveTestHost(t, root)
	next, fake := openHosted(t, h, "chat", script, someOffers(), hostRules{})
	if f := next.facts(); f.Model.Current != "large" || f.Model.ChosenBy != control.ChosenByOwner || f.Mode.Current != "plan" || f.Level.Current != "low" || len(f.Signals.Warnings) != 0 {
		t.Errorf("after another host started: %+v", f)
	}
	if made == 0 || fake.made.Load() != 2 {
		t.Errorf("%d choices were made again", fake.made.Load())
	}
	// The same process number goes on, so its Resume is told again as well.
	d := next.HostSession.driver.(*hostedDriver)
	if err := d.Resume(t.Context(), chattransport.SessionRef{ID: "s"}); err != nil {
		t.Fatal(err)
	}
	if now := d.now(); now.Model.Current != "large" || now.Mode.Current != "plan" {
		t.Errorf("after a new process: %+v", now)
	}
	if err := h.Sessions().CloseSession("chat"); err != nil {
		t.Fatal(err)
	}

	// The model is gone: the conversation goes on, and the owner reads both names.
	offers := someOffers()
	offers.Model.List = offers.Model.List[:1]
	gone, _ := openHosted(t, h, "chat", script, offers, hostRules{})
	f := gone.facts()
	if says := note(f, "choice-model"); !strings.Contains(says, "large") || !strings.Contains(says, "small") || f.Model.Current != "small" || f.Model.ChosenBy != control.ChosenByDefault {
		t.Errorf("%q, %+v", says, f.Model)
	}
	if _, err := h.operation("chat", control.ChooseModel{Model: "small"}); err != nil {
		t.Fatal(err)
	}
	if f := gone.facts(); note(f, "choice-model") != "" {
		t.Errorf("the note stays after a new choice: %+v", f.Signals)
	}
}

func TestConfinedMarshalKeepsAskingModes(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	rules := hostRules{confined: true, safeModes: []string{"default", "plan"}, startMode: "default"}
	offers := someOffers()
	offers.Mode.Current = "auto" // the owner's own default
	chat, _ := openHosted(t, h, "chat", sessiontest.NewProvider(allAbilities), offers, rules)
	f := chat.facts()
	if f.Mode.Current != "default" {
		t.Errorf("it started in %q", f.Mode.Current)
	}
	for _, option := range f.Mode.Options {
		if (option.Forbidden != "") != (option.ID == "auto") {
			t.Errorf("%s: %q", option.ID, option.Forbidden)
		}
	}
	chat.refuses(control.ChooseMode{Mode: "auto"}, model.ErrInvalid, "without asking")
	if _, err := h.operation("chat", control.ChooseMode{Mode: "plan"}); err != nil {
		t.Error(err)
	}
	// One that cannot be brought into such a mode does not start.
	offers.Mode.List = offers.Mode.List[2:]
	fake := &hostedFake{hostChatDriver: newHostChatDriver(allAbilities), offers: offers}
	_, err := h.Sessions().Open(t.Context(), HostSessionStart{ID: "other", Provider: "fake", Driver: func(o chattransport.DriverOptions) (chattransport.SessionDriver, error) {
		fake.Driver = fake.script.Driver(o)
		return newHostedDriver(fake, o.Generation, hostedOptions{rules: rules}), nil
	}})
	if !errors.Is(err, errUnfitAgent) {
		t.Errorf("%v", err)
	}
}

func TestRunProviderCommand(t *testing.T) {
	chat, fake := startHosted(t, allAbilities)
	reply, err := twice(t, chat, control.RunProviderCommand{Command: "compact", Arguments: "keep @tracked"})
	if err != nil {
		t.Fatal(err)
	}
	chat.received(string(reply.Message.ID))
	chat.driver.Finish()
	chat.idle()
	if got := chat.driver.script.Received(); len(got) != 1 || got[0].Text != "/compact keep @tracked" {
		t.Errorf("the provider got %+v", got)
	}
	chat.refuses(control.RunProviderCommand{Command: "other"}, model.ErrInvalid, "no command /other")
	unknown := someOffers()
	unknown.Commands = nil
	fake.Report(unknown)
	chat.until("the list is unknown", func() bool { return chat.facts().Commands == nil })
	chat.refuses(control.RunProviderCommand{Command: "compact"}, model.ErrUnavailable, "has not said")
	if got := chat.driver.script.Received(); len(got) != 1 {
		t.Errorf("a refusal sent something: %+v", got)
	}
}

func TestStopTurn(t *testing.T) {
	chat, fake := startHosted(t, allAbilities)
	chat.refuses(control.StopTurn{Turn: "one"}, model.ErrConflict, "not running")
	chat.say("one")
	chat.received("one")
	chat.say("two")
	chat.refuses(control.StopTurn{Turn: "two"}, model.ErrConflict, "not running")
	if fake.stopped.Load() != 0 {
		t.Fatal("a refusal stopped the turn")
	}
	if _, err := twice(t, chat, control.StopTurn{Turn: "one"}); err != nil {
		t.Fatal(err)
	}
	chat.idle()
	if fake.stopped.Load() != 1 {
		t.Errorf("stopped %d times", fake.stopped.Load())
	}
	if f := chat.facts(); f.Turn == nil || f.Turn.ID != "one" || f.Turn.State != hostedTurnInterrupted {
		t.Errorf("%+v", f.Turn)
	}
	page, err := ReadSessionTranscript(t.Context(), chat.journal, hostlog.TranscriptCursor{Session: chat.id}, 100)
	if last := len(page.Records) - 1; err != nil || last < 0 || page.Records[last].State != TranscriptInterrupted || page.Records[last].CutBy != stoppedByOwner {
		t.Errorf("the transcript does not say who stopped it: %+v, %v", page.Records, err)
	}
	if open := chat.open(); len(open) != 1 || !open[0].Held {
		t.Errorf("what waits: %+v", open)
	}
	chat.receivedAre("one")

	h := serveTestHost(t, diffTestRepo(t))
	cannot, _ := openHosted(t, h, "chat", sessiontest.NewProvider(chattransport.Capabilities{}), someOffers(), hostRules{})
	cannot.say("one")
	cannot.received("one")
	cannot.say("two")
	cannot.refuses(control.StopTurn{Turn: "one"}, model.ErrUnavailable, "cannot be stopped")
	if open := cannot.open(); slices.ContainsFunc(open, func(m hostlog.QueuedMessage) bool { return m.Held }) {
		t.Errorf("a refusal held the queue: %+v", open)
	}
}

func TestAddToTurn(t *testing.T) {
	chat, fake := startHosted(t, allAbilities)
	chat.refuses(control.AddToTurn{Turn: "one", Message: "more", Text: "also this"}, model.ErrConflict, "has ended")
	chat.say("one")
	chat.received("one")
	chat.say("two") // waits, and the addition goes before it
	reply, err := twice(t, chat, control.AddToTurn{Turn: "one", Message: "more", Text: "also this"})
	if err != nil {
		t.Fatal(err)
	}
	if m := reply.Message; m.ID != "more" || m.Turn != "one" || m.State != string(hostlog.MessageAcknowledged) {
		t.Errorf("%+v", m)
	}
	chat.receivedAre("one", "more")

	// The turn ends while the message is on its way.
	fake.before = func(turn chattransport.Turn) {
		if turn.ID == "late" {
			fake.Finish()
			chat.until("the turn is over", func() bool { return chat.State().Turn != "one" })
		}
	}
	chat.refuses(control.AddToTurn{Turn: "one", Message: "late", Text: "too late"}, model.ErrConflict, "has ended")
	chat.received("two")
	fake.Finish()
	chat.idle()
	chat.receivedAre("one", "more", "two") // never a turn of its own
	if open := chat.open(); len(open) != 0 {
		t.Errorf("it still waits: %+v", open)
	}
	if text := chat.transcriptText(); strings.Contains(text, "too late") {
		t.Errorf("the conversation shows it: %s", text)
	}

	h := serveTestHost(t, diffTestRepo(t))
	cannot, _ := openHosted(t, h, "chat", sessiontest.NewProvider(chattransport.Capabilities{}), someOffers(), hostRules{})
	cannot.say("one")
	cannot.received("one")
	cannot.refuses(control.AddToTurn{Turn: "one", Message: "more", Text: "also"}, model.ErrUnavailable, "next message")
	if open := cannot.open(); len(open) != 1 {
		t.Errorf("a refusal left a message: %+v", open)
	}
}

// The queue looks for work at any time. It must not turn the addition into a
// turn of its own.
func TestAddedMessageNeverStartsATurn(t *testing.T) {
	p := sessiontest.NewProvider(allAbilities)
	d := newHostedDriver(p.Driver(chattransport.DriverOptions{}), 1, hostedOptions{})
	defer d.Close()
	go func() {
		for range d.Events() {
		}
	}()
	if err := d.Start(t.Context(), chattransport.Session{}); err != nil {
		t.Fatal(err)
	}
	free := d.bind("more", "one")
	turn := chattransport.Turn{ID: "more", Text: "text", Owner: true}
	for _, how := range []chattransport.Delivery{{}, {Steer: "two"}} {
		if err := d.Send(t.Context(), turn, how); !errors.Is(err, chattransport.ErrRefused) || !errors.Is(err, errTurnOver) {
			t.Errorf("%+v: %v", how, err)
		}
	}
	free()
	if err := d.Send(t.Context(), turn, chattransport.Delivery{}); err != nil {
		t.Error(err)
	}
}

func TestPutPicture(t *testing.T) {
	chat, _ := startHosted(t, allAbilities)
	var drawn bytes.Buffer
	if err := png.Encode(&drawn, image.NewGray(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	picture := drawn.Bytes()
	reply, err := twice(t, chat, control.PutAttachment{FileName: "screen.png", MediaType: "image/png", Data: picture})
	if err != nil {
		t.Fatal(err)
	}
	a := reply.Attachment
	if a.MediaType != "image/png" || a.FileName != "screen.png" || a.Size != int64(len(picture)) {
		t.Errorf("%+v", a)
	}
	if err := chat.host.Sessions().Pictures().Check("chat", []string{string(a.ID)}); err != nil {
		t.Error(err)
	}
	if _, err := chat.Send(t.Context(), HostMessage{ID: "one", Text: "look", Pictures: []string{string(a.ID)}}); err != nil {
		t.Fatal(err)
	}
	chat.received("one")
	chat.driver.mu.Lock()
	if sent := chat.driver.sent["one"]; len(sent) != 1 || !sent[0].Picture() {
		t.Errorf("sent with %d attachments", len(sent))
	}
	chat.driver.mu.Unlock()
	chat.refuses(control.PutAttachment{FileName: "a.png", MediaType: "image/png", Data: []byte("text")}, model.ErrInvalid, "not a PNG")

	cannot, _ := openHosted(t, chat.host, "plain", sessiontest.NewProvider(chattransport.Capabilities{}), someOffers(), hostRules{})
	cannot.refuses(control.PutAttachment{FileName: "a.png", MediaType: "image/png", Data: picture}, model.ErrUnavailable, "no pictures")
}

func TestAnswersByRule(t *testing.T) {
	root := t.TempDir()
	planning := statepath.Path(root, "proposals", "plan.md")
	confined := hostRules{root: root, dir: statepath.Path(root, "marshal"), confined: true, ownTools: []string{"mcp_marshalab12_show"}}
	governed, session, running := confined, hostRules{root: root, dir: root}, confined
	governed.governed, governed.ownTools = true, nil
	marshals := hostRules{root: root, dir: root, marshal: true} // free of the other rules
	running.inRun = func(context.Context) bool { return true }
	const owner, yes = "owner", "yes"
	git, files, asRoot, key := "Git data", "project files", marshal.RootCommandRefusal, marshal.OperatorFolderRefusal
	for _, c := range []struct {
		tool, input                         string
		confined, governed, session, during string
	}{
		{"Bash", `{"command":"make check"}`, owner, owner, owner, owner},
		{"Bash", `{"command":"cd /tmp && sudo make install"}`, asRoot, asRoot, asRoot, asRoot},
		{"Bash", `{"command":"if true; then sudo ls; fi"}`, asRoot, asRoot, asRoot, asRoot},
		{"Bash", `{"command":"/bin/zsh -lc 'grep sudo README.md'"}`, owner, owner, owner, owner},
		{"shell", `{"command":["env","doas","ls"]}`, asRoot, asRoot, asRoot, asRoot},
		{"run_command", `{"CommandLine":"/usr/bin/sudo -n true"}`, asRoot, asRoot, asRoot, asRoot},
		{"command with more permissions", `{"request":{"command":"sudo id"},"description":"with more permissions"}`, asRoot, asRoot, asRoot, asRoot},
		{"terminal input", `{"request":{"command":"bash -c 'sudo id'"}}`, asRoot, asRoot, asRoot, asRoot},
		{"Bash", `{"command":"cat ~/.marshal-operator/credential"}`, key, key, key, key},
		{"Bash", `{"command":"cd ~ && cat .Marshal-\"operator\"/c*"}`, key, key, key, key},
		{"command", `{"command":["cat","/home/o/.marshal-operator/credential"]}`, key, key, key, key},
		{"Read", `{"file_path":"/home/o/.marshal-operator/credential"}`, key, key, key, key},
		{"Grep", `{"pattern":".","path":"/home/o","glob":".marshal-operator/*"}`, key, key, key, key},
		{"mcp__files__read", `{"where":"file:///home/o o/.marshal-operator/credential"}`, key, key, key, key},
		{"mcp__issues__new", `{"text":"The key is in ~/.marshal-operator."}`, owner, owner, owner, owner},
		{"Bash", `{"command":"cat docs/marshal-operator.md"}`, owner, owner, owner, owner},
		{"Edit", `{"file_path":` + jsonText(planning) + `,"new_string":".marshal-operator"}`, yes, owner, owner, yes},
		{"Write", `{"file_path":"/home/o/.marshal-operator/credential","content":"x"}`, key, key, key, key},
		{"Write", `{"file_path":"notes.md","content":"run sudo id"}`, yes, owner, owner, yes},
		{"Edit", `{"file_path":` + jsonText(planning) + `}`, yes, owner, owner, yes},
		{"write_file", `{"path":` + jsonText(planning) + `}`, yes, owner, owner, yes},
		{"write_file", `{"path":` + jsonText(planning) + `,"command":"make"}`, owner, owner, owner, owner},
		{"Edit", `{"file_path":` + jsonText(root+"/main.go") + `}`, files, owner, owner, owner},
		{"Edit", `{"file_path":` + jsonText(statepath.Path(root, "proposals", "..", "..", "main.go")) + `}`, files, owner, owner, owner},
		{"Edit", `{"file_path":` + jsonText(root+"/.git/config") + `}`, git, git, owner, owner},
		{"apply_patch", `{"changes":[{"path":` + jsonText(planning) + `},{"path":` + jsonText(root+"/a.go") + `}],"request":{}}`, files, owner, owner, owner},
		{"apply_patch", `{"changes":[],"request":{}}`, files, owner, owner, owner},
		{"replace_file_content", `{"TargetFile":"/etc/hosts"}`, files, owner, owner, owner},
		{"more permissions", `{"request":{"permissions":{"fileSystem":{"write":["/x"]}}}}`, files, owner, owner, owner},
		{"more permissions", `{"request":{"permissions":{"network":{"enabled":true}}}}`, owner, owner, owner, owner},
		{"Bash", `{"command":"git -C . commit -m x"}`, git, git, owner, owner},
		{"Bash", `{"command":"git status"}`, owner, owner, owner, owner},
		{"mcp_marshalab12_show", `{}`, yes, owner, owner, yes},
		{"mcp_marshalab12_show_all", `{}`, owner, owner, owner, owner},
		{"Bash", `not json`, owner, owner, owner, owner},
	} {
		for name, r := range map[string]struct {
			rules hostRules
			want  string
		}{"confined": {confined, c.confined}, "governed": {governed, c.governed}, "session": {session, c.session}, "in a run": {running, c.during}} {
			got := r.rules.rule(chattransport.Observation{Ask: &chattransport.PermissionAsk{ToolName: c.tool, Input: json.RawMessage(c.input), Summary: "one line"}})
			switch r.want {
			case owner:
				if got.decided {
					t.Errorf("%s, %s %s: %+v", name, c.tool, c.input, got)
				}
			case yes:
				if !got.decided || !got.allow {
					t.Errorf("%s, %s: %+v", name, c.tool, got)
				}
			default:
				if !got.decided || got.allow || !strings.Contains(got.reason, r.want) {
					t.Errorf("%s, %s %s: %+v", name, c.tool, c.input, got)
				}
			}
		}
	}
	for input, refused := range map[string]bool{
		`{"AbsolutePath":` + jsonText(statepath.Path(root, "state.db")) + `}`:              true,
		`{"path":"` + statepath.DirName + `/backups/one.db"}`:                              true,
		`{"command":"cat ` + statepath.DirName + `/state.db-wal | strings"}`:               true,
		`{"command":"cd /tmp && /usr/bin/sqlite3 x"}`:                                      true,
		`{"command":"tmux capture-pane -p"}`:                                               true,
		`{"AbsolutePath":` + jsonText(planning) + `}`:                                      false,
		`{"command":"cat ` + statepath.DirName + `/inbox/agy.md docs/state.db.md"}`:        false,
		`{"command":"tail ` + statepath.DirName + `/attempts/a/1-2-codex/stdout.0"}`:       true,
		`{"command":"cd ` + statepath.DirName + ` && cat state.db"}`:                       true,
		`{"command":"cd ` + statepath.DirName + `/marshal; cat ../state.db-wal"}`:          true,
		`{"command":"cd ` + statepath.DirName + ` && cat state*"}`:                         true,
		`{"command":"cd -- ` + statepath.DirName + ` && ls attempts/a"}`:                   true,
		`{"command":"find ` + statepath.DirName + ` -name state.db -exec cat {} +"}`:       true,
		`{"command":"cd ` + statepath.DirName + ` && ls && cat inbox/agy.md"}`:             false,
		`{"command":"grep architecture ` + statepath.DirName + `/marshal/plan/task-1.md"}`: false,
		`{"command":"ls ` + statepath.DirName + ` && echo knowledge"}`:                     false,
		`{"command":"cat docs/state.db"}`:                                                  false,
	} {
		ask := chattransport.Observation{Ask: &chattransport.PermissionAsk{ToolName: "view_file", Input: json.RawMessage(input)}}
		if got := marshals.rule(ask); got.decided != refused || got.allow {
			t.Errorf("the Marshal's %s: %+v", input, got)
		}
		if got := session.rule(ask); got.decided {
			t.Errorf("the owner's own conversation, %s: %+v", input, got)
		}
	}
	if got := confined.rule(chattransport.Observation{Ask: &chattransport.PermissionAsk{ToolName: "Write"}, Questions: []chattransport.Question{{ID: "q"}}}); got.decided {
		t.Errorf("a question was answered for the owner: %+v", got)
	}
	// The summary can be a sentence of the input. Alone, it is all there is.
	const sentence = "The key is in ~/.marshal-operator."
	for input, refused := range map[string]bool{`{"text":` + jsonText(sentence) + `}`: false, `not json`: true} {
		if got := session.rule(chattransport.Observation{Ask: &chattransport.PermissionAsk{ToolName: "mcp__issues__new", Input: json.RawMessage(input), Summary: sentence}}); got.decided != refused {
			t.Errorf("%s: %+v", input, got)
		}
	}
}

func jsonText(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// The line is recognized by its words, so they have to be the driver's.
func TestAgyLineIsTheDrivers(t *testing.T) {
	source, err := os.ReadFile("../chattransport/acp/agy.go")
	if err != nil || !strings.Contains(string(source), jsonText(agyEndedByNo)) {
		t.Errorf("the agy driver no longer says %q: %v", agyEndedByNo, err)
	}
}

// The owner sees what Marshal refused by itself, and is not said to have done it.
func TestRefusalByRuleIsShown(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	chat, fake := openHosted(t, h, "chat", sessiontest.NewProvider(allAbilities), someOffers(), hostRules{})
	d := chat.HostSession.driver.(*hostedDriver)
	told := make(chan string, 8)
	d.tell = func(text string) { told <- text }
	chat.say("one")
	chat.received("one")
	ask := chattransport.PermissionAsk{ID: "none", ToolName: "Bash", Input: json.RawMessage(`{"command":"sudo id"}`), Summary: "sudo id"}
	d.pass(chattransport.Observation{Generation: 1, Turn: "one", Ask: &ask})
	fake.Say(agyEndedByNo)
	fake.Finish()
	chat.idle()
	if len(chat.Asks()) != 0 {
		t.Error("the owner was asked as well")
	}
	if says := note(chat.facts(), "rule-refused"); says != marshal.RootCommandRefusal {
		t.Errorf("the note says %q", says)
	}
	if len(told) != 1 || <-told != marshal.RootCommandRefusal {
		t.Error("Activity has no line, or more than one, of the refused root command")
	}
	if text := chat.transcriptText(); strings.Contains(text, agyEndedByNo) || !strings.Contains(text, "Marshal refused this") {
		t.Errorf("%s", text)
	}
	// A request the rules leave alone reaches the owner, who answers it.
	chat.say("two")
	chat.received("two")
	if says := note(chat.facts(), "rule-refused"); says != "" {
		t.Errorf("the note stays: %q", says)
	}
	answer := fake.Ask("call")
	if err := chat.Decide(h.owner, HostAnswer{ID: chat.ask().Decision.ID}); err != nil {
		t.Fatal(err)
	}
	if got := <-answer; got.Allow {
		t.Error("it was allowed")
	}
	fake.Say(agyEndedByNo)
	fake.Finish()
	chat.idle()
	if text := chat.transcriptText(); !strings.Contains(text, agyEndedByNo) {
		t.Errorf("the owner's own no is not shown: %s", text)
	}
}

func TestChoiceWaitsForTheList(t *testing.T) {
	p := sessiontest.NewProvider(allAbilities)
	inner := p.Driver(chattransport.DriverOptions{})
	d := newHostedDriver(inner, 1, hostedOptions{saved: []chattransport.Choice{{Option: chattransport.OptionModel, Value: "large"}}})
	defer d.Close()
	go func() {
		for range d.Events() {
		}
	}()
	started := make(chan error, 1)
	go func() { started <- d.Start(context.Background(), chattransport.Session{}) }()
	select {
	case err := <-started:
		t.Fatalf("it did not wait: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	inner.Report(someOffers())
	if err := <-started; err != nil || d.now().Model.Current != "large" {
		t.Errorf("%v %+v", err, d.now().Model)
	}
}

// The model of a conversation has one name for every surface: the launch's until
// the provider says its own, then the full one of the provider.
func TestSessionFactsNameTheModel(t *testing.T) {
	got := launchNames(HostLaunch{Provider: "claude", Args: []string{"--model", "opus", "--effort=high", "--", "--model", "no"}})
	if got != (startedWith{"opus", "high"}) {
		t.Fatalf("the launch names %+v", got)
	}
	if got := launchNames(HostLaunch{Provider: "claude", Args: []string{"--effort", "high"}, Env: []string{"CLAUDE_CODE_EFFORT_LEVEL=low"}}); got != (startedWith{}) {
		t.Fatalf("a level that the environment replaces is named: %+v", got)
	}
}
