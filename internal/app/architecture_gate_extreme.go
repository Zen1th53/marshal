//go:build !governed

package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path"
	"sort"
	"strconv"
	"strings"

	"github.com/Zen1th53/marshal/internal/archconform"
	aw "github.com/Zen1th53/marshal/internal/architectureworkspace"
	"github.com/Zen1th53/marshal/internal/hostgit"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// architectureLegacyHint follows the drift of an architecture that declares
// no dependency between its parts. Such an architecture used to let every
// use of another part pass; now each one is drift like any other.
const architectureLegacyHint = "this architecture declares no dependency between its parts, so every use of another part is drift: the Marshal submits a revised architecture with the dependencies the code needs, or set architecture-conformance to warn to only record them"

// architectureGate is one check of a whole change (run base to candidate)
// against the accepted architecture, as a merge or delivery sees it.
type architectureGate struct {
	// NoArchitecture is a project with no accepted architecture yet: there
	// is nothing to check, which is not a failure.
	NoArchitecture bool
	ContractDigest string
	Blocking       []string
	Findings       []archconform.Finding
	// Receipt binds the contract, the run base, the candidate tree and the
	// result, so a journaled merge can prove what was checked.
	Receipt string
}

// architectureRecordOnly reports whether drift is recorded and flagged but
// never blocks: Manual mode stays as free as the provider's own CLI.
func architectureRecordOnly(run marshal.Run) bool {
	return run.Settings.EffectiveWorkMode() == marshal.WorkModeManual
}

// checkArchitectureChange compares the candidate with the run's base under
// the accepted architecture and reports only what the change introduced:
// uses of another part without a declared dependency, new production
// source that belongs to no part, and parts left with no file. Drift already
// present at the base is not the change's. It reads Git objects only.
func (r *Runtime) checkArchitectureChange(ctx context.Context, dir, base, candidate string) (architectureGate, error) {
	var out architectureGate
	accepted, err := r.store.ReadAcceptedProjectContract(ctx, r.ProjectContractBinding())
	if errors.Is(err, projectcontext.ErrReviewPending) {
		out.NoArchitecture = true
		return out, nil
	}
	if err != nil {
		return out, fmt.Errorf("architecture: the accepted architecture cannot be read, so the change cannot be checked: %w", err)
	}
	out.ContractDigest = accepted.Digest
	if base == "" || candidate == "" {
		return out, errors.New("architecture: the change to check has no base or no candidate commit")
	}
	tree, err := gitMarshal(ctx, dir, "rev-parse", "--verify", "--end-of-options", candidate+"^{tree}")
	if err != nil {
		return out, fmt.Errorf("architecture: cannot read the candidate: %w", err)
	}
	m := archconform.NewMap(accepted.Contract)
	changes, err := architectureChangedFiles(ctx, dir, base, candidate)
	if err != nil {
		return out, err
	}
	var code []string
	if changes.status["go.mod"] != "" {
		// A changed module path changes which imports are the project's
		// own, so every Go file is read again on both sides.
		for _, commit := range []string{base, candidate} {
			listed, err := architectureTreeFiles(ctx, dir, commit)
			if err != nil {
				return out, err
			}
			code = append(code, listed...)
		}
	} else {
		for file := range changes.status {
			code = append(code, file)
		}
	}
	code = architectureCodeFiles(code)
	findings, unparsed, err := architectureIntroducedUses(ctx, dir, m, base, candidate, code)
	if err != nil {
		return out, err
	}
	for _, f := range findings {
		out.Blocking = append(out.Blocking, f.String())
	}
	out.Findings = append(out.Findings, findings...)
	// A changed file whose imports cannot be read at the candidate is never
	// a pass; an unchanged one read only because go.mod changed is not the
	// run's.
	var changed []archconform.Finding
	for _, f := range unparsed {
		if changes.status[f.File] != "" {
			changed = append(changed, f)
		}
	}
	out.Blocking = append(out.Blocking, architectureUnparsedText(changed)...)
	for _, file := range changes.sorted("A") {
		if m.Owner(file) == "" && architectureProductionSource(file) {
			out.Blocking = append(out.Blocking, file+" belongs to no part of the architecture; place it inside a declared owning part, or ask the Marshal to revise the architecture")
			out.Findings = append(out.Findings, archconform.Finding{Kind: "unowned", File: file})
		}
	}
	if len(changes.sorted("D")) > 0 {
		emptied, err := architectureEmptiedParts(ctx, dir, accepted.Contract, m, base, candidate)
		if err != nil {
			return out, err
		}
		for _, part := range emptied {
			out.Blocking = append(out.Blocking, architectureEmptiedText(part))
			out.Findings = append(out.Findings, archconform.Finding{Kind: "emptied_part", Part: part})
		}
	}
	if len(findings) > 0 && m.Legacy() {
		out.Blocking = append(out.Blocking, architectureLegacyHint)
	}
	out.Receipt = checksOnlyDigest(struct {
		Contract, Base, Tree string
		Blocking             []string
	}{accepted.Digest, base, tree, out.Blocking})
	return out, nil
}

