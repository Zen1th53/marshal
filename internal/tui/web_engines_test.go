//go:build linux

package tui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter/providers"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// engineProject is a project whose Marshal is Claude Code, with Codex installed
// beside it.
func engineProject(t *testing.T) (*store.Store, *Workspace) {
	t.Helper()
	st, w := claudeMarshalProject(t, false)
	stubRoleModels(t, w, "claude", "codex")
	if err := w.savePlannerProvider(w.providerRoot(), "claude"); err != nil {
		t.Fatal(err)
	}
	w.v2m.mu.Lock()
	w.v2m.at, w.v2m.probe.Installed = time.Now(), map[string]bool{"claude": true, "codex": true}
	w.v2m.mu.Unlock()
	seedPickerCandidates(t, []pickerCand{{provider: "claude"}, {provider: "codex"}})
	seedCatalogs(t, func(_ context.Context, provider string) (providers.Catalog, error) {
		return map[string]providers.Catalog{
			"claude": {Models: []providers.Model{{ID: "opus", Name: "Opus"}}},
			"codex":  {Models: []providers.Model{{ID: "synthetic-large", Name: "Large", Efforts: []string{"low", "high"}}, {ID: "synthetic-small", Efforts: []string{"high", "max"}}}},
		}[provider], nil
	})
	return st, w
}

func seedCatalogs(t *testing.T, read func(context.Context, string) (providers.Catalog, error)) {
	t.Helper()
	old := webEngineCatalog
	webEngineCatalog = func(ctx context.Context, _ *Workspace, provider string) (providers.Catalog, error) {
		return read(ctx, provider)
	}
	t.Cleanup(func() { webEngineCatalog = old })
}

func engineCapability(w *Workspace) (webboard.SettingCapability, bool) {
	for _, c := range w.webSettingsStateContext(context.Background()).Capabilities {
		if c.Op == "settings/set" && c.Target.ID == settingscatalog.MarshalEngineKey {
			return c, true
		}
	}
	return webboard.SettingCapability{}, false
}

func setEngine(t *testing.T, w *Workspace, id, value string) webboard.Result {
	t.Helper()
	c, ok := engineCapability(w)
	if !ok {
		t.Fatal("the engine is not offered")
	}
	state := w.webSettingsStateContext(t.Context())
	i := store.WebIntent{ProjectEpoch: webboard.SettingsEpoch(state.Fence), ProjectID: state.ProjectID, TargetKind: "setting", MarshalProvider: c.MarshalProvider, Owner: "owner",
		Session: w.sessionID, RequestID: id, Digest: value, Op: c.Op, Key: c.Target.ID, Value: value, Revision: c.Revision}
	if _, err := w.store.AdmitWebSetting(t.Context(), i); err != nil {
		t.Fatal(err)
	}
	r := w.webSetting(webboard.Action{Kind: "cmd", Command: &i, Commit: func(f func() webboard.Result) webboard.Result { return f() }})
	receipt, err := w.store.WebReceipt(t.Context(), i.ProjectID, i.Owner, i.RequestID, i.Digest)
	if err != nil || receipt.Result != r.Text || (receipt.Status == "applied") != (r.Status == "done") {
		t.Fatalf("receipt %+v for %+v: %v", receipt, r, err)
	}
	return r
}

// The frame lists what each installed engine offers once it is read. A frame
// never waits for an engine, an engine that does not answer is not listed, and it
// is asked again later, not with every frame.
func TestWebListsTheModelsOfEachEngine(t *testing.T) {
	_, w := engineProject(t)
	var asked atomic.Int32
	hold := make(chan struct{})
	seedCatalogs(t, func(ctx context.Context, provider string) (providers.Catalog, error) {
		asked.Add(1)
		select {
		case <-hold:
		case <-ctx.Done():
		}
		if provider == "claude" {
			return providers.Catalog{}, errors.New("no answer")
		}
		return providers.Catalog{Models: []providers.Model{{ID: "synthetic-large", Name: "Large", Efforts: []string{"low", "high"}}, {ID: "synthetic-small", Efforts: []string{"high", "max"}}}}, nil
	})
	show := w.webDisplaySource(nil)
	if b := show(1); b.Settings.Engines != nil {
		t.Fatalf("lists before any engine answered: %+v", b.Settings.Engines)
	}
	close(hold)
	chatWaitFor(t, "both engines to be asked", func() bool {
		w.webEngines.mu.Lock()
		defer w.webEngines.mu.Unlock()
		return !w.webEngines.reading && len(w.webEngines.next) == 2
	})
	b := show(1)
	codex, ok := b.Settings.Engines["codex"]
	if !ok || len(b.Settings.Engines) != 1 {
		t.Fatalf("engines: %+v", b.Settings.Engines)
	}
	if m := codex.Model.Options; len(m) != 2 || m[0].ID != "synthetic-large" || m[0].Name != "Large" || m[1].Name != "synthetic-small" || !slices.Equal(m[1].Levels, []string{"high", "max"}) {
		t.Fatalf("models: %+v", m)
	}
	var levels []string
	for _, o := range codex.Level.Options {
		levels = append(levels, o.ID)
	}
	if !slices.Equal(levels, []string{"low", "high", "max"}) {
		t.Fatalf("levels: %v", levels)
	}
	if show(1); asked.Load() != 2 {
		t.Fatalf("asked %d times", asked.Load())
	}
	w.refreshWebEngines(time.Now().Add(webEnginesRetry + time.Minute))
	chatWaitFor(t, "the silent engine to be asked again", func() bool { return asked.Load() == 3 })
}

