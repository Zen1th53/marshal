package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/acp/acptest"
)

// withoutNode is a machine on which the adapter cannot start any more.
type withoutNode struct{ *codexBench }

const noNode = "Codex is running on Marshal's own connection: this machine has no Node.js."

func (withoutNode) Adapter(context.Context, string, ACPAdapterWish) (*ACPAdapter, error) {
	return nil, &ACPAdapterProblem{Line: noNode}
}

// ownCodex stands for Marshal's own connection to Codex: its modes are others
// than those of the adapter, and its sandbox comes with the launch.
type ownCodex struct {
	mu       sync.Mutex
	launches [][]string
	refuses  error
	models   []chattransport.ModelOption // the first one is its own
}

type ownCodexDriver struct {
	*hostedFake
	own *ownCodex
}

func (d ownCodexDriver) Start(ctx context.Context, s chattransport.Session) error {
	d.own.mu.Lock()
	d.own.launches = append(d.own.launches, slices.Clone(s.Args))
	refuses := d.own.refuses
	d.own.mu.Unlock()
	if refuses != nil {
		return refuses
	}
	return d.hostedFake.Start(ctx, s)
}

// sandbox is the one that Codex takes from the newest launch.
func (o *ownCodex) sandbox() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.launches) == 0 {
		return "not started"
	}
	last := ""
	for _, arg := range o.launches[len(o.launches)-1] {
		if value, ok := strings.CutPrefix(arg, "sandbox_mode="); ok {
			last = strings.Trim(value, `"`)
		}
	}
	return last
}

func newOwnCodex(t *testing.T, b *codexBench) *ownCodex {
	t.Helper()
	own := &ownCodex{}
	offers := chattransport.Facts{Mode: chattransport.ModeFacts{Current: "default", List: []chattransport.ModeOption{{ID: "default"}, {ID: "plan"}}}}
	t.Cleanup(SetHostDriverForTest(func(string) chattransport.DriverFactory {
		return func(o chattransport.DriverOptions) (chattransport.SessionDriver, error) {
			if offers.Model.List = own.models; len(own.models) > 0 {
				offers.Model.Current = own.models[0].ID
			}
			return ownCodexDriver{&hostedFake{hostChatDriver: &hostChatDriver{Driver: b.direct.Driver(o), script: b.direct, sent: map[string][]chattransport.Attachment{}}, offers: offers}, own}, nil
		}
	}))
	return own
}

func (c *carriedChat) chooses(op control.SessionOperation) {
	c.t.Helper()
	if _, err := c.host.operation(c.ID(), op); err != nil {
		c.t.Fatal(err)
	}
}

// A conversation that the owner made read-only over the adapter stays so on
// Marshal's own connection: when that takes over, in the hosts after it, and when
// the owner has chosen one of its own modes there.
func TestReadOnlyStaysWhenOwnConnectionTakesOver(t *testing.T) {
	b := newCodexBench(t, "settings")
	own := newOwnCodex(t, b)
	root := diffTestRepo(t)
	h := serveTestHost(t, root)
	c := b.chat(h, HostLaunch{ID: "own"})
	c.over("ACP 2.17.0")
	c.chooses(control.ChooseMode{Mode: "read-only"})
	c.send("one", "question one")
	c.ends("one")
	h.end()

	t.Cleanup(SetACPAdapters(SwitchCodexOverACP(withoutNode{b}, nil)))
	h = serveTestHost(t, root)
	c = b.chat(h, HostLaunch{ID: "own"})
	c.over("direct")
	if got := own.sandbox(); got != "read-only" {
		t.Errorf("Marshal's own connection took over with the sandbox %q", got)
	}
	c.until("the reason", func() bool { return strings.Contains(c.transcriptText(), noNode) })
	if text := c.transcriptText(); !strings.Contains(text, "It stays read-only, as you chose.") {
		t.Errorf("the owner reads %s", text)
	}
	c.chooses(control.ChooseMode{Mode: "plan"})
	h.end()

	h = serveTestHost(t, root)
	c = b.chat(h, HostLaunch{ID: "own"})
	if got, started := own.sandbox(), len(own.launches); got != "read-only" || started != 2 {
		t.Errorf("after plan mode, start %d of the own connection has the sandbox %q", started, got)
	}
	if mode := c.State().Facts.Mode.Current; mode != "plan" {
		t.Errorf("the mode is %q", mode)
	}
}