func architectureEmptiedText(part string) string {
	return "part " + part + " has no file left; restore its code, or ask the Marshal to remove the part in a revised architecture"
}

// architectureIntroducedUses are the undeclared uses in files at candidate
// that the same files did not have at base, and the files at candidate whose
// imports could not be read (so what they use is unknown).
func architectureIntroducedUses(ctx context.Context, dir string, m *archconform.Map, base, candidate string, files []string) (introduced, unparsed []archconform.Finding, err error) {
	key := func(f archconform.Finding) string { return f.File + "\x00" + f.Part + "\x00" + f.Uses }
	uses := func(commit string) (map[string]archconform.Finding, []string, []archconform.Finding, error) {
		sources, err := commitSources(ctx, dir, commit, append([]string{"go.mod"}, files...))
		if err != nil {
			return nil, nil, nil, err
		}
		var present []string
		for _, f := range files {
			if _, ok := sources[f]; ok {
				present = append(present, f)
			}
		}
		read := func(p string) (string, bool) { text, ok := sources[p]; return text, ok }
		found := map[string]archconform.Finding{}
		var order []string
		findings, unknowns := archconform.CheckFiles(m, present, nil, architectureGoModules(sources["go.mod"]), read)
		for _, f := range findings {
			if f.Kind == archconform.KindUndeclaredDependency {
				if _, dup := found[key(f)]; !dup {
					order = append(order, key(f))
				}
				found[key(f)] = f
			}
		}
		return found, order, unknowns, nil
	}
	before, _, _, err := uses(base)
	if err != nil {
		return nil, nil, err
	}
	after, order, unknowns, err := uses(candidate)
	if err != nil {
		return nil, nil, err
	}
	for _, k := range order {
		if _, old := before[k]; !old {
			introduced = append(introduced, after[k])
		}
	}
	for _, f := range unknowns {
		if f.Kind == archconform.KindUnparsed {
			unparsed = append(unparsed, f)
		}
	}
	return introduced, unparsed, nil
}

// architectureGoModules resolves Go imports by the root go.mod, the one file
// the gates read for the module path.
func architectureGoModules(gomod string) archconform.GoModules {
	modules := archconform.GoModules{}
	if module := archconform.GoModule(gomod); module != "" {
		modules[module] = "."
	}
	return modules
}

// architectureUnparsedText are the return reasons for handed-in or merged
// files whose imports could not be read.
func architectureUnparsedText(unknowns []archconform.Finding) []string {
	var out []string
	for _, f := range unknowns {
		if f.Kind == archconform.KindUnparsed {
			out = append(out, f.String()+"; what it uses cannot be checked, so fix the file so its imports can be read")
		}
	}
	return out
}

// architectureEmptiedParts are the active parts that own a file (directly or
// through a part inside them) at base and none at candidate.
func architectureEmptiedParts(ctx context.Context, dir string, c projectcontext.Contract, m *archconform.Map, base, candidate string) ([]string, error) {
	owned := func(commit string) (map[string]bool, error) {
		files, err := architectureTreeFiles(ctx, dir, commit)
		if err != nil {
			return nil, err
		}
		used := map[string]bool{}
		for _, f := range files {
			if owner := m.Owner(f); owner != "" {
				for _, x := range ancestorsOf(c, owner) {
					used[x] = true
				}
			}
		}
		return used, nil
	}
	before, err := owned(base)
	if err != nil {
		return nil, err
	}
	after, err := owned(candidate)
	if err != nil {
		return nil, err
	}
	var emptied []string
	for part := range before {
		if !after[part] {
			emptied = append(emptied, part)
		}
	}
	sort.Strings(emptied)
	return emptied, nil
}

type architectureChanges struct{ status map[string]string }

func (c architectureChanges) sorted(status string) []string {
	var files []string
	for f, s := range c.status {
		if s == status {
			files = append(files, f)
		}
	}
	sort.Strings(files)
	return files
}

