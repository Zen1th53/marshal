package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Zen1th53/marshal/internal/statepath"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
)

func (s *MarshalService) constitutionService() *ConstitutionService {
	return &ConstitutionService{runtime: &Runtime{store: s.Store}, registry: constitution.Default(), now: s.clock}
}

func (s *MarshalService) executionAdmission(ctx context.Context, runID, taskID string, run marshal.Run) error {
	service := s.constitutionService()
	_, found, err := service.SessionVersion(ctx, runID)
	if err != nil {
		return err
	}
	if !found {
		if _, err := service.BindSession(ctx, runID, s.ProjectID, constitution.ModeStandard); err != nil {
			return err
		}
	}
	envelope, state, err := s.gateInputs(ctx, runID, taskID, run, constitution.DomainProjectMutation)
	if err != nil {
		return err
	}
	envelope.Action = "marshal execution admission"
	if taskID == "" && run.ApprovalScopeDigest == "" {
		// Resume also inspects drafts and explains pre-approval pauses. This
		// snapshot is decision evidence, not plan or worker authorization.
		data, err := json.Marshal(run)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		envelope.StateDigest = "sha256:" + hex.EncodeToString(sum[:])
		state.AuthorizedActor = true
	}
	result, err := service.Decide(ctx, DecideRequest{Envelope: envelope, State: state})
	if err != nil {
		return err
	}
	if !result.Permitted() {
		if !uncheckedManualWorkerAdmitted(run, taskID, result) {
			if refusal := providerNotChecked(run, taskID, state, result); refusal != nil {
				return refusal
			}
			return fmt.Errorf("constitutional admission refused: %s (%s)", result.Verdict.Reason, result.Response)
		}
		// The owner is told, with every such build, that the provider runs
		// unchecked, and how to check it if he wants to.
		if note := manualBuildHooksOf(ctx).note; note != nil && !manualBuildNotesHeld(ctx) {
			note(uncheckedManualWorkerNote(run, taskID, state))
		}
	}
	return s.checkGoverningIntegrity(ctx, runID, run)
}

// uncheckedManualWorkerAdmitted lets a default-edition Manual build start
// with a worker provider MARSHAL has not checked, exactly as the owner could
// run that provider's CLI directly: the reduced mode is recorded with the
// decision, and no check (a model call the owner never asked for) runs
// first. Only that one finding is waived, only for a native task of a
// standalone Manual run; any other finding still refuses.
func uncheckedManualWorkerAdmitted(run marshal.Run, taskID string, result DecideResult) bool {
	if taskID == "" || !standaloneManualRun(run) || result.Verdict.Outcome != constitution.OutcomeDegrade || len(result.Verdict.Findings) == 0 {
		return false
	}
	if i := taskIndex(run, taskID); i < 0 || run.Tasks[i].Mode != marshal.Native {
		return false
	}
	for _, f := range result.Verdict.Findings {
		if f.Invariant != constitution.InvNativeConfigSubordinate || f.Outcome != constitution.OutcomeDegrade {
			return false
		}
	}
	return true
}

// uncheckedManualWorkerNote is the owner's notice for a build admitted by
// uncheckedManualWorkerAdmitted: which provider runs unchecked, and how to
// check it. No check runs unless the owner asks for one.
//
// The provider named is the one the build is about to launch: the task's
// worker in the run admission judges after the provider admission of that
// dispatch (limits, sign-in, a move of an unpinned task) has passed. The
// pass before that admission gives no notice (holdManualBuildNotes), so the
// notice never names a provider that the same dispatch then refuses or
// moves away from. (It once said "claude" for a task the owner had
// reassigned to agy: the provider admission had read agy's spent Claude and
// GPT group as "agy is out of limit" and moved the task to claude, and the
// pass after the move named the new worker, which was not checked either.
// An owner's choice is no longer moved, and the notice says whose choice
// the provider is.) It promises nothing about what follows: a later step
// can still refuse the build and says so itself. /marshal reassign is
// offered only for a task it applies to.
func uncheckedManualWorkerNote(run marshal.Run, taskID string, state constitution.RuntimeState) string {
	provider, chosen, other := "its worker provider", "", ""
	if i := taskIndex(run, taskID); i >= 0 && run.Tasks[i].Worker != "" {
		provider = providerHealthKey(run.Tasks[i].Worker)
		if ownerChoseWorker(run.Tasks[i]) {
			chosen = " (the provider you gave this task)"
		}
		if ownerCanReassign(run.Tasks[i]) {
			other = fmt.Sprintf(" To build with another provider instead, type /marshal reassign %s <provider>.", taskID)
		}
	}
	what := "has not been checked by MARSHAL"
	if state.HarnessGovernance == constitution.GovernanceDegraded {
		what = "was checked for another version or its check expired"
	}
	return fmt.Sprintf("%s builds with %s%s, which %s: it runs as its own CLI would (reduced mode). MARSHAL checks a provider by itself when a plan first uses it; to check %s now, type /provider check %s.%s", taskID, provider, chosen, what, provider, provider, other)
}

