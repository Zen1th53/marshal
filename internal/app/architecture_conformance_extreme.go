//go:build !governed

package app

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/Zen1th53/marshal/internal/projectcontext"

	"github.com/Zen1th53/marshal/internal/archconform"
	aw "github.com/Zen1th53/marshal/internal/architectureworkspace"
	"github.com/Zen1th53/marshal/internal/archtree"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// architectureFindingLimit bounds the return reason.
const architectureFindingLimit = 8

func (s *MarshalService) hasMandatoryArchitectureObligation(ctx context.Context, run marshal.Run) bool {
	if run.PlanID == "" || run.PlanVersion < 1 {
		return false
	}
	if s == nil || s.Store == nil {
		return true
	}
	p, err := s.Store.GetPlan(ctx, run.PlanID, run.PlanVersion)
	if err != nil {
		return true
	}
	return p.RequiredProjectContract != nil || p.DefersArchitecture()
}

func (s *MarshalService) architectureHandInForRunEdition(ctx context.Context, run marshal.Run, t marshal.Task, h marshal.HandIn) (conformanceOutcome, error) {
	mode, mandatory := s.EffectiveConformancePolicy(ctx, run)
	if mode == marshal.ConformanceOff {
		return conformanceOutcome{Policy: marshal.ConformanceOff, Omitted: true}, nil
	}
	// Manual mode stays as free as the provider's own CLI: drift is
	// recorded and flagged on the Web Board, never returned.
	manual := architectureRecordOnly(run)
	advisory := manual || s.defersArchitecture(ctx, run) || mode == marshal.ConformanceWarn
	check, err := s.architectureHandInCheck(ctx, t, h, manual)
	if err != nil {
		if advisory {
			return conformanceOutcome{Policy: marshal.ConformanceWarn, Findings: []string{err.Error()}, RecordOnly: manual}, nil
		}
		return conformanceOutcome{Policy: marshal.ConformanceEnforce, Mandatory: mandatory}, err
	}
	if advisory {
		return conformanceOutcome{Policy: marshal.ConformanceWarn, Findings: blockingTexts(check.Blocking), RecordOnly: manual, NoArchitecture: check.NoArchitecture}, nil
	}
	if len(check.Blocking) == 0 {
		return conformanceOutcome{Policy: mode, Mandatory: mandatory, NoArchitecture: check.NoArchitecture}, nil
	}
	return conformanceOutcome{Policy: marshal.ConformanceEnforce, Findings: blockingTexts(check.Blocking), Mandatory: mandatory}, formatArchitectureConformanceError(check.Blocking)
}

// architectureBlock is one finding that returns a hand-in: its sentence and
// its kind (a finding kind such as unowned, outside_task or
// undeclared_dependency, or emptied_part, undecided or hint).
type architectureBlock struct{ text, kind string }

func blockingTexts(blocking []architectureBlock) []string {
	out := make([]string, len(blocking))
	for i, b := range blocking {
		out[i] = b.text
	}
	return out
}

// formatArchitectureConformanceError is the return reason of the
// architecture check: every use or file that is not allowed, by name, then
// what the worker can do about each kind. A use the architecture has no
// link for cannot be fixed by writing the code another way, and the reason
// says so: handing the same use in again only spends the task's returns.
func formatArchitectureConformanceError(blocking []architectureBlock) error {
	shown := limitArchitectureText(blockingTexts(blocking))
	kinds := map[string]bool{}
	for _, b := range blocking {
		kinds[b.kind] = true
	}
	var next []string
	if kinds["emptied_part"] || kinds["undecided"] {
		next = append(next, "Change the code to fit the architecture.")
	}
	if kinds["undeclared_dependency"] {
		next = append(next, architectureMissingLinkAdvice)
	}
	if kinds["outside_task"] {
		next = append(next, "A file outside this task's parts is not this task's to change: undo that change, or say in the hand-in why the task cannot be done without it.")
	}
	next = append(next, "Only the Marshal can change the architecture: it submits a revised architecture, and a new part or link waits for the owner's Accept.")
	return errors.New(architectureMismatch + strings.Join(shown, "; ") + architectureWhatNext + strings.Join(next, " "))
}

// architectureHandInResult is one hand-in's check.
type architectureHandInResult struct {
	NoArchitecture bool
	Blocking       []architectureBlock
}