// Without a choice of the owner the launch decides, as before.
func TestOwnConnectionWithoutAChoiceKeepsItsLaunch(t *testing.T) {
	b := newCodexBench(t, "plain")
	own := newOwnCodex(t, b)
	t.Cleanup(SetACPAdapters(SwitchCodexOverACP(withoutNode{b}, nil)))
	c := b.newChat()
	c.over("direct")
	c.notes(noNode)
	if got := own.sandbox(); got == "read-only" {
		t.Errorf("the sandbox is %q", got)
	}
}

// Codex that does not confirm the owner's sandbox does not go on, and the owner
// reads which mode it is about and why the adapter was not used.
func TestOwnConnectionThatCannotStayReadOnlyDoesNotStart(t *testing.T) {
	b := newCodexBench(t, "settings")
	own := newOwnCodex(t, b)
	root := diffTestRepo(t)
	h := serveTestHost(t, root)
	b.chat(h, HostLaunch{ID: "own"}).chooses(control.ChooseMode{Mode: "read-only"})
	h.end()

	t.Cleanup(SetACPAdapters(SwitchCodexOverACP(withoutNode{b}, nil)))
	own.refuses = fmt.Errorf("%w: Codex uses the sandbox %q instead of read-only", chattransport.ErrUnqualified, "workspaceWrite")
	_, err := b.launch(serveTestHost(t, root), HostLaunch{ID: "own"})
	if !errors.Is(err, chattransport.ErrUnqualified) || !strings.Contains(err.Error(), "Codex was not started, because the mode you chose, read-only, has to stay in force") || !strings.Contains(err.Error(), "Node.js") {
		t.Errorf("the refusal: %v", err)
	}
	if len(b.direct.Received()) != 0 {
		t.Error("a message went out")
	}
}

// The modes of Claude Code have the same names on both connections. One that is
// not in force after the change gets no message.
func TestModeThatIsLostWithTheConnectionHoldsTheConversation(t *testing.T) {
	b := newBridgeBench(t)
	offers := func(modes ...string) chattransport.Facts {
		f := chattransport.Facts{Mode: chattransport.ModeFacts{Current: "default"}}
		for _, m := range modes {
			f.Mode.List = append(f.Mode.List, chattransport.ModeOption{ID: m})
		}
		return f
	}
	var direct chattransport.Facts
	t.Cleanup(SetHostDriverForTest(func(string) chattransport.DriverFactory {
		return func(o chattransport.DriverOptions) (chattransport.SessionDriver, error) {
			return &hostedFake{hostChatDriver: &hostChatDriver{Driver: b.direct.Driver(o), script: b.direct, sent: map[string][]chattransport.Attachment{}}, offers: direct}, nil
		}
	}))
	root := diffTestRepo(t)
	h := serveTestHost(t, root)
	c := b.chat(h, HostLaunch{ID: "own"})
	c.driver.Report(offers("default", "plan"))
	c.until("the modes", func() bool { return len(c.State().Facts.Mode.List) == 2 })
	c.chooses(control.ChooseMode{Mode: "plan"})
	h.end()

	b.problem = &ACPAdapterProblem{Line: "Claude Code is running on Marshal's own connection: this machine has no Node.js."}
	direct = offers("default")
	h = serveTestHost(t, root)
	if _, err := b.launch(h, HostLaunch{ID: "own"}); err == nil || !strings.Contains(err.Error(), "you chose plan") || !strings.Contains(err.Error(), "uses default") {
		t.Errorf("the refusal: %v", err)
	}
	direct = offers("default", "plan")
	c = b.chat(h, HostLaunch{ID: "own", Again: true}) // the owner tries again
	if mode := c.State().Facts.Mode.Current; mode != "plan" {
		t.Errorf("the mode is %q", mode)
	}
}

// A No by Marshal's own rule ends the turn in the same way, and the line has the
// reason instead of the owner's name.
func TestCodexRuleRefusalSaysWhy(t *testing.T) {
	b := newCodexBench(t)
	s, err := acptest.Read([]byte(`{"turns":[{"steps":[{"tool":{"name":"Bash","input":{"command":"sudo make"},"output":"ok","ask":true}},{"say":"Done."}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	b.agent.Scenarios = append(b.agent.Scenarios, s)
	c := b.newChat()
	c.send("one", "run it")
	c.ends("one")
	if text := c.transcriptText(); !strings.Contains(text, "Marshal refused this: ") || !strings.Contains(text, "Codex stopped there") || strings.Contains(text, "You refused") {
		t.Errorf("the owner reads %s", text)
	}
}
