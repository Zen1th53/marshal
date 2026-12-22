package tui

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

// Completion offers exactly the /marshal words the command reference lists,
// plus the guidance words.
func TestMarshalCompletionMatchesRegisteredCommands(t *testing.T) {
	w := NewWorkspace(nil, "project", "session")
	defer w.Close()
	got := w.completer.ctx.Subcommands["/marshal"]
	for _, name := range []string{"draft", "web", "import", "models", "deliver", "plan-show", "plan-approve", "plan-amend"} {
		if !slices.Contains(got, name) {
			t.Errorf("completion misses /marshal %s", name)
		}
	}
	for _, name := range got {
		if !strings.Contains(marshalUsage, "/marshal "+name) && marshalGuidance(name) == "" && name != "help" {
			t.Errorf("completion offers /marshal %s, which neither the reference nor guidance describes", name)
		}
	}
	// The typo dictionary also recognizes aliases omitted from completion.
	hidden := []string{"status", "resume", "stop", "approve-task", "pause"}
	for _, name := range allMarshalSubcommands {
		if !slices.Contains(hidden, name) && !slices.Contains(got, name) {
			t.Errorf("completion misses registered command /marshal %s", name)
		}
	}
	for _, name := range hidden {
		if slices.Contains(got, name) {
			t.Errorf("unexpected completion /marshal %s", name)
		}
	}
	for path, want := range map[string]string{"/view": "classic", "/marshal draft": "discard", "/marshal settings": "failover-order"} {
		if !slices.Contains(w.completer.ctx.Subcommands[path], want) {
			t.Errorf("completion of %q misses %q", path, want)
		}
	}
	help := (&CommandHandler{}).helpText()
	for _, want := range []string{"/view [console|board|classic", "/marshal retry", "/marshal reassign", "/marshal cancel", "/marshal draft discard", "Guidance only"} {
		if !strings.Contains(help, want) {
			t.Errorf("help misses %q", want)
		}
	}
}

// Guidance words name real commands and run nothing.
func TestMarshalGuidanceRunsNothing(t *testing.T) {
	h := &CommandHandler{}
	for _, sub := range []string{"models", "deliver", "plan-show", "plan-approve"} {
		out, err := h.handleMarshal(nil, []string{sub})
		if err != nil || !strings.Contains(out, "Nothing was run") {
			t.Errorf("/marshal %s: %q, %v", sub, out, err)
		}
	}
}

// Help lists exactly the mouse targets the Board draws, and none of the
// task evidence keys and clicks that are not available.
func TestMouseHelpMatchesHitRegions(t *testing.T) {
	v := boardVisual{theme: NewTheme(ThemeNoColor, true, true)}
	help, _, _ := v.helpOverlay(160, 80, 0)
	got := StripANSI(strings.Join(help, "\n"))
	for _, m := range boardMouseHelp {
		if !strings.Contains(got, m.Where) || !strings.Contains(got, m.What) {
			t.Errorf("help misses mouse line %q", m.Where)
		}
	}
	kinds := map[string]boardHitKind{"header chip": hitChip, "footer key": hitAction}
	if len(boardMouseHelp) != len(kinds) {
		t.Fatalf("mouse help lists %d targets, drawn regions cover %d", len(boardMouseHelp), len(kinds))
	}
	for _, m := range boardMouseHelp {
		if kinds[m.Where] == "" {
			t.Errorf("mouse help line %q has no drawn hit region", m.Where)
		}
	}
	if !boardChipClickable("inbox") {
		t.Error("help lists header chips but none is clickable")
	}
	_, _, hits := v.helpOverlay(160, 80, 0)
	if len(hits) == 0 {
		t.Error("help lists footer keys but draws no click region for them")
	}
	for _, h := range hits {
		if h.kind != hitAction || h.id == "" {
			t.Errorf("help draws a %q region %q that its mouse lines do not describe", h.kind, h.id)
		}
	}
	for _, dead := range []string{"inspect the selected task", "against base", "d  D", "inspector"} {
		if strings.Contains(got, dead) {
			t.Errorf("help advertises %q", dead)
		}
	}
	for _, k := range boardKeymap {
		if k.ID == "plan.inspect" {
			t.Error("the plan inspector key is still listed")
		}
	}
}

// A failover order and every catalogue key parse through one path, however
// the order is spaced.
func TestSettingsArgumentsParseConsistently(t *testing.T) {
	for _, in := range [][]string{
		{"failover-order", "claude,codex"},
		{"failover-order", "claude", "codex"},
		{"failover-order", "claude", "->", "codex"},
		{"failover-order", "claude -> codex"},
		{"failover-order", "claude,", "codex"},
	} {
		got := joinFailoverArgs(in)
		if len(got) != 2 {
			t.Errorf("%v folded to %v", in, got)
		}
	}
	w := NewWorkspace(nil, "project", "session")
	defer w.Close()
	for _, d := range settingscatalog.Catalogue() {
		if !slices.Contains(w.completer.ctx.Subcommands["/marshal settings"], d.Key) {
			t.Errorf("completion misses setting %s", d.Key)
		}
		if _, ok := w.completer.ctx.Descriptions["/marshal settings "+d.Key]; !ok {
			t.Errorf("no help for setting %s", d.Key)
		}
	}
}