// architectureHandInCheck checks the files a hand-in changed against the
// accepted project contract: a task writes only inside its parts (and the
// parts inside them), a task that names no part writes no part's files, code
// uses another part only through a declared dependency, newly added source
// held to the ownership rule has an owning part, and no part is left without
// a file. With no accepted contract there is nothing to check; a contract or
// code that cannot be read is an error, never a pass.
func (s *MarshalService) architectureHandInCheck(ctx context.Context, t marshal.Task, h marshal.HandIn, manual bool) (architectureHandInResult, error) {
	var out architectureHandInResult
	accepted, err := s.runtime.store.ReadAcceptedProjectContract(ctx, s.runtime.ProjectContractBinding())
	if errors.Is(err, projectcontext.ErrReviewPending) {
		out.NoArchitecture = true
		return out, nil
	}
	if err != nil {
		return out, fmt.Errorf("architecture: the accepted architecture cannot be read, so the hand-in cannot be checked: %w", err)
	}
	if h.ResultCommit == "" || len(h.FilesTouched) == 0 {
		return out, nil
	}
	m := archconform.NewMap(accepted.Contract)
	parts := taskArchitectureParts(m, t)
	// A compiled architecture is checked under the exact rules, in one
	// snapshot of the handed-in commit.
	scope := archconform.LegacyScope()
	var snap *archconform.Snapshot
	if m.Exact() {
		if snap, err = architectureSnapshot(ctx, s.Repository, h.ResultCommit); err != nil {
			return out, fmt.Errorf("architecture: cannot read the handed-in code: %w", err)
		}
		scope = snap.Scope()
	}
	base := t.BaseCommit
	if base == "" {
		base = h.BaseCommit
	}
	changes := architectureChanges{status: map[string]string{}}
	if base != "" {
		if changes, err = architectureChangedFiles(ctx, s.Repository, base, h.ResultCommit); err != nil {
			return out, err
		}
	}
	touched := make([]string, 0, len(h.FilesTouched))
	for _, f := range h.FilesTouched {
		touched = append(touched, architecturePath(gitUnquotePath(f)))
	}
	code := architectureCodeFiles(touched)
	// Go imports resolve by every go.mod at the handed-in commit, read only
	// when a handed-in file is Go.
	modules := archconform.GoModules{}
	if snap == nil && len(architectureGoFiles(code)) > 0 {
		if _, modules, err = architectureCommitModules(ctx, s.Repository, h.ResultCommit); err != nil {
			return out, fmt.Errorf("architecture: cannot read the handed-in code: %w", err)
		}
	}
	// A task that names no part, and whose files belong to none, may still
	// write files no part owns (documentation, tooling); it no longer writes
	// any part's files unchecked.
	limit := parts
	if limit == nil && len(accepted.Contract.Components) > 0 {
		limit = []string{}
	}
	var findings, unknowns []archconform.Finding
	if snap != nil {
		findings, unknowns, err = archconform.CheckChanged(m, snap, touched, limit)
	} else {
		findings, unknowns, err = architectureCheckFiles(ctx, s.Repository, m, h.ResultCommit, touched, limit, modules)
	}
	if err != nil {
		return out, fmt.Errorf("architecture: cannot read the handed-in code: %w", err)
	}
	var emptied []string
	deleted := changes.sorted("D")
	switch {
	case snap != nil && base != "" && changes.altersResolution(nil, snap):
		before, err := architectureSnapshot(ctx, s.Repository, base)
		if err != nil {
			return out, fmt.Errorf("architecture: cannot read the base of the handed-in code: %w", err)
		}
		emptied = m.EmptiedParts(before, snap, deleted)
	case snap == nil && len(deleted) > 0:
		if emptied, err = architectureEmptiedParts(ctx, s.Repository, accepted.Contract, m, h.ResultCommit, deleted); err != nil {
			return out, err
		}
	}
	// A legacy architecture declares no dependency at all: a use of another
	// part the task did not add stays a recorded finding, so legacy code does
	// not return every task that touches it; a use the task adds blocks.
	var introduced map[string]bool
	if m.Legacy() && base != "" {
		before := modules
		if changes.changedGoMod() {
			if _, before, err = architectureCommitModules(ctx, s.Repository, base); err != nil {
				return out, fmt.Errorf("architecture: cannot read the handed-in code: %w", err)
			}
		}
		added, _, err := architectureIntroducedUses(ctx, s.Repository, m, base, h.ResultCommit, code, before, modules)
		if err != nil {
			return out, fmt.Errorf("architecture: cannot read the handed-in code: %w", err)
		}
		introduced = map[string]bool{}
		for _, f := range added {
			introduced[f.File+"\x00"+f.Part+"\x00"+f.Uses] = true
		}
	}
	undeclared := false
	var drift []archconform.Finding
	for _, f := range findings {
		if f.Kind == "undeclared_dependency" && introduced != nil && !introduced[f.File+"\x00"+f.Part+"\x00"+f.Uses] {
			continue
		}
		switch {
		case f.Kind == "unowned" && changes.status[f.File] == "A" && scope.InScope(f.File):
			out.Blocking = append(out.Blocking, architectureBlock{f.String() + "; place it inside a declared owning part, or ask the Marshal to revise the architecture", f.Kind})
			drift = append(drift, f)
		case f.Kind == "outside_task" && len(limit) == 0:
			// A task's own scope, not the architecture: never Manual drift.
			out.Blocking = append(out.Blocking, architectureBlock{fmt.Sprintf("%s belongs to part %s, but this task names no part of the architecture; name the part in the plan, or ask the Marshal to revise the architecture", f.File, f.Part), f.Kind})
		case f.Kind == "outside_task":
			out.Blocking = append(out.Blocking, architectureBlock{f.String(), f.Kind})
		case f.Kind == archconform.KindInvalidHierarchy:
			out.Blocking = append(out.Blocking, architectureBlock{f.String(), f.Kind})
			drift = append(drift, f)
		case f.Kind == "undeclared_dependency":
			out.Blocking = append(out.Blocking, architectureBlock{f.String(), f.Kind})
			drift = append(drift, f)
			undeclared = true
		}
	}
	for _, part := range emptied {
		out.Blocking = append(out.Blocking, architectureBlock{architectureEmptiedText(part), "emptied_part"})
	}
	// A handed-in file whose imports cannot be decided is never a pass: what
	// it uses is unknown. It is not drift, so Manual only records it.
	for _, text := range architectureUndecidedText(unknowns, scope) {
		out.Blocking = append(out.Blocking, architectureBlock{text, "undecided"})
	}
	if undeclared && m.Legacy() {
		out.Blocking = append(out.Blocking, architectureBlock{architectureLegacyHint, "hint"})
	}
	// Every finding is kept for the Board; a Manual run's drift is also
	// flagged as Manual drift until the owner closes it.
	delivery := aw.StableID("hand-in", t.PlanTaskID+"\x00"+h.ResultCommit)
	observations := aw.WithProvenance(aw.Conformance(findings), aw.Provenance{Delivery: delivery, Commit: h.ResultCommit, Task: t.PlanTaskID})
	if _, err := s.runtime.store.ObserveArchitectureWorkspace(ctx, s.runtime.ProjectID(), accepted.Contract, observations); err != nil && !manual {
		return out, err
	}
	if manual {
		for _, part := range emptied {
			drift = append(drift, archconform.Finding{Kind: "emptied_part", Part: part})
		}
		_ = s.runtime.recordArchitectureDrift(ctx, drift, t.PlanTaskID, h.ResultCommit, "hand-in", true)
	} else if len(emptied) > 0 {
		emptiedFindings := make([]archconform.Finding, 0, len(emptied))
		for _, part := range emptied {
			emptiedFindings = append(emptiedFindings, archconform.Finding{Kind: "emptied_part", Part: part})
		}
		if err := s.runtime.recordArchitectureDrift(ctx, emptiedFindings, t.PlanTaskID, h.ResultCommit, "hand-in", false); err != nil {
			return out, err
		}
	}
	return out, nil
}

