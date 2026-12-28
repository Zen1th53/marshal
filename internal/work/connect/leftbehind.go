package connect

import (
	"context"
	"path"
	"slices"
	"strings"
)

// Tests, compilers and editors leave files behind that nobody writes and no project keeps by the
// usual rules of its language. Folders such as build, bin or vendor can hold code and are not here.
var (
	leftFolders = []string{"__pycache__", ".pytest_cache", ".mypy_cache", ".ruff_cache", ".tox", ".ipynb_checkpoints", "node_modules", ".gradle", ".swc", ".nyc_output"}
	leftNames   = []string{".DS_Store", "Thumbs.db", ".coverage", ".eslintcache"}
	leftEndings = []string{".pyc", ".pyo", ".class", ".o", ".test", ".tsbuildinfo"}
)

// leftBehind is the folder or the file that a tool made, or nothing for a file of the project.
func leftBehind(file string) string {
	parts := strings.Split(file, "/")
	for i, part := range parts[:len(parts)-1] {
		if slices.Contains(leftFolders, part) || strings.HasSuffix(part, ".egg-info") {
			return path.Join(parts[:i+1]...)
		}
	}
	if slices.Contains(leftNames, path.Base(file)) || slices.Contains(leftEndings, path.Ext(file)) {
		return file
	}
	return ""
}

// leftovers are such folders and files among the changes between two commits. What a request names
// is no leftover.
func leftovers(ctx context.Context, git Git, top, sub, before, after string, requests []string) (left []string) {
	out, _, code := git(ctx, top, "diff-tree", "-r", "-z", "--no-renames", "--name-only", before, after)
	if code != 0 {
		return nil // Check says so
	}
	for _, file := range strings.Split(strings.TrimSuffix(out, "\x00"), "\x00") {
		at := leftBehind(file)
		if at == "" || slices.Contains(left, at) || slices.ContainsFunc(requests, func(request string) bool {
			name := sub + File(request)
			return name == at || strings.HasPrefix(name, at+"/")
		}) {
			continue
		}
		left = append(left, at)
	}
	return left
}
