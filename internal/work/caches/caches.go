package caches

import (
	"os"
	"path/filepath"
)

// folder is the one place of all caches in a worker's folder. Go leaves folders
// out that begin with a dot, and so do most other tools.
const folder = ".marshal-caches"

// tools are the caches of a kind of project. Only what is empty without harm is
// here: a tool fills it again. What holds the parts a project is built from, such as
// Go's modules, stays where it is, because it can be read there and a worker
// without a network could not fetch it again.
var tools = []struct {
	marks  []string
	caches [][2]string // the variable, and the folder's name
}{
	{[]string{"go.mod", "go.work"}, [][2]string{{"GOCACHE", "go"}}},
	{[]string{"package.json"}, [][2]string{{"npm_config_cache", "npm"}}},
	{[]string{"yarn.lock"}, [][2]string{{"YARN_CACHE_FOLDER", "yarn"}}},
	{[]string{"pyproject.toml", "requirements.txt", "uv.lock"}, [][2]string{{"PIP_CACHE_DIR", "pip"}, {"UV_CACHE_DIR", "uv"}}},
}

// Make makes a place for the caches of a project in work, the folder in which its
// worker works, and returns the variables (NAME=value) that point there. top is the
// repository that work is in. env is empty when nothing was made: the project is of
// no known kind, or the place cannot be made or is taken. Git never sees the place.
func Make(work, top string) (env []string) {
	at := filepath.Join(work, folder)
	for _, t := range tools {
		if !has(work, top, t.marks) {
			continue
		}
		for _, c := range t.caches {
			env = append(env, c[0]+"="+filepath.Join(at, c[1]))
		}
	}
	if len(env) == 0 || os.Mkdir(at, 0o700) != nil {
		return nil
	}
	if hide(at) != nil {
		os.RemoveAll(at)
		return nil
	}
	return env
}

// Drop takes away what Make has made, before the worker's files are committed.
func Drop(work string) {
	at := filepath.Join(work, folder)
	if os.RemoveAll(at) != nil {
		_ = hide(at) // what could not be removed must not get into a commit
	}
}

func hide(at string) error {
	return os.WriteFile(filepath.Join(at, ".gitignore"), []byte("*\n"), 0o600)
}

// has looks for one of the files in work, in the folders right below it, and above
// it up to top.
func has(work, top string, marks []string) bool {
	places := []string{work}
	below, _ := os.ReadDir(work)
	for _, b := range below {
		if b.IsDir() {
			places = append(places, filepath.Join(work, b.Name()))
		}
	}
	for at := work; at != top && at != filepath.Dir(at); {
		at = filepath.Dir(at)
		places = append(places, at)
	}
	for _, p := range places {
		for _, mark := range marks {
			if _, err := os.Stat(filepath.Join(p, mark)); err == nil {
				return true
			}
		}
	}
	return false
}
