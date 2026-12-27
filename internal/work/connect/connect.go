package connect

import (
	"context"
	"errors"
	"io/fs"
	"path"
	"strings"
)

type Git func(context.Context, string, ...string) (string, string, int)

// Rule applies to both the worker's requests and the edits made for them.
const Rule = "A connection may change only files named in the request. It may add or update node.json in the worker's folder or an ancestor folder within the project. Otherwise it may only edit existing files outside the worker's folder."

var refused = errors.New("Marshal could not verify the connection. " + Rule)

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

// Check both the detached result and its application to the current destination.
// A rename during the merge must not extend the approved set of paths.
func Check(ctx context.Context, git Git, top, sub, folder, before, after string, requests []string) error {
	out, _, code := git(ctx, top, "diff-tree", "-r", "-z", "--no-renames", "--name-status", before, after)
	if code != 0 || out == "" {
		return refused
	}
	allowed := make(map[string]bool)
	for _, request := range requests {
		name, _, _ := strings.Cut(request, " ")
		if strings.HasPrefix(request, "`") {
			name, _, _ = strings.Cut(request[1:], "`")
		}
		allowed[strings.TrimSuffix(name, ":")] = true
	}
	fields := strings.Split(strings.TrimSuffix(out, "\x00"), "\x00")
	for len(fields) > 0 {
		if len(fields) < 2 {
			return refused
		}
		file, ok := strings.CutPrefix(fields[1], sub)
		if !ok || !allowed[file] || !permits(folder, file, fields[0]) {
			return refused
		}
		fields = fields[2:]
	}
	return nil
}

const CommitTitle = "Connect the branch"

// Save makes an immutable child of the worker commit without moving a branch.
func Save(ctx context.Context, git Git, path, worker string) (string, error) {
	failed := errors.New("Git could not save the connection. Try connecting the branch again.")
	if _, _, code := git(ctx, path, "add", "--all"); code != 0 {
		return "", failed
	}
	tree, _, code := git(ctx, path, "write-tree")
	if code != 0 {
		return "", failed
	}
	return commit(ctx, git, path, tree, worker)
}

// Conflict means Git could not combine the prepared connection with the destination.
var Conflict = errors.New("The connection no longer fits. Connect the branch again or keep it separate.")

// Apply keeps the combined worker and destination history as the first parent.
func Apply(ctx context.Context, git Git, top, combined, prepared string) (string, error) {
	tree, _, code := git(ctx, top, "merge-tree", "--write-tree", combined, prepared)
	if code != 0 {
		if code == 1 {
			return "", Conflict
		}
		return "", errors.New("Git could not apply the connection.")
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
