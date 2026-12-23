package app

import (
	"regexp"
	"strings"

	"github.com/Zen1th53/marshal/internal/adapter/providers"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// ownerOnlyModel reports a model that Marshal never takes by itself, neither as
// the first of a provider's list nor when another one is at its limit. Claude
// Code lists its dearest family, Fable, first. The owner's own word is needed:
// a setting, /model select, /marshal model, an order or a goal that names it.
func ownerOnlyModel(id string) bool {
	id = strings.ToLower(id[strings.LastIndex(id, "/")+1:])
	return id == "fable" || strings.HasPrefix(id, "claude-fable-")
}

// roleDefaultModel is the model of a role on Claude when nothing names one:
// Opus for the Marshal's chat, the reviews and the final check, for a worker
// the built-in default that Settings shows. "" where the provider reports a
// default of its own.
func roleDefaultModel(role, provider string, catalog providers.Catalog) string {
	if provider != "claude" {
		return ""
	}
	if role != "builder" {
		return "opus"
	}
	if choice := listedDefaultWorkerChoice(marshal.DefaultSettings(), provider, catalog); choice != nil {
		return choice.ModelArg
	}
	return ""
}

var ownerOnlyWord = regexp.MustCompile(`(?i)\bfable\b`)

// keepOwnerOnlyModels looks at the models a planner proposed. One that only the
// owner can choose stays where his words name it, as his choice for the task;
// otherwise the task runs on the default of its worker.
func keepOwnerOnlyModels(draft *MarshalDraft, words ...string) {
	named := false
	for _, text := range words {
		for _, at := range ownerOnlyWord.FindAllStringIndex(text, -1) {
			named = named || !goalWorkerExcluded.MatchString(strings.TrimSuffix(strings.ToLower(text[:at[0]]), "claude "))
		}
	}
	for i := range draft.Tasks {
		t := &draft.Tasks[i]
		c := t.WorkerChoiceFor(t.Worker)
		if c == nil || c.ByDefault || t.HasOwnerWorker() || !ownerOnlyModel(c.ModelArg) {
			continue
		}
		if named {
			t.OwnerWorker = t.Worker
			continue
		}
		draft.workerNotes = append(draft.workerNotes, t.PlanTaskID+": the plan proposed "+c.ModelArg+", which runs only when you name it. The default model of "+t.Worker+" is used.")
		t.WorkerChoice = nil
	}
}

// noteRoleStarted says in Activity which engine and model a review or the final
// check runs on.
func (s *MarshalService) noteRoleStarted(who, provider, id string) {
	if s.RecordActivity != nil {
		s.RecordActivity(who + " started on " + marshal.WorkerWords(provider, id, "") + ".")
	}
}