// gitUnquotePath reads Git's quoted form of a path ("a/m\\303\\263dulo.py",
// C-style with octal escapes), which a hand-in recorded before the driver
// listed its files with -z may carry for a name with non-ASCII bytes. Any
// other name is returned as it is.
func gitUnquotePath(p string) string {
	if len(p) < 2 || p[0] != '"' || p[len(p)-1] != '"' {
		return p
	}
	if unquoted, err := strconv.Unquote(p); err == nil {
		return unquoted
	}
	return p
}

// taskArchitectureParts are the parts a task builds: its declared
// components, else the parts owning its file scope; nil when neither names
// a part (the task is then not limited by part).
func taskArchitectureParts(m *archconform.Map, t marshal.Task) []string {
	if len(t.Components) > 0 {
		return t.Components
	}
	seen := map[string]bool{}
	var parts []string
	for _, f := range t.Files {
		// A file several parts name is every one of theirs.
		for _, owner := range m.Owners(f) {
			if !seen[owner] {
				seen[owner] = true
				parts = append(parts, owner)
			}
		}
	}
	return parts
}

// ArchitectureConformance is how a whole commit compares with the accepted
// architecture. Status is decided over every file before any display cap:
// Findings, Unknown and UnownedSample are capped for display only, with the
// rest counted.
type ArchitectureConformance struct {
	Commit               string                `json:"commit"`
	Contract             string                `json:"contract"`
	Status               archconform.Status    `json:"status"`
	DeclaresDependencies bool                  `json:"declares_dependencies"`
	EnforcesDependencies bool                  `json:"enforces_dependencies"`
	Findings             []archconform.Finding `json:"findings"`
	MoreFindings         int                   `json:"more_findings,omitempty"`
	Failures             int                   `json:"failures"`
	Unknown              []archconform.Finding `json:"unknown,omitempty"`
	UnknownCounts        map[string]int        `json:"unknown_counts,omitempty"`
	MoreUnknown          int                   `json:"more_unknown,omitempty"`
	UnimplementedParts   []string              `json:"unimplemented_parts"`
	UnownedFiles         int                   `json:"unowned_files"`
	UnownedSample        []string              `json:"unowned_sample,omitempty"`
	InScopeFiles         int                   `json:"in_scope_files"`
	CheckedFiles         int                   `json:"checked_files"`
	// Truncated is kept for readers of older reports; the check no longer
	// stops early, so it is always false.
	Truncated bool `json:"truncated,omitempty"`
	// Legacy is set for an architecture accepted without the compiled mark:
	// it is checked under the rules it was accepted with.
	Legacy bool `json:"legacy,omitempty"`
	// Grouping says how coarse the grouping is (exact check only);
	// StructureOnly that no part is described yet.
	Grouping      *archconform.Grouping `json:"grouping,omitempty"`
	StructureOnly bool                  `json:"structure_only,omitempty"`
	// Sync are accepted statements the code no longer needs, such as a
	// dependency no import uses: out of date, never a failure. SyncCount
	// counts all of them; Sync shows the first.
	Sync      []archconform.Finding `json:"sync,omitempty"`
	SyncCount int                   `json:"sync_count,omitempty"`
	// FailureCounts counts every failed rule by kind, before any display
	// cap; NewUses counts the pairs of parts behind the undeclared uses.
	FailureCounts map[string]int `json:"failure_counts,omitempty"`
	NewUses       int            `json:"new_uses,omitempty"`
	// Omitted says, in one line, what the tool answer left out to fit its
	// size: the counts above stay whole, the lists are cut.
	Omitted string `json:"omitted,omitempty"`
}

