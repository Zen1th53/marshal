package app

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/adapter/providers"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// claudeWithFableFirst is a signed-in Claude Code whose list begins with its
// dearest family, as the real one's does. Its earlier check knows checked.
func claudeWithFableFirst(t *testing.T, checked ...string) (context.Context, *Runtime, *MarshalService, *[]string) {
	t.Helper()
	ctx, r, s := manualOrderRuntime(t)
	installFixtureCLI(t, "claude", "")
	strongFixtureProviders(t, r, s, "claude")
	s.WorkerModels = func(context.Context, string) (providers.Catalog, error) {
		var c providers.Catalog
		for _, id := range []string{"fable", "opus", "sonnet"} {
			c.Models = append(c.Models, providers.Model{ID: id, Name: id, Efforts: []string{"low", "medium", "high"}})
		}
		return c, nil
	}
	profile, err := s.Store.GetHarnessProfile(ctx, marshalHarnessName("claude"))
	if err != nil {
		t.Fatal(err)
	}
	profile.DefaultModel, profile.SupportedModels = checked[0], checked
	if err := s.Store.SaveHarnessProfile(ctx, *profile); err != nil {
		t.Fatal(err)
	}
	var activity []string
	s.RecordActivity = func(line string) { activity = append(activity, line) }
	return ctx, r, s, &activity
}

// spendClaudeModels leaves no limit for the named Claude models.
func spendClaudeModels(r *Runtime, spent ...string) {
	left := func(_, id string) (int, bool, bool) {
		if providers.ContainsModel("claude", spent, id) {
			return 0, true, true
		}
		return 50, true, true
	}
	r.SetModelQuotaReader(left)
}

// Fable runs only when the owner names it: with nothing named the Marshal's
// chat and every reading role take Opus, and Sonnet when Opus has no limit.
func TestReadingRolesOnClaudeNeverTakeFableByThemselves(t *testing.T) {
	ctx, r, s, _ := claudeWithFableFirst(t, "fable", "opus", "sonnet")
	settings := marshal.DefaultSettings()
	roles := []string{"planner", "primary reviewer", "independent reviewer", "final checker", "architecture reviewer", "architecture drafter"}
	pick := func(role, explicit, preferred string) string {
		t.Helper()
		id, err := s.selectRoleModel(ctx, settings, role, "claude", explicit, preferred, nil)
		if err != nil {
			t.Fatalf("%s: %v", role, err)
		}
		return id
	}
	for _, role := range roles {
		if id := pick(role, "", ""); id != "opus" {
			t.Errorf("%s starts on %q", role, id)
		}
		if id := pick(role, "fable", ""); id != "fable" {
			t.Errorf("%s: the owner named fable and gets %q", role, id)
		}
	}
	spendClaudeModels(r, "opus")
	for _, role := range roles {
		if id := pick(role, "", "opus"); id != "sonnet" {
			t.Errorf("%s with Opus at its limit starts on %q", role, id)
		}
	}
	spendClaudeModels(r, "opus", "sonnet")
	for _, role := range roles {
		if id, err := s.catalogRoleModel(ctx, settings, role, "claude", "", "", nil); err == nil || !strings.Contains(err.Error(), "fable: used only when you name it") {
			t.Errorf("%s with only Fable left: %q, %v", role, id, err)
		}
	}
}

// A project whose earlier check knows only Fable has Opus checked for the chat.
func TestChatChecksOpusWhereOnlyFableWasChecked(t *testing.T) {
	ctx, _, s, activity := claudeWithFableFirst(t, "fable")
	id, err := s.selectRoleModel(ctx, marshal.DefaultSettings(), "planner", "claude", "", "opus", nil)
	if id == "fable" {
		t.Errorf("the chat starts on fable (%v)", err)
	}
	said := strings.Join(*activity, "\n")
	if !strings.Contains(said, "Re-checked claude opus for planner") || strings.Contains(said, "fable") {
		t.Errorf("checked: %q", said)
	}
}

