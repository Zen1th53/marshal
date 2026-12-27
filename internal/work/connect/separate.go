package connect

import (
	"context"
	"path"
	"strings"
	"unicode"
)

// Separate restores one ordered parent edit in a settled worker copy.
// The original edit remains in tip. The caller must settle again and
// check the entire remaining change before offering a connection.
func Separate(ctx context.Context, git Git, dir, sub, folder, base, tip, order string) string {
	if folder == "" || folder == "." || base == "" || tip == "" {
		return ""
	}
	out, _, code := git(ctx, dir, "diff-tree", "-r", "-z", "--no-renames", "--name-status", base, tip)
	if code != 0 {
		return ""
	}
	var parent string
	var inside bool
	fields := strings.Split(strings.TrimSuffix(out, "\x00"), "\x00")
	for len(fields) > 0 {
		if len(fields) < 2 {
			return ""
		}
		status := fields[0]
		file, ok := strings.CutPrefix(fields[1], sub)
		fields = fields[2:]
		if !ok {
			return ""
		}
		if strings.HasPrefix(file, folder+"/") {
			inside = true
			continue
		}
		if parent != "" || path.Dir(file) != path.Dir(folder) || !source(file) || !permits(folder, file, status) || !named(order, file) {
			return ""
		}
		parent = file
	}
	if !inside || parent == "" {
		return ""
	}
	// Never overwrite edits made since the worker finished.
	for _, args := range [][]string{{"diff", "--quiet", tip, "--"}, {"diff", "--cached", "--quiet", tip, "--"}} {
		if _, _, code := git(ctx, dir, args...); code != 0 {
			return ""
		}
	}
	if _, _, code := git(ctx, dir, "--literal-pathspecs", "restore", "--source="+base, "--staged", "--worktree", "--", sub+parent); code != 0 {
		return ""
	}
	return parent
}

func named(order, file string) bool {
	for _, word := range strings.FieldsFunc(order, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("./_-", r)
	}) {
		word = strings.TrimSuffix(word, ".")
		if word == file || word == path.Base(file) {
			return true
		}
	}
	return false
}
