package tui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/store"
)

// seedMarshalOffer replaces what the providers' CLIs offer with a fixed
// answer, so no provider is started: Claude Code names three aliases and
// three efforts, Codex two models with their own efforts.
func seedMarshalOffer(t *testing.T) {
	t.Helper()
	old := marshalModelOffer
	marshalModelOffer = func(_ context.Context, provider string) (marshalOffer, error) {
		switch provider {
		case "claude":
			return marshalOffer{models: []string{"fable", "opus", "sonnet"}, general: []string{"low", "medium", "high"}}, nil
		case "codex":
			return marshalOffer{models: []string{"gpt-6.2-sol", "gpt-6.2-astra"}, def: "gpt-6.2-sol", efforts: map[string][]string{"gpt-6.2-sol": {"low", "high"}, "gpt-6.2-astra": {"minimal", "low"}}}, nil
		}
		return marshalOffer{}, errors.New("no offer for " + provider)
	}
	t.Cleanup(func() { marshalModelOffer = old })
}

// marshalOwnWorkspace is a project whose Marshal is provider and whose work
// mode is already chosen: before that choice the Marshal's own model and
// effort are not saved (TestMarshalOwnModelWaitsForWorkModeChoice).
func marshalOwnWorkspace(t *testing.T, provider string) (*store.Store, *Workspace) {
	t.Helper()
	st, w := settingsWorkspace(t)
	w.marshalSession().provider = provider
	seedMarshalOffer(t)
	chooseWorkModeForTest(t, w)
	return st, w
}

// chooseWorkModeForTest records Auto as the project's work mode, as an
// earlier session's choice: written to the store directly, so no chat is
// started or rebriefed behind the test.
func chooseWorkModeForTest(t *testing.T, w *Workspace) {
	t.Helper()
	service := w.runtime.Marshal()
	rec, err := service.Store.GetMarshalSettings(t.Context(), service.ProjectID)
	if err != nil {
		t.Fatal(err)
	}
	rec.Value.WorkMode = marshal.WorkModeAuto
	if _, err := service.Store.SetMarshalSettings(t.Context(), service.ProjectID, rec.Value, rec.Revision); err != nil {
		t.Fatal(err)
	}
	if pending, err := service.Store.ProjectNeedsWorkModeChoice(t.Context(), service.ProjectID); err != nil || pending {
		t.Fatalf("the work mode is still to be chosen: %v, %v", pending, err)
	}
}

func marshalOwnStored(t *testing.T, st *store.Store, w *Workspace) marshal.Settings {
	t.Helper()
	rec, err := st.GetMarshalSettings(t.Context(), w.projectID)
	if err != nil {
		t.Fatal(err)
	}
	return rec.Value
}

// argPair reports whether args carry flag followed by value.
func argPair(args []string, flag, value string) bool {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag && args[i+1] == value {
			return true
		}
	}
	return false
}

