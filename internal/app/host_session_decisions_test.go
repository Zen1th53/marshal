package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/auth"
	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/sessiontest"
	"github.com/Zen1th53/marshal/internal/hostlog"
)

// decisionHost is one host run over a project, with a state of the work that a
// test can change.
type decisionHost struct {
	*HostSessionDecisions
	runtime *Runtime
	owner   context.Context
	path    string
	journal *hostlog.Store

	mu       sync.Mutex
	now      hostlog.DecisionFacts
	unread   error
	readings int
}

func newDecisionHost(t *testing.T) *decisionHost {
	t.Helper()
	r := runtimeForPlan(t)
	local, err := r.OpenLocalControl(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	h := &decisionHost{runtime: r, owner: local.Context(t.Context()), path: filepath.Join(t.TempDir(), hostlog.FileName),
		now: hostlog.DecisionFacts{Generation: 1, Revision: "7", Tree: "tree-a"}}
	h.start(t)
	return h
}

// start opens the journal as a new host run.
func (h *decisionHost) start(t *testing.T) {
	t.Helper()
	if h.journal != nil {
		if err := h.journal.Close(); err != nil {
			t.Fatal(err)
		}
	}
	journal, err := hostlog.Open(t.Context(), h.path, hostlog.Options{Project: h.runtime.ProjectIdentity()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = journal.Close() })
	h.journal = journal
	h.HostSessionDecisions, err = h.runtime.NewHostSessionDecisions(h.owner, journal, h.read)
	if err != nil {
		t.Fatal(err)
	}
}

func (h *decisionHost) read(context.Context, hostlog.Decision) (hostlog.DecisionFacts, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.readings++
	return h.now, h.unread
}

func (h *decisionHost) work(change func(*hostlog.DecisionFacts), unread error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if change != nil {
		change(&h.now)
	}
	h.unread = unread
}

func (h *decisionHost) askOwner(t *testing.T, id string) hostlog.Decision {
	t.Helper()
	d, err := h.AskOwner(t.Context(), SessionDecisionRequest{ID: id, Session: "chat", Revision: "7", Tree: "tree-a",
		Subject: []byte("the plan"), Question: "Start this plan?", Choices: []string{"approve", "reject"}})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func (h *decisionHost) state(t *testing.T, id string, want hostlog.DecisionState) {
	t.Helper()
	d, err := h.log.Get(t.Context(), id)
	if err != nil || d.State != want {
		t.Fatalf("decision is %q, want %q (%v)", d.State, want, err)
	}
}

func shownIn(surface, choice string, d hostlog.Decision) SessionDecisionAnswer {
	return SessionDecisionAnswer{ID: d.ID, Shown: d.DecisionBinding, Choice: choice, Surface: surface}
}

func providerAsk(input string) chattransport.Observation {
	return chattransport.Observation{Generation: 1, Turn: "turn-1", Call: "call-1",
		Ask: &chattransport.PermissionAsk{ID: "ask-1", Provider: "claude", ToolName: "Bash", Input: json.RawMessage(input)}}
}

// nextAsk reads a driver's stream up to its next permission request.
func nextAsk(t *testing.T, d chattransport.SessionDriver) chattransport.Observation {
	t.Helper()
	for {
		select {
		case o, ok := <-d.Events():
			if !ok {
				t.Fatal("the stream closed without a request")
			}
			if o.Ask != nil {
				return o
			}
		case <-time.After(30 * time.Second):
			t.Fatal("no request arrived")
		}
	}
}

// The terminal and the browser answer at once: one wins and only that answer
// reaches the provider.
func TestSessionDecisionTerminalAndWebAnswerAtOnce(t *testing.T) {
	h := newDecisionHost(t)
	provider := sessiontest.NewProvider(chattransport.Capabilities{Permissions: true})
	driver := provider.Driver(chattransport.DriverOptions{})
	defer driver.Close()
	if err := driver.Start(t.Context(), chattransport.Session{}); err != nil {
		t.Fatal(err)
	}
	if err := driver.Send(t.Context(), chattransport.Turn{ID: "turn-1", Text: "check it"}, chattransport.Delivery{}); err != nil {
		t.Fatal(err)
	}
	for round := range 40 {
		heard := driver.Ask(fmt.Sprintf("call-%d", round))
		seen := nextAsk(t, driver)
		asked, err := h.AskProvider(t.Context(), "chat", "7", seen)
		if err != nil {
			t.Fatal(err)
		}
		if asked.Turn != "turn-1" || asked.Call != seen.Call || string(asked.Question) != "Bash: make check" {
			t.Fatalf("recorded %+v %q", asked, []byte(asked.Question))
		}
		choices := map[string]string{"terminal": SessionDecisionAllow, "web": SessionDecisionDeny}
		start, won := make(chan struct{}), make(chan string, 2)
		var wg sync.WaitGroup
		for surface, choice := range choices {
			wg.Go(func() {
				<-start
				d, err := h.Answer(h.owner, shownIn(surface, choice, asked))
				if err != nil {
					if !errors.Is(err, hostlog.ErrDecisionAnswered) || d.Surface == surface || d.Surface == "" {
						t.Errorf("%s lost with %v, winner %q", surface, err, d.Surface)
					}
					return
				}
				won <- surface
				if err := driver.Decide(t.Context(), chattransport.PermissionAsk{ID: d.Ask}, chattransport.Decision{Allow: d.Choice == SessionDecisionAllow}); err != nil {
					t.Errorf("deliver: %v", err)
				}
			})
		}
		close(start)
		wg.Wait()
		if len(won) != 1 {
			t.Fatalf("round %d has %d winners", round, len(won))
		}
		if surface, answer := <-won, <-heard; answer.Allow != (choices[surface] == SessionDecisionAllow) {
			t.Fatalf("round %d: %s won, the provider heard allow=%v", round, surface, answer.Allow)
		}
	}
}

func TestSessionDecisionOnlyTheOwnerAnswers(t *testing.T) {
	h := newDecisionHost(t)
	d := h.askOwner(t, "plan-1")
	other := runtimeForPlan(t)
	stranger, err := other.OpenLocalControl(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	local, _ := auth.LocalFromContext(h.owner)
	for name, ctx := range map[string]context.Context{
		"nobody":                     t.Context(),
		"identity without authority": local.Context(t.Context()),
		"owner of another project":   stranger.Context(t.Context()),
	} {
		if _, err := h.Answer(ctx, shownIn("web", "approve", d)); !errors.Is(err, authz.ErrDenied) {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := h.runtime.NewHostSessionDecisions(ctx, h.journal, h.read); !errors.Is(err, authz.ErrDenied) {
			t.Errorf("%s made a decision service: %v", name, err)
		}
	}
	h.state(t, d.ID, hostlog.DecisionOpen)

	// The identity comes from the context; what the client wrote does not count.
	a := shownIn("web", "approve", d)
	a.Shown.Owner = "somebody"
	if got, err := h.Answer(h.owner, a); err != nil || got.Owner != local.ID() {
		t.Errorf("answered by %q (%v)", got.Owner, err)
	}
}

func TestSessionDecisionNeedsTheStateItWasAskedAbout(t *testing.T) {
	h := newDecisionHost(t)
	d := h.askOwner(t, "plan-1")
	unreadable := errors.New("no repository")
	for _, c := range []struct {
		name   string
		change func(*hostlog.DecisionFacts)
		unread error
		want   error
	}{
		{"changed files", func(f *hostlog.DecisionFacts) { f.Tree = "tree-b" }, nil, hostlog.ErrDecisionStale},
		{"new revision", func(f *hostlog.DecisionFacts) { f.Tree, f.Revision = "tree-a", "8" }, nil, hostlog.ErrDecisionStale},
		{"unreadable state", func(f *hostlog.DecisionFacts) { f.Revision = "7" }, unreadable, unreadable},
	} {
		h.work(c.change, c.unread)
		if _, err := h.Answer(h.owner, shownIn("web", "approve", d)); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", c.name, err)
		}
		h.state(t, d.ID, hostlog.DecisionOpen)
	}
	h.work(nil, nil)
	foreign := shownIn("web", "approve", d)
	foreign.Shown.Digest = decisionInputDigest([]byte("another plan"))
	if _, err := h.Answer(h.owner, foreign); !errors.Is(err, hostlog.ErrDecisionForeign) {
		t.Errorf("another subject: %v", err)
	}
	if _, err := h.Answer(h.owner, shownIn("web", "approve", d)); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Check(t.Context(), d.ID); err != nil {
		t.Errorf("check: %v", err)
	}
	h.work(func(f *hostlog.DecisionFacts) { f.Tree = "tree-b" }, nil)
	if _, err := h.Check(t.Context(), d.ID); !errors.Is(err, hostlog.ErrDecisionStale) {
		t.Errorf("the approval holds for changed files: %v", err)
	}
	h.work(nil, unreadable)
	if _, err := h.Check(t.Context(), d.ID); !errors.Is(err, unreadable) {
		t.Errorf("the approval holds for unreadable files: %v", err)
	}
	// The reason for a second answer does not depend on the state of the work.
	if _, err := h.Answer(h.owner, shownIn("terminal", "reject", d)); !errors.Is(err, hostlog.ErrDecisionAnswered) {
		t.Errorf("second answer: %v", err)
	}
}

func TestSessionDecisionWithdrawnOrEnded(t *testing.T) {
	h := newDecisionHost(t)
	withdrawn := h.askOwner(t, "plan-1")
	if _, err := h.Withdraw(t.Context(), withdrawn.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Answer(h.owner, shownIn("web", "approve", withdrawn)); !errors.Is(err, hostlog.ErrDecisionWithdrawn) {
		t.Errorf("answer to a withdrawn question: %v", err)
	}

	request, err := h.AskProvider(t.Context(), "chat", "", providerAsk(`{"command":"make check"}`))
	if err != nil {
		t.Fatal(err)
	}
	// A new process runs, but nobody has closed the old one's request yet.
	h.work(func(f *hostlog.DecisionFacts) { f.Generation = 2 }, nil)
	if _, err := h.Answer(h.owner, shownIn("web", SessionDecisionAllow, request)); !errors.Is(err, hostlog.ErrDecisionEnded) {
		t.Errorf("answer to the old process: %v", err)
	}
	if _, err := h.AskProvider(t.Context(), "chat", "", providerAsk(`{"command":"late"}`)); !errors.Is(err, hostlog.ErrDecisionEnded) {
		t.Errorf("late request of the old process: %v", err)
	}
	if ended, err := h.ProcessEnded(t.Context(), "chat", 1); err != nil || len(ended) != 1 || ended[0].ID != request.ID {
		t.Errorf("ended %+v (%v)", ended, err)
	}
	if pending, err := h.Pending(t.Context(), ""); err != nil || len(pending) != 0 {
		t.Errorf("still open: %+v (%v)", pending, err)
	}
}

// After a restart Marshal's question is still there. The provider's is not, and
// the same request of the next process is a new question.
func TestSessionDecisionAcrossARestart(t *testing.T) {
	h := newDecisionHost(t)
	plan := h.askOwner(t, "plan-1")
	seen := providerAsk(`{"command":"make check"}`)
	old, err := h.AskProvider(t.Context(), "chat", "", seen)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := h.AskProvider(t.Context(), "chat", "", seen); err != nil || again.Seq != old.Seq {
		t.Fatalf("the same request became record %d after %d (%v)", again.Seq, old.Seq, err)
	}
	h.start(t)
	if _, err := h.Answer(h.owner, shownIn("web", SessionDecisionAllow, old)); !errors.Is(err, hostlog.ErrDecisionEnded) {
		t.Errorf("answer to the earlier host's request: %v", err)
	}
	fresh, err := h.AskProvider(t.Context(), "chat", "", seen)
	if err != nil || fresh.ID == old.ID {
		t.Fatalf("the next process shares the old request (%v)", err)
	}
	if pending, err := h.Pending(t.Context(), "chat"); err != nil || len(pending) != 2 || pending[0].ID != plan.ID || pending[1].ID != fresh.ID {
		t.Errorf("open %+v (%v)", pending, err)
	}
	if again := h.askOwner(t, "plan-1"); again.Seq != plan.Seq {
		t.Errorf("Marshal's question was put twice")
	}
	if _, err := h.Answer(h.owner, shownIn("terminal", "approve", plan)); err != nil {
		t.Error(err)
	}
}

// Giving up waiting decides nothing.
func TestSessionDecisionExpiredCallerDecidesNothing(t *testing.T) {
	h := newDecisionHost(t)
	d := h.askOwner(t, "plan-1")
	ctx, cancel := context.WithDeadline(h.owner, time.Now().Add(-time.Hour))
	defer cancel()
	if _, err := h.Answer(ctx, shownIn("web", "approve", d)); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("answer with an expired context: %v", err)
	}
	h.state(t, d.ID, hostlog.DecisionOpen)
}

// The digest separates every part of a request.
func TestSessionDecisionDigestIsExact(t *testing.T) {
	h := newDecisionHost(t)
	seen := map[string]string{}
	for i, c := range []struct{ provider, tool, input string }{
		{"claude", "Bash", `{"command":"a"}`},
		{"claude", "Bash", `{"command": "a"}`},
		{"claude", "Bas", `h{"command":"a"}`},
		{"claud", "eBash", `{"command":"a"}`},
		{"claude", "Bash", `{"command":"a","timeout":9}`},
	} {
		o := providerAsk(c.input)
		o.Ask.ID, o.Ask.Provider, o.Ask.ToolName = fmt.Sprint("ask-", i), c.provider, c.tool
		d, err := h.AskProvider(t.Context(), "chat", "", o)
		if err != nil {
			t.Fatal(err)
		}
		if other, twice := seen[d.Digest]; twice {
			t.Errorf("%v has the digest of %s", c, other)
		}
		seen[d.Digest] = fmt.Sprint(c)
	}
}

// Secrets of the input and of the owner's message are in no file and no error.
func TestSessionDecisionSavesNoSecret(t *testing.T) {
	h := newDecisionHost(t)
	const secret = "ghp_SyntheticSyntheticSynthetic123456789"
	// The second one lies across the end of the saved summary.
	for i, command := range []string{"push --token " + secret, strings.Repeat("a ", maxDecisionSummary/2-10) + secret} {
		input, _ := json.Marshal(map[string]string{"command": command})
		o := providerAsk(string(input))
		o.Ask.ID = fmt.Sprint("ask-", i)
		d, err := h.AskProvider(t.Context(), "chat", "", o)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(d.Question), "ghp_") {
			t.Errorf("the question shows %q", []byte(d.Question))
		}
		a := shownIn("web", SessionDecisionDeny, d)
		a.Message = "use " + secret
		if d, err = h.Answer(h.owner, a); err != nil {
			t.Fatal(err)
		}
		if _, err = h.Answer(h.owner, a); err == nil || strings.Contains(fmt.Sprint(err, d), "ghp_") {
			t.Errorf("the refusal shows it: %v", err)
		}
	}
	for _, suffix := range []string{"", "-wal"} {
		content, err := os.ReadFile(h.path + suffix)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(content), "ghp_") {
			t.Errorf("the secret is in the journal file %q", suffix)
		}
	}
}

// A value that only the conversation knows to be secret is not saved either, also
// where the description is cut off.
func TestSessionDecisionSavesNoSecretOfTheConversation(t *testing.T) {
	h := newDecisionHost(t)
	const secret = "plain synthetic words"
	decisions := h.Masking((&SessionOutbox{secrets: []string{secret}}).mask)
	for i, command := range []string{"say " + secret, strings.Repeat("a ", maxDecisionSummary/2-10) + secret} {
		input, _ := json.Marshal(map[string]string{"command": command})
		o := providerAsk(string(input))
		o.Ask.ID = fmt.Sprint("ask-", i)
		d, err := decisions.AskProvider(t.Context(), "chat", "", o)
		if err != nil {
			t.Fatal(err)
		}
		if string(o.Ask.Input) != string(input) {
			t.Errorf("the request itself changed: %s", o.Ask.Input)
		}
		a := shownIn("web", SessionDecisionDeny, d)
		a.Message = "no " + secret
		if _, err = decisions.Answer(h.owner, a); err != nil {
			t.Fatal(err)
		}
	}
	for _, suffix := range []string{"", "-wal"} {
		content, err := os.ReadFile(h.path + suffix)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(content), "plain syn") {
			t.Errorf("the secret is in the journal file %q", suffix)
		}
	}
}

