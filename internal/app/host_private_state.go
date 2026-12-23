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
		"attempts/",
	}
}

// touchesPrivateState reports that a request names Marshal's private state, or
// a program that the Marshal could read it or the owner's Board with. It covers
// what the provider asks about. What it does without asking is refused by the
// rules of its launch, which for agy is a hook (AgyGuardAnswer).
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
		if private(command) || namesPrivateStateApart(command) {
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

// namesPrivateStateApart reports a command that names Marshal's folder in one
// word and private state in it in another, as `cd .marshal && cat state.db` does.
// The name of a file is enough. The names of the folders are ordinary words and
// count, like a pattern, only in a command that goes into Marshal's folder.
func namesPrivateStateApart(command string) bool {
	words := shellWords(strings.ToLower(command))
	for i, folder := range words {
		if !slices.Contains(strings.Split(folder, "/"), statepath.DirName) {
			continue
		}
		before := i - 1
		for before >= 0 && strings.HasPrefix(words[before], "-") && words[before] != "-c" {
			before--
		}
		enters := before >= 0 && slices.Contains([]string{"cd", "pushd", "-c"}, words[before])
		for j, word := range words {
			if j == i || path.IsAbs(word) {
				continue
			}
			_, at, ok := strings.Cut("/"+path.Join(folder, word), "/"+statepath.DirName+"/")
			if ok && slices.ContainsFunc(MarshalPrivateStatePaths(), func(rel string) bool {
				name, isFolder := strings.CutSuffix(rel, "/")
				if !enters {
					return !isFolder && at == name
				}
				fits, err := path.Match(at, name)
				return at == name || isFolder && strings.HasPrefix(at, rel) || err == nil && fits
			}) {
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
