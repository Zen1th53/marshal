package connect

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"path"
	"slices"
	"strings"
)

type Git func(context.Context, string, ...string) (string, string, int)

// Rule applies to both the worker's requests and the edits made for them.
const Rule = "A connection may change only files named in the request, with one exception: when a request asks for other inputs of a function, or the work in this copy has given it other inputs already, also change the calls of that function that would not compile any more, in whatever file or test they stand, and nothing else there. It may add or update node.json in the parent folder: list this branch in children there and bring the line does up to date; the rest of that card stays. It may edit existing source files in that parent. Connecting a new branch means listing it in its parent's card and adding the smallest call or registration the parent needs to use it. A branch that only offers data, such as a list, is used by handing that data on, for example in an export. List a child by the name of its folder, without the path. A card alone does not make the code run. Name each file that needs to change."

var refused = errors.New("Marshal could not verify the connection. Connect the branch again or keep it separate.")

// Unasked are changes that no request covers. A compiler can still show that a file needs its
// change; Check takes such files then.
type Unasked struct {
	Files  []string
	Unsure bool // no compiler could say whether they are needed, so another try ends the same way
	// Callers are the files that do not compile with the work itself. The connection took back what
	// the worker had made instead of repairing them.
	Callers []string
}

func (u Unasked) Error() string {
	files := u.Files
	if len(files) > 3 {
		files = append(slices.Clone(files[:3]), "more")
	}
	text := "The connection also changed " + List(files) + " in a way that was not requested, so nothing of it was taken. "
	if len(u.Callers) > 0 {
		return text + "The worker made that change, and the project does not build with it before these files follow. Send the work back and name " + List(u.Callers) + ", so that the worker changes them too, or keep the branch separate."
	}
	if u.Unsure {
		return text + "Marshal could not find out with a compiler whether that change is needed. Keep the branch separate or send the work back."
	}
	return text + "Connect the branch again, keep it separate or send the work back."
}