// A secret spread over lines is masked, and a value nobody can describe is not
// saved at all.
func TestSessionDecisionDescribesACallWithoutItsSecrets(t *testing.T) {
	key := "-----BEGIN RSA PRIVATE KEY-----\n" + strings.Repeat("SYNTHETICkey0123456789abcdefghijklmnopqrstuvwxyz\n", 3)
	netrc := "machine example.com\nlogin bob\npassword SYNTHETICpassword\n"
	for name, c := range map[string]struct {
		input any
		want  string
	}{
		"key":          {map[string]string{"command": "cat > k <<E\n" + key + "-----END RSA PRIVATE KEY-----\nE"}, "cat > k"},
		"unfinished":   {map[string]string{"command": "cat > k <<E\n" + key}, "cat > k"},
		"netrc":        {map[string]string{"command": "cat > n <<E\n" + netrc + "E"}, "cat > n"},
		"plain value":  {map[string]string{"password": "SYNTHETICpassword"}, "fields: password"},
		"plain values": {map[string]any{"b": netrc, "a": key, "command": 1}, "fields: a, b, command"},
		"other fields": {map[string]any{"path": "a.txt", "mode": 1, "content": "SYNTHETICpassword"}, "a.txt (also: content, mode)"},
		"long command": {map[string]string{"command": strings.Repeat("x", 2*maxDecisionSummary), "cwd": "/"}, "xxx"},
		"command":      {map[string]string{"command": "make", "description": "Build it"}, "make"},
		"places":       {map[string]any{"title": "Edit files", "kind": "edit", "locations": []any{map[string]string{"path": "/p/a.go"}, map[string]string{"path": "/p/b.go"}}, "content": "SYNTHETICpassword"}, "Edit files (2): /p/a.go, /p/b.go"},
		"list":         {[]string{"SYNTHETICpassword"}, "input without named fields"},
	} {
		raw, err := json.Marshal(c.input)
		if err != nil {
			t.Fatal(err)
		}
		if got := describeToolInput(raw); !strings.HasPrefix(got, c.want) || strings.Contains(got, "SYNTHETIC") || strings.Contains(got, "\n") {
			t.Errorf("%s: %q", name, got)
		}
	}
}

// A request that cannot be recorded is reported, and nobody can grant it.
func TestSessionDecisionOddRequestIsNotOpen(t *testing.T) {
	h := newDecisionHost(t)
	for name, call := range map[string]string{"space": "call 1", "not ASCII": "käll", "long": strings.Repeat("c", 300)} {
		o := providerAsk(`{}`)
		o.Call = call
		if d, err := h.AskProvider(t.Context(), "chat", "", o); !errors.Is(err, hostlog.ErrInvalid) || d.ID != "" || strings.Contains(err.Error(), call) {
			t.Errorf("%s: %+v %v", name, d, err)
		}
	}
	if _, err := h.AskProvider(t.Context(), "chat", "", chattransport.Observation{Generation: 1}); err == nil {
		t.Error("an observation without a request was accepted")
	}
	if pending, err := h.Pending(t.Context(), ""); err != nil || len(pending) != 0 {
		t.Errorf("open: %+v (%v)", pending, err)
	}
}
