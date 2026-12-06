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
	findings := archconform.Check(m, touched, limit, archconform.GoModule(sources["go.mod"]), read)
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
	if !m.DeclaresDependencies() && base != "" {
		added, err := architectureIntroducedUses(ctx, s.Repository, m, base, h.ResultCommit, architectureCodeFiles(touched))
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
	if undeclared && !m.DeclaresDependencies() {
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
// architecture.
type ArchitectureConformance struct {
	Commit               string                `json:"commit"`
	Contract             string                `json:"contract"`
	DeclaresDependencies bool                  `json:"declares_dependencies"`
	Findings             []archconform.Finding `json:"findings"`
	MoreFindings         int                   `json:"more_findings,omitempty"`
	UnimplementedParts   []string              `json:"unimplemented_parts"`
	UnownedFiles         int                   `json:"unowned_files"`
	UnownedSample        []string              `json:"unowned_sample,omitempty"`
	CheckedFiles         int                   `json:"checked_files"`
	Truncated            bool                  `json:"truncated,omitempty"`
}

const (
	conformanceFileLimit    = 4000
	conformanceFindingLimit = 30
	conformanceByteLimit    = 512 << 10
)

var conformanceCode = map[string]bool{".go": true, ".js": true, ".jsx": true, ".mjs": true, ".cjs": true, ".ts": true, ".tsx": true, ".mts": true, ".cts": true, ".vue": true, ".svelte": true, ".py": true}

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

func (r *Runtime) checkArchitectureConformance(ctx context.Context, contract projectcontext.Contract, commit string) (ArchitectureConformance, error) {
	var out ArchitectureConformance
	if commit == "" {
		commit = "HEAD"
	}
	if !commitArgument.MatchString(commit) || strings.Contains(commit, "..") {
		return out, errors.New("commit must be a commit id, branch, tag or HEAD expression")
	}
	root := r.ProjectRoot()
	sha, err := gitMarshal(ctx, root, "rev-parse", "--verify", "--end-of-options", commit+"^{commit}")
	if err != nil {
		return out, errors.New("no such commit in this repository")
	}
	listing, err := gitMarshal(ctx, root, "ls-tree", "-r", "--name-only", "-z", sha)
	if err != nil {
		return out, err
	}
	files := strings.Split(strings.TrimRight(listing, "\x00"), "\x00")
	m := archconform.NewMap(contract)
	out.Commit, out.Contract, out.DeclaresDependencies = sha, fmt.Sprintf("%s rev %d", contract.ID, contract.Revision), m.DeclaresDependencies()
	used := map[string]bool{}
	var code []string
	for _, f := range files {
		if f == "" || strings.HasPrefix(f, ".marshal/") {
			continue
		}
		owner := m.Owner(f)
		if owner == "" {
			out.UnownedFiles++
			if len(out.UnownedSample) < 12 {
				out.UnownedSample = append(out.UnownedSample, f)
			}
			continue
		}
		for _, x := range ancestorsOf(contract, owner) {
			used[x] = true
		}
		if conformanceCode[pathExt(f)] {
			code = append(code, f)
		}
	}
	for _, v := range contract.Components {
		if v.Removed {
			continue
		}
		if !used[v.ID] {
			out.UnimplementedParts = append(out.UnimplementedParts, v.ID)
		}
	}
	if len(code) > conformanceFileLimit {
		code, out.Truncated = code[:conformanceFileLimit], true
	}
	texts, err := r.gitBlobs(ctx, root, sha, code)
	if err != nil {
		return out, err
	}
	gomod, _ := gitMarshal(ctx, root, "show", sha+":go.mod")
	read := func(p string) (string, bool) { t, ok := texts[p]; return t, ok }
	all := archconform.Check(m, code, nil, archconform.GoModule(gomod), read)
	out.CheckedFiles = len(code)
	out.Findings = []archconform.Finding{}
	for _, f := range all {
		if f.Kind != "undeclared_dependency" {
			continue
		}
		if len(out.Findings) == conformanceFindingLimit {
			out.MoreFindings++
			continue
		}
		out.Findings = append(out.Findings, f)
	}
	return out, nil
}

// gitBlobs reads files at a commit in one git cat-file process, skipping
// files over the byte limit.
func (r *Runtime) gitBlobs(ctx context.Context, dir, commit string, files []string) (map[string]string, error) {
	texts := map[string]string{}
	if len(files) == 0 {
		return texts, nil
	}
	cmd, err := hostgit.Command(ctx, dir, "cat-file", "--batch")
	if err != nil {
		return nil, err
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
			break
		}
		header := strings.Fields(string(rest[:nl]))
		rest = rest[nl+1:]
		if len(header) != 3 || header[1] != "blob" {
			continue
		}
		size, err := strconv.Atoi(header[2])
		if err != nil || size+1 > len(rest) {
			break
		}
		if size <= conformanceByteLimit {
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

func pathExt(p string) string {
	i := strings.LastIndexByte(p, '.')
	if i < 0 || strings.ContainsRune(p[i:], '/') {
		return ""
	}
	return p[i:]
}

// Tests, fixtures and documentation are advisory when unowned. Source extensions
// match the conformance scanner; test naming conventions are excluded.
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
	return conformanceCode[pathExt(lower)]
}
