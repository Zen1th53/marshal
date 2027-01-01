package workers

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Git runs git in a folder: what it printed, what it complained about, and its
// exit code, or -1 when it did not run.
type Git func(ctx context.Context, dir string, args ...string) (out, says string, code int)

// Workers makes the folders in which workers work. The user's own folder is
// never one of them. Its caller lets only one call that makes or removes a
// folder run at a time.
type Workers struct {
	Git Git
	// Root holds the folders of all projects.
	Root string
}

// Place is the user's repository as a worker will find it.
type Place struct {
	Top    string // the repository's own folder
	Sub    string // the project's folder in it; mostly empty
	Base   string // the commit a worker starts from
	Branch string // the user's branch; empty when none is open
}

// Folder is where one worker works.
type Folder struct {
	Path   string // the worktree
	Work   string // the project's folder in it
	Branch string // empty for a folder without a branch
}

// In is a folder of the project in this copy of it.
func (f Folder) In(sub string) string { return filepath.Join(f.Path, filepath.FromSlash(sub)) }

// Look finds the repository of the project's folder. The text of an error is a
// sentence for the user, here and in all of this node.
func (w *Workers) Look(ctx context.Context, project string) (Place, error) {
	top, says, code := w.Git(ctx, project, "rev-parse", "--show-toplevel")
	if code < 0 {
		return Place{}, errors.New("Git could not open the project folder.")
	}
	if code != 0 {
		if strings.Contains(says, "dubious ownership") {
			return Place{}, errors.New("This folder belongs to another user of this computer, so Git does not open it.")
		}
		return Place{}, errors.New("This folder has no Git repository, and a worker needs one to work beside you.")
	}
	sub, _, _ := w.Git(ctx, project, "rev-parse", "--show-prefix")
	base, _, code := w.Git(ctx, project, "rev-parse", "--verify", "--quiet", "HEAD^{commit}")
	if code != 0 {
		return Place{}, errors.New("This Git repository has no commit yet, and a worker starts from the last commit.")
	}
	branch, _, _ := w.Git(ctx, project, "symbolic-ref", "--quiet", "--short", "HEAD")
	return Place{
		Top:    strings.TrimSuffix(top, "\n"),
		Sub:    strings.TrimSuffix(sub, "\n"),
		Base:   strings.TrimSpace(base),
		Branch: strings.TrimSpace(branch),
	}, nil
}

// Unsaved reports whether the user has changes that are in no commit.
func (w *Workers) Unsaved(ctx context.Context, p Place) bool {
	status, _, _ := w.Git(ctx, p.Top, "status", "--porcelain")
	return status != ""
}

// Plan names the folder and ref before Git creates either one.
func (w *Workers) Plan(ctx context.Context, p Place, id, title string) Folder {
	return Folder{Path: w.path(p, id), Branch: w.branch(ctx, p.Top, id, title)}
}

// Start creates the previously recorded worker folder and branch.
func (w *Workers) Start(ctx context.Context, p Place, planned Folder) (Folder, error) {
	f, err := w.add(ctx, p, planned.Path, p.Base, "-b", planned.Branch)
	f.Branch = planned.Branch
	return f, err
}

// Reuse puts the folder of an ended worker on the planned branch.
// Nothing may be left there that is in no commit.
func (w *Workers) Reuse(ctx context.Context, p Place, path, branch string) (Folder, error) {
	if status, says, code := w.Git(ctx, path, "status", "--porcelain"); code != 0 || status != "" {
		return Folder{}, errors.New("The worker's folder cannot be used again: " + reason(says))
	}
	if _, says, code := w.Git(ctx, path, "checkout", "--quiet", "-b", branch, p.Base); code != 0 {
		return Folder{}, errors.New("The worker's folder cannot be used again: " + reason(says))
	}
	f := Folder{Path: path, Branch: branch}
	f.Work = f.In(p.Sub)
	return f, nil
}

func (w *Workers) branch(ctx context.Context, top, id, title string) string {
	branch := "marshal/" + name(title) + id
	if _, _, code := w.Git(ctx, top, "show-ref", "--verify", "--quiet", "refs/heads/marshal"); code == 0 {
		// Git cannot have a branch "marshal" and one below it.
		branch = strings.Replace(branch, "/", "-", 1)
	}
	return branch
}

// Show makes a folder without a branch in which the commit can be read.
func (w *Workers) Show(ctx context.Context, p Place, id, commit string) (Folder, error) {
	return w.add(ctx, p, w.path(p, id), commit, "--detach")
}

