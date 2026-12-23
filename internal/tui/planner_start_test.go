package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/webboard"
)

func TestFirstEngineRequiresEvidence(t *testing.T) {
	onlyPickerStubs(t, "codex")
	w := pickerWorkspace(t)
	if w.decideMarshalPicker(t.Context()) || !w.plannerAsked().asked || project.SavedPlanner(w.providerRoot()) != "" {
		t.Fatal("unchecked engine must be offered on the Console")
	}
	if p, _ := w.chooseMarshalProvider(t.Context()); p != "" {
		t.Fatalf("chat took %q", p)
	}
}

func TestFirstEngineShowsState(t *testing.T) {
	w, _ := firstUseShellWith(t, "claude", "codex")
	w.askPlanner(plannerQuestion{asked: true})
	card, ok := w.plannerCard(time.Now())
	if !ok || len(card.Choices) != 2 {
		t.Fatalf("choices %+v", card)
	}
	for _, c := range card.Choices {
		if !strings.Contains(c.Label, "not checked") {
			t.Errorf("label %q", c.Label)
		}
	}
	w.v2m.mu.Lock()
	w.v2m.signedOut = map[string]string{authProviderKey("codex"): notSignedInReason("codex")}
	w.v2m.mu.Unlock()
	w.prov.mu.Lock()
	w.prov.snap = providerSnapshot{Loaded: true, At: time.Now(), Providers: []store.ProviderStatus{{Provider: "claude", VerifiedAt: time.Now()}}}
	w.prov.mu.Unlock()
	updated, ok := w.plannerCard(time.Now())
	if !ok || updated.Revision == card.Revision || len(updated.Choices) != 2 {
		t.Fatalf("updated card %+v", updated)
	}
	for _, c := range updated.Choices {
		want := map[string]string{"claude": "ready", "codex": "not signed in"}[c.Value]
		if !strings.Contains(c.Label, want) {
			t.Errorf("label %q, want %q", c.Label, want)
		}
	}
}

func TestSavedEngineKeepsInput(t *testing.T) {
	w, _ := firstUseShell(t)
	onlyPickerStubs(t, "claude")
	w.v2m.mu.Lock()
	w.v2m.signedOut = map[string]string{authProviderKey("claude"): "not signed in"}
	w.v2m.mu.Unlock()
	if w.decideMarshalPicker(t.Context()) || w.pickerOpen() {
		t.Fatal("saved engine opened a screen that swallows typing")
	}
	w.boardSettings.chooseWorkMode = false
	consoleViewCommand(t, w, t.Context(), "/view console")
	firstUseFrame(w)
	w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyPaste, Paste: "hello again"})
	if got := w.consoleBoxText(); got != "hello again" {
		t.Fatalf("draft %q", got)
	}
}

func TestPlannerCheckAfterRefusal(t *testing.T) {
	w, _ := firstUseShell(t)
	why := "No strong model for planner. claude sign-in could not be confirmed."
	w.marshalStartWhy.Store(&why)
	card, ok := w.plannerCard(time.Now())
	if !ok || len(card.Choices) != 1 || !strings.Contains(card.Choices[0].Label, "Check Claude now") {
		t.Fatalf("missing check %+v", card)
	}
}

func TestPlannerButtonChoosesDisplayedEngine(t *testing.T) {
	w, _ := firstUseShellWith(t, "claude", "codex")
	w.boardSettings.chooseWorkMode = false
	w.askPlanner(plannerQuestion{asked: true})
	consoleViewCommand(t, w, t.Context(), "/view console")
	text := firstUseSized(w, 100, 30)
	for i, line := range strings.Split(text, "\n") {
		if !strings.Contains(line, "Claude Code · not checked") {
			continue
		}
		if h, ok := w.boardHits.at(i, 8); !ok || h.kind != hitPlanner {
			t.Fatalf("missing mouse target row %d: %+v\n%s", i, h, text)
		}
		w.handleBoardMouse(t.Context(), KeyEvent{Type: KeyMouse, MouseRow: i + 1, MouseColumn: 9})
		w.commandWG.Wait()
		if got := project.SavedPlanner(w.providerRoot()); got != "claude" {
			t.Fatalf("saved %q\n%s", got, text)
		}
		return
	}
	t.Fatalf("missing choice\n%s", text)
}

