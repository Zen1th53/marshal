package connect

import (
	"context"
	"errors"
	"io/fs"
	"strings"
)

type Git func(context.Context, string, ...string) (string, string, int)

var refused = errors.New("The connection must change only the existing files named in the request.")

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
		if len(fields) < 2 || fields[0] != "M" {
			return refused
		}
		file, ok := strings.CutPrefix(fields[1], sub)
		if !ok || !fs.ValidPath(file) || folder == "." || file == folder || strings.HasPrefix(file, folder+"/") {
			return refused
		}
		if !allowed[file] {
			return refused
		}
		fields = fields[2:]
	}
	return nil
}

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

// Apply keeps the combined worker and destination history as the first parent.
func Apply(ctx context.Context, git Git, top, combined, prepared string) (string, error) {
	tree, _, code := git(ctx, top, "merge-tree", "--write-tree", combined, prepared)
	if code != 0 {
		return "", errors.New("The connection no longer fits. Choose again before merging.")
	}
	return commit(ctx, git, top, tree, combined)
}

func commit(ctx context.Context, git Git, dir, tree, parent string) (string, error) {
	out, _, code := git(ctx, dir, "commit-tree", strings.TrimSpace(tree), "-p", parent, "-m", "Connect the branch")
	if code != 0 || strings.TrimSpace(out) == "" {
		return "", errors.New("Git could not commit the connection.")
	}
	return strings.TrimSpace(out), nil
}