func (w *Workers) path(p Place, id string) string {
	sum := sha256.Sum256([]byte(p.Top))
	return filepath.Join(w.Root, fmt.Sprintf("%s-%x", name(filepath.Base(p.Top))+"project", sum[:4]), id)
}

func (w *Workers) add(ctx context.Context, p Place, path, commit string, how ...string) (Folder, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return Folder{}, fmt.Errorf("A folder for the worker could not be made in %s.", w.Root)
	}
	args := append(append([]string{"worktree", "add"}, how...), path, commit)
	if _, says, code := w.Git(ctx, p.Top, args...); code != 0 {
		return Folder{}, errors.New("Git could not make a folder for the worker: " + reason(says))
	}
	f := Folder{Path: path}
	f.Work = f.In(p.Sub)
	// The project's folder may be in no commit yet.
	if err := os.MkdirAll(f.Work, 0o700); err != nil {
		return f, errors.New("The project's folder could not be made for the worker.")
	}
	return f, nil
}

// Settle puts everything the worker left into its branch, whatever it did with
// git itself. The worker must have ended.
func (w *Workers) Settle(ctx context.Context, f Folder, title string) error {
	lost := func(says string) error {
		return fmt.Errorf("Check the worker folder %s: %s", f.Path, reason(says))
	}
	if !w.Owns(ctx, f) {
		return lost("the worker left its branch. Check the folder before continuing.")
	}
	if _, says, code := w.Git(ctx, f.Path, "add", "--all"); code != 0 {
		return lost(says)
	}
	_, diagnostic, merge := w.Git(ctx, f.Path, "rev-parse", "--verify", "--quiet", "MERGE_HEAD")
	if merge != 0 && merge != 1 {
		return lost(diagnostic)
	}
	_, says, code := w.Git(ctx, f.Path, "diff", "--cached", "--quiet")
	if code != 0 && code != 1 {
		return lost(says)
	}
	if merge == 0 || code == 1 {
		if !w.Owns(ctx, f) {
			return lost("the worker left its branch. Check the folder before continuing.")
		}
		if merge == 0 {
			title = "Bring in the user's branch"
		}
		if _, says, code := w.Git(ctx, f.Path, "commit", "--quiet", "--no-verify", "--no-gpg-sign", "-m", title); code != 0 {
			return lost(says)
		}
	}
	if !w.Owns(ctx, f) {
		return lost("the worker left its branch. Check the folder before continuing.")
	}
	return nil
}

// Owns checks the full symbolic name even when two branches share a tip.
func (w *Workers) Owns(ctx context.Context, f Folder) bool {
	ref, _, code := w.Git(ctx, f.Path, "symbolic-ref", "--quiet", "HEAD")
	return code == 0 && f.Branch != "" && strings.TrimSpace(ref) == "refs/heads/"+f.Branch
}

// Clear removes a worker's folder; its branch stays. A folder with files that
// are in no commit stays too, but files that git ignores do not count and go.
func (w *Workers) Clear(ctx context.Context, top, path string) {
	w.Git(ctx, top, "worktree", "remove", path)
}

// Drop removes a folder made by Show with everything in it.
func (w *Workers) Drop(ctx context.Context, top, path string) {
	w.Git(ctx, top, "worktree", "remove", "--force", path)
}

var notInNames = regexp.MustCompile(`[^a-z0-9]+`)

// name makes a short piece of a branch or folder name, ending in "-", or empty.
func name(title string) string {
	s := strings.Trim(notInNames.ReplaceAllString(strings.ToLower(title), "-"), "-")
	if len(s) > 32 {
		s = strings.Trim(s[:32], "-")
	}
	if s == "" {
		return ""
	}
	return s + "-"
}

// Only known diagnostics are safe to show. Git can echo arbitrary file contents.
func reason(says string) string {
	switch {
	case strings.Contains(says, "No space left on device"):
		return "the disk is full."
	case strings.Contains(says, "Permission denied"):
		return "Git does not have permission."
	case strings.Contains(says, "index.lock"):
		return "the Git index is locked."
	case strings.HasPrefix(says, "Git could not find the filter program "):
		return says
	case strings.HasPrefix(says, "the worker left its branch."):
		return "the worker left its branch. Check the folder before continuing."
	default:
		return "Git could not complete the operation."
	}
}
