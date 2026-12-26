package architecture

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/Zen1th53/marshal/internal/architecture/conform"
	"github.com/Zen1th53/marshal/internal/architecture/files"
	"github.com/Zen1th53/marshal/internal/architecture/links"
	"github.com/Zen1th53/marshal/internal/architecture/problems"
	"github.com/Zen1th53/marshal/internal/architecture/revisions"
	"github.com/Zen1th53/marshal/internal/architecture/tree"
)

// Conform holds the code at a commit against the newest accepted map; "" means
// the files as they are now, and that report is kept for LastReport and Problems.
func (p *Project) Conform(ctx context.Context, commit string) (Report, error) {
	r, state, err := p.check(ctx, commit)
	if err != nil {
		return Report{}, err
	}
	if commit == "" {
		if err := p.compared.Keep(problems.Report{Revision: r.of.Number, Digest: r.of.Digest, State: state, Made: r.made, Findings: r.found}); err != nil {
			return Report{}, err
		}
	}
	return report(r.of.Number, r.made, r.found), nil
}

// checked is a comparison that nobody has kept.
type checked struct {
	of    revisions.Revision
	made  time.Time
	found []problems.Finding
}

// check compares like Conform and keeps nothing. The tools of an engine use it: one that
// only advises has them too, and what the user sees as the last comparison is the user's.
func (p *Project) check(ctx context.Context, commit string) (checked, string, error) {
	r, err := p.accepted()
	if err != nil {
		return checked{}, "", err
	}
	found, state, err := p.compare(ctx, r.Map, commit)
	return checked{of: r, made: time.Now().UTC(), found: found}, state, err
}

// ConformSince tells only what the work from the commit base to the commit changed
// for the worse: the differences at commit that were not at base yet.
func (p *Project) ConformSince(ctx context.Context, base, commit string) (Report, error) {
	r, err := p.accepted()
	if err != nil {
		return Report{}, err
	}
	before, _, err := p.compare(ctx, r.Map, base)
	if err != nil {
		return Report{}, err
	}
	after, _, err := p.compare(ctx, r.Map, commit)
	if err != nil {
		return Report{}, err
	}
	old := map[string]bool{}
	for _, f := range before {
		old[f.Key] = true
	}
	after = slices.DeleteFunc(after, func(f problems.Finding) bool { return old[f.Key] })
	return report(r.Number, time.Now().UTC(), after), nil
}

// LastReport returns the last comparison with the files in the folder, also after a
// restart. found is false when there was none. Report.Old says that files or the
// accepted map have changed since.
func (p *Project) LastReport(ctx context.Context) (last Report, found bool, err error) {
	kept, err := p.compared.Last()
	if err != nil || kept == nil {
		return Report{}, false, err
	}
	out := report(kept.Revision, kept.Made, kept.Findings)
	r, err := p.accepted()
	if err != nil {
		return Report{}, false, err
	}
	tree, err := files.Folder(ctx, p.folder)
	if err != nil {
		return Report{}, false, err
	}
	out.Old = r.Digest != kept.Digest || stateOf(tree.Files) != kept.State
	return out, true, nil
}

// Problems lists the differences between the code and the map, from the comparison
// that first had them on: first those that are there, then those that are gone.
func (p *Project) Problems() ([]Problem, error) {
	all, err := p.compared.All()
	if err != nil {
		return nil, err
	}
	var out []Problem
	for _, f := range all {
		x := Problem{ID: f.Key, Finding: plainFinding(f.Finding), State: ProblemOpen, Since: f.Since}
		switch {
		case !f.Gone.IsZero():
			x.State = ProblemFixed
		case f.Planned:
			x.State = ProblemPlanned
		}
		out = append(out, x)
	}
	return out, nil
}

// PlanProblem marks an open problem as one that will be mended, or takes the mark
// away. Whether it is fixed only the next comparison says.
func (p *Project) PlanProblem(id string, planned bool) error { return p.compared.Plan(id, planned) }

func (p *Project) accepted() (revisions.Revision, error) {
	r, err := p.book.Newest(true)
	if errors.Is(err, ErrNoMap) {
		return r, errors.New("no map was accepted yet, so there is nothing to compare the code with")
	}
	return r, err
}

// stateOf changes when a file comes, goes or is written.
func stateOf(list []files.File) string {
	sum := sha256.New()
	for _, f := range list {
		fmt.Fprintf(sum, "%s\n%d %d\n", f.Path, f.Size, f.Stamp)
	}
	return hex.EncodeToString(sum.Sum(nil))
}

