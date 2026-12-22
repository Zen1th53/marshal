package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"
)

// The owner can look at more than the diff of one task: the working tree, the
// branch against the one it left, and a recent commit. All are read with Git and
// change nothing, the index included.

const (
	// DiffSourceTree and DiffSourceBranch are two sources by name; every other
	// source is a full commit ID.
	DiffSourceTree   = "tree"
	DiffSourceBranch = "branch"

	diffSourceMaxBytes = 2 << 20
	diffSourceCommits  = 20
)

// ErrDiffSourceGone means that the source is not there any more.
var ErrDiffSourceGone = errors.New("this diff is not there any more")

// DiffSource is one thing the owner can choose to look at.
type DiffSource struct{ ID, Label string }

// SourceDiff is the whole patch of a source. Cut means that its end is left out.
type SourceDiff struct {
	Text string
	Cut  bool
}

var patchArgs = []string{"--no-ext-diff", "--no-textconv", "--no-renames", "--no-color", "--patch"}

// ListDiffSources names the sources of the repository of dir. One that has
// nothing to compare with is left out.
func ListDiffSources(ctx context.Context, dir string) ([]DiffSource, error) {
	if _, _, err := diffGit(ctx, dir, 4096, "rev-parse", "--git-dir"); err != nil {
		return nil, err
	}
	out := []DiffSource{{DiffSourceTree, "Working tree"}}
	if branch, against, _, ok := branchBase(ctx, dir); ok {
		out = append(out, DiffSource{DiffSourceBranch, "Branch " + branch + " against " + against})
	}
	log, _, err := diffGit(ctx, dir, 64<<10, "log", "-"+strconv.Itoa(diffSourceCommits), "--no-show-signature", "--no-color", "--format=%H%x00%s")
	if err != nil {
		return out, nil // a repository without a commit
	}
	for _, line := range strings.Split(log, "\n") {
		if id, subject, ok := strings.Cut(line, "\x00"); ok && commitID(id) {
			out = append(out, DiffSource{id, id[:9] + " " + strings.ToValidUTF8(subject, "?")})
		}
	}
	return out, nil
}

// branchBase is the branch that is checked out, the one it is compared with and
// the commit where the two part.
func branchBase(ctx context.Context, dir string) (branch, against, base string, ok bool) {
	line := func(args ...string) string {
		out, cut, err := diffGit(ctx, dir, 4096, args...)
		if err != nil || cut {
			return ""
		}
		return strings.TrimSpace(out)
	}
	if branch = line("symbolic-ref", "--quiet", "--short", "HEAD"); branch == "" {
		return "", "", "", false
	}
	refs := []string{line("symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD"), "main", "master"}
	for _, ref := range refs {
		if ref == "" || line("rev-parse", "--verify", "--quiet", ref+"^{commit}") == "" {
			continue
		}
		if strings.TrimPrefix(ref, "origin/") == branch {
			// On the main branch the question is what is not pushed yet.
			if ref = line("rev-parse", "--abbrev-ref", "--symbolic-full-name", "@{upstream}"); ref == "" {
				return "", "", "", false
			}
		}
		base = line("merge-base", ref, "HEAD")
		return branch, ref, base, commitID(base)
	}
	return "", "", "", false
}

// ReadDiffSource reads the diff of one source.
func ReadDiffSource(ctx context.Context, dir, id string) (SourceDiff, error) {
	with := func(args ...string) []string { return append(args, patchArgs...) }
	switch {
	case id == DiffSourceTree:
		return treeDiff(ctx, dir)
	case id == DiffSourceBranch:
		_, _, base, ok := branchBase(ctx, dir)
		if !ok {
			return SourceDiff{}, ErrDiffSourceGone
		}
		return patch(ctx, dir, diffSourceMaxBytes, append(with("diff"), base, "HEAD", "--")...)
	case commitID(id):
		// A merge shows what it brought to the branch it was made on.
		return patch(ctx, dir, diffSourceMaxBytes, append(with("show", "--no-show-signature", "--format=", "--first-parent", "-m"), id, "--")...)
	}
	return SourceDiff{}, ErrDiffSourceGone
}

func patch(ctx context.Context, dir string, limit int, args ...string) (SourceDiff, error) {
	text, cut, err := diffGit(ctx, dir, limit, args...)
	if err != nil {
		return SourceDiff{}, err
	}
	text = strings.TrimLeft(text, "\n")
	if cut {
		// Half a line could hold half of a secret, which nothing would mask.
		text = text[:strings.LastIndexByte(text, '\n')+1]
	}
	return SourceDiff{Text: strings.ToValidUTF8(text, "?"), Cut: cut}, nil
}

// treeDiff is what is not committed: changes, staged or not, then new files.
func treeDiff(ctx context.Context, dir string) (SourceDiff, error) {
	against := "HEAD"
	if _, _, err := diffGit(ctx, dir, 4096, "rev-parse", "--verify", "--quiet", "HEAD"); err != nil {
		against = "--cached" // no commit yet: what is staged is all that Git can compare
	}
	d, err := patch(ctx, dir, diffSourceMaxBytes, append(append([]string{"diff"}, patchArgs...), against, "--")...)
	if err != nil || d.Cut {
		return d, err
	}
	names, cut, err := diffGit(ctx, dir, DiffMaxTotalBytes, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return SourceDiff{}, err
	}
	if d.Cut = cut; cut {
		names = names[:strings.LastIndexByte(names, 0)+1]
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return SourceDiff{}, err
	}
	defer root.Close()
	var b strings.Builder
	b.WriteString(d.Text)
	for i, name := range strings.Split(names, "\x00") {
		if name == "" {
			continue
		}
		if i >= DiffMaxFiles || b.Len() >= diffSourceMaxBytes || ctx.Err() != nil {
			d.Cut = true
			break
		}
		b.WriteString(newFilePatch(root, name))
	}
	d.Text = b.String()
	return d, ctx.Err()
}

// newFilePatch shows a file that Git does not know yet as an added one.
func newFilePatch(root *os.Root, name string) string {
	shown := filepath.ToSlash(name)
	if strings.ContainsAny(shown, "\n\r\t\"") || !utf8.ValidString(shown) {
		shown = strings.Trim(strconv.Quote(shown), `"`)
	}
	head := fmt.Sprintf("diff --git a/%s b/%s\nnew file\n--- /dev/null\n+++ b/%s\n", shown, shown, shown)
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() {
		return head + "(not a regular file)\n"
	}
	if info.Size() > DiffMaxFileBytes {
		return head + fmt.Sprintf("(%d bytes, too large to show here)\n", info.Size())
	}
	data, err := root.ReadFile(name)
	if err != nil {
		return head + "(could not be read)\n"
	}
	if strings.IndexByte(string(data), 0) >= 0 || !utf8.Valid(data) {
		return head + "Binary file\n"
	}
	if len(data) == 0 {
		return head
	}
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	return head + fmt.Sprintf("@@ -0,0 +1,%d @@\n+", len(lines)) + strings.Join(lines, "\n+") + "\n"
}
