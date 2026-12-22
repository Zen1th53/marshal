package app

import (
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/hostlog"
	"github.com/Zen1th53/marshal/internal/statepath"
)

// privateStateRefusal is said to a Marshal that asks for Marshal's own state.
const privateStateRefusal = "This is Marshal's private state. The Marshal reads it with Marshal's tools only."

// MarshalPrivateStatePaths are the paths in Marshal's own folder that only its
// tools read or write. A path ending in "/" is a directory.
func MarshalPrivateStatePaths() []string {
	return []string{
		"state.db",
		"state.db-wal",
		"state.db-shm",
		"state.db-journal",
		hostlog.FileName,
		hostlog.FileName + "-wal",
		hostlog.FileName + "-shm",
		hostlog.FileName + "-journal",
		hostlog.FileName + ".lock",
		"knowledge/",
		"backups/",
		"architecture/",
	}
}

// touchesPrivateState reports that a request names Marshal's private state, or
// a program that the Marshal could read it or the owner's Board with. A
// provider with launch rules of its own refuses this before it asks; for agy,
// whose conversation takes none, this answer is the only one. It covers what
// the provider asks about, and nothing that it does without asking.
func (r hostRules) touchesPrivateState(ask hostAskDetails) bool {
	private := func(text string) bool {
		text = strings.ToLower(filepath.ToSlash(text))
		return slices.ContainsFunc(MarshalPrivateStatePaths(), func(rel string) bool {
			at := statepath.DirName + "/" + strings.TrimSuffix(rel, "/")
			return strings.Contains(text, at+"/") || strings.HasSuffix(text, at) || strings.ContainsAny(after(text, at), " \t\n\"';|&<>)*")
		})
	}
	for _, file := range ask.files {
		if !filepath.IsAbs(file) {
			file = filepath.Join(r.dir, file)
		}
		if private(filepath.Clean(file)) {
			return true
		}
	}
	for _, command := range ask.commands {
		if private(command) {
			return true
		}
		for _, part := range strings.FieldsFunc(command, func(c rune) bool { return strings.ContainsRune(";|&\n\r`(){}", c) }) {
			if words := strings.Fields(part); len(words) > 0 && slices.Contains([]string{"sqlite3", "tmux"}, strings.ToLower(path.Base(strings.Trim(words[0], `"'\`)))) {
				return true
			}
		}
	}
	return false
}

// after is the one character that follows the first at in text.
func after(text, at string) string {
	_, rest, found := strings.Cut(text, at)
	if !found || rest == "" {
		return ""
	}
	return rest[:1]
}
