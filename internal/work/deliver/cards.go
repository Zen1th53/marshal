package deliver

import (
	"context"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/work/deliver/cards"
)

// Text is a file for Put.
type Text struct{ Path, Mode, Text string }

// Put writes a tree like another one, but with these files in it. It touches no folder and no list of
// files of the user.
type Put func(ctx context.Context, top, tree string, files []Text) (string, error)

// together is the tree of two commits. Git takes changes in neighbouring lines as a conflict, and
// Marshal itself writes into the cards of a branch while a worker has it. So where nothing but cards is
// in conflict, they are joined by what they say. When code is 1, conflict has the files.
func together(ctx context.Context, git Git, put Put, top, ours, theirs string) (tree string, conflict []string, says string, code int) {
	out, says, code := git(ctx, top, "merge-tree", "--write-tree", "--name-only", "--no-messages", "-z", ours, theirs)
	parts := strings.Split(strings.TrimRight(out, "\x00\n"), "\x00")
	if code != 1 {
		return parts[0], nil, says, code
	}
	conflict = parts[1:]
	if put == nil || len(conflict) == 0 || slices.ContainsFunc(conflict, func(file string) bool { return path.Base(file) != cards.Name }) {
		return "", conflict, says, code
	}
	out, _, again := git(ctx, top, "merge-tree", "--write-tree", "--messages", "-z", ours, theirs)
	files, ok := joinCards(ctx, git, top, out)
	if again != 1 || !ok {
		return "", conflict, says, code
	}
	tree, err := put(ctx, top, parts[0], files)
	if err != nil {
		return "", nil, err.Error(), -1
	}
	return tree, nil, "", 0
}

// joinCards reads what merge-tree prints of a conflict. It is false when anything in it is more than
// two versions of a card that was there before.
func joinCards(ctx context.Context, git Git, top, out string) (files []Text, ok bool) {
	_, rest, _ := strings.Cut(out, "\x00")
	stages, messages, ok := strings.Cut(rest, "\x00\x00")
	if !ok {
		return nil, false
	}
	type version struct{ mode, object string }
	versions := map[string]*[3]version{}
	for entry := range strings.SplitSeq(stages, "\x00") {
		about, file, _ := strings.Cut(entry, "\t")
		is := strings.Fields(about)
		if len(is) != 3 || len(is[2]) != 1 || is[2] < "1" || is[2] > "3" {
			return nil, false
		}
		if versions[file] == nil {
			versions[file] = new([3]version)
			files = append(files, Text{Path: file})
		}
		versions[file][is[2][0]-'1'] = version{is[0], is[1]}
	}
	// Each message: how many files, their names, its kind, and a text.
	for fields := strings.Split(messages, "\x00"); len(fields) > 3; fields = fields[4:] {
		if fields[0] != "1" || fields[2] != "Auto-merging" && fields[2] != "CONFLICT (contents)" {
			return nil, false
		}
	}
	for i := range files {
		var texts [3]string
		for at, v := range versions[files[i].Path] {
			if v.mode != "100644" && v.mode != "100755" || v.mode != versions[files[i].Path][0].mode {
				return nil, false
			}
			text, _, code := git(ctx, top, "cat-file", "blob", v.object)
			if code != 0 {
				return nil, false
			}
			texts[at], files[i].Mode = text, v.mode
		}
		if files[i].Text, ok = cards.Merge(texts[0], texts[1], texts[2]); !ok {
			return nil, false
		}
	}
	return files, true
}

// NameBranches gives the cards that are the first ones of their folders the branches in there which the
// user's branch had already: whoever wrote such a card may not have seen them. ours is the tip of the
// user's branch and made the merge into it. It returns made itself when no name is missing, and also
// when that cannot be found out: no work is refused for it.
func NameBranches(ctx context.Context, git Git, put Put, top, ours, made, title string) string {
	out, _, code := git(ctx, top, "diff-tree", "-r", "-z", "--name-only", "--no-renames", "--diff-filter=A", ours, made)
	first := slices.DeleteFunc(split(out), func(file string) bool { return !treeCard(file) })
	if code != 0 || len(first) == 0 {
		return made
	}
	var there [2]map[string]string // the mode of each card of ours and of made
	for i, commit := range []string{ours, made} {
		out, _, code := git(ctx, top, "ls-tree", "-r", "-z", "--full-tree", commit)
		if code != 0 {
			return made
		}
		there[i] = map[string]string{}
		for _, entry := range split(out) {
			about, file, _ := strings.Cut(entry, "\t")
			if mode, _, _ := strings.Cut(about, " "); treeCard(file) && (mode == "100644" || mode == "100755") {
				there[i][file] = mode
			}
		}
	}
	var files []Text
	for _, file := range first {
		var children []string
		for _, card := range slices.Sorted(maps.Keys(there[0])) {
			branch := path.Dir(card)
			if branch != "." && path.Dir(branch) == path.Dir(file) && there[1][card] != "" && cards.Child(path.Base(branch)) {
				children = append(children, path.Base(branch))
			}
		}
		if len(children) == 0 || there[1][file] == "" {
			continue
		}
		text, _, code := git(ctx, top, "show", made+":"+file)
		if named, missing := cards.Naming(text, children); code == 0 && missing {
			files = append(files, Text{Path: file, Mode: there[1][file], Text: named})
		}
	}
	if len(files) == 0 {
		return made
	}
	tree, err := put(ctx, top, made, files)
	if err != nil {
		return made
	}
	named, _, code := git(ctx, top, "commit-tree", tree, "-p", made, "-m", title)
	if code != 0 || strings.TrimSpace(named) == "" {
		return made
	}
	return strings.TrimSpace(named)
}

// treeCard reports whether a file is a card that the check of the tree reads. Data for tests, the
// folders of tools and the packages of others are no part of the tree.
func treeCard(file string) bool {
	folders, name := path.Split(file)
	return name == cards.Name && !slices.ContainsFunc(strings.Split(folders, "/"), func(folder string) bool {
		return strings.HasPrefix(folder, ".") || folder == "testdata" ||
			slices.Contains([]string{"node_modules", "vendor", "__pycache__"}, strings.ToLower(folder))
	})
}
