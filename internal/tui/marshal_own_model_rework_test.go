//go:build linux

package tui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// These tests answer the owner's review of the Marshal's own model, one per
// finding, through the entry points the review names: the /marshal chat
// launch (runNativeAgent), the first-start gate, the m opener
// (openMarshalPicker) and the Web Board's settings. No provider is started:
// "claude" is a shell script that prints the installed Claude Code's --help,
// so the discovery itself runs (marshalModelOffer is not replaced) where the
// test says so. They use no edition-specific helper and run in both editions.

// fakeClaudeCLI puts a claude first on PATH that answers --help with the
// help text of the installed Claude Code (the adapter's fixture: aliases
// fable, opus, sonnet; efforts low, medium, high, xhigh, max) and anything
// else with a version. It calls no model. It returns its directory.
func fakeClaudeCLI(t *testing.T) string {
	t.Helper()
	help, err := os.ReadFile(filepath.Join("..", "app", "testdata", "providerhelp", "claude", "top.txt"))
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	helpFile := filepath.Join(bin, "help.txt")
	if err := os.WriteFile(helpFile, help, 0600); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\nif [ \"$1\" = --help ]; then exec /bin/cat \"${0%/*}/help.txt\"; fi\necho '0.159.2'\n"
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("MARSHAL_PROVIDER_PATH_ONLY", "1")
	t.Cleanup(InvalidateProbeCache)
	InvalidateProbeCache()
	return bin
}

// claudeMarshalProject is a project whose Marshal is Claude Code, with the
// fake CLI installed. The work mode is chosen unless fresh is set.
func claudeMarshalProject(t *testing.T, fresh bool) (*store.Store, *Workspace) {
	t.Helper()
	st, w := settingsWorkspace(t)
	fakeClaudeCLI(t)
	checkRoleFixture(t, w, "claude", "0.159.2")
	w.marshalSession().provider = "claude"
	if !fresh {
		chooseWorkModeForTest(t, w)
	}
	return st, w
}

// seedPickerCandidates fixes the rows the m opener reads.
func seedPickerCandidates(t *testing.T, cands []pickerCand) {
	t.Helper()
	old := boardMarshalCandidates
	boardMarshalCandidates = func(*Workspace, context.Context) []pickerCand { return slices.Clone(cands) }
	t.Cleanup(func() { boardMarshalCandidates = old })
}

func pickerKey(t *testing.T, w *Workspace, r rune) {
	t.Helper()
	if !w.handleMarshalPickerKey(t.Context(), KeyEvent{Type: KeyRune, Rune: r}) {
		t.Fatalf("the picker did not take %q", r)
	}
}

func pickerOwnLines(t *testing.T, w *Workspace) string {
	t.Helper()
	view := w.marshalPickerPaint()
	if view.own == nil {
		t.Fatal("the picker shows no model and effort")
	}
	return strings.Join(view.own.lines(view.onCurrent()), "\n")
}

// countArg counts flag in args.
func countArg(args []string, flag string) int {
	n := 0
	for _, a := range args {
		if a == flag || strings.HasPrefix(a, flag+"=") {
			n++
		}
	}
	return n
}

// marshalChatLaunchForTest is a project ready for a /marshal chat launch of
// Claude Code through runNativeAgent, with the work mode chosen and
// /model select claude sonnet saved.
func marshalChatLaunchForTest(t *testing.T) (*Workspace, string) {
	t.Helper()
	w := recoveryChatWorkspace(t)
	fakeClaudeCLI(t)
	checkRoleFixture(t, w, "claude", "0.159.2")
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	w.marshalSession().provider = "claude"
	chooseWorkModeForTest(t, w)
	// /model select claude sonnet, as the store keeps it.
	if _, err := w.store.SetExecutionModelPreference(t.Context(), model.ExecutionModelPreference{ProjectID: "PROJECT-local", Adapter: "claude", Model: "sonnet"}, 0); err != nil {
		t.Fatal(err)
	}
	if pref, err := w.runtime.ClaudeModelPreference(t.Context()); err != nil || pref.Model != "sonnet" {
		t.Fatalf("the /model select preference was not saved: %+v, %v", pref, err)
	}
	protocol, err := marshalRoleBriefing([]string{"codex"}, marshal.DefaultSettings())
	if err != nil {
		t.Fatal(err)
	}
	return w, protocol
}

func launchedMarshalArgs(t *testing.T, w *Workspace) []string {
	t.Helper()
	w.chat.mu.Lock()
	defer w.chat.mu.Unlock()
	if w.chat.tr == nil {
		t.Fatal("no Marshal launch")
	}
	return w.chat.args
}

// P1 (native_codex.go:238,855). With /model select claude sonnet and
// marshal-model opus, the normal /marshal chat launch starts Opus: the older
// preference is not inserted first and is not taken for an explicit override.
// Without a Marshal model the preference still applies, which also proves
// the launch reads it here; and with the settings unreadable the chat is not
// started at all.
func TestMarshalChatLaunchOwnModelBeforeModelSelect(t *testing.T) {
	t.Run("own model first", func(t *testing.T) {
		w, protocol := marshalChatLaunchForTest(t)
		ctx := t.Context()
		for _, set := range [][]string{{"marshal-model", "opus"}, {"marshal-effort", "high"}} {
			if _, err := w.marshalSettings(ctx, set); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := w.runNativeAgent(ctx, "claude", nil, protocol); err != nil {
			t.Fatalf("launch: %v (%v)", err, marshalStartCause(err))
		}
		args := launchedMarshalArgs(t, w)
		if !argPair(args, "--model", "opus") || argPair(args, "--model", "sonnet") || countArg(args, "--model") != 1 {
			t.Fatalf("the chat was not started on the Marshal's own model alone: %q", args)
		}
		if !argPair(args, "--effort", "high") || countArg(args, "--effort") != 1 {
			t.Fatalf("the chat was not started at the Marshal's own effort: %q", args)
		}
		// What the Board reports is what was started.
		list, err := w.marshalSettings(ctx, nil)
		if err != nil || !strings.Contains(list, "marshal model and effort model opus · effort high · project · owner choice for Claude Code") {
			t.Fatalf("settings do not report the started model: %v\n%s", err, list)
		}
	})
	t.Run("no own model: /model select applies", func(t *testing.T) {
		w, protocol := marshalChatLaunchForTest(t)
		if _, err := w.runNativeAgent(t.Context(), "claude", nil, protocol); err != nil {
			t.Fatalf("launch: %v (%v)", err, marshalStartCause(err))
		}
		args := launchedMarshalArgs(t, w)
		if !argPair(args, "--model", "sonnet") || countArg(args, "--model") != 1 || countArg(args, "--effort") != 0 {
			t.Fatalf("without a Marshal model the chat did not take /model select: %q", args)
		}
		if own := w.marshalOwn(t.Context(), "claude"); own.modelText() != "default: sonnet (chosen with /model select claude)" {
			t.Fatalf("the Board names another default than the one started: %q", own.modelText())
		}
	})
	t.Run("settings unread: not started", func(t *testing.T) {
		w, protocol := marshalChatLaunchForTest(t)
		ctx := t.Context()
		if _, err := w.marshalSettings(ctx, []string{"marshal-model", "opus"}); err != nil {
			t.Fatal(err)
		}
		failMarshalOwnRead(t)
		_, err := w.runNativeAgent(ctx, "claude", nil, protocol)
		if cause := marshalStartCause(err); cause == nil || !errors.Is(cause, errMarshalOwnUnread) {
			t.Fatalf("launch with unreadable settings = %v (%v)", err, cause)
		}
		if w.nativeChatActive() {
			t.Fatal("the chat was started although its model setting could not be read")
		}
	})
}

// failMarshalOwnRead makes every read of the Marshal's own model and effort
// fail with an error that names a path.
func failMarshalOwnRead(t *testing.T) {
	t.Helper()
	old := marshalOwnRead
	marshalOwnRead = func(context.Context, *store.Store, string) (store.MarshalRecord[marshal.Settings], error) {
		return store.MarshalRecord[marshal.Settings]{}, errors.New("open /secret/place/state.db: database is locked")
	}
	t.Cleanup(func() { marshalOwnRead = old })
}

// P1 (marshal_own_model.go:290, store/work_mode.go:27). On a fresh project
// with Claude selected, setting the Marshal's model or effort before the
// work mode is chosen saves nothing, from the command, the m picker or the
// Web Board: no settings row appears, the first-start question stays, the
// mode is not silently Auto, and a chat waiting for the choice starts when
// the owner makes it.
func TestMarshalOwnModelWaitsForWorkModeChoice(t *testing.T) {
	st, w := claudeMarshalProject(t, true)
	ctx := t.Context()
	started := make(chan string, 2)
	launchChatAtStartForTest = func(_ *Workspace, root string) { started <- root }
	t.Cleanup(func() { launchChatAtStartForTest = nil })
	w.startChatAfterWorkModeChoice(w.workDir)

	stillAsked := func(after string) {
		t.Helper()
		pending, err := st.ProjectNeedsWorkModeChoice(ctx, w.runtime.ProjectID())
		if err != nil || !pending {
			t.Fatalf("after %s the first-start question is gone: pending=%v, %v", after, pending, err)
		}
		rec, err := st.GetMarshalSettings(ctx, w.runtime.ProjectID())
		if err != nil || rec.Revision != 0 || rec.Value.WorkMode != marshal.WorkModeUnset || rec.Value.MarshalModel != "" || rec.Value.MarshalEffort != "" {
			t.Fatalf("after %s settings were created: revision %d, %+v, %v", after, rec.Revision, rec.Value, err)
		}
		w.refreshBoardSettings(ctx)
		if w.boardWorkModeChosen() {
			t.Fatalf("after %s the Board no longer asks for the work mode", after)
		}
		select {
		case <-started:
			t.Fatalf("after %s the chat started before the work mode was chosen", after)
		default:
		}
	}
	for _, set := range [][]string{{"marshal-model", "opus"}, {"marshal-effort", "high"}} {
		_, err := w.marshalSettings(ctx, set)
		if err == nil || !strings.Contains(err.Error(), "choose the work mode first") || !strings.Contains(err.Error(), "Nothing was saved") {
			t.Fatalf("/marshal settings %v before the work mode = %v", set, err)
		}
		stillAsked("/marshal settings " + set[0])
	}
	// The m picker: staged with o, Enter refuses the same way.
	seedPickerCandidates(t, []pickerCand{{provider: "claude", known: true, left: 80}, {provider: "codex", known: true, left: 80}})
	w.openMarshalPicker(ctx)
	if !w.marshalPickerOpen() {
		t.Fatal("m did not open the picker")
	}
	pickerKey(t, w, 'o')
	w.handleMarshalPickerKey(ctx, KeyEvent{Type: KeyEnter})
	if out := w.GetUIState().LastOutput; !strings.Contains(out, "were not changed") || !strings.Contains(out, "choose the work mode first") {
		t.Fatalf("the picker answered %q", out)
	}
	stillAsked("the m picker")
	// The Web Board offers neither setting yet.
	for _, c := range w.webSettingsStateContext(ctx).Capabilities {
		if c.Op == "settings/set" && marshalOwnKey(c.Target.ID) {
			t.Fatalf("the Web Board offers %s before the work mode is chosen", c.Target.ID)
		}
	}
	// The owner's choice is the mode, and it starts the waiting chat.
	if _, err := w.marshalSettings(ctx, []string{"work-mode", "manual"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("the waiting chat did not start after the work mode was chosen")
	}
	rec, err := st.GetMarshalSettings(ctx, w.runtime.ProjectID())
	if err != nil || rec.Value.WorkMode != marshal.WorkModeManual {
		t.Fatalf("work mode = %q, %v", rec.Value.WorkMode, err)
	}
	// Now the Marshal's model is saved, and the mode stays the owner's.
	if _, err := w.marshalSettings(ctx, []string{"marshal-model", "opus"}); err != nil {
		t.Fatal(err)
	}
	if got := marshalOwnStored(t, st, w); got.MarshalModel != "opus" || got.WorkMode != marshal.WorkModeManual {
		t.Fatalf("stored model %q in mode %q", got.MarshalModel, got.WorkMode)
	}
}

// P2 (marshal_own_model.go:69). A settings read error is not an unset
// choice: the launch arguments are refused instead of falling back, the
// Board says the choice is unknown, nothing is saved, the cause's path is
// not shown, and a launch takes the model and the effort from one read.
func TestMarshalOwnModelReadErrorIsNotADefault(t *testing.T) {
	st, w := claudeMarshalProject(t, false)
	ctx := t.Context()
	for _, set := range [][]string{{"marshal-model", "opus"}, {"marshal-effort", "high"}} {
		if _, err := w.marshalSettings(ctx, set); err != nil {
			t.Fatal(err)
		}
	}
	// One read per launch: model and effort cannot come from two revisions.
	reads := 0
	old := marshalOwnRead
	marshalOwnRead = func(ctx context.Context, s *store.Store, project string) (store.MarshalRecord[marshal.Settings], error) {
		reads++
		return old(ctx, s, project)
	}
	args, err := w.marshalChatEffortArgs(ctx, "claude", w.workDir, nil)
	marshalOwnRead = old
	if err != nil || !argPair(args, "--model", "opus") || !argPair(args, "--effort", "high") || reads != 1 {
		t.Fatalf("launch = %q, %v after %d reads of the settings", args, err, reads)
	}

	failMarshalOwnRead(t)
	args, err = w.marshalChatEffortArgs(ctx, "claude", w.workDir, nil)
	if !errors.Is(err, errMarshalOwnUnread) || args != nil {
		t.Fatalf("launch with unreadable settings = %q, %v", args, err)
	}
	reason := marshalStartReason(err)
	if !strings.Contains(reason, "could not be read") || strings.Contains(reason, "/secret/place") {
		t.Fatalf("the Board's reason = %q", reason)
	}
	// The Board shows unknown, never a default.
	list, err := w.marshalSettings(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Since v0.9.3 the model and its effort are one row.
	for _, want := range []string{"marshal model and effort model " + marshalOwnUnreadText + " · effort " + marshalOwnUnreadText} {
		if !strings.Contains(list, want) {
			t.Fatalf("settings list lacks %q:\n%s", want, list)
		}
	}
	if strings.Contains(list, "default: Claude Code") || strings.Contains(list, "/secret/place") {
		t.Fatalf("an unread choice is shown as a default, or the path is shown:\n%s", list)
	}
	// Saving refuses, in plain words.
	_, err = w.marshalSettings(ctx, []string{"marshal-model", "sonnet"})
	if err == nil || !strings.Contains(err.Error(), "could not be read") || !strings.Contains(err.Error(), "nothing was changed") || strings.Contains(err.Error(), "/secret/place") {
		t.Fatalf("save with unreadable settings = %v", err)
	}
	// The m picker says unknown and stages nothing.
	seedPickerCandidates(t, []pickerCand{{provider: "claude", known: true, left: 80}, {provider: "codex", known: true, left: 80}})
	w.openMarshalPicker(ctx)
	if got := pickerOwnLines(t, w); !strings.Contains(got, marshalOwnUnreadText) || strings.Contains(got, "default:") {
		t.Fatalf("picker with unreadable settings:\n%s", got)
	}
	pickerKey(t, w, 'o')
	if view := w.marshalPickerPaint(); view.own.changed() || strings.Contains(view.hint("↑↓"), "o model") {
		t.Fatalf("the picker staged a value it could not compare: %+v", view.own)
	}
	w.handleMarshalPickerKey(ctx, KeyEvent{Type: KeyEsc})
	// The Web Board does not offer to edit what it could not read.
	for _, c := range w.webSettingsStateContext(ctx).Capabilities {
		if c.Op == "settings/set" && marshalOwnKey(c.Target.ID) {
			t.Fatalf("the Web Board offers %s with unreadable settings", c.Target.ID)
		}
	}
	marshalOwnRead = old
	if got := marshalOwnStored(t, st, w); got.MarshalModel != "opus" || got.MarshalEffort != "high" {
		t.Fatalf("stored %q %q", got.MarshalModel, got.MarshalEffort)
	}
}

// P2 (marshal_own_model.go:151,194). Only a model the installed CLI lists is
// taken: a well-formed claude- name it does not list is refused with the
// list, read here from the CLI's own --help and not from a stub. An effort
// is checked against the levels the CLI lists; where the CLI lists them for
// all models together, the answer says the pair was checked only that far,
// while Codex's per-model lists are enforced.
func TestMarshalOwnModelCheckedAgainstInstalledCLI(t *testing.T) {
	st, w := claudeMarshalProject(t, false)
	ctx := t.Context()
	for _, name := range []string{"claude-does-not-exist-9", "claude-opus-4-5", "gpt-9"} {
		_, err := w.marshalSettings(ctx, []string{"marshal-model", name})
		if err == nil || !strings.Contains(err.Error(), `Claude Code does not offer model "`+name+`"`) || !strings.Contains(err.Error(), "allowed: fable, opus, sonnet") {
			t.Fatalf("model %s: %v", name, err)
		}
	}
	if got := marshalOwnStored(t, st, w); got.MarshalModel != "" || got.MarshalModelProvider != "" {
		t.Fatalf("a refused model was saved: %q for %q", got.MarshalModel, got.MarshalModelProvider)
	}
	if _, err := w.marshalSettings(ctx, []string{"marshal-model", "opus"}); err != nil {
		t.Fatal(err)
	}
	_, err := w.marshalSettings(ctx, []string{"marshal-effort", "turbo"})
	if err == nil || !strings.Contains(err.Error(), `does not offer effort "turbo"`) || !strings.Contains(err.Error(), "allowed: low, medium, high, xhigh, max") {
		t.Fatalf("unknown effort: %v", err)
	}
	out, err := w.marshalSettings(ctx, []string{"marshal-effort", "max"})
	if err != nil {
		t.Fatal(err)
	}
	// Claude Code names its levels for all models together: said, not
	// passed off as a check of this model.
	for _, want := range []string{"model opus · effort max", "lists its effort levels for all its models together", "Claude Code that decides at the chat's start"} {
		if !strings.Contains(out, want) {
			t.Fatalf("answer lacks %q: %q", want, out)
		}
	}
	if got := marshalOwnStored(t, st, w); got.MarshalModel != "opus" || got.MarshalEffort != "max" || got.MarshalModelProvider != "claude" {
		t.Fatalf("stored %q %q for %q", got.MarshalModel, got.MarshalEffort, got.MarshalModelProvider)
	}
	// The usage line lists what the CLI lists.
	if _, err = w.marshalSettings(ctx, []string{"marshal-model"}); err == nil || !strings.Contains(err.Error(), "allowed: fable, opus, sonnet ·") {
		t.Fatalf("usage = %v", err)
	}
	// Codex lists efforts per model, and that is enforced without the note.
	seedMarshalOffer(t)
	w.marshalSession().provider = "codex"
	if _, err = w.marshalSettings(ctx, []string{"marshal-model", "gpt-6.2-astra"}); err != nil {
		t.Fatal(err)
	}
	if _, err = w.marshalSettings(ctx, []string{"marshal-effort", "high"}); err == nil || !strings.Contains(err.Error(), "allowed: minimal, low") {
		t.Fatalf("codex effort outside the model's list: %v", err)
	}
	if out, err = w.marshalSettings(ctx, []string{"marshal-effort", "minimal"}); err != nil || strings.Contains(out, "all its models together") {
		t.Fatalf("codex per-model effort: %q, %v", out, err)
	}
}

// P2 (board_marshal_picker.go:321). When the current Claude row is out of
// quota, m still lets the owner stage a model and effort, says Enter saves
// them, and Enter does save them. With nothing staged the row is refused as
// before, and the hint does not promise Enter.
func TestMarshalPickerSavesOwnModelOnOutOfQuotaRow(t *testing.T) {
	st, w := claudeMarshalProject(t, false)
	ctx := t.Context()
	seedPickerCandidates(t, []pickerCand{
		{provider: "claude", known: true, out: true, until: time.Now().Add(time.Hour)},
		{provider: "codex", known: true, left: 80},
	})
	w.openMarshalPicker(ctx)
	if !w.marshalPickerOpen() {
		t.Fatal("m did not open the picker")
	}
	view := w.marshalPickerPaint()
	if !view.onCurrent() || !view.cands[view.cursor].out {
		t.Fatalf("the cursor is not on the out-of-quota current Marshal: %+v", view)
	}
	if hint := view.hint("↑↓"); strings.Contains(hint, "Enter") || !strings.Contains(hint, "o model · e effort") {
		t.Fatalf("hint with nothing staged on an out-of-quota row = %q", hint)
	}
	pickerKey(t, w, 'o') // fable
	pickerKey(t, w, 'o') // opus
	pickerKey(t, w, 'e') // low
	if got := pickerOwnLines(t, w); !strings.Contains(got, "o  model   opus  (Enter saves)") || !strings.Contains(got, "e  effort  low  (Enter saves)") {
		t.Fatalf("staged choice not shown:\n%s", got)
	}
	if hint := w.marshalPickerPaint().hint("↑↓"); !strings.HasPrefix(hint, "Enter save model and effort") {
		t.Fatalf("hint with a staged choice = %q", hint)
	}
	w.handleMarshalPickerKey(ctx, KeyEvent{Type: KeyEnter})
	if w.marshalPickerOpen() {
		t.Fatalf("Enter refused the row it said it would save: %q", w.marshalPickerNote())
	}
	if got := marshalOwnStored(t, st, w); got.MarshalModel != "opus" || got.MarshalEffort != "low" || got.MarshalModelProvider != "claude" {
		t.Fatalf("Enter stored %q %q for %q", got.MarshalModel, got.MarshalEffort, got.MarshalModelProvider)
	}
	if out := w.GetUIState().LastOutput; !strings.Contains(out, "The Marshal stays Claude Code.") || !strings.Contains(out, "model opus · effort low") {
		t.Fatalf("answer = %q", out)
	}
	// Staged, but the cursor moved to another row: the lines no longer say
	// Enter saves, and Enter there answers who plans.
	w.openMarshalPicker(ctx)
	pickerKey(t, w, 'o') // sonnet
	w.moveMarshalPicker(1)
	if got := pickerOwnLines(t, w); strings.Contains(got, "(Enter saves)") || !strings.Contains(got, "not saved: Enter on Claude Code saves") {
		t.Fatalf("lines on another row:\n%s", got)
	}
	w.handleMarshalPickerKey(ctx, KeyEvent{Type: KeyEsc})
	// Nothing staged: Enter on the out-of-quota row is refused, as before.
	w.openMarshalPicker(ctx)
	w.handleMarshalPickerKey(ctx, KeyEvent{Type: KeyEnter})
	if !w.marshalPickerOpen() || !strings.Contains(w.marshalPickerNote(), "cannot be chosen") {
		t.Fatalf("an out-of-quota row was taken with nothing to save: open=%v note=%q", w.marshalPickerOpen(), w.marshalPickerNote())
	}
	w.handleMarshalPickerKey(ctx, KeyEvent{Type: KeyEsc})
	if got := marshalOwnStored(t, st, w); got.MarshalModel != "opus" {
		t.Fatalf("stored %q", got.MarshalModel)
	}
}

// webOwnRow is the Web Board's row for key, as the Board's probe builds it.
func webOwnRow(t *testing.T, w *Workspace, key string) settingscatalog.Row {
	t.Helper()
	w.refreshV2Marshal(t.Context(), w.v2ProbeInput(v2Chat{}))
	w.v2m.mu.Lock()
	rows := slices.Clone(w.v2m.probe.SettingsView.Rows)
	w.v2m.mu.Unlock()
	for _, r := range rows {
		if r.Key == key {
			return r
		}
	}
	t.Fatalf("the Web Board has no %s row", key)
	return settingscatalog.Row{}
}

// webSetOwn sends one settings/set of key from the Web Board, bound to the
// capability the Board offers now.
func webSetOwn(t *testing.T, w *Workspace, requestID, key, value string, before func()) webboard.Result {
	t.Helper()
	// A read that ran out of time offers nothing; the Board reads again for
	// its next frame.
	var state webboard.SettingsState
	var offered *webboard.SettingCapability
	chatWaitFor(t, "the Web Board to offer "+key, func() bool {
		state = w.webSettingsStateContext(t.Context())
		for i, c := range state.Capabilities {
			if c.Op == "settings/set" && c.Target.Kind == "setting" && c.Target.ID == key {
				offered = &state.Capabilities[i]
			}
		}
		return offered != nil
	})
	if len(offered.Values) != 0 {
		t.Fatalf("%s is offered with fixed values %v", key, offered.Values)
	}
	i := store.WebIntent{ProjectEpoch: webboard.SettingsEpoch(state.Fence), ProjectID: state.ProjectID, TargetKind: "setting", MarshalProvider: offered.MarshalProvider, AttemptID: offered.AttemptID, Owner: "owner", Session: w.sessionID,
		RequestID: requestID, Digest: key + "=" + value, Op: "settings/set", Key: key, Value: value, Revision: offered.Revision}
	if _, err := w.store.AdmitWebSetting(t.Context(), i); err != nil {
		t.Fatal(err)
	}
	if before != nil {
		before()
	}
	return w.webSetting(webboard.Action{Kind: "cmd", Command: &i, Commit: func(f func() webboard.Result) webboard.Result { return f() }})
}

// P2 (webboard_settings.go:32, boardv2_marshal_state.go:208). The Web Board
// edits both settings through the same check as the terminal, and shows them
// for the provider that is the Marshal now: after a switch to Codex the
// saved Claude choice is not shown as in effect, and is not started.
func TestWebBoardEditsAndShowsMarshalOwnModel(t *testing.T) {
	st, w := claudeMarshalProject(t, false)
	ctx := t.Context()
	// Since v0.9.3 the model and its effort are one choice: the Web sets
	// both together through the marshal-choice key.
	if r := webSetOwn(t, w, "00112233445566778899aabbccddee01", settingscatalog.MarshalChoiceKey, "opus HIGH", nil); r.Status != "done" || !strings.Contains(r.Text, "model opus") || !strings.Contains(r.Text, "effort high") {
		t.Fatalf("web marshal-choice = %+v", r)
	}
	if got := marshalOwnStored(t, st, w); got.MarshalModel != "opus" || got.MarshalEffort != "high" || got.MarshalModelProvider != "claude" {
		t.Fatalf("the Web Board stored %q %q for %q", got.MarshalModel, got.MarshalEffort, got.MarshalModelProvider)
	}
	// A save makes the Board describe its rows again on the next frame.
	w.v2m.mu.Lock()
	reprobe := w.v2m.key == ""
	w.v2m.mu.Unlock()
	if !reprobe {
		t.Fatal("a saved choice does not refresh the Board's settings rows")
	}
	// A model the CLI does not list is refused with the list; nothing moves.
	r := webSetOwn(t, w, "00112233445566778899aabbccddee03", settingscatalog.MarshalChoiceKey, "claude-does-not-exist-9 high", nil)
	if r.Status != "refused" || !strings.Contains(r.Text, "does not offer model") || !strings.Contains(r.Text, "allowed: fable, opus, sonnet") {
		t.Fatalf("web unknown model = %+v", r)
	}
	// A change made elsewhere after the page read the settings refuses.
	r = webSetOwn(t, w, "00112233445566778899aabbccddee04", settingscatalog.MarshalChoiceKey, "sonnet high", func() {
		if _, err := w.marshalSettings(ctx, []string{"marshal-effort", "low"}); err != nil {
			t.Fatal(err)
		}
	})
	if r.Status != "refused" || !strings.Contains(r.Text, "settings changed") {
		t.Fatalf("web stale revision = %+v", r)
	}
	if got := marshalOwnStored(t, st, w); got.MarshalModel != "opus" || got.MarshalEffort != "low" {
		t.Fatalf("stored %q %q", got.MarshalModel, got.MarshalEffort)
	}
	// Shown for Claude Code, the Marshal now.
	row := webOwnRow(t, w, settingscatalog.MarshalModelKey)
	if row.Value != "opus" || row.Effective != "opus" || row.Source != "owner choice for Claude Code · model: pinned: you set this value · effort: pinned: you set this value" || row.LockedReason != "" {
		t.Fatalf("web row for Claude Code = %+v", row)
	}
	// default on the page returns that half to the provider's own.
	if r = webSetOwn(t, w, "00112233445566778899aabbccddee05", settingscatalog.MarshalChoiceKey, "opus default", nil); r.Status != "done" {
		t.Fatalf("web effort default = %+v", r)
	}
	if got := marshalOwnStored(t, st, w); got.MarshalModel != "opus" || got.MarshalEffort != "" {
		t.Fatalf("stored %q %q", got.MarshalModel, got.MarshalEffort)
	}
	// The Marshal becomes Codex: Claude's opus is not its model. Since
	// v0.9.13 a Codex Marshal with no choice of its own starts on a checked
	// strong model, gpt-6.2-sol when Codex offers it.
	stubRoleModels(t, w, "codex")
	w.marshalSession().provider = "codex"
	// The model's row speaks for both. Its pin holds for every provider.
	pins := map[string]string{
		settingscatalog.MarshalModelKey:  "no choice for Codex · model: pinned: you decide this setting · effort: pinned: you decide this setting",
		settingscatalog.MarshalEffortKey: "no choice for Codex · pinned: you decide this setting",
	}
	for key, want := range map[string]string{settingscatalog.MarshalModelKey: "default: gpt-6.2-sol (preferred when offered; otherwise another strong model)", settingscatalog.MarshalEffortKey: "default: high (MARSHAL's default for the Marshal chat)"} {
		row = webOwnRow(t, w, key)
		if row.Value != "" || row.Effective != want || row.Next != want || row.Source != pins[key] {
			t.Fatalf("web %s row after the switch to Codex = %+v", key, row)
		}
	}
	if args, err := w.marshalChatEffortArgs(ctx, "codex", w.workDir, nil); err != nil || !argPair(args, "--model", "gpt-6.2-sol") || strings.Contains(strings.Join(args, " "), "opus") {
		t.Fatalf("codex launch after the switch = %q, %v", args, err)
	}
	// A stale OpenCode session leaves no eligible Marshal to edit.
	w.marshalSession().provider = "opencode"
	if row = webOwnRow(t, w, settingscatalog.MarshalModelKey); row.LockedReason != "Not applicable: no Marshal provider is chosen yet" || w.currentMarshalProvider() != "" || row.Source != "not applicable" {
		t.Fatalf("web row for OpenCode = %+v", row)
	}
	for _, c := range w.webSettingsStateContext(ctx).Capabilities {
		if c.Op == "settings/set" && (marshalOwnKey(c.Target.ID) || c.Target.ID == settingscatalog.MarshalChoiceKey) {
			t.Fatalf("the Web Board offers %s for OpenCode", c.Target.ID)
		}
	}
}

// P2 (marshal_own_model.go:459,504). A provider CLI that cannot be started
// is reported in plain words by /marshal settings, the m picker and the Web
// Board: never the raw error, which names the program's absolute path.
func TestMarshalOwnModelDiscoveryFailureShowsNoPath(t *testing.T) {
	st, w := settingsWorkspace(t)
	ctx := t.Context()
	w.marshalSession().provider = "claude"
	chooseWorkModeForTest(t, w)
	// An executable file that is no program: starting it fails with an
	// error that carries its path.
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte{0x00, 0x01, 0x02, 0x03, 'n', 'o'}, 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("MARSHAL_PROVIDER_PATH_ONLY", "1")
	clean := func(where, text string) {
		t.Helper()
		if strings.Contains(text, bin) || strings.Contains(text, string(os.PathSeparator)+"claude") || strings.Contains(text, "exec format") || strings.Contains(text, "fork/exec") {
			t.Fatalf("%s shows the raw start failure: %q", where, text)
		}
	}
	_, err := w.marshalSettings(ctx, []string{"marshal-model", "opus"})
	if err == nil || !strings.Contains(err.Error(), "Claude Code") || !strings.Contains(err.Error(), "nothing was changed") {
		t.Fatalf("save with a CLI that does not start = %v", err)
	}
	clean("/marshal settings marshal-model opus", err.Error())
	_, err = w.marshalSettings(ctx, []string{"marshal-effort"})
	if err == nil || !strings.Contains(err.Error(), "allowed: unknown (Claude Code") {
		t.Fatalf("usage with a CLI that does not start = %v", err)
	}
	clean("/marshal settings marshal-effort", err.Error())
	// The m picker.
	seedPickerCandidates(t, []pickerCand{{provider: "claude", known: true, left: 80}, {provider: "codex", known: true, left: 80}})
	w.openMarshalPicker(ctx)
	pickerKey(t, w, 'o')
	lines := pickerOwnLines(t, w)
	if !strings.Contains(lines, "Claude Code") || !strings.Contains(lines, "nothing to choose from here") {
		t.Fatalf("the picker does not say why it offers nothing:\n%s", lines)
	}
	clean("the m picker", lines)
	w.handleMarshalPickerKey(ctx, KeyEvent{Type: KeyEnter})
	clean("the picker's answer", w.GetUIState().LastOutput)
	// The Web Board.
	r := webSetOwn(t, w, "00112233445566778899aabbccddee06", settingscatalog.MarshalChoiceKey, "opus high", nil)
	if r.Status != "refused" || !strings.Contains(r.Text, "Not saved: Claude Code") {
		t.Fatalf("web save with a CLI that does not start = %+v", r)
	}
	clean("the Web Board", r.Text)
	if got := marshalOwnStored(t, st, w); got.MarshalModel != "" || got.MarshalModelProvider != "" {
		t.Fatalf("an unchecked model was saved: %q for %q", got.MarshalModel, got.MarshalModelProvider)
	}
}

func TestWebMarshalOwnSettingRefusesProviderChangedBeforeApply(t *testing.T) {
	st, w := claudeMarshalProject(t, false)
	before := marshalOwnStored(t, st, w)
	result := webSetOwn(t, w, "00112233445566778899aabbccddee41", settingscatalog.MarshalChoiceKey, "default high", func() {
		m := w.marshalSession()
		m.mu.Lock()
		m.provider = "codex"
		m.mu.Unlock()
	})
	if result.Status != "refused" || !strings.Contains(result.Text, "provider changed") {
		t.Fatalf("setting with a stale provider: %+v", result)
	}
	after := marshalOwnStored(t, st, w)
	if before.MarshalModelProvider != after.MarshalModelProvider || before.MarshalModel != after.MarshalModel || before.MarshalEffort != after.MarshalEffort {
		t.Fatalf("stale confirmation changed the saved choice: %+v", after)
	}
}
