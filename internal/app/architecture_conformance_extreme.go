//go:build !governed

package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/Zen1th53/marshal/internal/hostgit"
	"github.com/Zen1th53/marshal/internal/projectcontext"

	"github.com/Zen1th53/marshal/internal/archconform"
	aw "github.com/Zen1th53/marshal/internal/architectureworkspace"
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
	return p.RequiredProjectContract != nil
}

func (s *MarshalService) architectureHandInForRunEdition(ctx context.Context, run marshal.Run, t marshal.Task, h marshal.HandIn) (conformanceOutcome, error) {
	mode, mandatory := s.EffectiveConformancePolicy(ctx, run)
	if mode == marshal.ConformanceOff {
		return conformanceOutcome{Policy: marshal.ConformanceOff, Omitted: true}, nil
	}
	// Manual mode stays as free as the provider's own CLI: drift is
	// recorded and flagged on the Web Board, never returned.
	manual := architectureRecordOnly(run)
	check, err := s.architectureHandInCheck(ctx, t, h, manual)
	if err != nil {
		if manual || mode == marshal.ConformanceWarn {
			return conformanceOutcome{Policy: marshal.ConformanceWarn, Findings: []string{err.Error()}, RecordOnly: manual}, nil
		}
		return conformanceOutcome{Policy: marshal.ConformanceEnforce, Mandatory: mandatory}, err
	}
	if manual || mode == marshal.ConformanceWarn {
		return conformanceOutcome{Policy: marshal.ConformanceWarn, Findings: check.Blocking, RecordOnly: manual, NoArchitecture: check.NoArchitecture}, nil
	}
	if len(check.Blocking) == 0 {
		return conformanceOutcome{Policy: mode, Mandatory: mandatory, NoArchitecture: check.NoArchitecture}, nil
	}
	return conformanceOutcome{Policy: marshal.ConformanceEnforce, Findings: check.Blocking, Mandatory: mandatory}, formatArchitectureConformanceError(check.Blocking)
}

func formatArchitectureConformanceError(blocking []string) error {
	return errors.New("architecture: the code does not match the accepted architecture: " + strings.Join(limitArchitectureText(blocking), "; ") +
		". Change the code to fit the architecture; if the architecture itself must change, the Marshal submits a revised project contract and a new part or dependency waits for the owner's Accept in the browser")
}

// architectureHandInEdition checks the files a hand-in changed against the
// accepted project contract: a task writes only inside its parts (and the
// parts inside them), a task that names no part writes no part's files, code
// uses another part only through a declared dependency, a newly added
// production source file has an owning part, and no part is left without a
// file. With no accepted contract there is nothing to check; a contract or
// code that cannot be read is an error, never a pass.
func (s *MarshalService) architectureHandInEdition(ctx context.Context, t marshal.Task, h marshal.HandIn) error {
	check, err := s.architectureHandInCheck(ctx, t, h, false)
	if err != nil {
		return err
	}
	if len(check.Blocking) == 0 {
		return nil
	}
	return formatArchitectureConformanceError(check.Blocking)
}