func TestFailoverOrderForms(t *testing.T) {
	if _, err := settingscatalog.Apply(marshal.DefaultSettings(), "failover-order", "claude,codex"); err != nil && strings.Contains(err.Error(), "not configurable") {
		t.Skip("failover is not in this edition")
	}
	for _, v := range []string{"claude,codex", "claude, codex", "claude codex", "claude -> codex", "claude->codex"} {
		if _, err := settingscatalog.Apply(marshal.DefaultSettings(), "failover-order", v); err != nil {
			t.Errorf("%q: %v", v, err)
		}
	}
}

// A goal that merely starts with a guidance word is still a goal.
func TestMarshalGuidanceWordsStartingAGoalAreNotGuidance(t *testing.T) {
	// v0.9.2 ("One Stop, one Continue"): /marshal pause is the Stop, not guidance.
	for _, sub := range []string{"deliver", "models", "plan-show"} {
		if marshalGuidance(sub) == "" {
			t.Fatalf("%s is not guidance", sub)
		}
	}
	w := NewWorkspace(nil, "project", "session")
	defer w.Close()
	h := &CommandHandler{ws: w}
	out, _ := h.handleMarshal(context.Background(), []string{"deliver", "the", "onboarding", "flow"})
	if strings.Contains(out, "Nothing was run") {
		t.Errorf("a goal was answered as guidance: %q", out)
	}
}

// Every unlocked catalogue key applies a value of its own shape.
func TestEveryUnlockedSettingApplies(t *testing.T) {
	for _, d := range settingscatalog.Catalogue() {
		if d.LockReason != "" {
			continue
		}
		v := "1"
		if len(d.Values) > 0 {
			v = d.Values[0]
		}
		if d.Key == "failover-order" {
			v = "claude,codex"
		}
		switch d.Key {
		case settingscatalog.WorkerDirsKey:
			v = t.TempDir()
		case settingscatalog.WorkerCommandsKey:
			v = "node, npx"
		}
		// An effort setting takes an effort name; the Board checks which
		// ones the provider offers, so the catalogue lists no fixed values.
		if strings.HasSuffix(d.Key, "-effort") {
			v = "medium"
		}
		if _, err := settingscatalog.Apply(marshal.DefaultSettings(), d.Key, v); err != nil && !strings.Contains(err.Error(), "not configurable") {
			t.Errorf("%s %s: %v", d.Key, v, err)
		}
	}
}

func TestRetiredCommandsAreAbsent(t *testing.T) {
	w := NewWorkspace(nil, "project", "session")
	defer w.Close()
	help := (&CommandHandler{}).helpText()
	for _, command := range []string{"/learning", "/memory-search", "/memory-stale", "/provenance", "/trust", "/fingerprints", "/playbooks", "/replay-index"} {
		t.Run(command, func(t *testing.T) {
			if w.knownCommand(command) || strings.Contains(help, command+" ") {
				t.Errorf("%s is still offered in completion or help", command)
			}
			for _, action := range GlobalRegistry.ToPaletteActions() {
				if action.Command == command || strings.HasPrefix(action.Command, command+" ") {
					t.Errorf("%s is still in the palette", action.Command)
				}
			}
			out, err := w.ExecuteCommand(t.Context(), command)
			if err != nil || !strings.Contains(out, "Unknown command") {
				t.Errorf("dispatch = %q, %v", out, err)
			}
		})
	}
}

func TestLegacyCommandsAreHiddenFromTerminalDiscovery(t *testing.T) {
	w := NewWorkspace(nil, "project", "session")
	defer w.Close()
	help := w.cmd.helpText() + "\n" + marshalUsage
	actions := w.palette.refresh()
	hidden := []string{"/tasks", "/marshal architecture list", "/approvals", "/sessions"}
	for _, command := range hidden {
		for _, line := range strings.Split(help, "\n") {
			usage := strings.TrimSpace(line)
			if usage == command || strings.HasPrefix(usage, command+" ") {
				t.Errorf("help advertises %q in %q", command, line)
			}
		}
		for _, action := range actions {
			if action.Command == command || (command != "/approvals" && strings.HasPrefix(action.Command, command+" ")) {
				t.Errorf("palette advertises %q in %q", command, action.Command)
			}
		}
	}
	for _, in := range []struct{ text, hidden string }{
		{"/", "/tasks"}, {"/", "/approvals"}, {"/", "/sessions"},
		{"/task ", "list"}, {"/tasks ", "list"}, {"/checkpoint ", "list"}, {"/marshal architecture ", "list"},
	} {
		_, matches := w.completer.Suggest(in.text, len(in.text))
		if slices.Contains(matches, in.hidden) {
			t.Errorf("completion for %q suggests %q", in.text, in.hidden)
		}
	}
	_, matches := w.completer.Suggest("/approv", len("/approv"))
	if !slices.Contains(matches, "/approve") || !strings.Contains(help, "/approve [approval_id]") {
		t.Fatal("terminal discovery lost /approve")
	}
}

func TestTaskStillSubmitsWhenTaskModelIsSuggested(t *testing.T) {
	w := NewWorkspace(nil, "project", "session")
	defer w.Close()
	w.composer.SetText("/task")
	w.refreshCompletion()
	if !slices.Contains(w.completions, "/task-model") {
		t.Fatalf("/task suggestions = %v", w.completions)
	}
	if !w.completionShouldSubmit() {
		t.Fatal("Enter on /task would replace it with /task-model")
	}
	w.moveCompletion(1)
	if w.completionShouldSubmit() {
		t.Fatal("selecting /task-model must still accept the completion")
	}
}
