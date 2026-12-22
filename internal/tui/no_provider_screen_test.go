package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/tui/board/layout"
	"github.com/Zen1th53/marshal/internal/usage"
)

// noProviderWorkspace is a workspace on a PATH with no coding CLI at all.
func noProviderWorkspace(t *testing.T) *Workspace {
	t.Helper()
	t.Setenv("PATH", t.TempDir())
	t.Setenv("MARSHAL_PROVIDER_PATH_ONLY", "1")
	w := &Workspace{workDir: t.TempDir()}
	w.provSource = nil
	return w
}

func TestNoProviderScreenIsOneClearScreen(t *testing.T) {
	w := noProviderWorkspace(t)
	// A planner saved or assumed earlier must not be named.
	if err := saveDefaultProvider(w.providerRoot(), "codex"); err != nil {
		t.Fatal(err)
	}
	w.nativeStartupProvider = "codex"
	if !w.decideMarshalPicker(t.Context()) || !w.noProviderScreen() {
		t.Fatal("the no-CLI screen did not open")
	}
	v := boardVisual{pick: w.pickerPaint()}
	text := strings.Join(v.pickerBody(120, 20, 0), "\n")
	for _, want := range []string{"No provider can plan yet.", "For the Marshal, sign in to Claude, Codex or agy. OpenCode is worker only.", "[r] check again", "[Enter] continue to the Board", "[q] quit"} {
		if !strings.Contains(text, want) {
			t.Errorf("screen lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "is not installed") || strings.Contains(text, "↑↓") {
		t.Errorf("screen names an assumed planner or a picker key:\n%s", text)
	}
	hints := w.boardHints(v)
	if strings.Join(hints, ",") != "picker.recheck,picker.board,picker.quit" {
		t.Errorf("footer hints = %v, want recheck, board, quit only", hints)
	}
}

func TestNoProviderScreenEnterGoesToBoardWithoutChat(t *testing.T) {
	w := noProviderWorkspace(t)
	started := false
	w.launch.pending = append(w.launch.pending, func() { started = true })
	if !w.decideMarshalPicker(t.Context()) {
		t.Fatal("the no-CLI screen did not open")
	}
	if !w.handlePickerKey(KeyEvent{Type: KeyEnter}) {
		t.Fatal("Enter was not taken")
	}
	if w.pickerOpen() {
		t.Fatal("Enter left the install screen open")
	}
	w.releaseLaunchPending()
	if started {
		t.Fatal("Enter started a chat on a provider that is not installed")
	}
}

func TestNoProviderScreenSwallowsOtherKeys(t *testing.T) {
	w := noProviderWorkspace(t)
	w.decideMarshalPicker(t.Context())
	for _, r := range "?wtp" {
		if !w.handlePickerKey(KeyEvent{Type: KeyRune, Rune: r}) || !w.pickerOpen() {
			t.Fatalf("%q changed the install screen", r)
		}
	}
}

func TestBlockLineHasNoDoubledPeriod(t *testing.T) {
	line := blockLine("execution.readiness", "Your planner codex can't run: install `codex` on PATH.", project.Layout{})
	if strings.Contains(line, "..") || !strings.HasSuffix(line, ". Run marshal doctor, then press r.") {
		t.Fatalf("line = %q", line)
	}
}

func TestNotInstalledProviderShowsNoLimitReadFailure(t *testing.T) {
	in := v2MarshalIn{
		Installed: map[string]bool{"claude": false, "agy": false, "codex": false, "opencode": false},
		Quotas:    map[string]usage.Quota{"codex": {Provider: "codex", Err: "no such file"}},
	}
	l := limitsFor(t, buildV2Limits(in), "codex")
	if string(l.State) != "not installed" || len(l.Rows) != 0 || l.Err != "" {
		t.Fatalf("codex = %#v", l)
	}
}

// The Enter of "y, Enter" at the setup question can arrive after the launch
// screen opened but before it was drawn: it must not answer that screen.
func TestNoProviderScreenKeepsAnEnterTypedBeforeItShowed(t *testing.T) {
	w := noProviderWorkspace(t)
	w.decideMarshalPicker(t.Context())
	enter := func(at time.Time) { w.handlePickerKey(KeyEvent{Type: KeyEnter, At: at}) }
	early := time.Now()
	if enter(early); !w.pickerOpen() {
		t.Fatal("an Enter typed before the screen was drawn closed it")
	}
	w.paintPicker(layout.Compute(120, 40, layout.Home), NewTheme(ThemeDefault, true, false), boardVisual{})
	if enter(early); !w.pickerOpen() {
		t.Fatal("an Enter older than the drawn screen closed it")
	}
	if enter(time.Now().Add(time.Second)); w.pickerOpen() {
		t.Fatal("Enter on the drawn screen did not go on to the Board")
	}
}