// architectureChangedFiles lists every path changed from base to candidate
// with its status letter (A, M, D, T).
func architectureChangedFiles(ctx context.Context, dir, base, candidate string) (architectureChanges, error) {
	raw, err := gitMarshalStdout(ctx, dir, "diff", "--no-ext-diff", "--no-textconv", "--no-renames", "--name-status", "-z", base, candidate, "--")
	if err != nil {
		return architectureChanges{}, fmt.Errorf("architecture: cannot list the changed files: %w", err)
	}
	out := architectureChanges{status: map[string]string{}}
	fields := strings.Split(strings.TrimRight(raw, "\x00"), "\x00")
	if len(fields) == 1 && fields[0] == "" {
		return out, nil
	}
	if len(fields)%2 != 0 {
		return out, errors.New("architecture: unexpected changed-file listing from git")
	}
	for i := 0; i < len(fields); i += 2 {
		out.status[fields[i+1]] = fields[i][:1]
	}
	return out, nil
}

// architectureTreeFiles lists every tracked file at commit, outside the
// runtime's own folder.
func architectureTreeFiles(ctx context.Context, dir, commit string) ([]string, error) {
	listing, err := gitMarshalStdout(ctx, dir, "ls-tree", "-r", "--name-only", "-z", commit)
	if err != nil {
		return nil, fmt.Errorf("architecture: cannot list the files of %s: %w", commit, err)
	}
	var files []string
	for _, f := range strings.Split(listing, "\x00") {
		if f != "" && !strings.HasPrefix(f, ".marshal/") {
			files = append(files, f)
		}
	}
	return files, nil
}

// architectureCodeFiles keeps the distinct files whose imports are read.
func architectureCodeFiles(files []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, f := range files {
		f = architecturePath(f)
		if _, adapter := archconform.Language(f); !seen[f] && adapter && !strings.HasPrefix(f, ".marshal/") {
			seen[f] = true
			out = append(out, f)
		}
	}
	sort.Strings(out)
	return out
}

// architecturePath is a repository path the way archconform compares it.
func architecturePath(p string) string {
	p = path.Clean(strings.TrimPrefix(strings.TrimSpace(p), "./"))
	return strings.TrimSuffix(p, "/")
}

// commitSources reads files at commit in one git cat-file process, whole.
// A file absent at commit (deleted, a directory or a submodule) is left
// out; anything else that fails is an error, never a file read as empty.
func commitSources(ctx context.Context, dir, commit string, files []string) (map[string]string, error) {
	texts := map[string]string{}
	if len(files) == 0 {
		return texts, nil
	}
	var input strings.Builder
	for _, f := range files {
		if strings.ContainsAny(f, "\n\r") {
			return nil, fmt.Errorf("architecture: cannot read a path with a line break: %q", f)
		}
		input.WriteString(commit + ":" + f + "\n")
	}
	cmd, err := hostgit.Command(ctx, dir, "cat-file", "--batch")
	if err != nil {
		return nil, err
	}
	cmd.Stdin = strings.NewReader(input.String())
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	raw, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("architecture: cannot read files at %s: %w: %s", commit, err, strings.TrimSpace(stderr.String()))
	}
	rest := raw
	for _, f := range files {
		nl := bytes.IndexByte(rest, '\n')
		if nl < 0 {
			return nil, fmt.Errorf("architecture: incomplete read of %s at %s", f, commit)
		}
		header := string(rest[:nl])
		rest = rest[nl+1:]
		if strings.HasSuffix(header, " missing") {
			continue
		}
		fields := strings.Fields(header)
		if len(fields) != 3 {
			return nil, fmt.Errorf("architecture: unexpected read of %s at %s: %s", f, commit, header)
		}
		size, err := strconv.Atoi(fields[2])
		if err != nil || size < 0 || size+1 > len(rest) {
			return nil, fmt.Errorf("architecture: incomplete read of %s at %s", f, commit)
		}
		if fields[1] == "blob" {
			texts[f] = string(rest[:size])
		}
		rest = rest[size+1:]
	}
	return texts, nil
}

