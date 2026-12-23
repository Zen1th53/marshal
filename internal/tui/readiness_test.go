package tui

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/permission"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
	"github.com/Zen1th53/marshal/internal/usage"
)

func TestReadinessSurfacesUsePlannerVerdict(t *testing.T) {
	in := v2MarshalIn{Probed: true, Probe: v2Probe{Lead: "codex", Installed: map[string]bool{"codex": true}}, SignedOut: map[string]string{"codex": "not signed in"}}
	r := in.readiness()
	if got := pickerReadiness(in); got != r.Blocker {
		t.Fatalf("picker %q, verdict %q", got, r.Blocker)
	}
	b := vm.Board{Top: vm.TopBar{State: "READY"}}
	applyReadiness(&b, r, true)
	if b.Top.State == "READY" || b.NowLine.FromYou != r.Blocker || b.Inbox.Lines[0] != r.Blocker || b.Inbox.Count != 1 || b.Top.Inbox != 1 {
		t.Fatalf("%+v", b)
	}
	ready := buildV2Ready(in)
	if len(ready.Checks) == 0 || ready.Checks[0].Text != r.Blocker {
		t.Fatalf("%+v", ready)
	}
	header := runtimeStateSegment(UIState{ReadinessBlocker: r.Blocker}, NewTheme(ThemeNoColor, false, false))
	if !strings.Contains(header, r.Blocker) || strings.Contains(header, "READY") {
		t.Fatal(header)
	}
}

func TestReadinessUsesPinnedPolicy(t *testing.T) {
	r := marshal.ComputeReadiness("codex", map[string]marshal.ProviderReadiness{"codex": {Installed: true, SignedIn: true}}, marshal.ReviewPolicy{FinalModel: marshal.FinalModelOff, CrossReview: marshal.CrossReviewOff})
	if !r.NeedsConfirmation || r.Blocker != "" || !strings.Contains(r.Guarantee, "Review is Off") || r.ChecksOnly || !r.FinalCheckEligible || r.ReviewPolicy.FinalModel != marshal.FinalModelRequired {
		t.Fatalf("%+v", r)
	}
}

func TestWebAndTerminalFramesShareReadiness(t *testing.T) {
	w := emptyBoardWorkspace(t)
	defer w.Close()
	w.v2m.probe = v2Probe{Lead: "codex", Installed: map[string]bool{"codex": true}}
	w.v2m.at = time.Now()
	w.v2m.key = "\x00"
	w.endOpening()
	r, probed := w.executionReadiness()
	// An unknown sign-in is no blocker: the provider is checked the first
	// time a plan uses it (0.9.3 "Providers check themselves when used").
	want := "nothing"
	if !probed || r.Blocker != "" {
		t.Fatalf("the recorded probe was not used, or an unchecked codex blocks: probed=%v %+v", probed, r)
	}
	for name, frame := range map[string]vm.Board{"terminal": w.boardV2(), "web": w.webBoardFrame()} {
		if frame.Top.State != "READY" || frame.NowLine.FromYou != want || len(frame.Inbox.Lines) != 0 {
			t.Fatalf("%s: %+v", name, frame)
		}
	}
}

func TestApprovalCardStatesEffectiveGuarantee(t *testing.T) {
	for _, policy := range []marshal.ReviewPolicy{{}, {CrossReview: marshal.CrossReviewOff}, {FinalModel: marshal.FinalModelOff}} {
		r := marshal.ComputeReadiness("codex", map[string]marshal.ProviderReadiness{"codex": {Installed: true, SignedIn: true}}, policy)
		scope, reason := approvalGuaranteeText("Plan", "Please check this plan.", r)
		if editionExtreme && r.NeedsConfirmation {
			continue // Reduced review has its own plain-language card test.
		}
		if !strings.Contains(scope, r.Guarantee) || !strings.Contains(scope, Edition()) || !strings.Contains(reason, "Confirm this guarantee or deny") {
			t.Fatalf("%s %s", scope, reason)
		}
	}
}

// probedProvidersReady records a finished provider probe in which lead plans
// and every named provider is installed and signed in, so the readiness
// verdict can reach full guarantees without starting a provider.
func probedProvidersReady(w *Workspace, lead string, names ...string) {
	installed := map[string]bool{}
	var quotas []usage.Quota
	for _, name := range names {
		installed[name] = true
		quotas = append(quotas, usage.Quota{Provider: name, Known: true, AsOf: time.Now()})
	}
	w.v2m.mu.Lock()
	w.v2m.probe = v2Probe{Lead: lead, Installed: installed, Settings: marshal.DefaultSettings(), HasSettings: true}
	w.v2m.at = time.Now()
	w.v2m.key = "\x00"
	w.v2m.mu.Unlock()
	w.usage.mu.Lock()
	w.usage.quotas = quotas
	w.usage.read = true
	w.usage.mu.Unlock()
}

