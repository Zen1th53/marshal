package deliver

import (
	"context"
	"slices"
	"strings"
)

// What a merge would meet, looked up before anybody orders it. Nothing here changes
// anything of the user.

// Tips are the last commits of all branches, by name.
func Tips(ctx context.Context, git Git, top string) (map[string]string, bool) {
	out, _, code := git(ctx, top, "for-each-ref", "--format=%(objectname) %(refname:lstrip=2)", "refs/heads")
	tips := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		tip, name, _ := strings.Cut(line, " ")
		tips[name] = tip
	}
	return tips, code == 0
}

// Writes are the files of the user's branch that a merge of two commits would write or
// take away. There are none when it would be refused for a conflict. It is false when git
// cannot tell.
func Writes(ctx context.Context, git Git, top, ours, theirs string) ([]string, bool) {
	if Has(ctx, git, top, theirs, ours) {
		return nil, true
	}
	out, _, code := git(ctx, top, "merge-tree", "--write-tree", "--name-only", "--no-messages", "-z", ours, theirs)
	if code != 0 {
		return nil, code == 1
	}
	tree, _, _ := strings.Cut(strings.TrimRight(out, "\n"), "\x00")
	out, _, code = git(ctx, top, "diff-tree", "-r", "-z", "--name-only", "--no-renames", ours, tree)
	return split(out), code == 0
}

// Own are those of these files that have changes of the user in no commit, so that git
// would refuse to write them. It looks at no other file, because it is asked often.
func Own(ctx context.Context, git Git, folder string, files []string) (own []string, known bool) {
	for some := range slices.Chunk(files, 500) { // a command can only be so long
		out, _, code := git(ctx, folder, append([]string{"--literal-pathspecs", "status", "--porcelain", "-z", "--no-renames",
			"--untracked-files=all", "--ignored=traditional", "--ignore-submodules=all", "--"}, some...)...)
		if code != 0 {
			return nil, false
		}
		for _, line := range split(out) {
			// Git writes a file again that is only gone from the folder.
			if len(line) > 3 && line[:2] != " D" && slices.Contains(some, line[3:]) {
				own = append(own, line[3:])
			}
		}
	}
	slices.Sort(own)
	return own, true
}

func split(out string) []string {
	if out == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(out, "\x00"), "\x00")
}
