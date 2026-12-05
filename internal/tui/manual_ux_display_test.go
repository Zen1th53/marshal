package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/usage"
)

// A new project shows a focused work-mode choice and says "choose mode" in
// the header, never Auto, until the owner picks one.
func TestHomeFirstStartWorkModeChoice(t *testing.T) {
	v := boardVisual{theme: NewTheme(ThemeNoColor, true, false)}
	b := homeRunning()
	b.Top.Run, b.Top.State, b.Top.WorkMode, b.Top.ChooseWorkMode = "", "", "auto", true
	text := strings.Join(renderHome(v, b, homePrimaryOf(b, homeIn{}), 132, 24), "\n")
	for _, want := range []string{"choose mode", "Work mode:", "[a] Auto · [m] Manual"} {
		if !strings.Contains(text, want) {
			t.Fatalf("home lacks %q:\n%s", want, text)
		}
	}
	if header := strings.SplitN(text, "\n", 2)[0]; strings.Contains(header, "Auto") {
		t.Fatalf("header names a mode before one was chosen: %q", header)
	}
	b.Top.ChooseWorkMode = false
	header := strings.SplitN(strings.Join(renderHome(v, b, homePrimaryOf(b, homeIn{}), 132, 24), "\n"), "\n", 2)[0]
	if !strings.Contains(header, "Auto") || strings.Contains(header, "choose mode") {
		t.Fatalf("chosen mode header %q", header)
	}
}

// m on a new project's Home picks Manual; once chosen, a and m no longer
// answer the prompt.
func TestHomeFirstStartKeyChoosesManual(t *testing.T) {
	st, w := settingsWorkspace(t)
	ctx := t.Context()
	if !w.workModeChoicePending(ctx) {
		t.Fatal("a new project does not ask for a work mode")
	}
	if !w.handleHomeKey(KeyEvent{Type: KeyRune, Rune: 'm'}) {
		t.Fatal("m was not taken by the work-mode prompt")
	}
	deadline := time.Now().Add(10 * time.Second)
	for w.workModeChoicePending(ctx) && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	record, err := st.GetMarshalSettings(ctx, w.runtime.ProjectID())
	if err != nil || record.Value.EffectiveWorkMode() != marshal.WorkModeManual {
		t.Fatalf("work mode = %+v, %v", record.Value.WorkMode, err)
	}
	if w.workModeChoicePending(ctx) {
		t.Fatal("the prompt stays after a choice")
	}
}

// The settings notice keeps its audit id for the Marshal, but the chat
// shows the owner the sentence only.
func TestSettingNoticeHidesChangeID(t *testing.T) {
	text := "Settings r1: work-mode changed auto → manual by owner. Applies to next run. [settings:0695ce61f3aa:1:work-mode]"
	got := nativeChatVisibleText(text)
	if strings.Contains(got, "settings:") || strings.Contains(got, "[") || !strings.HasSuffix(got, "next run.") {
		t.Fatalf("visible notice %q", got)
	}
}

// The configured Marshal model wins over the provider's newest session,
// which may be a worker's or the provider's internal reviewer.
func TestMarshalModelPrefersConfigured(t *testing.T) {
	in := v2MarshalIn{Now: time.Now(), Probed: true,
		Chat:  v2Chat{Live: true, Provider: "codex", History: "x", Args: []string{"-m", "gpt-6.2-sol"}},
		Probe: v2Probe{Lead: "codex", HasSession: true, Session: usage.Session{Model: "gpt-6.1-sol"}}}
	if got := in.marshalModel("codex"); got != "GPT-6.2-Sol" {
		t.Fatalf("model %q", got)
	}
	in.Chat.Args = nil
	in.Probe.Session.Model = "codex-auto-review"
	if got := in.marshalModel("codex"); strings.Contains(strings.ToLower(got), "review") {
		t.Fatalf("internal reviewer shown as the Marshal: %q", got)
	}
}