const (
	conformanceFindingLimit = 30
	conformanceByteLimit    = archtree.ByteLimit
)

// ArchitectureConformance checks every tracked file at a commit: parts with
// no file at all, files that belong to no part, and code that uses another
// part without a declared dependency. It reads Git objects only.
func (r *Runtime) ArchitectureConformance(ctx context.Context, commit string) (ArchitectureConformance, error) {
	if r == nil || r.store == nil {
		return ArchitectureConformance{}, errors.New("no project runtime")
	}
	accepted, err := r.store.ReadAcceptedProjectContract(ctx, r.ProjectContractBinding())
	if err != nil {
		return ArchitectureConformance{}, errors.New("no accepted architecture to check against")
	}
	return r.checkArchitectureConformance(ctx, accepted.Contract, commit)
}

// ArchitectureCheck is the whole-tree check of a commit against the accepted
// architecture, with nothing capped. With no accepted architecture the
// report is UNCHECKED.
func (r *Runtime) ArchitectureCheck(ctx context.Context, commit string) (archconform.Report, error) {
	if r == nil || r.store == nil {
		return archconform.Report{}, errors.New("no project runtime")
	}
	accepted, err := r.store.ReadAcceptedProjectContract(ctx, r.ProjectContractBinding())
	if err != nil {
		reason := "no accepted architecture"
		if !errors.Is(err, projectcontext.ErrReviewPending) {
			reason += ": " + err.Error()
		}
		return archconform.Report{Status: archconform.Unchecked, Reason: reason}, nil
	}
	return r.architectureReport(ctx, accepted.Contract, commit)
}