// idleBeforePlannerReady is whether a frame's top bar shows an idle project
// whose planner is not known to run yet: CHECKING before the first provider
// probe, YOUR TURN after it, never READY.
func idleBeforePlannerReady(frame string) bool {
	return (strings.Contains(frame, " CHECKING ") || strings.Contains(frame, " YOUR TURN ")) && !strings.Contains(frame, " READY ")
}

func TestBoardSaysCheckingBeforeTheFirstProbe(t *testing.T) {
	b := vm.Board{Top: vm.TopBar{State: "READY"}, NowLine: vm.NowLine{FromYou: "nothing", FromYouOK: true}}
	applyReadiness(&b, marshal.Readiness{}, false)
	if b.Top.State != "CHECKING" || b.Inbox.Count != 0 || b.NowLine.FromYou != "nothing" {
		t.Fatalf("%+v", b)
	}
}

func TestReadinessKeepsAWaitingDecisionOnFromYou(t *testing.T) {
	r := marshal.ComputeReadiness("", nil, marshal.ReviewPolicy{})
	b := vm.Board{Top: vm.TopBar{State: "YOUR TURN"}, NowLine: vm.NowLine{FromYou: "changed files: keep or undo them"}}
	applyReadiness(&b, r, true)
	if b.NowLine.FromYou != "changed files: keep or undo them" || len(b.Inbox.Lines) == 0 || b.Inbox.Lines[0] != r.Blocker {
		t.Fatalf("%+v", b)
	}
}

func TestPlannerNoticeReducedGuaranteeApproval(t *testing.T) {
	req := permission.Request{Kind: "marshal-command", Object: "/marshal approve", OwnerConfirmation: true}
	item := boardmodel.NewInboxItem(req)
	if !editionExtreme {
		if item.Gate != boardmodel.GateTyped {
			t.Fatalf("governed plan approval gate = %s", item.Gate)
		}
		return
	}
	r := marshal.ComputeReadiness("codex", map[string]marshal.ProviderReadiness{"codex": {Installed: true, SignedIn: true}}, marshal.ReviewPolicy{CrossReview: marshal.CrossReviewOff, Design: marshal.DesignReviewOff, FinalModel: marshal.FinalModelOff})
	scope, reason := approvalGuaranteeText("Plan", "Please check this plan.", r)
	for _, want := range []string{"Task results will skip independent review", "The design will skip independent review", "An independent provider still checks the finished work before delivery"} {
		if !strings.Contains(scope+" "+reason, want) {
			t.Errorf("approval text lacks %q: %s %s", want, scope, reason)
		}
	}
	if item.Gate != boardmodel.GateSingle {
		t.Errorf("reduced plan approval gate = %s", item.Gate)
	}
}

// D2-6: a missing Git identity shows in the Board's readiness before the
// first build, with the two commands that set it.
func TestReadinessShowsAMissingGitIdentity(t *testing.T) {
	root := t.TempDir()
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=x", "-c", "user.email=x@example.invalid", "commit", "-q", "--allow-empty", "-m", "first"}} {
		if out, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	repo := defaultV2Repo(context.Background(), root)
	if !repo.OK || len(repo.NoIdentity) != 2 {
		t.Fatalf("repo = %+v", repo)
	}
	in := v2MarshalIn{Probed: true, Probe: v2Probe{Lead: "claude", Installed: map[string]bool{"claude": true}, Repo: repo, PlatformOK: true}}
	var found bool
	for _, c := range buildV2Ready(in).Checks {
		if c.Label == "Git identity" {
			found = c.Mark == "bad" && strings.Contains(c.Text, "user.name and user.email") &&
				strings.Contains(c.Hint, `git config --global user.name "Your Name"`) && strings.Contains(c.Hint, `git config --global user.email "you@example.com"`)
		}
	}
	if !found {
		t.Fatalf("readiness lacks the Git identity row: %+v", buildV2Ready(in).Checks)
	}
	v := boardVisual{theme: NewTheme(ThemeNoColor, true, false)}
	frame := renderHome(v, vm.Board{Ready: buildV2Ready(in)}, homePrimary{}, 80, 24)
	if text := StripANSI(strings.Join(frame, "\n")); !strings.Contains(text, "user.name and user.email") || !strings.Contains(text, "Readiness") {
		t.Fatalf("Home before the first build lacks the identity requirement: %s", text)
	}
	if out, err := exec.Command("git", "-C", root, "config", "user.name", "Trial").CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	if out, err := exec.Command("git", "-C", root, "config", "user.email", "t@example.invalid").CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	if repo := defaultV2Repo(context.Background(), root); len(repo.NoIdentity) != 0 {
		t.Fatalf("identity set, still missing: %v", repo.NoIdentity)
	}
}