// Through the real choice of a reviewer and of the final checker.
func TestReviewAndFinalCheckOnClaudeRunOnOpus(t *testing.T) {
	ctx, r, s, activity := claudeWithFableFirst(t, "fable", "opus", "sonnet")
	for _, named := range []string{"", "fable"} {
		want := "opus"
		if named != "" {
			want = named
			if _, err := r.SetClaudeModelPreference(ctx, named, 0); err != nil {
				t.Fatal(err)
			}
		}
		selection := roleSelection{service: s, role: "independent reviewer"}
		var ran []string
		_, _, err := r.routeHandInReview(ctx, s, "claude", "independent reviewer", marshal.Task{PlanTaskID: "fix", Worker: "codex"}, marshal.HandIn{Provider: "codex"}, &selection, func(provider, id string) (marshal.Review, error) {
			ran = append(ran, provider+" "+id)
			return marshal.Review{Verdict: marshal.VerdictAccept}, nil
		})
		if err != nil || !slices.Equal(ran, []string{"claude " + want}) {
			t.Errorf("the owner named %q: the review ran on %q, %v", named, ran, err)
		}
		run := marshal.Run{Settings: marshal.DefaultSettings(), Tasks: []marshal.Task{{PlanTaskID: "fix", Worker: "codex"}}}
		provider, id, _, err := s.independentVerifierModel(ctx, run, nil)
		if err != nil || provider != "claude" || id != want {
			t.Errorf("the owner named %q: the final check ran on %s %q, %v", named, provider, id, err)
		}
	}
	*activity = nil
	s.noteRoleStarted("The final checker", "claude", "opus")
	if !slices.Equal(*activity, []string{"The final checker started on claude opus."}) {
		t.Errorf("activity: %q", *activity)
	}
}

// A worker with the setting "none", or at a limit, does not fall to Fable.
func TestClaudeWorkerNeverTakesFableByItself(t *testing.T) {
	ctx, r, s, _ := claudeWithFableFirst(t, "fable", "opus", "sonnet")
	settings := marshal.DefaultSettings()
	if err := settings.SetWorkerDefaultModel("claude", "none"); err != nil {
		t.Fatal(err)
	}
	start := func(task marshal.Task) (string, error) {
		admission := providerDispatch{choice: s.dispatchWorkerChoice(ctx, settings, task)}
		if admission.choice != nil {
			admission.model = admission.choice.ModelArg
		}
		return s.workerRoleModel(ctx, marshal.Run{}, task, settings, admission)
	}
	for _, mode := range []marshal.WorkerMode{marshal.Native, marshal.Governed} {
		for _, owner := range []string{"", "claude"} {
			id, err := start(marshal.Task{PlanTaskID: "fix", Worker: "claude", OwnerWorker: owner, Mode: mode})
			if err != nil || ownerOnlyModel(id) || id == "" {
				t.Errorf("%s, owner's worker %q: starts on %q, %v", mode, owner, id, err)
			}
		}
	}
	named := marshal.Task{PlanTaskID: "fix", Worker: "claude", OwnerWorker: "claude", Mode: marshal.Native, WorkerChoice: &marshal.WorkerChoice{Provider: "claude", Model: "fable", ModelArg: "fable"}}
	if id, err := start(named); err != nil || id != "fable" {
		t.Errorf("the owner's order names fable and starts on %q, %v", id, err)
	}
	spendClaudeModels(r, "sonnet")
	if id, err := start(marshal.Task{PlanTaskID: "fix", Worker: "claude", Mode: marshal.Native}); err != nil || id != "opus" {
		t.Errorf("with Sonnet at its limit the worker starts on %q, %v", id, err)
	}
}

// A planner's own proposal of Fable is not the owner's word.
func TestPlansFableNeedsTheOwnersWord(t *testing.T) {
	for words, keeps := range map[string]bool{
		"Tidy the reader.": false,
		"Use claude fable for the reader and codex for the rest.": true,
		"Tidy the reader, never use fable.":                       false,
		"Tidy the reader, do not use claude fable.":               false,
	} {
		draft := MarshalDraft{Tasks: []marshal.Task{{PlanTaskID: "reader", Worker: "claude", WorkerChoice: &marshal.WorkerChoice{Provider: "claude", Model: "fable", ModelArg: "fable"}}}}
		keepOwnerOnlyModels(&draft, words)
		if kept := draft.Tasks[0].WorkerChoice != nil; kept != keeps || draft.Tasks[0].HasOwnerWorker() != keeps || (len(draft.workerNotes) == 0) != keeps {
			t.Errorf("%q: kept %v, notes %q", words, kept, draft.workerNotes)
		}
	}
}