func (p *Project) compare(ctx context.Context, m revisions.Map, commit string) ([]problems.Finding, string, error) {
	list, uses, unread, err := p.code(ctx, commit)
	if err != nil {
		return nil, "", err
	}
	var in conform.Input
	for _, x := range m.Parts {
		in.Parts = append(in.Parts, conform.Part{ID: x.ID, Name: x.Name, Parent: x.Parent, Files: x.Files})
	}
	for _, x := range m.Lines {
		in.Lines = append(in.Lines, conform.Line{ID: x.ID, From: x.From, To: x.To, Stated: x.Stated})
	}
	for _, f := range list {
		in.Files = append(in.Files, conform.File{Path: f.Path, Source: f.Source, Other: f.Source && !links.Reads(f.Path) && !links.UsesNothing(f.Path)})
	}
	for _, u := range uses {
		in.Uses = append(in.Uses, conform.Use(u))
	}
	for _, x := range unread {
		in.Unread = append(in.Unread, conform.Finding{File: x.File, At: x.Line, Text: x.Text})
	}
	var out []problems.Finding
	for _, f := range conform.Compare(in) {
		out = append(out, problems.Finding{Key: f.Key, Part: f.Part, Line: f.Line, File: f.File, At: f.At, Text: f.Text, Unknown: f.Unknown})
	}
	return out, stateOf(list), nil
}

func report(revision int, made time.Time, found []problems.Finding) Report {
	out := Report{Revision: revision, Made: made, Matches: true}
	for _, f := range found {
		out.Findings = append(out.Findings, plainFinding(f))
		out.Matches = out.Matches && f.Unknown
	}
	return out
}

func plainFinding(f problems.Finding) Finding {
	return Finding{Part: f.Part, Line: f.Line, File: f.File, At: f.At, Text: f.Text, Unknown: f.Unknown}
}

// inspectTree keeps empty folders in the provisional tree even though
// they have no entry in the code reader's list of files.
func (p *Project) inspectTree(ctx context.Context, list []files.File, uses []links.Use, unread []links.Problem) (TreeReading, error) {
	var unknown []tree.Finding
	var folders, names []string
	err := filepath.WalkDir(p.folder, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			if name == p.folder {
				return err
			}
			rel, e := filepath.Rel(p.folder, name)
			if e == nil && !files.Hidden(filepath.ToSlash(rel)) {
				unknown = append(unknown, tree.Finding{File: filepath.ToSlash(rel), Reason: "This folder could not be read."})
			}
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if !d.IsDir() {
			return nil
		}
		dir, err := filepath.Rel(p.folder, name)
		if err != nil {
			return err
		}
		dir = filepath.ToSlash(dir)
		if files.Hidden(dir) {
			return fs.SkipDir
		}
		if dir == "." {
			dir = ""
		}
		folders = append(folders, dir)
		return nil
	})
	if err != nil {
		return TreeReading{}, err
	}
	for _, f := range list {
		names = append(names, f.Path)
		if f.Source && !links.Reads(f.Path) && !links.UsesNothing(f.Path) {
			unknown = append(unknown, tree.Finding{File: f.Path, Reason: "This language is not covered."})
		}
	}
	for _, x := range unread {
		unknown = append(unknown, tree.Finding{File: x.File, Line: x.Line, Reason: x.Text})
	}
	var resolved []tree.Use
	for _, u := range uses {
		resolved = append(resolved, tree.Use(u))
	}
	return tree.Inspect(folders, names, resolved, unknown), ctx.Err()
}

func (p *Project) keepBaseline(reading TreeReading) error {
	if _, err := p.TreeBaseline(); errors.Is(err, fs.ErrNotExist) {
		data, err := json.Marshal(reading)
		if err != nil {
			return err
		}
		return replace(filepath.Join(p.keep, "tree-start.json"), data)
	} else if err != nil {
		return err
	}
	return nil
}

// TreeBaseline returns the first provisional reading, even after growth.
func (p *Project) TreeBaseline() (TreeReading, error) {
	data, err := os.ReadFile(filepath.Join(p.keep, "tree-start.json"))
	if err != nil {
		return TreeReading{}, err
	}
	var reading TreeReading
	err = json.Unmarshal(data, &reading)
	return reading, err
}