// architectureObservations records gate findings on the Board. Manual drift
// carries its own delivery kind, so the Board can flag it until the owner
// closes it.
func (r *Runtime) recordArchitectureDrift(ctx context.Context, findings []archconform.Finding, task, commit, stage string, manual bool) error {
	if len(findings) == 0 {
		return nil
	}
	accepted, err := r.store.ReadAcceptedProjectContract(ctx, r.ProjectContractBinding())
	if err != nil {
		return err
	}
	observations := make([]aw.Finding, 0, len(findings))
	for _, f := range findings {
		switch f.Kind {
		case "emptied_part":
			observations = append(observations, aw.Finding{Kind: f.Kind, Title: architectureEmptiedText(f.Part), Part: f.Part, Source: "conformance", Severity: "error", Status: "open"})
		default:
			observations = append(observations, aw.Conformance([]archconform.Finding{f})...)
		}
	}
	kind := stage
	if manual {
		kind = architectureManualDrift
	}
	observations = aw.WithProvenance(observations, aw.Provenance{Delivery: aw.StableID(kind, stage+"\x00"+task+"\x00"+commit), Commit: commit, Task: task})
	_, err = r.store.ObserveArchitectureWorkspace(ctx, r.ProjectID(), accepted.Contract, observations)
	return err
}

// architectureManualDrift names the delivery of drift a Manual run recorded.
const architectureManualDrift = "manual-drift"

// architectureMergeGateEdition checks a staged merge candidate. A Manual
// run, a warn policy and an off policy never block; otherwise drift is a
// refusal (the task returns) and a check that cannot run is an error
// (nothing publishes).
func (s *MarshalService) architectureMergeGateEdition(ctx context.Context, run marshal.Run, t marshal.Task, candidate string) (architectureGate, string, error) {
	gate, block, err := s.architectureChangeGate(ctx, run, t.PlanTaskID, candidate, "merge")
	if err != nil || !block {
		return gate, "", err
	}
	return gate, "merge refused: the merged result does not match the accepted architecture: " + strings.Join(limitArchitectureText(gate.Blocking), "; "), nil
}

// architectureDeliveryGateEdition checks the delivered head the same way
// before the target branch moves.
func (s *MarshalService) architectureDeliveryGateEdition(ctx context.Context, run marshal.Run, head string) error {
	gate, block, err := s.architectureChangeGate(ctx, run, "", head, "delivery")
	if err != nil {
		return err
	}
	if !block {
		return nil
	}
	return &DeliveryStopError{
		Reason: "The integrated work does not match the accepted architecture: " + strings.Join(limitArchitectureText(gate.Blocking), "; ") + ".",
		Next:   "Ask the Marshal to fix the code, or to submit a revised architecture for your Accept in the Web Board.",
		Cause:  errors.New("architecture conformance failed at delivery"),
	}
}

func (s *MarshalService) architectureChangeGate(ctx context.Context, run marshal.Run, task, candidate, stage string) (architectureGate, bool, error) {
	if s == nil || s.runtime == nil || s.runtime.store == nil {
		return architectureGate{NoArchitecture: true}, false, nil
	}
	mode, _ := s.EffectiveConformancePolicy(ctx, run)
	if mode == marshal.ConformanceOff {
		return architectureGate{}, false, nil
	}
	manual := architectureRecordOnly(run)
	gate, err := s.runtime.checkArchitectureChange(ctx, s.Repository, run.BaseCommit, candidate)
	if err != nil {
		if manual || mode == marshal.ConformanceWarn {
			return architectureGate{}, false, nil
		}
		return gate, false, err
	}
	if recordErr := s.runtime.recordArchitectureDrift(ctx, gate.Findings, task, candidate, stage, manual); recordErr != nil && !manual && mode == marshal.ConformanceEnforce {
		return gate, false, recordErr
	}
	if manual {
		// A Manual run is recorded and flagged, never bound or blocked.
		return architectureGate{}, false, nil
	}
	return gate, mode == marshal.ConformanceEnforce && len(gate.Blocking) > 0, nil
}

func limitArchitectureText(blocking []string) []string {
	if len(blocking) <= architectureFindingLimit {
		return blocking
	}
	return append(append([]string(nil), blocking[:architectureFindingLimit]...), fmt.Sprintf("and %d more", len(blocking)-architectureFindingLimit))
}

// architectureIntentCurrentEdition reports why a journaled merge no longer
// matches the accepted architecture it was checked against, or "".
func (s *MarshalService) architectureIntentCurrentEdition(ctx context.Context, in *marshal.MergeIntent) string {
	if in.ArchitectureContract == "" {
		return ""
	}
	if s == nil || s.runtime == nil || s.runtime.store == nil {
		return "the accepted architecture cannot be read"
	}
	accepted, err := s.runtime.store.ReadAcceptedProjectContract(ctx, s.runtime.ProjectContractBinding())
	if err != nil {
		return "the accepted architecture cannot be read"
	}
	if accepted.Digest != in.ArchitectureContract {
		return "the accepted architecture changed"
	}
	return ""
}
