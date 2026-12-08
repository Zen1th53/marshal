package tui

import (
	"regexp"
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
	for _, want := range []string{"choose mode", "Work mode  ", "[A] Auto · [M] Manual"} {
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
	if !w.handleHomeKey(KeyEvent{Type: KeyRune, Rune: 'M'}) {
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

// Trials: on a new project the launch picker ("Who plans?") was open when
// the owner pressed Shift+M, took the key, and the mode stayed unchosen.
// The first Shift+M sets Manual at once; the picker stays to be answered.
func TestWorkModeKeyWinsOverTheLaunchPicker(t *testing.T) {
	st, w := settingsWorkspace(t)
	ctx := t.Context()
	w.screen = NewScreen(NewTerminal(strings.NewReader(""), &strings.Builder{}))
	w.homeBoard = true
	w.openPicker([]pickerCand{{provider: "codex"}, {provider: "claude"}}, 0, "")
	if !w.handleBoardKey(KeyEvent{Type: KeyRune, Rune: 'M'}) {
		t.Fatal("Shift+M was not taken")
	}
	deadline := time.Now().Add(10 * time.Second)
	for w.workModeChoicePending(ctx) && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	record, err := st.GetMarshalSettings(ctx, w.runtime.ProjectID())
	if err != nil || record.Value.EffectiveWorkMode() != marshal.WorkModeManual {
		t.Fatalf("work mode = %+v, %v", record.Value.WorkMode, err)
	}
	if !w.pickerOpen() {
		t.Fatal("the mode key answered the picker")
	}
	// Once chosen, M is the picker's again (swallowed, not a mode change).
	w.handleBoardKey(KeyEvent{Type: KeyRune, Rune: 'A'})
	time.Sleep(100 * time.Millisecond)
	if record, _ := st.GetMarshalSettings(ctx, w.runtime.ProjectID()); record.Value.EffectiveWorkMode() != marshal.WorkModeManual {
		t.Fatal("a second mode key changed the chosen mode")
	}
}

// Trials: the chat launched in Auto before the owner chose Manual, then got
// the change as a fake owner turn carrying an internal hash. The chat start
// waits for the choice, and the change is never typed into the chat.
func TestChatStartWaitsForTheWorkModeChoice(t *testing.T) {
	_, w := settingsWorkspace(t)
	ctx := t.Context()
	var told []string
	w.draftTell = func(text string) { told = append(told, text) }
	started := make(chan string, 2)
	launchChatAtStartForTest = func(_ *Workspace, root string) { started <- root }
	t.Cleanup(func() { launchChatAtStartForTest = nil })
	w.startChatAfterWorkModeChoice(w.workDir)
	select {
	case <-started:
		t.Fatal("the chat started before the work mode was chosen")
	case <-time.After(200 * time.Millisecond):
	}
	if _, err := w.ExecuteCommand(ctx, "/marshal settings work-mode manual"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("the chat did not start after the choice")
	}
	select {
	case <-started:
		t.Fatal("the chat started twice")
	case <-time.After(200 * time.Millisecond):
	}
	// Once chosen, a launch starts the chat at once.
	w.startChatAfterWorkModeChoice(w.workDir)
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("a launch after the choice did not start the chat")
	}
	brief, err := w.currentMarshalRoleBriefing(ctx, "codex")
	if err != nil || !strings.Contains(brief, "MANUAL WORK MODE") {
		t.Fatalf("the chat's briefing after the choice is not Manual: %v", err)
	}
	for _, text := range told {
		if strings.Contains(text, "work-mode") || strings.Contains(text, "settings:") {
			t.Fatalf("the work-mode change was typed into the chat: %q", text)
		}
	}
}

// Every /marshal command the Manual Marshal is briefed to suggest, and every
// one a stage reply names, is a command the Board's Manual usage lists; the
// Board's help lists the work-mode keys and the Manual commands.
func TestManualSuggestedCommandsExist(t *testing.T) {
	_, w := settingsWorkspace(t)
	ctx := t.Context()
	if _, err := w.ExecuteCommand(ctx, "/marshal settings work-mode manual"); err != nil {
		t.Fatal(err)
	}
	usage, _ := w.ExecuteCommand(ctx, "/marshal")
	if !strings.Contains(usage, "/marshal plan") {
		t.Fatalf("Manual usage = %q", usage)
	}
	brief, err := w.currentMarshalRoleBriefing(ctx, "codex")
	if err != nil {
		t.Fatal(err)
	}
	suggested := regexp.MustCompile(`/marshal ([a-z-]+)`)
	sources := brief + manualStageCall("merge", "order-1") + (&manualTurn{task: "order-1", step: "review"}).waiting()
	for _, m := range suggested.FindAllStringSubmatch(sources, -1) {
		if !strings.Contains(usage, "/marshal "+m[1]) {
			t.Errorf("/marshal %s is suggested but the Manual usage does not list it", m[1])
		}
	}
	help := StripANSI(strings.Join(func() []string {
		lines, _, _ := boardVisual{theme: NewTheme(ThemeNoColor, true, true)}.helpOverlay(120, 1000, 0)
		return lines
	}(), "\n"))
	for _, want := range []string{"Shift+A  Shift+M", "new project: Auto or Manual work", "/marshal <step>", "Manual: build review return merge close"} {
		if !strings.Contains(help, want) {
			t.Errorf("help lacks %q", want)
		}
	}
}