// /marshal settings lists the Marshal's own model and effort and sets them.
func TestMarshalOwnModelListedAndSetThroughSettings(t *testing.T) {
	st, w := marshalOwnWorkspace(t, "claude")
	ctx := t.Context()
	out, err := w.marshalSettings(ctx, []string{"marshal-model", "opus"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Claude Code", "model opus", "next start of the Marshal chat"} {
		if !strings.Contains(out, want) {
			t.Fatalf("answer lacks %q: %q", want, out)
		}
	}
	// The effort is taken in any case and stored as the CLI names it.
	if _, err = w.marshalSettings(ctx, []string{"marshal-effort", "HIGH"}); err != nil {
		t.Fatal(err)
	}
	got := marshalOwnStored(t, st, w)
	if got.MarshalModel != "opus" || got.MarshalEffort != "high" || got.MarshalModelProvider != "claude" {
		t.Fatalf("stored %q %q for %q", got.MarshalModel, got.MarshalEffort, got.MarshalModelProvider)
	}
	list, err := w.marshalSettings(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"marshal model and effort model opus · effort high · project · owner choice for Claude Code", "next chat start"} {
		if !strings.Contains(list, want) {
			t.Fatalf("settings list lacks %q:\n%s", want, list)
		}
	}
	// A name the CLI does not list is not taken, however well formed:
	// nothing says such a model exists.
	if _, err = w.marshalSettings(ctx, []string{"marshal-model", "claude-opus-4-5"}); err == nil || !strings.Contains(err.Error(), "allowed: fable, opus, sonnet") {
		t.Fatalf("an unlisted full model name was taken: %v", err)
	}
	if got = marshalOwnStored(t, st, w); got.MarshalModel != "opus" || got.MarshalEffort != "high" {
		t.Fatalf("stored %q %q", got.MarshalModel, got.MarshalEffort)
	}
	// default returns to the provider's own.
	if _, err = w.marshalSettings(ctx, []string{"marshal-model", "default"}); err != nil {
		t.Fatal(err)
	}
	if got = marshalOwnStored(t, st, w); got.MarshalModel != "" || got.MarshalEffort != "high" {
		t.Fatalf("default left %q %q", got.MarshalModel, got.MarshalEffort)
	}
	// With one argument it says what is set and what may be set.
	if _, err = w.marshalSettings(ctx, []string{"marshal-effort"}); err == nil || !strings.Contains(err.Error(), "now for Claude Code: high") || !strings.Contains(err.Error(), "allowed: low, medium, high") {
		t.Fatalf("usage = %v", err)
	}
}

// The Board names the preferred default. Only the model is pinned for Claude.
func TestMarshalOwnModelDefaultIsNamed(t *testing.T) {
	_, w := marshalOwnWorkspace(t, "claude")
	stubRoleModels(t, w, "claude")
	ctx := t.Context()
	list, err := w.marshalSettings(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"marshal model and effort model default: opus (preferred when offered; otherwise another strong model) · effort default: Claude Code's own default · project · no choice for Claude Code"} {
		if !strings.Contains(list, want) {
			t.Fatalf("settings list lacks %q:\n%s", want, list)
		}
	}
	args, err := w.marshalChatEffortArgs(ctx, "claude", w.workDir, nil)
	if err != nil || len(args) != 2 || !argPair(args, "--model", "opus") {
		t.Fatalf("launch with no choice = %v, %v", args, err)
	}
	// Codex: the Marshal chat's effort default is MARSHAL's own, and named.
	w.marshalSession().provider = "codex"
	own := w.marshalOwn(ctx, "codex")
	if own.modelText() != "default: gpt-6.2-sol (preferred when offered; otherwise another strong model)" || !strings.HasPrefix(own.effortText(), "default: high") {
		t.Fatalf("codex defaults = %q · %q", own.modelText(), own.effortText())
	}
	// A provider that takes no such choice says so.
	w.marshalSession().provider = "opencode"
	if list, err = w.marshalSettings(ctx, nil); err != nil || !strings.Contains(list, "marshal model and effort model not applicable (") || !strings.Contains(list, "· effort not applicable (") {
		t.Fatalf("opencode list: %v\n%s", err, list)
	}
	if _, err = w.marshalSettings(ctx, []string{"marshal-model", "opus"}); err == nil || !strings.Contains(err.Error(), "not applicable") {
		t.Fatalf("opencode took a Marshal model: %v", err)
	}
}

// A model or effort the provider does not offer is refused with the values
// it does offer, and nothing is saved.
func TestMarshalOwnModelUnknownValueRefusedWithAllowed(t *testing.T) {
	st, w := marshalOwnWorkspace(t, "claude")
	ctx := t.Context()
	before := marshalOwnStored(t, st, w)
	_, err := w.marshalSettings(ctx, []string{"marshal-model", "gpt-9"})
	if err == nil || !strings.Contains(err.Error(), `does not offer model "gpt-9"`) || !strings.Contains(err.Error(), "allowed: fable, opus, sonnet") {
		t.Fatalf("unknown model: %v", err)
	}
	_, err = w.marshalSettings(ctx, []string{"marshal-effort", "turbo"})
	if err == nil || !strings.Contains(err.Error(), `does not offer effort "turbo"`) || !strings.Contains(err.Error(), "allowed: low, medium, high") {
		t.Fatalf("unknown effort: %v", err)
	}
	if after := marshalOwnStored(t, st, w); after.MarshalModel != before.MarshalModel || after.MarshalEffort != before.MarshalEffort || after.MarshalModelProvider != before.MarshalModelProvider {
		t.Fatalf("a refused value was saved: %+v", after)
	}
	// Codex: the effort is checked against the chosen model's own list.
	w.marshalSession().provider = "codex"
	if _, err = w.marshalSettings(ctx, []string{"marshal-model", "gpt-6.2-astra"}); err != nil {
		t.Fatal(err)
	}
	_, err = w.marshalSettings(ctx, []string{"marshal-effort", "high"})
	if err == nil || !strings.Contains(err.Error(), "allowed: minimal, low") {
		t.Fatalf("codex effort outside the model's list: %v", err)
	}
	_, err = w.marshalSettings(ctx, []string{"marshal-model", "opus"})
	if err == nil || !strings.Contains(err.Error(), "allowed: gpt-6.2-sol, gpt-6.2-astra") {
		t.Fatalf("codex took a Claude model: %v", err)
	}
	// A CLI that cannot be asked refuses every value.
	marshalModelOffer = func(context.Context, string) (marshalOffer, error) {
		return marshalOffer{}, errors.New("not installed")
	}
	_, err = w.marshalSettings(ctx, []string{"marshal-model", "gpt-6.2-sol"})
	if err == nil || !strings.Contains(err.Error(), "nothing was changed") {
		t.Fatalf("unchecked value accepted: %v", err)
	}
	if after := marshalOwnStored(t, st, w); after.MarshalModel != "gpt-6.2-astra" {
		t.Fatalf("stored %q", after.MarshalModel)
	}
}

// The Marshal chat's command line carries the chosen model and effort, for
// the provider they were chosen for only.
func TestMarshalChatLaunchCarriesOwnModelAndEffort(t *testing.T) {
	_, w := marshalOwnWorkspace(t, "claude")
	stubRoleModels(t, w, "claude", "codex")
	ctx := t.Context()
	for _, set := range [][]string{{"marshal-model", "opus"}, {"marshal-effort", "high"}} {
		if _, err := w.marshalSettings(ctx, set); err != nil {
			t.Fatal(err)
		}
	}
	args, err := w.marshalChatEffortArgs(ctx, "claude", w.workDir, nil)
	if err != nil || !argPair(args, "--model", "opus") || !argPair(args, "--effort", "high") {
		t.Fatalf("claude launch = %v, %v", args, err)
	}
	// Applying it to its own output adds nothing: a launch passes here
	// more than once.
	if again, _ := w.marshalChatEffortArgs(ctx, "claude", w.workDir, slices.Clone(args)); !slices.Equal(again, args) {
		t.Fatalf("second pass changed %v to %v", args, again)
	}
	// A launch that names its own model and effort keeps them.
	named := []string{"--model", "sonnet", "--effort", "low"}
	if got, _ := w.marshalChatEffortArgs(ctx, "claude", w.workDir, slices.Clone(named)); !slices.Equal(got, named) {
		t.Fatalf("launch arguments were replaced: %v", got)
	}
	// The Marshal's own turns run the same model.
	if got := w.marshalTurnModel(ctx, "claude"); got != "opus" {
		t.Fatalf("turn model = %q", got)
	}
	// Claude's choice is not Codex's: a Codex Marshal starts on its own
	// default model, at MARSHAL's default effort.
	codexArgs, err := w.marshalChatEffortArgs(ctx, "codex", w.workDir, nil)
	if err != nil || !argPair(codexArgs, "--model", "gpt-6.2-sol") || chatEffortArg(codexArgs) != "high" {
		t.Fatalf("codex launch with claude's choice = %v, %v", codexArgs, err)
	}
	// Chosen for Codex, they go into Codex's own arguments.
	w.marshalSession().provider = "codex"
	for _, set := range [][]string{{"marshal-model", "gpt-6.2-astra"}, {"marshal-effort", "minimal"}} {
		if _, err := w.marshalSettings(ctx, set); err != nil {
			t.Fatal(err)
		}
	}
	codexArgs, err = w.marshalChatEffortArgs(ctx, "codex", w.workDir, nil)
	if err != nil || !argPair(codexArgs, "--model", "gpt-6.2-astra") || chatEffortArg(codexArgs) != "minimal" {
		t.Fatalf("codex launch = %v, %v", codexArgs, err)
	}
	if args, err = w.marshalChatEffortArgs(ctx, "claude", w.workDir, nil); err != nil || !slices.Equal(args, []string{"--model", "opus"}) {
		t.Fatalf("claude launch after the choice moved to codex = %v", args)
	}
}

// The m picker shows the current Marshal's own model and effort; o and e
// stage another, Enter on the current Marshal saves it and Esc drops it.
func TestMarshalPickerShowsAndChangesOwnModel(t *testing.T) {
	st, w := marshalOwnWorkspace(t, "claude")
	ctx := t.Context()
	cands := []pickerCand{{provider: "claude"}, {provider: "codex"}}
	shown := func() string {
		view := w.marshalPickerPaint()
		if view.own == nil {
			t.Fatal("the picker shows no model and effort")
		}
		return strings.Join(view.own.lines(true), "\n")
	}
	w.openPickerFor(w.marshalPickerConfig(ctx, cands))
	// Since v0.9.13 (9f115006, strong models) the Claude Marshal's default
	// model is named: Opus when offered, otherwise another strong model.
	for _, want := range []string{"Claude Code as the Marshal, from the next chat start:", "o  model   default: " + marshalDefaultModels["claude"] + " (preferred when offered; otherwise another strong model)", "e  effort  default: Claude Code's own default"} {
		if !strings.Contains(shown(), want) {
			t.Fatalf("picker lacks %q:\n%s", want, shown())
		}
	}
	key := func(r rune) {
		if !w.handleMarshalPickerKey(ctx, KeyEvent{Type: KeyRune, Rune: r}) {
			t.Fatalf("the picker did not take %q", r)
		}
	}
	key('o') // fable
	key('o') // opus
	key('e') // low
	if got := shown(); !strings.Contains(got, "o  model   opus  (Enter saves)") || !strings.Contains(got, "e  effort  low  (Enter saves)") {
		t.Fatalf("staged choice not shown:\n%s", got)
	}
	if got := marshalOwnStored(t, st, w); got.MarshalModel != "" || got.MarshalEffort != "" {
		t.Fatalf("o and e saved before Enter: %q %q", got.MarshalModel, got.MarshalEffort)
	}
	w.handleMarshalPickerKey(ctx, KeyEvent{Type: KeyEnter})
	if w.marshalPickerOpen() {
		t.Fatal("Enter did not close the picker")
	}
	if got := marshalOwnStored(t, st, w); got.MarshalModel != "opus" || got.MarshalEffort != "low" || got.MarshalModelProvider != "claude" {
		t.Fatalf("Enter stored %q %q for %q", got.MarshalModel, got.MarshalEffort, got.MarshalModelProvider)
	}
	out := w.GetUIState().LastOutput
	for _, want := range []string{"The Marshal stays Claude Code.", "model opus · effort low", "next start of the Marshal chat"} {
		if !strings.Contains(out, want) {
			t.Fatalf("answer lacks %q: %q", want, out)
		}
	}
	// Reopened, it shows what is saved; a staged change dropped with Esc
	// saves nothing and says so.
	w.openPickerFor(w.marshalPickerConfig(ctx, cands))
	if got := shown(); !strings.Contains(got, "o  model   opus") || !strings.Contains(got, "e  effort  low") || strings.Contains(got, "Enter saves") {
		t.Fatalf("saved choice not shown:\n%s", got)
	}
	key('o') // sonnet
	w.handleMarshalPickerKey(ctx, KeyEvent{Type: KeyEsc})
	if got := marshalOwnStored(t, st, w); got.MarshalModel != "opus" {
		t.Fatalf("Esc saved %q", got.MarshalModel)
	}
	if out = w.GetUIState().LastOutput; !strings.Contains(out, "The Marshal stays Claude Code.") || !strings.Contains(out, "were not changed") {
		t.Fatalf("Esc answered %q", out)
	}
}

func TestMarshalPickerKeepsSavedChoiceWhenDiscoveryFails(t *testing.T) {
	st, w := marshalOwnWorkspace(t, "claude")
	ctx := t.Context()
	for _, setting := range [][]string{{"marshal-model", "opus"}, {"marshal-effort", "high"}} {
		if _, err := w.marshalSettings(ctx, setting); err != nil {
			t.Fatal(err)
		}
	}
	marshalModelOffer = func(context.Context, string) (marshalOffer, error) {
		return marshalOffer{}, errors.New("discovery unavailable")
	}
	w.openPickerFor(w.marshalPickerConfig(ctx, []pickerCand{{provider: "claude"}}))
	for _, key := range []rune{'o', 'e', 'o'} {
		w.handleMarshalPickerKey(ctx, KeyEvent{Type: KeyRune, Rune: key})
	}
	p := w.marshalPickerPaint().own
	if p == nil || p.changed() || p.note == "" {
		t.Fatalf("failed discovery staged a change or hid the error: %+v", p)
	}
	w.handleMarshalPickerKey(ctx, KeyEvent{Type: KeyEnter})
	got := marshalOwnStored(t, st, w)
	if got.MarshalModel != "opus" || got.MarshalEffort != "high" || got.MarshalModelProvider != "claude" {
		t.Fatalf("saved choice after Enter: %+v", got)
	}
}
