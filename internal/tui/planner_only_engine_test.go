//go:build linux || darwin

package tui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/buildversion"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/projectid"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/testutil/testgit"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// onlyCodex is a real runtime with a stand-in codex as the only engine, signed
// in while the file it returns exists. signed says whether it does at the start, checked whether
// codex has passed its check before.
func onlyCodex(t *testing.T, signed, checked bool) (*Workspace, string) {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	if err := os.Symlink(git, filepath.Join(dir, "git")); err != nil {
		t.Fatal(err)
	}
	signedIn := filepath.Join(dir, "signed-in")
	if signed {
		if err := os.WriteFile(signedIn, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	script := "#!/bin/sh\nif [ \"$2\" = status ]; then\n  if [ -f '" + signedIn + "' ]; then echo 'Logged in'; exit 0; fi\n  echo 'Not logged in' >&2; exit 1\nfi\nif [ \"$2\" = models ]; then\n  echo '{\"models\":[{\"slug\":\"gpt-6.2-sol\",\"display_name\":\"GPT 6.2 Sol\",\"visibility\":\"list\",\"is_default\":true}]}'; exit 0\nfi\necho 1\n"
	if err := os.WriteFile(filepath.Join(dir, "codex"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CODEX_HOME", t.TempDir())
	repo := testgit.New(t)
	if _, err := app.Bootstrap(t.Context(), repo.Path()); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("MARSHAL_PROVIDER_PATH_ONLY", "1")
	// The provider checks run, as in the real program.
	t.Setenv("MARSHAL_NO_USAGE_PROBES", "")
	rt, err := app.OpenWithOptions(t.Context(), repo.Path(), app.Options{RequireLifecycleOwner: true})
	if err != nil {
		t.Fatal(err)
	}
	status, err := rt.Status(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	w := NewWorkspace(rt.Store(), string(status.Project.ID), "only-engine")
	w.workDir = rt.ProjectRoot()
	w.AttachRuntime(rt, projectid.ID(rt.ProjectIdentity()))
	t.Cleanup(func() {
		w.Close()
		_ = rt.Close()
	})
	if !checked {
		return w, signedIn
	}
	passCodex(t, w, filepath.Join(dir, "codex"))
	return w, signedIn
}

// passCodex records that codex passed its check.
func passCodex(t *testing.T, w *Workspace, binary string) {
	t.Helper()
	now := time.Now().UTC()
	if err := w.runtime.Store().SaveHarnessProfile(t.Context(), model.HarnessProfile{Harness: "codex", InstalledVersion: "1", MarshalVersion: buildversion.Version,
		BinaryPath: binary, SupportedModels: []string{"gpt-6.2-sol"}, DefaultModel: "gpt-6.2-sol", ProbeEvidenceID: "synthetic_evidence",
		ProbedAt: now, ExpiresAt: now.Add(24 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
}

// untilPlanner reads the card as a painting window does, until done.
func untilPlanner(t *testing.T, w *Workspace, what string, done func(vm.Decision, bool) bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		card, ok := w.plannerCard(time.Now())
		if done(card, ok) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s did not come: card %v %+v, saved %q", what, ok, card, project.SavedPlanner(w.providerRoot()))
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestOpenEngineQuestionClosesWhenTheOnlyEngineIsReady(t *testing.T) {
	w, signedIn := onlyCodex(t, false, true)
	w.refreshV2Marshal(t.Context(), v2ProbeInput{Root: w.providerRoot()})
	if w.decideMarshalPicker(t.Context()) || !w.plannerAsked().asked {
		t.Fatal("a signed-out engine must be offered")
	}
	untilPlanner(t, w, "the signed-out card", func(c vm.Decision, ok bool) bool {
		return ok && len(c.Choices) == 1 && strings.Contains(c.Choices[0].Label, "not signed in")
	})
	// The owner has typed words into the open Console.
	w.homeBoard = true
	w.theme = NewTheme(ThemeNoColor, true, false)
	w.terminal = NewTerminal(strings.NewReader(""), &strings.Builder{})
	w.screen = NewScreen(w.terminal)
	t.Cleanup(w.detachConsole)
	consoleViewCommand(t, w, t.Context(), "/view console")
	firstUseFrame(w)
	w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyPaste, Paste: "fix the lexer"})
	if err := os.WriteFile(signedIn, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	w.runtime.SignInRan("codex")
	if _, err := w.signInChecked(t.Context(), "codex", SignInEnvironment(), true, nil); err != nil {
		t.Fatal(err)
	}
	w.refreshV2Marshal(t.Context(), v2ProbeInput{Root: w.providerRoot()})
	defer func() {
		if t.Failed() {
			cands, waits := w.plannerCandidates(t.Context())
			t.Logf("candidates %+v waits %q", cands, waits)
		}
	}()
	untilPlanner(t, w, "the closed question", func(_ vm.Decision, ok bool) bool {
		return !ok && project.SavedPlanner(w.providerRoot()) == "codex"
	})
	if w.plannerAsked().asked {
		t.Fatal("the question stayed open")
	}
	for _, c := range w.webTeamCapabilities(t.Context()) {
		if c.Op == "team/provider.choose" || c.Op == "team/provider.check" {
			t.Fatalf("the Web still asks: %+v", c)
		}
	}
	firstUseFrame(w)
	if got := w.consoleBoxText(); got != "fix the lexer" {
		t.Fatalf("the typed words are %q", got)
	}
}

func TestOnlyReadyEngineIsNotAskedAbout(t *testing.T) {
	w, _ := onlyCodex(t, true, true)
	w.refreshV2Marshal(t.Context(), v2ProbeInput{Root: w.providerRoot()})
	untilPlanner(t, w, "no question", func(c vm.Decision, ok bool) bool {
		if ok && strings.Contains(c.Choices[0].Label, "· ready") {
			t.Fatalf("asked about a ready engine: %+v", c)
		}
		return !ok && project.SavedPlanner(w.providerRoot()) == "codex"
	})
}

// A check that failed at the start is not run again by painting the card, and a
// later check that passes closes the question.
func TestFailedCheckOfTheOnlyEngineIsNotRepeated(t *testing.T) {
	w, _ := onlyCodex(t, true, false)
	w.refreshV2Marshal(t.Context(), v2ProbeInput{Root: w.providerRoot()})
	if w.decideMarshalPicker(t.Context()) || !w.plannerAsked().asked {
		t.Fatal("an engine that failed its check must be offered")
	}
	untilPlanner(t, w, "the ready card", func(c vm.Decision, ok bool) bool {
		if !ok {
			t.Fatal("the check ran again")
		}
		return strings.Contains(c.Choices[0].Label, "· ready")
	})
	passCodex(t, w, "codex")
	w.recordVerifyNote("codex", "Verified codex.", nil)
	untilPlanner(t, w, "the closed question", func(_ vm.Decision, ok bool) bool {
		return !ok && project.SavedPlanner(w.providerRoot()) == "codex"
	})
}

func oneUncheckedCard(t *testing.T, w *Workspace) vm.Decision {
	t.Helper()
	card, ok := w.plannerCard(time.Now())
	if !ok || len(card.Choices) != 1 || card.Choices[0].Label != "Check Claude and go on" {
		t.Fatalf("card %v %+v", ok, card)
	}
	if !strings.Contains(card.Summary, "never checked") || !strings.Contains(card.Summary, "one model call") {
		t.Fatalf("summary %q", card.Summary)
	}
	return card
}

func oneCheckOfClaude(t *testing.T, w *Workspace, src *teamProviders) {
	t.Helper()
	if got := project.SavedPlanner(w.providerRoot()); got != "claude" {
		t.Fatalf("saved %q", got)
	}
	if _, checks := src.calls(); len(checks) != 1 || checks[0] != "claude " {
		t.Fatalf("checks %q", checks)
	}
}

func TestOnlyUncheckedEngineIsCheckedByOnePress(t *testing.T) {
	w, _ := firstUseShellWith(t, "claude", "opencode")
	src := &teamProviders{}
	w.provSource = src
	w.askPlanner(plannerQuestion{asked: true})
	w.choosePlanner(oneUncheckedCard(t, w).Choices[0].Value)
	w.commandWG.Wait()
	oneCheckOfClaude(t, w, src)
}

func TestOnlyUncheckedEngineIsCheckedByOneWebPress(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "check-only-engine")
	src := &teamProviders{}
	w.provSource = src
	w.v2m.mu.Lock()
	w.v2m.running = true
	w.v2m.at = time.Now()
	w.v2m.probe.Installed = map[string]bool{"claude": true}
	w.v2m.mu.Unlock()
	w.askPlanner(plannerQuestion{asked: true})
	oneUncheckedCard(t, w)
	if _, ok := teamCapability(w, "team/provider.choose", ""); ok {
		t.Fatal("the Web offers a second press")
	}
	c := mustTeamCapability(t, w, "team/provider.check", "claude")
	a := runTestAction(t, w, c, "68112233445566778899aabbccddeeff", webboard.SettingPayload{Provider: "claude"})
	if r := w.webTeamCommand(a); r.Status != "done" {
		t.Fatalf("%+v", r)
	}
	if r := teamReceipt(t, w, a); r.Status != "applied" {
		t.Fatalf("receipt %+v", r)
	}
	oneCheckOfClaude(t, w, src)
}

// With several engines the question is the owner's, also when one is ready.
func TestSeveralEnginesAreStillAskedAbout(t *testing.T) {
	w, _ := firstUseShellWith(t, "claude", "codex")
	w.askPlanner(plannerQuestion{asked: true})
	w.prov.mu.Lock()
	w.prov.snap = providerSnapshot{Loaded: true, At: time.Now(), Providers: []store.ProviderStatus{{Provider: "claude", VerifiedAt: time.Now()}}}
	w.prov.mu.Unlock()
	card, ok := w.plannerCard(time.Now())
	w.workers.wg.Wait()
	if !ok || len(card.Choices) != 2 || project.SavedPlanner(w.providerRoot()) != "" {
		t.Fatalf("card %v %+v, saved %q", ok, card, project.SavedPlanner(w.providerRoot()))
	}
}