// One press makes another engine the Marshal. The offer names only engines that
// can be it now, and the row says what runs.
func TestWebChoosesTheMarshalsEngine(t *testing.T) {
	_, w := engineProject(t)
	c, ok := engineCapability(w)
	if !ok || !slices.Equal(c.Values, []string{"codex", "claude"}) && !slices.Equal(c.Values, []string{"claude", "codex"}) {
		t.Fatalf("offer: %+v", c)
	}
	if r := setEngine(t, w, "00112233445566778899aabbccddee01", "opencode"); r.Status != "refused" || w.currentMarshalProvider() != "claude" {
		t.Fatalf("a worker-only engine: %+v", r)
	}
	seedPickerCandidates(t, []pickerCand{{provider: "claude"}, {provider: "codex", out: true, known: true}})
	if r := setEngine(t, w, "00112233445566778899aabbccddee02", "codex"); r.Status != "refused" || !strings.Contains(r.Text, "Codex cannot be chosen") || w.currentMarshalProvider() != "claude" {
		t.Fatalf("an engine out of limit: %+v", r)
	}
	seedPickerCandidates(t, []pickerCand{{provider: "claude"}, {provider: "codex"}})
	if r := setEngine(t, w, "00112233445566778899aabbccddee03", "codex"); r.Status != "done" || !strings.Contains(r.Text, "The Marshal is now Codex") {
		t.Fatalf("switch: %+v", r)
	}
	if w.currentMarshalProvider() != "codex" || project.SavedPlanner(w.providerRoot()) != "codex" {
		t.Fatalf("the Marshal is %q", w.currentMarshalProvider())
	}
	w.v2m.mu.Lock()
	w.v2m.probe.Installed = map[string]bool{"codex": true}
	w.v2m.mu.Unlock()
	if c, ok := engineCapability(w); ok {
		t.Fatalf("offered with nothing to change to: %+v", c)
	}
	b := vm.Board{Settings: settingscatalog.Snapshot{Rows: []settingscatalog.Row{{Key: "global-cap"}}}}
	if w.webEngineRows(&b); !strings.HasPrefix(b.Settings.Rows[1].LockedReason, "no other engine") {
		t.Fatalf("the row does not say why: %+v", b.Settings.Rows[1])
	}
}

// While the Marshal works on a step the choice waits for its end.
func TestWebEngineWaitsForTheStep(t *testing.T) {
	_, w := engineProject(t)
	m := w.marshalSession()
	m.mu.Lock()
	m.busy = true
	m.mu.Unlock()
	if r := setEngine(t, w, "00112233445566778899aabbccddee04", "codex"); r.Status != "done" || !strings.Contains(r.Text, "Codex takes over when it ends") {
		t.Fatalf("during a step: %+v", r)
	}
	b := vm.Board{Settings: settingscatalog.Snapshot{Rows: []settingscatalog.Row{{Key: "global-cap"}}}}
	w.webEngineRows(&b)
	row := b.Settings.Rows[len(b.Settings.Rows)-1]
	if row.Key != settingscatalog.MarshalEngineKey || row.Effective != "claude" || row.Next != "codex" || !strings.Contains(row.Applies, "step ends") {
		t.Fatalf("row: %+v", row)
	}
	if r := setEngine(t, w, "00112233445566778899aabbccddee05", "claude"); r.Status != "done" || w.queuedMarshalProvider() != "" {
		t.Fatalf("taken back: %+v, queued %q", r, w.queuedMarshalProvider())
	}
}

// engineHost keeps the conversation of the engine that was changed to.
type engineHost struct {
	control.Client
	got []control.SessionCommand
}

func (h *engineHost) SessionOperation(_ context.Context, c control.SessionCommand) (control.SessionReply, error) {
	h.got = append(h.got, c)
	return control.SessionReply{State: control.Completed, Facts: &control.SessionFacts{Model: control.Choices{Current: c.Operation.(control.ChooseModel).Model}}}, nil
}

