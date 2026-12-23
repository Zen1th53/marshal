package tui

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter/antigravity"
	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/tui/board/layout"
	"github.com/Zen1th53/marshal/internal/usage"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

// choiceStubs puts an executable stub for each name on PATH, so the pickers
// count it as installed without running it.
func choiceStubs(t *testing.T, names ...string) {
	t.Helper()
	dir := t.TempDir()
	for _, n := range names {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("#!/bin/sh\necho 1\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

type choiceProviders struct{ overview []store.ProviderStatus }

func (c choiceProviders) ProviderOverview(context.Context) ([]store.ProviderStatus, error) {
	return c.overview, nil
}
func (choiceProviders) VerifyHarness(context.Context, string, string) (string, error) {
	return "", nil
}
func (choiceProviders) RouteTask(context.Context, string, string) (string, error) { return "", nil }

func choiceWorkspace(t *testing.T, quotas ...usage.Quota) *Workspace {
	t.Helper()
	w := &Workspace{workDir: t.TempDir()}
	w.provSource = choiceProviders{}
	w.usage.readFn = func(time.Time) []usage.Quota { return quotas }
	return w
}

// agyQuota is agy's /usage reading from the trial: the "Claude and GPT"
// family spent, Gemini with quota left.
func agyQuota(now time.Time, geminiWeek, geminiFive float64) usage.Quota {
	return usage.Quota{Provider: "agy", Known: true, AsOf: now, Windows: []usage.Window{
		{Label: "Claude and GPT wk", LeftPercent: 0, ResetsAt: now.Add(5 * 24 * time.Hour)},
		{Label: "Gemini wk", LeftPercent: geminiWeek, ResetsAt: now.Add(4 * 24 * time.Hour)},
		{Label: "Gemini 5h", LeftPercent: geminiFive, ResetsAt: now.Add(3 * time.Hour)},
	}}
}

func candidate(cands []pickerCand, provider string) (pickerCand, bool) {
	i := slices.IndexFunc(cands, func(c pickerCand) bool { return c.provider == provider })
	if i < 0 {
		return pickerCand{}, false
	}
	return cands[i], true
}

// TestAgyMarshalChoosableWhileOtherFamilySpent: agy's limits are per model
// family. With "Claude and GPT" at 0% and Gemini at 62%, the model picker offers
// agy as the Marshal on Gemini (the family the Marshal chat runs), labelled
// with that family, and its readiness names no blocker. Only when the Gemini
// family is spent too is it out, and then it says which family.
func TestAgyMarshalChoosableWhileOtherFamilySpent(t *testing.T) {
	choiceStubs(t, "agy", "codex")
	now := time.Now()
	w := choiceWorkspace(t, agyQuota(now, 62, 100), quotaWithLeft("codex", 40, now))
	cands := w.marshalCandidates(t.Context())
	agy, ok := candidate(cands, "agy")
	if !ok {
		t.Fatalf("agy is not a candidate: %+v", cands)
	}
	if agy.out || !agy.known || agy.left != 62 || agy.family != "Gemini" {
		t.Fatalf("agy with Gemini quota left: %+v, want choosable at Gemini 62%%", agy)
	}
	if agy.readiness != "" {
		t.Fatalf("agy's readiness blocks the Marshal although Gemini has quota: %q", agy.readiness)
	}
	v := boardVisual{theme: NewTheme(ThemeNoColor, true, false), now: now}
	if got := StripANSI(strings.Join(v.marshalPickerOverlay(layout.Rect{W: 160, H: 12}, marshalPickerView{open: true, cands: cands}), "\n")); !strings.Contains(got, "Gemini 62% left") || strings.Contains(got, "out of limit") {
		t.Fatalf("model picker = %q", got)
	}

	spent := choiceWorkspace(t, agyQuota(now, 0, 0), quotaWithLeft("codex", 40, now))
	agy, _ = candidate(spent.marshalCandidates(t.Context()), "agy")
	if !agy.out || agy.family != "Gemini" || !strings.Contains(outFigure(agy, now), "Gemini out of limit until") {
		t.Fatalf("agy with every family spent: %+v (%q)", agy, outFigure(agy, now))
	}
}

func quotaWithLeft(provider string, pct float64, now time.Time) usage.Quota {
	return usage.Quota{Provider: provider, Known: true, AsOf: now, Windows: []usage.Window{{Label: "5h", LeftPercent: pct, ResetsAt: now.Add(3 * time.Hour)}}}
}

// TestMarshalPickerRefusalInsideOverlay: the m picker says why a row cannot
// be chosen inside its own box, and its hint drops "Enter keep" on that row.
func TestMarshalPickerRefusalInsideOverlay(t *testing.T) {
	now := time.Now()
	w := &Workspace{workDir: t.TempDir()}
	w.openPickerFor(pickerFor{title: " WHO PLANS? ", current: "codex", cands: []pickerCand{
		{provider: "codex", known: true, left: 50},
		{provider: "agy", known: true, out: true, family: "Gemini", until: now.Add(2 * time.Hour)},
	}, apply: func(context.Context, string) { t.Fatal("an out-of-limit row was applied") }})
	w.applyPickerChoice(t.Context(), 1)
	if !w.marshalPickerOpen() {
		t.Fatal("the overlay closed on a refused row")
	}
	view := w.marshalPickerPaint()
	if view.cursor != 1 || !strings.Contains(view.note, "Antigravity cannot be chosen: Gemini out of limit until") {
		t.Fatalf("overlay state: %+v", view)
	}
	v := boardVisual{theme: NewTheme(ThemeNoColor, true, false), now: now}
	box := StripANSI(strings.Join(v.marshalPickerOverlay(layout.Rect{W: 100, H: 10}, view), "\n"))
	if !strings.Contains(box, "Antigravity cannot be chosen") || strings.Contains(box, "Enter keep") {
		t.Fatalf("overlay:\n%s", box)
	}
}

func TestMarshalPickerUpdatesBoardDuringProbe(t *testing.T) {
	choiceStubs(t, "codex", "claude")
	now := time.Now()
	w := &Workspace{workDir: t.TempDir()}
	w.workers.stop() // This test drives the probe itself.
	if err := saveDefaultProvider(w.providerRoot(), "codex"); err != nil {
		t.Fatal(err)
	}
	w.v2m.probe.Lead, w.v2m.at, w.v2m.key = "codex", now, "\x00"
	w.v2m.running = true

	checkMarshal := func(want string) {
		t.Helper()
		b := vm.Board{Now: now}
		w.collectV2Marshal(&b)
		if b.Marshal.Provider != want {
			t.Fatalf("Board Marshal provider = %q, want %q", b.Marshal.Provider, want)
		}
	}
	checkMarshal("codex")

	runCommand := boardRunCommand
	boardRunCommand = func(w *Workspace, ctx context.Context, cmd string) {
		if cmd != "/marshal model claude" {
			t.Fatalf("picker ran %q", cmd)
		}
		if _, err := w.marshalSetModel(ctx, []string{"claude"}); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { boardRunCommand = runCommand })

	parts := v2ProbeParts
	v2ProbeParts.repo = func(context.Context, string) v2Repo {
		// The probe has already read Codex. Confirm the switch before it publishes.
		w.openPickerFor(pickerFor{
			cands:   []pickerCand{{provider: "codex"}, {provider: "claude"}},
			current: "codex", apply: w.applyMarshalChoice,
		})
		w.moveMarshalPicker(1)
		w.handleMarshalPickerKey(t.Context(), KeyEvent{Type: KeyEnter})
		checkMarshal("claude")
		return v2Repo{}
	}
	t.Cleanup(func() { v2ProbeParts = parts })

	w.refreshV2Marshal(t.Context(), v2ProbeInput{Root: w.providerRoot()})
	checkMarshal("claude")
}

// agyChatNotGoverned reports the governed edition, after checking that w starts
// no agy Marshal chat there and says why: no check of agy counts for the
// Marshal inside the governed boundary, however good the reading is.
func agyChatNotGoverned(t *testing.T, w *Workspace, args ...string) bool {
	t.Helper()
	if !workerlaunch.OSConfinement {
		return false
	}
	if got, err := w.marshalChatEffortArgs(t.Context(), "agy", w.workDir, args); err == nil || err.Error() != providerspec.AgyNotGovernedMarshal || got != nil {
		t.Fatalf("governed agy chat: args %q, err %v", got, err)
	}
	return true
}

// TestAgyMarshalChatRunsGeminiNeon: the agy Marshal chat prefers Gemini 4
// Neon at high effort, medium when high is not offered, among the models
// agy's check confirmed, and keeps a model the launch names itself. Since
// v0.9.13 it no longer leaves the choice to agy: with no Neon model offered,
// or no listing at all, the chat is pinned to a checked strong model instead
// of agy's own default (Unreleased: "The planner also requires a strong model
// unless you choose a specific one"). The governed edition refuses the chat.
func TestAgyMarshalChatRunsGeminiNeon(t *testing.T) {
	offered := []antigravity.Model{{ID: "claude-opus-5-5-high"}, {ID: "gemini-4-neon-medium"}, {ID: "gemini-4-neon-high"}, {ID: "gemini-4-carbon-high"}}
	var listErr error
	old := agyListModels
	agyListModels = func(context.Context) ([]antigravity.Model, error) { return offered, listErr }
	t.Cleanup(func() { agyListModels = old })

	w := &Workspace{workDir: t.TempDir()}
	stubRoleModels(t, w, "agy")
	// The agy installed now lists these models (agy models), and its check
	// covered them; a binary of its own keeps another test's listing out.
	catalog := []string{"gemini-4-neon-high", "gemini-4-neon-medium", "claude-opus-5-5-high"}
	bin := t.TempDir()
	script := "#!/bin/sh\n[ \"$*\" = models ] && { printf '%s\\n' " + strings.Join(catalog, " ") + "; exit 0; }\n" +
		strings.TrimPrefix(roleCLI("1.2.7"), "#!/bin/sh\n") + "exit 0\n"
	if err := os.WriteFile(filepath.Join(bin, "agy"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	profile := checkedRoleProfile("agy", "1.2.7")
	profile.SupportedModels = catalog
	if err := w.runtime.Store().SaveHarnessProfile(t.Context(), profile); err != nil {
		t.Fatal(err)
	}
	InvalidateProbeCache()

	if agyChatNotGoverned(t, w, "--conversation", "c1") {
		return
	}
	got, err := w.marshalChatEffortArgs(t.Context(), "agy", w.workDir, []string{"--conversation", "c1"})
	if err != nil || !slices.Equal(got, []string{"--model", "gemini-4-neon-high", "--conversation", "c1"}) {
		t.Fatalf("agy chat args = %q, %v", got, err)
	}
	offered = []antigravity.Model{{ID: "gemini-4-neon-medium"}, {ID: "gemini-4-neon-low"}}
	if got, err := w.marshalChatEffortArgs(t.Context(), "antigravity", w.workDir, nil); !slices.Equal(got, []string{"--model", "gemini-4-neon-medium"}) {
		t.Fatalf("without high: %q, %v", got, err)
	}
	if got, _ := w.marshalChatEffortArgs(t.Context(), "agy", w.workDir, []string{"--model", "x"}); !slices.Equal(got, []string{"--model", "x"}) {
		t.Fatalf("a named model was replaced: %q", got)
	}
	offered = []antigravity.Model{{ID: "claude-opus-5-5-high"}}
	if got, err := w.marshalChatEffortArgs(t.Context(), "agy", w.workDir, nil); err != nil || !slices.Contains(catalog, nativeModelArg(got)) {
		t.Fatalf("no Neon offered: %q, %v", got, err)
	}
	listErr = errors.New("agy models failed")
	if got, err := w.marshalChatEffortArgs(t.Context(), "agy", w.workDir, nil); err != nil || !slices.Contains(catalog, nativeModelArg(got)) {
		t.Fatalf("listing failed: %q, %v", got, err)
	}
	// Every launch named its model, so none was reported as agy's default.
	if strings.Contains(dvOutput(w), "own default model") {
		t.Fatalf("a pinned or named model was reported as agy's default: %q", dvOutput(w))
	}
}

// TestAgyDefaultModelChatRefusedWhenEveryFamilySpent: a current reading with
// every agy model family spent covers whatever model the agy Marshal chat
// would run, so the chat does not start and says why; a reading with room
// in some family, or a stale one, lets it start on its pinned model. The
// governed edition names the spent limits too, and otherwise refuses the chat.
func TestAgyDefaultModelChatRefusedWhenEveryFamilySpent(t *testing.T) {
	old := agyListModels
	agyListModels = func(context.Context) ([]antigravity.Model, error) {
		return []antigravity.Model{{ID: "claude-opus-5-5-high"}}, nil
	}
	t.Cleanup(func() { agyListModels = old })
	now := time.Now()

	w := &Workspace{workDir: t.TempDir()}
	stubRoleModels(t, w, "agy")
	w.storeUsage([]usage.Quota{agyQuota(now, 0, 0)})
	if got, err := w.marshalChatEffortArgs(t.Context(), "agy", w.workDir, nil); err == nil || !strings.Contains(err.Error(), "every agy model family is at its limit") {
		t.Fatalf("every family spent: args %q, err %v", got, err)
	}

	for _, args := range [][]string{nil, {"--model", "claude-opus-5-5-high"}} {
		w.storeUsage([]usage.Quota{agyQuota(now, 0, 30)})
		if got, err := w.marshalChatEffortArgs(t.Context(), "agy", w.workDir, args); err == nil || err.Error() != agyEveryFamilySpentRefusal || got != nil {
			t.Fatalf("weekly limits spent with args %q: got %q, %v", args, got, err)
		}
	}

	offerNone := usage.Quota{Provider: "agy", Offer: []usage.ModelGroup{{Name: "Gemini 4"}, {Name: "Claude and GPT"}}}
	w = &Workspace{workDir: t.TempDir()}
	stubRoleModels(t, w, "agy")
	w.storeUsage([]usage.Quota{offerNone})
	if _, err := w.marshalChatEffortArgs(t.Context(), "agy", w.workDir, nil); err == nil {
		t.Fatal("agy offering no family started the chat on its default model")
	}

	for name, q := range map[string]usage.Quota{
		"room in one family": agyQuota(now, 30, 30),
		"stale":              func() usage.Quota { q := agyQuota(now, 0, 0); q.Stale = true; return q }(),
	} {
		w = &Workspace{workDir: t.TempDir()}
		stubRoleModels(t, w, "agy")
		w.storeUsage([]usage.Quota{q})
		if agyChatNotGoverned(t, w) {
			continue
		}
		// Since v0.9.13 the chat runs the checked catalogue's strong agy
		// model, never agy's own default.
		args, err := w.marshalChatEffortArgs(t.Context(), "agy", w.workDir, nil)
		if err != nil {
			t.Fatalf("%s: refused: %v", name, err)
		}
		if !slices.Contains(args, "--model") {
			t.Fatalf("%s: args = %q, want a pinned model", name, args)
		}
	}
}

// TestOpenCodeLaunchConfig: OpenCode's TUI takes no --model, so the model a
// launch runs and the refusal of OpenCode's own subagents go in its
// per-launch OPENCODE_CONFIG_CONTENT, merged over what is already there; a
// model or task permission the person set is kept.
func TestOpenCodeLaunchConfig(t *testing.T) {
	decode := func(env []string) map[string]any {
		t.Helper()
		var config map[string]any
		for _, e := range env {
			if v, ok := strings.CutPrefix(e, "OPENCODE_CONFIG_CONTENT="); ok {
				if err := json.Unmarshal([]byte(v), &config); err != nil {
					t.Fatal(err)
				}
			}
		}
		return config
	}
	env, err := openCodeLaunchEnv([]string{"A=1", `OPENCODE_CONFIG_CONTENT={"instructions":["brief.md"],"mcp":{"marshal":{"type":"local"}}}`}, "opencode/some-free", false)
	if err != nil {
		t.Fatal(err)
	}
	config := decode(env)
	if config["model"] != "opencode/some-free" || config["permission"].(map[string]any)["task"] != "deny" || config["mcp"] == nil || len(config["instructions"].([]any)) != 1 || env[0] != "A=1" || len(env) != 2 {
		t.Fatalf("config = %v (env %q)", config, env)
	}
	env, err = openCodeLaunchEnv([]string{`OPENCODE_CONFIG_CONTENT={"model":"mine/model","permission":{"task":"allow","edit":"ask"}}`}, "opencode/some-free", false)
	if err != nil {
		t.Fatal(err)
	}
	config = decode(env)
	if perm := config["permission"].(map[string]any); config["model"] != "mine/model" || perm["task"] != "allow" || perm["edit"] != "ask" {
		t.Fatalf("person's config overwritten: %v", config)
	}
	if config := decode(must(openCodeLaunchEnv(nil, "", false))); config["model"] != nil || config["permission"].(map[string]any)["task"] != "deny" {
		t.Fatalf("no model known: %v", config)
	}
	if _, err := openCodeLaunchEnv([]string{"OPENCODE_CONFIG_CONTENT=[1]"}, "", false); err == nil {
		t.Fatal("a config that is not a JSON object was accepted")
	}
	// The Marshal chat is also kept off MARSHAL's private state and the
	// Board's tmux, in every mode; nothing else is denied or asked, and what
	// the person set stays. A session opened from the Board gets none of it.
	chat := decode(must(openCodeLaunchEnv([]string{`OPENCODE_CONFIG_CONTENT={"permission":{"edit":"ask","bash":{"git push *":"ask","tmux *":"allow"}}}`}, "", true)))
	perm := chat["permission"].(map[string]any)
	bash, edit, read := perm["bash"].(map[string]any), perm["edit"].(map[string]any), perm["read"].(map[string]any)
	state := "*" + statepath.DirName + "/state.db*"
	if bash["sqlite3 *"] != "deny" || bash[state] != "deny" || bash["*"+statepath.DirName+"/architecture/*"] != "deny" || bash["git push *"] != "ask" || bash["tmux *"] != "allow" || bash["*"] != nil {
		t.Fatalf("Marshal chat shell rules = %v", bash)
	}
	if edit["*"] != "ask" || edit[state] != "deny" || edit["*"+statepath.DirName+"/knowledge/*"] != "deny" || read[state] != "deny" || read["*"+statepath.DirName+"/backups/*"] != "deny" || read["*"] != nil || perm["task"] != "deny" {
		t.Fatalf("Marshal chat file rules: edit %v, read %v", edit, read)
	}
	for tool, rules := range map[string]map[string]any{"bash": bash, "edit": edit, "read": read} {
		for pattern, action := range rules {
			if action == "deny" && pattern != "sqlite3 *" && !slices.Contains(marshal.RootCommandPrograms(), strings.TrimSuffix(pattern, " *")) && !strings.HasPrefix(pattern, "*"+statepath.DirName+"/") {
				t.Fatalf("%s denies %q, which is not MARSHAL's private state", tool, pattern)
			}
		}
	}
	if plain := decode(must(openCodeLaunchEnv(nil, "", true)))["permission"].(map[string]any); plain["bash"].(map[string]any)["tmux *"] != "deny" || len(plain) != 4 {
		t.Fatalf("Marshal chat without a config of the person's: %v", plain)
	}
	if session := decode(must(openCodeLaunchEnv(nil, "", false)))["permission"].(map[string]any); len(session) != 2 || len(session["bash"].(map[string]any)) != len(marshal.RootCommandPrograms()) {
		t.Fatalf("a plain session got the Marshal chat's rules: %v", session)
	}
	if !strings.Contains(plainSessionBriefingNote("opencode"), "runs in the Marshal") || plainSessionBriefingNote("codex") != "" {
		t.Fatal("plain OpenCode session note")
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// TestHomeNeverCallsTheWorkingMarshalUnchecked: Home's From-you line never
// says "<provider> is not checked yet" for the provider the live Marshal chat
// runs on. When its workers' check refused work, it says that only the
// workers need the check; another provider is still named as before.
func TestHomeNeverCallsTheWorkingMarshalUnchecked(t *testing.T) {
	var b vm.Board
	b.NowLine.FromYouOK = true
	text, _ := homeFromYou(b, homePrimaryOf(b, homeIn{mustCheck: "claude", leading: "claude"}))
	if text != "nothing" {
		t.Fatalf("working Marshal: %q", text)
	}
	if p := homePrimaryOf(b, homeIn{verify: "claude", leading: "claude"}); p.kind == "verify" {
		t.Fatalf("Home offers to check the working Marshal: %+v", p)
	}
	text, _ = homeFromYou(b, homePrimaryOf(b, homeIn{mustCheck: "codex", leading: "claude"}))
	if text != "nothing" {
		t.Fatalf("another provider: %q", text)
	}
}

// TestOpenCodeModelIsShown: OpenCode reports no model, so the model picker shows
// the model its row would run, or how to choose one; /opencode models marks
// the free models and says how to choose. Without a project store the model
// named for the launch (MARSHAL_OPENCODE_MODEL) is the one used.
func TestOpenCodeModelIsShown(t *testing.T) {
	if got := openCodeModelNote(pickerCand{provider: "opencode", model: "opencode/a-free"}); got != " · opencode/a-free" {
		t.Fatalf("note = %q", got)
	}
	if got := openCodeModelNote(pickerCand{provider: "opencode"}); !strings.Contains(got, "/model select opencode") {
		t.Fatalf("no model: %q", got)
	}
	if openCodeModelNote(pickerCand{provider: "codex", model: "x"}) != "" {
		t.Fatal("note on a row that is not OpenCode")
	}
	if !openCodeFreeModel("opencode/deepseek-v4.1-flash-free") || openCodeFreeModel("opencode/paid-model") {
		t.Fatal("free model marking")
	}
	if got := openCodeModelsFooter(""); !strings.Contains(got, "/model select opencode <model>") || !strings.Contains(got, "none chosen") {
		t.Fatalf("footer = %q", got)
	}
	t.Setenv("MARSHAL_OPENCODE_MODEL", " opencode/a-free ")
	w := &Workspace{workDir: t.TempDir()}
	if got := w.openCodeModel(t.Context()); got != "opencode/a-free" {
		t.Fatalf("launch model without a store = %q", got)
	}
	v := boardVisual{theme: NewTheme(ThemeNoColor, true, false), now: time.Now()}
	view := marshalPickerView{open: true, cands: []pickerCand{{provider: "opencode", model: "opencode/a-free"}}}
	if got := StripANSI(strings.Join(v.marshalPickerOverlay(layout.Rect{W: 160, H: 10}, view), "\n")); !strings.Contains(got, "opencode/a-free") {
		t.Fatalf("model picker = %q", got)
	}
}

// TestAgyCooldownDoesNotHideGeminiRoom: a run on agy's other family left a
// provider-wide cooldown. A Gemini reading taken after it, with room, keeps
// agy choosable as the Marshal; a cooldown newer than the reading still marks
// it out, as the provider's limit (not "Gemini out of limit") with the
// cooldown's own reset.
func TestAgyCooldownDoesNotHideGeminiRoom(t *testing.T) {
	choiceStubs(t, "agy", "codex")
	now := time.Now()
	until := now.Add(3 * time.Hour)
	cooldown := func(at time.Time) choiceProviders {
		return choiceProviders{overview: []store.ProviderStatus{{Provider: "agy", LastLimitAt: at, LimitUntil: until}}}
	}
	w := choiceWorkspace(t, agyQuota(now, 62, 100), quotaWithLeft("codex", 40, now))
	w.provSource = cooldown(now.Add(-2 * time.Hour))
	if agy, _ := candidate(w.marshalCandidates(t.Context()), "agy"); agy.out || agy.family != "Gemini" || agy.left != 62 {
		t.Fatalf("an older cooldown hid Gemini's room: %+v", agy)
	}
	// The Board's readiness follows the same rule: the planner the picker
	// offers is not called limited there, and a newer cooldown limits both.
	board := func(reading usage.Quota, limitAt time.Time) v2Provider {
		in := v2MarshalIn{Now: now, Quotas: map[string]usage.Quota{"agy": reading}, Installed: map[string]bool{"agy": true}, SignedIn: map[string]bool{"agy": true},
			Providers: map[string]store.ProviderStatus{"agy": {Provider: "agy", LastLimitAt: limitAt, LimitUntil: until}}}
		return in.marshalSide("agy")
	}
	if p := board(agyQuota(now, 62, 100), now.Add(-2*time.Hour)); p.State == "limit" {
		t.Fatalf("Board readiness calls agy limited although the picker offers it: %+v", p)
	}
	if p := board(agyQuota(now.Add(-10*time.Minute), 62, 100), now.Add(-time.Minute)); p.State != "limit" {
		t.Fatalf("Board readiness ignored a newer cooldown: %+v", p)
	}
	reading := agyQuota(now.Add(-10*time.Minute), 62, 100)
	w = choiceWorkspace(t, reading, quotaWithLeft("codex", 40, now))
	w.provSource = cooldown(now.Add(-time.Minute))
	agy, _ := candidate(w.marshalCandidates(t.Context()), "agy")
	if !agy.out || agy.family != "" || !agy.until.Equal(until) || strings.Contains(outFigure(agy, now), "Gemini") {
		t.Fatalf("a newer cooldown: %+v (%q)", agy, outFigure(agy, now))
	}
}

// With no figures for agy, its offer is all there is: the Marshal's family
// (Gemini 4) not offered means agy cannot be the Marshal, although another
// family is offered; the Board's readiness says the same.
func TestAgyMarshalOutWhenItsFamilyIsNotOffered(t *testing.T) {
	choiceStubs(t, "agy", "codex")
	now := time.Now()
	offer := func(gemini bool) usage.Quota {
		return usage.Quota{Provider: "agy", Reason: usage.NotExposed, AsOf: now, Offer: []usage.ModelGroup{{Name: "Gemini 4", Offered: gemini}, {Name: "Flash", Offered: true}}}
	}
	w := choiceWorkspace(t, offer(false), quotaWithLeft("codex", 40, now))
	if agy, _ := candidate(w.marshalCandidates(t.Context()), "agy"); !agy.out {
		t.Fatalf("agy offered as the Marshal with Gemini 4 not offered: %+v", agy)
	}
	in := v2MarshalIn{Quotas: map[string]usage.Quota{"agy": offer(false)}, Installed: map[string]bool{"agy": true}, SignedIn: map[string]bool{"agy": true}, Now: now}
	if p := in.marshalSide("agy"); p.State != "limit" || !strings.Contains(p.Reason, "Gemini 4") {
		t.Fatalf("Board readiness: %+v", p)
	}
	w = choiceWorkspace(t, offer(true), quotaWithLeft("codex", 40, now))
	if agy, _ := candidate(w.marshalCandidates(t.Context()), "agy"); agy.out {
		t.Fatalf("agy out with Gemini 4 offered: %+v", agy)
	}
}