// architectureHandInResult is one hand-in's check.
type architectureHandInResult struct {
	NoArchitecture bool
	Blocking       []string
}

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
	touched := make([]string, 0, len(h.FilesTouched))
	for _, f := range h.FilesTouched {
		touched = append(touched, architecturePath(f))
	}
	sources, err := commitSources(ctx, s.Repository, h.ResultCommit, append([]string{"go.mod"}, architectureCodeFiles(touched)...))
	if err != nil {
		return out, fmt.Errorf("architecture: cannot read the handed-in code: %w", err)
	}
	read := func(p string) (string, bool) { text, ok := sources[p]; return text, ok }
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
	// A task that names no part, and whose files belong to none, may still
	// write files no part owns (documentation, tooling); it no longer writes
	// any part's files unchecked.
	limit := parts
	if limit == nil && len(accepted.Contract.Components) > 0 {
		limit = []string{}
	}
	findings, unknowns := archconform.CheckFiles(m, touched, limit, architectureGoModules(sources["go.mod"]), read)
	var emptied []string
	if base != "" && len(changes.sorted("D")) > 0 {
		if emptied, err = architectureEmptiedParts(ctx, s.Repository, accepted.Contract, m, base, h.ResultCommit); err != nil {
			return out, err
		}
	}
	// A legacy architecture declares no dependency at all: a use of another
	// part the task did not add stays a recorded finding, so legacy code does
	// not return every task that touches it; a use the task adds blocks.
	var introduced map[string]bool
	if m.Legacy() && base != "" {
		added, _, err := architectureIntroducedUses(ctx, s.Repository, m, base, h.ResultCommit, architectureCodeFiles(touched))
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
		case f.Kind == "unowned" && changes.status[f.File] == "A" && architectureProductionSource(f.File):
			out.Blocking = append(out.Blocking, f.String()+"; place it inside a declared owning part, or ask the Marshal to revise the architecture")
			drift = append(drift, f)
		case f.Kind == "outside_task" && len(limit) == 0:
			// A task's own scope, not the architecture: never Manual drift.
			out.Blocking = append(out.Blocking, fmt.Sprintf("%s belongs to part %s, but this task names no part of the architecture; name the part in the plan, or ask the Marshal to revise the architecture", f.File, f.Part))
		case f.Kind == "outside_task":
			out.Blocking = append(out.Blocking, f.String())
		case f.Kind == "undeclared_dependency":
			out.Blocking = append(out.Blocking, f.String())
			drift = append(drift, f)
			undeclared = true
		}
	}
	for _, part := range emptied {
		out.Blocking = append(out.Blocking, architectureEmptiedText(part))
	}
	// A handed-in file whose imports cannot be read is never a pass: what
	// it uses is unknown. It is not drift, so Manual only records it.
	out.Blocking = append(out.Blocking, architectureUnparsedText(unknowns)...)
	if undeclared && m.Legacy() {
		out.Blocking = append(out.Blocking, architectureLegacyHint)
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
		if owner := m.Owner(f); owner != "" && !seen[owner] {
			seen[owner] = true
			parts = append(parts, owner)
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
}

const (
	conformanceFindingLimit = 30
	conformanceByteLimit    = 512 << 10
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
	listing, err := gitMarshal(ctx, root, "ls-tree", "-r", "--name-only", "-z", sha)
	if err != nil {
		return archconform.Report{}, err
	}
	files := strings.Split(strings.TrimRight(listing, "\x00"), "\x00")
	return archconform.CheckTree(contract, archconform.Tree{Commit: sha, Files: files, Read: func(paths []string) (map[string]string, error) {
		return r.gitBlobs(ctx, root, sha, paths)
	}})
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
		UnimplementedParts: report.UnimplementedParts, InScopeFiles: report.InScope, CheckedFiles: report.Checked}
	// Dependency findings keep their place in Findings; for a legacy
	// contract they are shown as before but decide nothing.
	shown := append([]archconform.Finding(nil), report.Edges...)
	for _, f := range report.Findings {
		if f.Kind != archconform.KindUndeclaredDependency && f.Kind != archconform.KindUnowned {
			shown = append(shown, f)
		}
	}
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

// gitBlobs reads files at a commit with one git cat-file process per call.
// A file over the byte limit, or a path that is not a blob, is left out of
// the result, which the caller reports as unread.
func (r *Runtime) gitBlobs(ctx context.Context, dir, commit string, files []string) (map[string]string, error) {
	texts := map[string]string{}
	if len(files) == 0 {
		return texts, nil
	}
	cmd, err := hostgit.Command(ctx, dir, "cat-file", "--batch")
	if err != nil {
		return nil, err
	}
	// A name with a line break cannot be asked for on a line of its own; it
	// stays unread instead of shifting every later reply.
	asked := files[:0:0]
	for _, f := range files {
		if !strings.ContainsAny(f, "\r\n") {
			asked = append(asked, f)
		}
	}
	files = asked
	if len(files) == 0 {
		return texts, nil
	}
	var input strings.Builder
	for _, f := range files {
		input.WriteString(commit + ":" + f + "\n")
	}
	cmd.Stdin = strings.NewReader(input.String())
	raw, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	rest := raw
	for _, f := range files {
		nl := bytes.IndexByte(rest, '\n')
		if nl < 0 {
			return nil, fmt.Errorf("git cat-file ended before %s", f)
		}
		line := string(rest[:nl])
		rest = rest[nl+1:]
		if strings.HasSuffix(line, " missing") || strings.HasSuffix(line, " ambiguous") {
			continue
		}
		header := strings.Fields(line)
		if len(header) != 3 {
			return nil, fmt.Errorf("git cat-file: unexpected reply for %s", f)
		}
		size, err := strconv.Atoi(header[2])
		if err != nil || size+1 > len(rest) {
			return nil, fmt.Errorf("git cat-file: short object for %s", f)
		}
		if header[1] == "blob" && size <= conformanceByteLimit {
			texts[f] = string(rest[:size])
		}
		rest = rest[size+1:]
	}
	return texts, nil
}

func ancestorsOf(c projectcontext.Contract, id string) []string {
	parent := map[string]string{}
	for _, v := range c.Components {
		parent[v.ID] = v.Parent
	}
	var chain []string
	seen := map[string]bool{}
	for x := id; x != "" && !seen[x]; x = parent[x] {
		chain = append(chain, x)
		seen[x] = true
	}
	return chain
}

// Tests, fixtures and documentation are advisory when unowned. Source is
// any language the ownership rule holds (archconform.Language), with or
// without an import reader; test naming conventions are excluded.
func architectureProductionSource(file string) bool {
	if strings.HasPrefix(file, ".marshal/") {
		return false
	}
	lower := strings.ToLower(file)
	for _, segment := range strings.Split(lower, "/") {
		switch segment {
		case "docs", "test", "tests", "testdata", "__tests__", "fixtures":
			return false
		}
	}
	name := lower[strings.LastIndex(lower, "/")+1:]
	if strings.HasSuffix(name, "_test.go") || strings.HasPrefix(name, "test_") || strings.HasSuffix(name, "_test.py") || strings.Contains(name, ".test.") || strings.Contains(name, ".spec.") {
		return false
	}
	language, _ := archconform.Language(lower)
	return language != ""
}
