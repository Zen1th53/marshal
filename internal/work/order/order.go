package order

import (
	"path"
	"slices"
	"strings"
)

// Circle reports whether a task would wait for itself when it waited for after.
// waits says for each other task what it waits for.
func Circle(task string, after []string, waits func(task string) []string) bool {
	seen := map[string]bool{}
	next := slices.Clone(after)
	for len(next) > 0 {
		one := next[0]
		next = next[1:]
		if one == task {
			return true
		}
		if !seen[one] {
			seen[one] = true
			next = append(next, waits(one)...)
		}
	}
	return false
}

// Files tidies a list of files: relative to the project, with slashes, each once.
func Files(list []string) []string {
	var tidy []string
	for _, f := range list {
		f = strings.TrimSpace(strings.ReplaceAll(f, "\\", "/"))
		if f == "" {
			continue
		}
		folder := strings.HasSuffix(f, "/")
		if f = strings.TrimPrefix(path.Clean("/"+f), "/"); folder && f != "" {
			f += "/"
		}
		if f != "" && !slices.Contains(tidy, f) {
			tidy = append(tidy, f)
		}
	}
	return tidy
}

// Share reports whether two lists name the same file, or one names a folder with a
// file of the other in it. A folder ends in a slash.
func Share(a, b []string) bool {
	for _, x := range a {
		for _, y := range b {
			if x == y || strings.HasSuffix(x, "/") && strings.HasPrefix(y, x) || strings.HasSuffix(y, "/") && strings.HasPrefix(x, y) {
				return true
			}
		}
	}
	return false
}