type manualBuildNotesHeldKey struct{}

// holdManualBuildNotes makes an admission pass keep its notices to itself:
// it still refuses, but the owner is told nothing by it.
func holdManualBuildNotes(ctx context.Context) context.Context {
	return context.WithValue(ctx, manualBuildNotesHeldKey{}, true)
}

func manualBuildNotesHeld(ctx context.Context) bool {
	held, _ := ctx.Value(manualBuildNotesHeldKey{}).(bool)
	return held
}

// providerNotChecked names the provider whose unchecked harness is why
// admission refused, so the owner sees what to check rather than the
// reduced-mode verdict's empty reason code. nil for any other refusal.
func providerNotChecked(run marshal.Run, taskID string, state constitution.RuntimeState, result DecideResult) error {
	if taskID == "" || result.Verdict.Outcome != constitution.OutcomeDegrade {
		return nil
	}
	if state.HarnessGovernance != constitution.GovernanceUnverified && state.HarnessGovernance != constitution.GovernanceDegraded {
		return nil
	}
	i := taskIndex(run, taskID)
	if i < 0 || run.Tasks[i].Worker == "" {
		return nil
	}
	provider := run.Tasks[i].Worker
	if provider == "claude-code" {
		provider = "claude"
	}
	return &ProviderNotCheckedError{Provider: provider, Stale: state.HarnessGovernance == constitution.GovernanceDegraded}
}

// ReservedMergePurpose binds one popup decision to the accepted commit and run revision.
func ReservedMergePurpose(taskID, result string, revision int64) string {
	return fmt.Sprintf("reserved:%s:%s:%d", taskID, result, revision)
}

func (s *MarshalService) approveReservedMerge(ctx context.Context, runID, taskID string, run marshal.Run, revision int64) error {
	t := run.Tasks[taskIndex(run, taskID)]
	if t.Mode != marshal.Governed {
		return nil
	}
	// Inspect the actual commit, including both sides of renames, rather than claims.
	changed, err := gitMarshal(ctx, s.Repository, "diff", "--name-only", "--no-renames", "-z", t.BaseCommit, t.ResultCommit)
	if err != nil {
		return err
	}
	var reserved []string
	for _, name := range strings.Split(changed, "\x00") {
		if name != "" && marshal.ReservedPath(name) {
			reserved = append(reserved, name)
		}
	}
	if len(reserved) == 0 {
		return nil
	}
	if s.ApprovalActor != nil {
		if actor, err := s.ApprovalActor(ctx, runID, ReservedMergePurpose(taskID, t.ResultCommit, revision)); err == nil && actor != "" {
			return nil
		}
	}
	if s.ReservedMergeRequest != nil {
		s.ReservedMergeRequest(ctx, runID, taskID, revision, t.ResultCommit, reserved)
	}
	return errors.New("reserved governance changes require explicit owner approval on the card")
}

// Operational records under .marshal change during normal work. Only governing
// configuration and instructions there belong in the integrity baseline.
func governingFile(name string) bool {
	if !marshal.ReservedPath(name) {
		return false
	}
	if statepath.Reserved(name) {
		if name == statepath.DirName+"/briefing" || strings.HasPrefix(name, statepath.DirName+"/briefing/") {
			return false
		}
		lower := strings.ToLower(name)
		return strings.Contains(lower, "policy") || strings.Contains(lower, "constitution") || strings.Contains(lower, "config") || strings.HasSuffix(lower, "instructions.md") || strings.HasSuffix(lower, "agents.md") || strings.HasSuffix(lower, "claude.md")
	}
	return true
}