func (r *Runtime) architectureReport(ctx context.Context, contract projectcontext.Contract, commit string) (archconform.Report, error) {
	if commit == "" {
		commit = "HEAD"
	}
	if !commitArgument.MatchString(commit) || strings.Contains(commit, "..") {
		return archconform.Report{}, errors.New("commit must be a commit id, branch, tag or HEAD expression")
	}
	root := r.ProjectRoot()
	sha, err := gitMarshal(ctx, root, "rev-parse", "--verify", "--end-of-options", commit+"^{commit}")
	if err != nil {
		return archconform.Report{}, errors.New("no such commit in this repository")
	}
	// The same commit under the same contract always checks the same, so a
	// Board request on an unchanged HEAD reads nothing again.
	// A draft that does not canonicalise is checked, just not kept.
	key := ""
	if digest, err := contract.CanonicalDigest(); err == nil {
		key = sha + "\x00" + digest
	}
	if report, ok := r.architectureReports.get(key); key != "" && ok {
		return report, nil
	}
	// One listing of the commit, with every path's mode, serves both rule
	// sets: a compiled contract is checked under the exact rules, any other
	// under the rules it was accepted with.
	tree, err := archtree.Commit(ctx, root, sha)
	if err != nil {
		return archconform.Report{}, err
	}
	report, err := archconform.CheckTree(contract, tree)
	if err != nil {
		return report, err
	}
	if key != "" {
		r.architectureReports.put(key, report)
	}
	return report, nil
}

func (r *Runtime) checkArchitectureConformance(ctx context.Context, contract projectcontext.Contract, commit string) (ArchitectureConformance, error) {
	report, err := r.architectureReport(ctx, contract, commit)
	if err != nil {
		return ArchitectureConformance{}, err
	}
	m := archconform.NewMap(contract)
	out := ArchitectureConformance{Commit: report.Commit, Contract: report.Contract, Status: report.Status,
		DeclaresDependencies: m.DeclaresDependencies(), EnforcesDependencies: m.EnforcesDependencies(),
		Findings: []archconform.Finding{}, Failures: report.Failures(), UnknownCounts: report.UnknownCounts,
		UnimplementedParts: report.UnimplementedParts, InScopeFiles: report.InScope, CheckedFiles: report.Checked, Legacy: report.Legacy,
		Grouping: report.Grouping, StructureOnly: archconform.StructureOnly(contract), SyncCount: len(report.Sync)}
	out.Sync = report.Sync[:min(len(report.Sync), conformanceFindingLimit)]
	// Dependency findings keep their place in Findings; for a legacy
	// contract they are shown as before but decide nothing.
	shown := append([]archconform.Finding(nil), report.Edges...)
	for _, f := range report.Findings {
		if f.Kind != archconform.KindUndeclaredDependency && f.Kind != archconform.KindUnowned {
			shown = append(shown, f)
		}
	}
	pairs := map[archconform.Pair]bool{}
	for _, f := range report.Findings {
		if out.FailureCounts == nil {
			out.FailureCounts = map[string]int{}
		}
		out.FailureCounts[f.Kind]++
		if f.Kind == archconform.KindUndeclaredDependency {
			pairs[archconform.Pair{From: f.Part, To: f.Uses}] = true
		}
	}
	out.NewUses = len(pairs)
	for _, f := range shown {
		if len(out.Findings) == conformanceFindingLimit {
			out.MoreFindings++
			continue
		}
		out.Findings = append(out.Findings, f)
	}
	for _, f := range report.Unknown {
		if f.Kind == archconform.KindUndeclaredDependency {
			continue // shown in Findings
		}
		if len(out.Unknown) == conformanceFindingLimit {
			out.MoreUnknown++
			continue
		}
		out.Unknown = append(out.Unknown, f)
	}
	for _, f := range report.Findings {
		if f.Kind == archconform.KindUnowned {
			out.UnownedFiles++
			if len(out.UnownedSample) < 12 {
				out.UnownedSample = append(out.UnownedSample, f.File)
			}
		}
	}
	out.UnownedFiles += report.UnownedOther
	for _, f := range report.UnownedOtherSample {
		if len(out.UnownedSample) < 12 {
			out.UnownedSample = append(out.UnownedSample, f)
		}
	}
	return out, nil
}
