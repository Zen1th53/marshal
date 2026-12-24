package deliver

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// Git runs git in a folder: what it printed, what it complained about, and its
// exit code, or -1 when it did not run.
type Git func(ctx context.Context, dir string, args ...string) (out, says string, code int)

// File is one changed file.
type File struct {
	Path           string
	Was            string // the earlier path of a renamed file, or empty
	Change         string // "added", "changed", "deleted" or "renamed"
	Added, Removed int
	Binary         bool // it has no lines to show
	Lines          []Line
}

// Line is one line of a changed file.
type Line struct {
	Kind     string // "same", "added" or "removed"
	Old, New int    // its number before and after; 0 when it is not there
	Text     string
}

// compare are the arguments of a diff that the user's own settings do not bend.
var compare = []string{"diff", "--no-color", "--no-ext-diff", "--no-textconv", "--submodule=short", "--find-renames"}

// Patch is the difference between two commits as git prints it.
func Patch(ctx context.Context, git Git, top, from, to string) (string, error) {
	out, says, code := git(ctx, top, append(append([]string{}, compare...), "--patch", from, to, "--")...)
	if code < 0 && ctx.Err() == nil {
		return "", errors.New("The changes cannot be shown. " + says)
	}
	if code != 0 {
		return "", errors.New("Git could not compare this work with where it started.")
	}
	return out, nil
}

// Diff is the difference between two commits as data.
func Diff(ctx context.Context, git Git, top, from, to string) ([]File, error) {
	patch, err := Patch(ctx, git, top, from, to)
	if err != nil {
		return nil, err
	}
	raw, _, code := git(ctx, top, append(append([]string{}, compare...), "--raw", "-z", from, to, "--")...)
	if code != 0 {
		return nil, errors.New("Git could not list the changed files.")
	}
	// Both lists have the same order. The names come from raw, where they stand as
	// they are. A line of a file always has a sign before it, so none can look like
	// the start of a section.
	sections := strings.Split("\n"+patch, "\ndiff --git ")[1:]
	next := func() string {
		if len(sections) == 0 {
			return ""
		}
		first := sections[0]
		sections = sections[1:]
		return first
	}
	var files []File
	fields := strings.Split(raw, "\x00")
	for i := 0; i+1 < len(fields); {
		about := strings.Fields(fields[i])
		if len(about) < 5 {
			return nil, errors.New("Git listed the changed files in a way Marshal does not know.")
		}
		f := File{Path: fields[i+1], Change: "changed"}
		i += 2
		switch about[4][0] {
		case 'A':
			f.Change = "added"
		case 'D':
			f.Change = "deleted"
		case 'R':
			if i < len(fields) {
				f.Change, f.Was, f.Path = "renamed", f.Path, fields[i]
				i++
			}
		}
		read(&f, next())
		if about[4][0] == 'T' { // a file became a link or the other way: two sections
			read(&f, next())
		}
		files = append(files, f)
	}
	return files, nil
}

// read adds the lines of one section of a patch to f.
func read(f *File, section string) {
	var before, after, oldLeft, newLeft int
	for _, line := range strings.Split(section, "\n") {
		if oldLeft <= 0 && newLeft <= 0 {
			if strings.HasPrefix(line, "Binary files ") {
				f.Binary = true
			}
			if strings.HasPrefix(line, "@@ ") {
				before, oldLeft, after, newLeft = hunk(line)
			}
			continue
		}
		if strings.HasPrefix(line, "\\") { // "\ No newline at end of file"
			continue
		}
		if line == "" { // git can be set to leave out the sign of an empty line
			line = " "
		}
		l := Line{Text: strings.TrimSuffix(line[1:], "\r")}
		switch line[0] {
		case '+':
			l.Kind, l.New = "added", after
			f.Added++
		case '-':
			l.Kind, l.Old = "removed", before
			f.Removed++
		default:
			l.Kind, l.Old, l.New = "same", before, after
		}
		if l.Kind != "added" {
			before++
			oldLeft--
		}
		if l.Kind != "removed" {
			after++
			newLeft--
		}
		f.Lines = append(f.Lines, l)
	}
}

// hunk reads "@@ -10,3 +12 @@": a length that is left out is 1.
func hunk(line string) (oldStart, oldLength, newStart, newLength int) {
	parts := strings.Fields(line)
	one := func(s string) (start, length int) {
		if n, _ := fmt.Sscanf(s[1:], "%d,%d", &start, &length); n < 2 {
			length = 1
		}
		return
	}
	oldStart, oldLength = one(parts[1])
	newStart, newLength = one(parts[2])
	return
}

// Names are the changed files between two commits, also when their lines are too
// many to read.
func Names(ctx context.Context, git Git, top, from, to string) ([]string, error) {
	out, _, code := git(ctx, top, append(append([]string{}, compare...), "--name-only", "-z", from, to, "--")...)
	if code != 0 {
		return nil, errors.New("Git could not list the changed files.")
	}
	if out = strings.TrimSuffix(out, "\x00"); out == "" {
		return nil, nil
	}
	return strings.Split(out, "\x00"), nil
}

// Count says how many files and lines differ between two commits.
func Count(ctx context.Context, git Git, top, from, to string) (files, added, removed int, err error) {
	out, _, code := git(ctx, top, append(append([]string{}, compare...), "--numstat", from, to, "--")...)
	if code != 0 {
		return 0, 0, 0, errors.New("Git could not count what was changed.")
	}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if line == "" {
			continue
		}
		files++
		var more, less int
		if n, _ := fmt.Sscanf(line, "%d %d", &more, &less); n == 2 { // "-" for a binary file
			added, removed = added+more, removed+less
		}
	}
	return files, added, removed, nil
}