// List puts names into a sentence.
func List(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

func permits(folder, file, status string) bool {
	if !fs.ValidPath(file) || file == "." || file == folder {
		return false
	}
	dir := path.Dir(file)
	if path.Base(file) == "node.json" && (dir == "." || dir == folder || strings.HasPrefix(folder, dir+"/")) {
		return status == "M" || status == "A"
	}
	return status == "M" && folder != "." && !strings.HasPrefix(file, folder+"/")
}

// File reads the path and requires an edit after it. A sentence such as
// "none needed" has neither a project path nor a file name.
func File(request string) string {
	name, edit, ok := strings.Cut(request, " ")
	if strings.HasPrefix(request, "`") {
		name, edit, ok = strings.Cut(request[1:], "`")
		if !strings.HasPrefix(edit, " ") && !strings.HasPrefix(edit, ": ") {
			return ""
		}
	} else {
		name = strings.TrimSuffix(name, ":")
		if strings.EqualFold(name, "n/a") || !strings.ContainsAny(name, "./") && name != "Makefile" && name != "Dockerfile" {
			return ""
		}
	}
	if !ok || strings.TrimSpace(strings.TrimPrefix(edit, ":")) == "" || !fs.ValidPath(name) || name == "." || strings.ContainsAny(name, "`\x00") {
		return ""
	}
	description := strings.ToLower(strings.Trim(strings.TrimSpace(edit), ":- ."))
	if strings.EqualFold(name, "none") || description == "none needed" || description == "none" || description == "no changes needed" {
		return ""
	}
	return name
}

// ParentEdit is a request for the parent to list or use this branch.
func ParentEdit(folder, request string) bool {
	file := File(request)
	return folder != "" && folder != "." && path.Dir(file) == path.Dir(folder) && (path.Base(file) == "node.json" || source(file))
}

// Asked is what a connection may change.
type Asked struct {
	Requests []string // the Join lines
	Also     []string // files that no request names and that would not build without their change
	Allowed  []string // files that the user let the engine change when it asked
}

// Check both the detached result and its application to the current destination.
// A rename during the merge must not extend the approved set of paths.
func Check(ctx context.Context, git Git, top, sub, folder, before, after string, asked Asked) error {
	requests := asked.Requests
	out, _, code := git(ctx, top, "diff-tree", "-r", "-z", "--no-renames", "--name-status", before, after)
	if code != 0 || len(requests) == 0 {
		return refused
	}
	show := func(commit, file string) string {
		text, _, code := git(ctx, top, "show", commit+":"+sub+file)
		if code != 0 {
			return ""
		}
		return text
	}
	allowed := make(map[string][]string)
	for _, request := range requests {
		name := File(request)
		if name == "" && !strings.Contains(request, " ") {
			name = request // Older records can contain just the path.
		}
		allowed[name] = append(allowed[name], request)
	}
	parent := path.Dir(folder)
	parentCard := path.Join(parent, "node.json")
	_, card := allowed[parentCard]
	chooses := choosesCaller(folder, requests) && !inUseAt(ctx, git, top, sub, folder, before)
	// loaded reports whether the file names the branch more often than before, and uses what it offers.
	loaded := func(file, old, now string) bool {
		return naming(file, now, folder) > naming(file, old, folder) && usesOffered(file, now, offers(ctx, git, top, sub, folder, after))
	}
	// A request can ask for what the project has: its parent was written with the call, or named the
	// branch when it was grown.
	inPlaceNow := func(file string, asked []string) bool {
		text := show(after, file)
		if file == parentCard {
			return listsChild([]byte(text), folder) && !slices.ContainsFunc(asked, func(r string) bool { return !asksToList(r, folder) })
		}
		return path.Dir(file) == parent && source(file) && (len(uses(file, text, folder)) > 0 || loaded(file, "", text)) &&
			!slices.ContainsFunc(asked, func(r string) bool { return !inPlace(file, text, r) })
	}
	var call, used bool
	var others []string
	var fields []string
	if out != "" {
		fields = strings.Split(strings.TrimSuffix(out, "\x00"), "\x00")
	}
	first := false // the parent gets its first card here, so the card above it can need its name
	for i := 0; i+1 < len(fields); i += 2 {
		first = first || fields[i] == "A" && fields[i+1] == sub+parentCard
	}
	for len(fields) > 0 {
		if len(fields) < 2 {
			return refused
		}
		file, ok := strings.CutPrefix(fields[1], sub)
		wanted, named := allowed[file]
		if ok && chooses && path.Dir(file) == parent && source(file) {
			named, chooses = true, false // the one file that was left open
		}
		if ok && !named && first && fields[0] == "M" && file == cardAbove(parent) &&
			onlyAdds(ctx, git, top, fields[1], path.Base(parent), before, after) {
			fields = fields[2:]
			continue
		}
		if ok && !named && file == parentCard && fields[0] != "D" && broughtUpToDate(show(before, file), show(after, file), folder) {
			fields = fields[2:]
			continue
		}
		if ok && !named && path.Base(file) != "node.json" && permits(folder, file, fields[0]) {
			if slices.Contains(asked.Allowed, file) {
			} else if !slices.Contains(asked.Also, file) {
				others = append(others, file)
			} else if !keepsCalls(file, show(before, file), show(after, file)) {
				return Unasked{Files: []string{file}}
			}
			fields = fields[2:]
			continue
		}
		if !ok || !named || !permits(folder, file, fields[0]) {
			return Unasked{Files: []string{fields[1]}}
		}
		if path.Dir(file) == parent && source(file) {
			old, now := show(before, file), show(after, file)
			if branch := lost(file, old, now, folder, []byte(show(before, parentCard)), requests); branch != "" {
				return Lost{file, branch}
			}
			call = true
			if path.Ext(file) == ".go" {
				used = used || usesChild(file, old, now, folder)
			} else {
				used = used || addedCall(file, old, now, folder) || loaded(file, old, now)
			}
			used = used || inPlaceNow(file, wanted)
		}
		delete(allowed, file)
		fields = fields[2:]
	}
	if len(others) > 0 {
		return Unasked{Files: others}
	}
	if card && !call && !inUseAt(ctx, git, top, sub, folder, after) {
		return errors.New("The parent still needs a call or registration. Send the work back or keep it separate.")
	}
	if (card || call) && !listsChild([]byte(show(after, parentCard)), folder) {
		return errors.New("The parent card does not list the new branch. Try connecting again or send the work back.")
	}
	if call && !used {
		return errors.New("Marshal could not find a new call or registration for this branch in its parent, and nothing there hands its data on. Try connecting again or send the work back.")
	}
	for _, file := range slices.Sorted(maps.Keys(allowed)) {
		if !inPlaceNow(file, allowed[file]) {
			return errors.New("The connection left out a requested file: " + file + " does not have what was asked for. Send the work back or try connecting again.")
		}
	}
	return nil
}

const CommitTitle = "Connect the branch"

// Save makes an immutable child of the worker commit without moving a branch. A card that says the
// same in another layout stays as it was, and so does what a tool left behind, which is named in left.
func Save(ctx context.Context, git Git, path, sub, worker string, requests []string) (joined string, left []string, err error) {
	failed := errors.New("Git could not save the connection. Try connecting the branch again.")
	if _, says, code := git(ctx, path, "add", "--all"); code != 0 {
		if strings.HasPrefix(says, "Git could not find the filter program ") {
			return "", nil, errors.New(says)
		}
		return "", nil, failed
	}
	tree, _, code := git(ctx, path, "write-tree")
	if code != 0 {
		return "", nil, failed
	}
	tree = strings.TrimSpace(tree)
	left = leftovers(ctx, git, path, sub, worker, tree, requests)
	if stays := append(rewritten(ctx, git, path, worker, tree), left...); len(stays) > 0 {
		if tree, code = asBefore(ctx, git, path, worker, stays); code != 0 {
			return "", nil, failed
		}
	}
	joined, err = commit(ctx, git, path, tree, worker)
	return joined, left, err
}

// Without is a commit like joined, but with the files of back as they are in the worker commit. all
// are the files that an earlier call may have put back: they are as in joined again.
func Without(ctx context.Context, git Git, path, worker, joined string, all, back []string) (string, error) {
	_, code := asBefore(ctx, git, path, joined, all)
	tree := ""
	if code == 0 {
		tree, code = asBefore(ctx, git, path, worker, back)
	}
	if code != 0 {
		return "", errors.New("Git could not compare the connection.")
	}
	return commit(ctx, git, path, tree, worker)
}

// asBefore is the tree of what was added, with these files as they are in a commit.
func asBefore(ctx context.Context, git Git, path, as string, files []string) (tree string, code int) {
	for some := range slices.Chunk(files, 500) { // a command can only be so long
		args := []string{"reset", "-q", as, "--"}
		for _, file := range some {
			args = append(args, ":(literal)"+file)
		}
		if _, _, code := git(ctx, path, args...); code != 0 {
			return "", code
		}
	}
	tree, _, code = git(ctx, path, "write-tree")
	return strings.TrimSpace(tree), code
}

// Conflict means Git could not combine the prepared connection with the destination.
var Conflict = errors.New("The connection no longer fits. Connect the branch again or keep it separate.")

// Apply keeps the combined worker and destination history as the first parent. card is that of the
// parent: when it names a branch whose folder has gone since, the connection does not fit any more.
func Apply(ctx context.Context, git Git, top, combined, prepared, card string) (string, error) {
	tree, _, code := git(ctx, top, "merge-tree", "--write-tree", combined, prepared)
	if code != 0 {
		if code == 1 {
			return "", Conflict
		}
		return "", errors.New("Git could not apply the connection.")
	}
	if namesGone(ctx, git, top, card, prepared, strings.TrimSpace(tree)) {
		return "", Conflict
	}
	return commit(ctx, git, top, tree, combined)
}

func commit(ctx context.Context, git Git, dir, tree, parent string) (string, error) {
	out, _, code := git(ctx, dir, "commit-tree", strings.TrimSpace(tree), "-p", parent, "-m", CommitTitle)
	if code != 0 || strings.TrimSpace(out) == "" {
		return "", errors.New("Git could not commit the connection.")
	}
	return strings.TrimSpace(out), nil
}