func TestWebPlannerButtons(t *testing.T) {
	w, _ := firstUseShellWith(t, "claude", "codex")
	w.askPlanner(plannerQuestion{asked: true})
	offered := func(op string) []string {
		var names []string
		for _, c := range w.webTeamCapabilities(t.Context()) {
			if c.Op == op && c.AttemptID != "" && len(c.Values) == 1 {
				names = append(names, c.Target.ID)
			}
		}
		return names
	}
	if len(offered("team/provider.choose")) != 2 {
		t.Fatal("missing planner choices")
	}
	if _, err := w.selectFirstPlanner("claude"); err != nil {
		t.Fatal(err)
	}
	if _, err := w.selectFirstPlanner("codex"); err == nil {
		t.Fatal("stale choice replaced planner")
	}
	why := "No strong model for planner. claude sign-in could not be confirmed."
	w.marshalStartWhy.Store(&why)
	if got := offered("team/provider.check"); len(got) != 1 || got[0] != "claude" {
		t.Fatalf("checks %v", got)
	}
}

func TestWebPlannerReceipts(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "choose-engine")
	src := &teamProviders{}
	w.provSource = src
	w.v2m.mu.Lock()
	w.v2m.running = true
	w.v2m.at = time.Now()
	w.v2m.probe.Installed = map[string]bool{"claude": true, "codex": true}
	w.v2m.mu.Unlock()
	w.askPlanner(plannerQuestion{asked: true})
	submit := func(op, id string) {
		c := mustTeamCapability(t, w, op, "claude")
		a := runTestAction(t, w, c, id, webboard.SettingPayload{Provider: "claude"})
		if r := w.webTeamCommand(a); r.Status != "done" {
			t.Fatalf("%s: %+v", op, r)
		}
		if r := teamReceipt(t, w, a); r.Status != "applied" {
			t.Fatalf("receipt %+v", r)
		}
	}
	submit("team/provider.choose", "66112233445566778899aabbccddeeff")
	why := "No strong model for planner. claude sign-in could not be confirmed."
	w.marshalStartWhy.Store(&why)
	submit("team/provider.check", "67112233445566778899aabbccddeeff")
	if _, v := src.calls(); len(v) != 1 || v[0] != "claude " || w.marshalStartWhy.Load() != nil {
		t.Fatalf("checks %v", v)
	}
}

func TestPlannerButtonKeepsRefusedMessage(t *testing.T) {
	w, _ := firstUseShell(t)
	src := &teamProviders{}
	w.provSource = src
	w.boardSettings.chooseWorkMode = false
	consoleViewCommand(t, w, t.Context(), "/view console")
	why := "No strong model for planner. claude sign-in could not be confirmed."
	w.marshalStartWhy.Store(&why)
	w.sayToMarshal(t.Context(), "Keep this message")
	text := firstUseSized(w, 100, 30)
	for i, line := range strings.Split(text, "\n") {
		if !strings.Contains(line, "Check Claude now") {
			continue
		}
		w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyMouse, MouseRow: i + 1, MouseColumn: 9})
		w.commandWG.Wait()
		if _, v := src.calls(); len(v) != 1 || v[0] != "claude " || w.marshalStartWhy.Load() != nil {
			t.Fatalf("checks %v\n%s", v, text)
		}
		if got := w.consoleBoxText(); got != "Keep this message" {
			t.Fatalf("draft %q", got)
		}
		return
	}
	t.Fatalf("missing recovery button\n%s", text)
}

func TestPlannerButtonKeyboardRetry(t *testing.T) {
	w, _ := firstUseShell(t)
	src := &teamProviders{}
	w.provSource = src
	w.boardSettings.chooseWorkMode = false
	consoleViewCommand(t, w, t.Context(), "/view console")
	why := "No strong model for planner. claude sign-in could not be confirmed."
	w.marshalStartWhy.Store(&why)
	w.sayToMarshal(t.Context(), "Hello by keyboard")
	for _, key := range []KeyEvent{{Type: KeyTab}, {Type: KeyRune, Rune: '1'}, {Type: KeyEnter}} {
		firstUseSized(w, 100, 30)
		w.handleTerminalKey(t.Context(), key)
		if key.Type == KeyTab && !w.consoleMount.focus.keys {
			t.Fatalf("Tab blocked by %q", w.boardAnswerText())
		}
	}
	w.commandWG.Wait()
	if _, v := src.calls(); len(v) != 1 || w.consoleBoxText() != "Hello by keyboard" {
		t.Fatalf("checks %v, draft %q\n%s", v, w.consoleBoxText(), firstUseSized(w, 100, 30))
	}
}