// A model of another engine makes that engine the Marshal and is then chosen in
// its conversation, once for one request of the page, however often it asks.
func TestWebChoosesAModelOfAnotherEngine(t *testing.T) {
	_, w := engineProject(t)
	host := &engineHost{}
	w.executionClient = host
	oldThread, oldStart := webEngineThread, webStartChat
	t.Cleanup(func() { webEngineThread, webStartChat = oldThread, oldStart })
	hold := make(chan struct{})
	var starts atomic.Int32
	webStartChat = func(_ *Workspace, ctx context.Context) error {
		starts.Add(1)
		select {
		case <-hold:
		case <-ctx.Done():
		}
		return nil
	}
	webEngineThread = func(*Workspace) (webboard.ThreadSource, bool) {
		return webboard.ThreadSource{Conversation: "chat-2", Facts: &control.SessionFacts{Provider: "codex", Model: control.Choices{Current: "synthetic-large", Options: []control.Choice{
			{ID: "synthetic-large", Name: "Large"}, {ID: "synthetic-small"}, {ID: "synthetic-closed", Forbidden: "Not allowed here."},
		}}}}, true
	}
	soon := func() context.Context {
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
		t.Cleanup(cancel)
		return ctx
	}
	// The engine that answers already is an ordinary choice of a model.
	if _, handled, err := w.webSwitchEngine(soon(), "chat-1", "request-0", "claude", "opus", true); handled || err != nil {
		t.Fatalf("the same engine: %v %v", handled, err)
	}
	// A model that the engine does not have changes nothing.
	if _, handled, err := w.webSwitchEngine(t.Context(), "chat-1", "request-1", "codex", "synthetic-none", true); !handled || !webboard.ConversationRefused(err) || w.currentMarshalProvider() != "claude" || starts.Load() != 0 {
		t.Fatalf("an unknown model: %v %v", handled, err)
	}
	reply, handled, err := w.webSwitchEngine(soon(), "chat-1", "request-2", "codex", "synthetic-small", true)
	if !handled || err != nil || reply.Status != "pending" {
		t.Fatalf("a slow start: %+v %v %v", reply, handled, err)
	}
	if _, _, err := w.webSwitchEngine(soon(), "chat-1", "request-3", "agy", "x", true); !webboard.ConversationRefused(err) {
		t.Fatalf("a second change beside the first: %v", err)
	}
	close(hold)
	// The Board shows the new conversation by now; the page still asks.
	for range 2 {
		reply, handled, err = w.webSwitchEngine(t.Context(), "chat-1", "request-2", "codex", "synthetic-small", false)
		if !handled || err != nil || reply.Status != "done" || reply.Current != "synthetic-small" || !strings.Contains(reply.Text, "Codex is your Marshal now, with synthetic-small") {
			t.Fatalf("the answer: %+v %v %v", reply, handled, err)
		}
	}
	if w.currentMarshalProvider() != "codex" || starts.Load() != 1 || len(host.got) != 1 || host.got[0].Session != "chat-2" {
		t.Fatalf("Marshal %q, %d starts, operations %+v", w.currentMarshalProvider(), starts.Load(), host.got)
	}
	// A new request from a conversation that is not shown is not taken.
	if _, handled, err := w.webSwitchEngine(soon(), "chat-1", "request-4", "claude", "opus", false); handled || err != nil {
		t.Fatalf("from an old page: %v %v", handled, err)
	}
}

// An engine that does not talk now is listed with names a person reads, and with
// what it offered when it talked. That is what can be chosen there again.
func TestWebNamesTheModelsOfAnEngineThatIsQuiet(t *testing.T) {
	named := func(provider, id string) string {
		return engineChoices(provider, providers.Catalog{Models: []providers.Model{{ID: id, Name: id}}}).Model.Options[0].Name
	}
	for _, c := range [][3]string{{"codex", "gpt-6.2-sol", "GPT-6.2-Sol"}, {"claude", "opus", "Opus"}, {"codex", "synthetic-small", "synthetic-small"}} {
		if got := named(c[0], c[1]); got != c[2] {
			t.Errorf("%s is named %q, want %q", c[1], got, c[2])
		}
	}

	_, w := engineProject(t)
	w.webEngineTalked(&control.SessionFacts{Provider: "codex", Model: control.Choices{Options: []control.Choice{
		{ID: "default", Name: "Default (recommended)"}, {ID: "closed", Name: "Closed", Forbidden: "Not allowed here."}}}})
	list := w.webBoardFrame().Settings.Talked["codex"].Model.Options
	if len(list) != 1 || list[0].ID != "default" || list[0].Name != "Default (recommended)" {
		t.Fatalf("offered when it talked: %+v", list)
	}
	if w.webTalkedModel("codex", "default") == "" || w.webTalkedModel("codex", "closed") != "" || w.webTalkedModel("claude", "default") != "" {
		t.Fatal("what can be chosen is not what was offered")
	}
}
