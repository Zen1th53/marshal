package accounts

import (
	"path/filepath"
	"slices"
	"strings"
)

// Earlier is the ID of the account that an earlier Marshal called by this name, or "" when
// none or more than one can be meant.
func Earlier(env []string, name string) string {
	home := ""
	for _, entry := range env {
		if value, ok := strings.CutPrefix(entry, "HOME="); ok {
			home = value
		}
	}
	found := slices.DeleteFunc(List(env), func(a Account) bool { return earlierName(home, a.Folder) != name })
	if len(found) != 1 {
		return ""
	}
	return found[0].ID
}

// earlierName is the name that a folder had there: below the user's home with its path,
// and without the part that holds an e-mail address.
func earlierName(home, folder string) string {
	called := filepath.Base(folder)
	if near, err := filepath.Rel(home, folder); home != "" && err == nil && filepath.IsLocal(near) {
		called = "~/" + filepath.ToSlash(near)
	}
	parts := strings.Split(called, "/")
	for i, part := range parts {
		switch {
		case !strings.Contains(part, "@"):
		case strings.HasPrefix(part, ".codex-"):
			parts[i] = ".codex-…"
		case strings.HasPrefix(part, "."):
			parts[i] = ".…"
		default:
			parts[i] = "…"
		}
	}
	return strings.Join(parts, "/")
}
