//go:build !governed

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/Zen1th53/marshal/internal/archconform"
	aw "github.com/Zen1th53/marshal/internal/architectureworkspace"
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
	Contract       projectcontext.ContractRef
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
// uses of another part without a declared dependency, new source held to the
// ownership rule that belongs to no part, newly undecided imports, and
// parts left with no file. Drift already present at the
// base is not the change's. It reads Git objects only.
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
	out.Contract = projectcontext.ContractRef{ID: accepted.Contract.ID, Revision: accepted.Contract.Revision, Digest: accepted.Digest}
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
	for file, status := range changes.status {
		if status != "D" {
			code = append(code, file)
		}
	}
	if m.Exact() {
		if err := checkArchitectureChangeExact(ctx, dir, m, base, candidate, changes, code, &out); err != nil {
			return out, err
		}
		out.Receipt = checksOnlyDigest(struct {
			Contract, Base, Tree string
			Blocking             []string
		}{accepted.Digest, base, tree, out.Blocking})
		return out, nil
	}
	code = architectureCodeFiles(code)
	// Go imports resolve by every go.mod of the commit. The map is read only
	// when Go is involved; when a go.mod changed and the map differs, which
	// imports are the project's own changed, so every Go file is read again
	// on both sides.
	before, after := archconform.GoModules{}, archconform.GoModules{}
	if changes.touchesGo() {
		afterFiles, modules, err := architectureCommitModules(ctx, dir, candidate)
		if err != nil {
			return out, err
		}
		after, before = modules, modules
		if changes.changedGoMod() {
			beforeFiles, modules, err := architectureCommitModules(ctx, dir, base)
			if err != nil {
				return out, err
			}
			before = modules
			if !before.Equal(after) {
				code = architectureCodeFiles(append(code, architectureGoFiles(append(beforeFiles, afterFiles...))...))
			}
		}
	}
	findings, unknowns, err := architectureIntroducedUses(ctx, dir, m, base, candidate, code, before, after)
	if err != nil {
		return out, err
	}
	for _, f := range findings {
		out.Blocking = append(out.Blocking, f.String())
	}
	out.Findings = append(out.Findings, findings...)
	// A changed file whose imports cannot be decided at the candidate is
	// never a pass; an unchanged one read only because a module moved is not
	// the run's.
	var changed []archconform.Finding
	for _, f := range unknowns {
		if status := changes.status[f.File]; status != "" && status != "D" {
			changed = append(changed, f)
		}
	}
	out.Blocking = append(out.Blocking, architectureUndecidedText(changed, archconform.LegacyScope())...)
	for _, file := range changes.sorted("A") {
		if m.Owner(file) == "" && archconform.InScope(file) {
			out.Blocking = append(out.Blocking, file+" belongs to no part of the architecture; place it inside a declared owning part, or ask the Marshal to revise the architecture")
			out.Findings = append(out.Findings, archconform.Finding{Kind: archconform.KindUnowned, File: file})
		}
	}
	if deleted := changes.sorted("D"); len(deleted) > 0 {
		emptied, err := architectureEmptiedParts(ctx, dir, accepted.Contract, m, candidate, deleted)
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

// checkArchitectureChangeExact is the change check under the exact rules of
// a compiled architecture: both sides are read in their own snapshot, so an
// import is charged to the owner of a file that exists on that side.
func checkArchitectureChangeExact(ctx context.Context, dir string, m *archconform.Map, base, candidate string, changes architectureChanges, changed []string, out *architectureGate) error {
	after, err := architectureSnapshot(ctx, dir, candidate)
	if err != nil {
		return err
	}
	before, err := architectureSnapshot(ctx, dir, base)
	if err != nil {
		return err
	}
	touched := make(map[string]bool, len(changed))
	for _, f := range changed {
		touched[f] = true
	}
	if len(changes.status) > 0 {
		oldLinks, err := before.SourceLinkTargets()
		if err != nil {
			return err
		}
		newLinks, err := after.SourceLinkTargets()
		if err != nil {
			return err
		}
		for link, target := range newLinks {
			oldTarget := oldLinks[link]
			if oldTarget != target || (target != "" && changes.status[target] != "") {
				touched[link] = true
			}
		}
	}

	// A path can enter the ownership scope without itself changing. For
	// example, deleting vendor/modules.txt exposes the remaining source.
	added := changes.sorted("A")
	for _, f := range after.Sources() {
		if before.IsFile(f) && !before.Scope().InScope(f) {
			touched[f] = true
			added = append(added, f)
		}
	}
	sort.Strings(added)
	files := make([]string, 0, len(touched))
	for f := range touched {
		files = append(files, f)
	}
	sort.Strings(files)
	// Either tree's resolution inputs, the set of paths, and Go build
	// constraints can change what an untouched file uses.
	resolutionChanged := changes.altersResolution(before, after)
	if !resolutionChanged {
		resolutionChanged, err = archconform.GoBuildsChanged(before, after, files)
		if err != nil {
			return fmt.Errorf("architecture: cannot compare Go build constraints at %s and %s: %w", base, candidate, err)
		}
	}
	if resolutionChanged {
		files = architectureAllSources(files, before, after)
	}
	findings, unknowns, err := architectureExactIntroduced(m, before, after, files, touched)
	if err != nil {
		return fmt.Errorf("architecture: cannot read files at %s: %w", candidate, err)
	}
	for _, f := range findings {
		out.Blocking = append(out.Blocking, f.String())
	}
	out.Findings = append(out.Findings, findings...)
	out.Blocking = append(out.Blocking, architectureUndecidedText(unknowns, after.Scope())...)
	for _, file := range added {
		if m.Owner(file) == "" && after.Scope().InScope(file) {
			out.Blocking = append(out.Blocking, file+" belongs to no part of the architecture; place it inside a declared owning part, or ask the Marshal to revise the architecture")
			out.Findings = append(out.Findings, archconform.Finding{Kind: archconform.KindUnowned, File: file})
		}
	}
	if resolutionChanged {
		for _, part := range m.EmptiedParts(before, after, changes.sorted("D")) {
			out.Blocking = append(out.Blocking, architectureEmptiedText(part))
			out.Findings = append(out.Findings, archconform.Finding{Kind: archconform.KindEmptiedPart, Part: part})
		}
	}
	return nil
}

func architectureEmptiedText(part string) string {
	return "part " + part + " has no file left; restore its code, or ask the Marshal to remove the part in a revised architecture"
}

// architectureCommitModules lists a commit's files and reads every go.mod
// among them, the same module map the whole-tree check builds.
func architectureCommitModules(ctx context.Context, dir, commit string) ([]string, archconform.GoModules, error) {
	files, err := architectureTreeFiles(ctx, dir, commit)
	if err != nil {
		return nil, nil, err
	}
	modules, err := archconform.ReadGoModules(files, func(paths []string) (map[string]string, error) {
		blobs, err := readArchitectureBlobs(ctx, dir, commit, paths, conformanceByteLimit)
		if err != nil {
			return nil, fmt.Errorf("architecture: cannot read go.mod at %s: %w", commit, err)
		}
		return blobs.Texts, nil
	})
	return files, modules, err
}

// architectureGoFiles are the Go files held to the rules.
func architectureGoFiles(files []string) []string {
	var out []string
	for _, f := range files {
		if strings.HasSuffix(strings.ToLower(f), ".go") {
			out = append(out, f)
		}
	}
	return out
}

// architectureIntroducedUses are the undeclared uses in files at candidate
// that the same files did not have at base, and the files at candidate whose
// imports could not be decided (unknowns). Each side resolves Go imports by
// its own module map.
func architectureIntroducedUses(ctx context.Context, dir string, m *archconform.Map, base, candidate string, files []string, before, after archconform.GoModules) (introduced, unknowns []archconform.Finding, err error) {
	key := func(f archconform.Finding) string { return f.File + "\x00" + f.Part + "\x00" + f.Uses }
	uses := func(commit string, modules archconform.GoModules) (map[string]archconform.Finding, []string, []archconform.Finding, error) {
		found := map[string]archconform.Finding{}
		if len(files) == 0 {
			return found, nil, nil, nil
		}
		findings, unknowns, err := architectureCheckFiles(ctx, dir, m, commit, files, nil, modules)
		if err != nil {
			return nil, nil, nil, err
		}
		var order []string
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
	old, _, _, err := uses(base, before)
	if err != nil {
		return nil, nil, err
	}
	now, order, unknowns, err := uses(candidate, after)
	if err != nil {
		return nil, nil, err
	}
	for _, k := range order {
		if _, seen := old[k]; !seen {
			introduced = append(introduced, now[k])
		}
	}
	return introduced, unknowns, nil
}

// architectureCheckFiles checks changed files and streams their imports one
// source file at a time. Files that cannot be read carry an unread reason.
// Files absent at commit are still held to the ownership and task rules.
func architectureCheckFiles(ctx context.Context, dir string, m *archconform.Map, commit string, files, taskParts []string, modules archconform.GoModules) (findings, unknowns []archconform.Finding, err error) {
	sorted := append([]string(nil), files...)
	sort.Strings(sorted)
	res := archconform.Resolution{Modules: modules}
	// A Python absolute import names the project's code only when the commit
	// holds that module; the listing is read only when Python is involved.
	for _, f := range sorted {
		if strings.HasSuffix(strings.ToLower(f), ".py") && archconform.ReadsImports(f) {
			listing, err := architectureTreeFiles(ctx, dir, commit)
			if err != nil {
				return nil, nil, err
			}
			res.Python = archconform.NewPythonLayout(listing)
			break
		}
	}
	for start := 0; start < len(sorted); start += archconform.ReadChunk {
		chunk := sorted[start:min(start+archconform.ReadChunk, len(sorted))]
		var code []string
		for _, f := range chunk {
			if archconform.ReadsImports(f) {
				code = append(code, f)
			}
		}
		type fileCheck struct {
			findings, unknowns []archconform.Finding
			unread             string
		}
		checked := make(map[string]fileCheck, len(code))
		err := visitArchitectureImportBlobs(ctx, dir, commit, code, func(file, text, unread string) {
			f, u := archconform.CheckFilesIn(m, []string{file}, taskParts, res, func(p string) (string, bool) {
				return text, p == file && unread == ""
			})
			checked[file] = fileCheck{findings: f, unknowns: u, unread: unread}
		})
		if err != nil {
			return nil, nil, fmt.Errorf("architecture: cannot read files at %s: %w", commit, err)
		}
		for _, file := range chunk {
			check, ok := checked[file]
			if !ok {
				check.findings, check.unknowns = archconform.CheckFilesIn(m, []string{file}, taskParts, res, func(string) (string, bool) {
					return "", false
				})
			}
			findings = append(findings, check.findings...)
			unknowns = append(unknowns, check.unknowns...)
		}
		for _, file := range code {
			if why := checked[file].unread; why != "" {
				unknowns = append(unknowns, archconform.Finding{Kind: archconform.KindUnread, File: file, Part: m.Owner(file), Reason: why})
			}
		}
	}
	return findings, unknowns, nil
}

// architectureBlockingUnknown reports whether an undecided rule on a changed
// file returns the work in Auto: the file is in a language Marshal reads,
// held to the ownership rule, and what it uses could not be decided.
// Languages with no reader, unresolved imports and files outside the
// contract's ownership scope only keep the tree PARTIAL.
func architectureBlockingUnknown(f archconform.Finding, scope archconform.Scope) bool {
	if !scope.InScope(f.File) {
		return false
	}
	switch f.Kind {
	case archconform.KindUnparsed, archconform.KindNoGoModule, archconform.KindUnread:
		return true
	}
	return false
}

// architectureUndecidedText are the return reasons for handed-in or merged
// files whose imports could not be decided.
func architectureUndecidedText(unknowns []archconform.Finding, scope archconform.Scope) []string {
	var out []string
	for _, f := range unknowns {
		if !architectureBlockingUnknown(f, scope) {
			continue
		}
		switch f.Kind {
		case archconform.KindNoGoModule:
			out = append(out, f.String()+"; what it uses cannot be checked, so place it inside a Go module")
		case archconform.KindUnread:
			out = append(out, f.String()+"; what it uses cannot be checked, so split the file or make it a regular file")
		default:
			out = append(out, f.String()+"; what it uses cannot be checked, so fix the file so its imports can be read")
		}
	}
	return out
}

// architectureEmptiedParts are the active parts that owned a deleted file
// (directly or through a part inside them) and own no file at candidate.
// Only those parts are looked at, and only under their own paths: a file
// there counts for a part only when the part (or a part inside it) owns it.
func architectureEmptiedParts(ctx context.Context, dir string, c projectcontext.Contract, m *archconform.Map, candidate string, deleted []string) ([]string, error) {
	suspects := map[string]bool{}
	for _, f := range deleted {
		// A file several parts name is each of theirs.
		for _, owner := range m.Owners(f) {
			for _, x := range m.Ancestors(owner) {
				suspects[x] = true
			}
		}
	}
	var emptied []string
	for part := range suspects {
		var paths []string
		for _, v := range c.Components {
			if !v.Removed && m.Contains(part, v.ID) {
				for _, p := range v.Paths {
					paths = append(paths, architecturePath(p))
				}
			}
		}
		left := false
		if len(paths) > 0 {
			listing, err := gitMarshalStdout(ctx, dir, append([]string{"ls-tree", "-r", "--full-tree", "--name-only", "-z", candidate, "--"}, paths...)...)
			if err != nil {
				return nil, fmt.Errorf("architecture: cannot list the files of %s: %w", candidate, err)
			}
			for _, f := range strings.Split(listing, "\x00") {
				if f == "" || strings.HasPrefix(f, ".marshal/") {
					continue
				}
				for _, owner := range m.Owners(f) {
					if m.Contains(part, owner) {
						left = true
					}
				}
				if left {
					break
				}
			}
		}
		if !left {
			emptied = append(emptied, part)
		}
	}
	sort.Strings(emptied)
	return emptied, nil
}

type architectureChanges struct{ status map[string]string }

// touchesGo reports whether a Go file or a go.mod changed.
func (c architectureChanges) touchesGo() bool {
	for f := range c.status {
		if strings.HasSuffix(strings.ToLower(f), ".go") || path.Base(f) == "go.mod" {
			return true
		}
	}
	return false
}

// changedGoMod reports whether any go.mod changed.
func (c architectureChanges) changedGoMod() bool {
	for f := range c.status {
		if path.Base(f) == "go.mod" {
			return true
		}
	}
	return false
}

// altersResolution reports whether the change can affect scope or the
// imports of files it did not edit. A path can be an import candidate
// regardless of its name, so additions, removals and type changes count.
func (c architectureChanges) altersResolution(before, after *archconform.Snapshot) bool {
	for f, status := range c.status {
		if status == "A" || status == "D" || status == "T" || before.ResolutionInput(f) || after.ResolutionInput(f) {
			return true
		}
	}
	return false
}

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

// architectureCodeFiles keeps the distinct files whose imports are read:
// source in a language Marshal reads, outside vendored, installed, cache and
// fixture trees (archconform.ReadsImports), as the whole-tree check reads
// them. Source in a build, dist, third_party or dot-directory is read too:
// such a directory can hold real code.
func architectureCodeFiles(files []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, f := range files {
		f = architecturePath(f)
		if !seen[f] && archconform.ReadsImports(f) && !strings.HasPrefix(f, ".marshal/") {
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

// architectureMergeGateEdition records conformance evidence for the staged
// candidate. Default Auto defers enforcement until delivery.
func (s *MarshalService) architectureMergeGateEdition(ctx context.Context, run marshal.Run, t marshal.Task, candidate string) (architectureGate, string, error) {
	gate, block, err := s.architectureChangeGate(ctx, run, t.PlanTaskID, candidate, "merge")
	if err != nil || !block {
		return gate, "", err
	}
	return gate, "merge refused: the merged result does not match the accepted architecture: " + strings.Join(limitArchitectureText(gate.Blocking), "; "), nil
}

type deliveryArchitectureKey struct{}

// architectureDeliveryGateEdition checks the integrated head and passes the
// checked contract digest to the delivery proof.
func (s *MarshalService) architectureDeliveryGateEdition(ctx context.Context, run marshal.Run, head string) (context.Context, error) {
	deferred := s.defersArchitecture(ctx, run)
	if deferred && s.runtime != nil {
		pending, found, err := s.runtime.store.ReadPendingProjectContract(ctx, s.runtime.ProjectContractBinding(), "")
		if err == nil && !found && s.runtime.recoverDeliveryReview(ctx) == nil {
			pending, found, err = s.runtime.store.ReadPendingProjectContract(ctx, s.runtime.ProjectContractBinding(), "")
		}
		if err != nil {
			return ctx, err
		}
		if found {
			return ctx, architectureAcceptanceStop(&architectureDeliveryWait{revision: pending.Revision, previous: pending.Contract.SupersedesDigest})
		}
		owner, applying, err := s.runtime.store.ReadOwnerAcceptedProjectContract(ctx, s.runtime.ProjectContractBinding())
		if err != nil {
			return ctx, err
		}
		if applying {
			c := owner.Submission.Contract
			return ctx, architectureAcceptanceStop(&architectureDeliveryWait{revision: c.Revision, previous: c.SupersedesDigest})
		}
	}
	if deferArchitectureGate(run) && s.RequireArchitectureAcceptance != nil {
		if err := s.RequireArchitectureAcceptance(ctx); err != nil && !(deferred && s.runtime.withdrawnBrowserDraft(ctx)) {
			return ctx, architectureAcceptanceStop(err)
		}
	}
	gate, block, err := s.architectureChangeGate(ctx, run, "", head, "delivery")
	if err != nil {
		return ctx, err
	}
	if deferArchitectureGate(run) && gate.NoArchitecture && s.runtime != nil && s.hasMandatoryArchitectureObligation(ctx, run) {
		if deferred {
			return ctx, architectureAcceptanceStop(&architectureDeliveryWait{revision: 1, head: head})
		}
		return ctx, architectureAcceptanceStop(projectcontext.ErrReviewPending)
	}
	if !block {
		if deferArchitectureGate(run) && gate.Contract.ID != "" {
			ctx = context.WithValue(ctx, deliveryArchitectureKey{}, gate.Contract)
		}
		return ctx, nil
	}
	var cause error = errors.New("architecture conformance failed at delivery")
	if deferred && gate.Contract.ID != "" {
		cause = &architectureDeliveryWait{revision: gate.Contract.Revision + 1, previous: gate.Contract.Digest, head: head}
	}
	return ctx, &DeliveryStopError{
		Reason: "The integrated work does not match the accepted architecture: " + strings.Join(limitArchitectureText(gate.Blocking), "; ") + ".",
		Next:   "Open Architecture in the Web Board to review a revision for the integrated code, then retry delivery.",
		Cause:  cause,
	}
}

func architectureAcceptanceStop(err error) error {
	return &DeliveryStopError{
		Reason: "Delivery needs an accepted architecture.",
		Next:   "Review and accept the architecture in the Web Board, then retry delivery.",
		Cause:  err,
	}
}

func (s *MarshalService) architectureChangeGate(ctx context.Context, run marshal.Run, task, candidate, stage string) (architectureGate, bool, error) {
	if s == nil || s.runtime == nil || s.runtime.store == nil {
		return architectureGate{NoArchitecture: true}, false, nil
	}
	mode, _ := s.EffectiveConformancePolicy(ctx, run)
	advisory := stage == "merge" && s.defersArchitecture(ctx, run)
	if mode == marshal.ConformanceOff {
		return architectureGate{}, false, nil
	}
	manual := architectureRecordOnly(run)
	gate, err := s.runtime.checkArchitectureChange(ctx, s.Repository, run.BaseCommit, candidate)
	if err != nil {
		if manual || advisory || mode == marshal.ConformanceWarn {
			return architectureGate{}, false, nil
		}
		return gate, false, err
	}
	if recordErr := s.runtime.recordArchitectureDrift(ctx, gate.Findings, task, candidate, stage, manual); recordErr != nil && !manual && !advisory && mode == marshal.ConformanceEnforce {
		return gate, false, recordErr
	}
	if manual {
		return architectureGate{}, false, nil
	}
	if advisory {
		// Keep the result as evidence. Recovery does not enforce its receipt.
		return gate, false, nil
	}
	return gate, mode == marshal.ConformanceEnforce && len(gate.Blocking) > 0, nil
}

func limitArchitectureText(blocking []string) []string {
	if len(blocking) <= architectureFindingLimit {
		return blocking
	}
	return append(append([]string(nil), blocking[:architectureFindingLimit]...), fmt.Sprintf("and %d more", len(blocking)-architectureFindingLimit))
}

// architectureIntentCurrentEdition reports staleness for an enforced merge
// binding. When the approved plan defers architecture, the binding is evidence
// only.
func (s *MarshalService) architectureIntentCurrentEdition(ctx context.Context, run marshal.Run, in *marshal.MergeIntent) string {
	if s == nil || s.runtime == nil || s.runtime.store == nil {
		if in.ArchitectureContract == "" {
			return ""
		}
		return "the accepted architecture cannot be read"
	}
	mode, _ := s.EffectiveConformancePolicy(ctx, run)
	// Manual, off and warn never block, so they bind nothing a publish needs.
	if architectureRecordOnly(run) || mode != marshal.ConformanceEnforce || s.defersArchitecture(ctx, run) {
		return ""
	}
	accepted, err := s.runtime.store.ReadAcceptedProjectContract(ctx, s.runtime.ProjectContractBinding())
	switch {
	case errors.Is(err, projectcontext.ErrReviewPending):
		if in.ArchitectureContract == "" {
			return ""
		}
		return "the accepted architecture changed"
	case err != nil:
		return "the accepted architecture cannot be read"
	case accepted.Digest == in.ArchitectureContract:
		return ""
	}
	return "the accepted architecture changed"
}

// architectureReceiptCurrentEdition re-runs enforced checks for a
// journaled merge unless the approved plan defers architecture to delivery.
func (s *MarshalService) architectureReceiptCurrentEdition(ctx context.Context, run marshal.Run, in *marshal.MergeIntent) string {
	if in.ArchitectureReceipt == "" || s == nil || s.runtime == nil || s.runtime.store == nil || s.defersArchitecture(ctx, run) {
		return ""
	}
	gate, err := s.runtime.checkArchitectureChange(ctx, s.Repository, run.BaseCommit, in.Candidate)
	if err != nil {
		return "the staged candidate cannot be checked again: " + err.Error()
	}
	if gate.Receipt != in.ArchitectureReceipt {
		return "the architecture check of the staged candidate no longer matches its receipt"
	}
	return ""
}

// withdrawnBrowserDraft reports whether the browser review holds an
// unaccepted draft of a project contract that is neither waiting for the
// owner nor accepted: a revision withdrawn before any decision. Such a page
// cannot be accepted, so it does not stand in for the owner's decision at
// delivery; the accepted contract is still checked against the integrated
// code, and a mismatch drafts a new revision for the owner.
func (r *Runtime) withdrawnBrowserDraft(ctx context.Context) bool {
	if r == nil || r.store == nil {
		return false
	}
	data, err := r.acceptedArchitectureContext(ctx, r.layout.Root)
	if err != nil || len(data) == 0 {
		return false
	}
	var packet struct {
		Status       string `json:"status"`
		Architecture struct {
			Source *struct {
				Digest string `json:"digest"`
			} `json:"source_contract"`
		} `json:"architecture"`
	}
	if json.Unmarshal(data, &packet) != nil || packet.Status == "accepted" || packet.Architecture.Source == nil || packet.Architecture.Source.Digest == "" {
		return false
	}
	digest := packet.Architecture.Source.Digest
	binding := r.ProjectContractBinding()
	accepted, err := r.store.ReadAcceptedProjectContract(ctx, binding)
	if err != nil || accepted.Digest == "" || accepted.Digest == digest {
		return false
	}
	if pending, found, err := r.store.ReadPendingProjectContract(ctx, binding, ""); err != nil || found && pending.Digest == digest {
		return false
	}
	_, applying, err := r.store.ReadOwnerAcceptedProjectContract(ctx, binding)
	return err == nil && !applying
}