func governingDigest(root string) (string, error) {
	var names []string
	err := filepath.WalkDir(root, func(full string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, full)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if entry.IsDir() {
			// .claude/worktrees holds whole checkouts made by agents; their
			// files govern those checkouts, not this one.
			if entry.Name() == ".git" || entry.Name() == "node_modules" || rel == ".claude/worktrees" || rel == statepath.OtherDirName || rel == statepath.DirName+"/worktrees" || rel == statepath.DirName+"/branches" || rel == statepath.DirName+"/artifacts" || rel == statepath.DirName+"/logs" || rel == statepath.DirName+"/checkpoints" || rel == statepath.DirName+"/proposals" || rel == statepath.DirName+"/inbox" || rel == statepath.DirName+"/briefing" || strings.HasPrefix(rel, statepath.DirName+"/briefing/") {
				return filepath.SkipDir
			}
			return nil
		}
		if governingFile(rel) {
			names = append(names, rel)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	sort.Strings(names)
	h := sha256.New()
	for _, name := range names {
		info, err := os.Lstat(filepath.Join(root, name))
		if err != nil {
			return "", err
		}
		var data []byte
		if info.Mode()&os.ModeSymlink != 0 {
			target, err := os.Readlink(filepath.Join(root, name))
			if err != nil {
				return "", err
			}
			resolved, err := os.Stat(filepath.Join(root, name))
			if err != nil {
				return "", err
			}
			if !resolved.Mode().IsRegular() {
				return "", fmt.Errorf("governing symlink target is not a regular file: %s", name)
			}
			content, err := os.ReadFile(filepath.Join(root, name))
			if err != nil {
				return "", err
			}
			data = append([]byte(target+"\x00"), content...)
		} else {
			if !info.Mode().IsRegular() {
				return "", fmt.Errorf("governing path is not a regular file: %s", name)
			}
			data, err = os.ReadFile(filepath.Join(root, name))
			if err != nil {
				return "", err
			}
		}
		sum := sha256.Sum256(data)
		fmt.Fprintf(h, "%s\x00%s\x00%x\x00", name, info.Mode().String(), sum)
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}

func (s *MarshalService) checkGoverningIntegrity(ctx context.Context, runID string, run marshal.Run) error {
	if run.GoverningDigest == "" {
		return nil
	} // Runs created before the baseline existed.
	if standaloneManualRun(run) {
		// Default-edition Manual: the owner (and the free chat on his plain
		// orders) edits instruction, CI and policy files as with the
		// provider's own CLI, so no baseline stops a build, merge or close,
		// and the integrity monitor raises no alert for such a run. Auto and
		// the governed edition keep the check.
		return nil
	}
	digest, err := governingDigest(s.Repository)
	if err == nil && digest == run.GoverningDigest {
		return nil
	}
	if recordErr := s.record(ctx, runID, "", events.EventTypeMarshalEscalated, map[string]any{"reason": "governing files changed unexpectedly; inspect policy, CI and instruction files before continuing", "expected_digest": run.GoverningDigest, "observed_digest": digest}); recordErr != nil {
		return recordErr
	}
	return errors.New("governing files changed unexpectedly; inspect policy, CI and instruction files before continuing")
}

func (s *MarshalService) recordConstitutionalVerdict(ctx context.Context, envelope constitution.Envelope, verdict constitution.Verdict) error {
	violations := constitution.ViolationsFrom(verdict, envelope, s.clock())
	result := DecideResult{Verdict: verdict, Violations: violations}
	if response, ok := constitution.MostSevereResponse(violations); ok {
		result.Response = response
	}
	return s.constitutionService().record(ctx, envelope, result)
}

// CheckGoverningIntegrity lets the active runtime monitor report tampering even
// while no worker is being dispatched. Closed and unapproved runs have no active baseline.
func (s *MarshalService) CheckGoverningIntegrity(ctx context.Context, runID string) error {
	run, _, err := s.load(ctx, runID)
	if err != nil {
		return err
	}
	if run.State == marshal.Closed || run.State == marshal.Drafting {
		return nil
	}
	return s.checkGoverningIntegrity(ctx, runID, run)
}
