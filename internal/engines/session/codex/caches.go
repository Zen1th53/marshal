package codex

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
)

// caches are the folders outside the project that building and testing it write to:
// those of Go, npm, Cargo and pip that are there. Never the user's home or a folder
// around it, whatever a variable says.
func caches(env map[string]string, folder string) (found []string) {
	home := env["HOME"]
	if !filepath.IsAbs(home) {
		return nil
	}
	first := func(paths ...string) string {
		for _, path := range paths {
			if filepath.IsAbs(path) {
				return path
			}
		}
		return ""
	}
	base := first(env["XDG_CACHE_HOME"], filepath.Join(home, ".cache"))
	if runtime.GOOS == "darwin" {
		base = filepath.Join(home, "Library", "Caches")
	}
	goBuild := first(env["GOCACHE"], filepath.Join(base, "go-build"))
	if _, err := os.Stat(filepath.Join(folder, "go.mod")); err == nil && env["GOCACHE"] != "off" && !around(goBuild, home) {
		_ = os.MkdirAll(goBuild, 0o755) // as Go does at its first build, which could not here
	}
	goPath := first(append(filepath.SplitList(env["GOPATH"]), filepath.Join(home, "go"))...)
	for _, path := range []string{
		goBuild, first(env["GOMODCACHE"], filepath.Join(goPath, "pkg", "mod")),
		filepath.Join(home, ".npm"), filepath.Join(home, ".cargo", "registry"), filepath.Join(home, ".cargo", "git"), filepath.Join(base, "pip"),
	} {
		// Codex can refuse a folder that is named through a link.
		real, err := filepath.EvalSymlinks(path)
		if err != nil || around(real, home) || slices.Contains(found, real) {
			continue
		}
		if info, err := os.Stat(real); err == nil && info.IsDir() {
			found = append(found, real)
		}
	}
	return found
}

// around reports that home lies in path, or is it.
func around(path, home string) bool {
	for _, home := range spellings(home) {
		if in, err := filepath.Rel(path, home); err != nil || filepath.IsLocal(in) {
			return true
		}
	}
	return false
}

var quotedText = regexp.MustCompile(`"([^"\\]*)"|'([^']*)'`)

// ownRoots are the folders that the user's settings already let Codex write to.
func ownRoots(config string) (roots []string) {
	_, table, ok := strings.Cut("\n"+config, "\n[sandbox_workspace_write]")
	if !ok {
		return nil
	}
	inside := false
	for _, line := range strings.Split(table, "\n")[1:] {
		line = strings.TrimSpace(line)
		if !inside {
			if strings.HasPrefix(line, "[") {
				return nil // the next table
			}
			name, value, _ := strings.Cut(line, "=")
			if strings.TrimSpace(name) != "writable_roots" {
				continue
			}
			inside, line = true, strings.TrimSpace(value)
		}
		if strings.HasPrefix(line, "#") {
			continue
		}
		for _, match := range quotedText.FindAllStringSubmatch(line, -1) {
			roots = append(roots, match[1]+match[2])
		}
		if strings.Contains(quotedText.ReplaceAllString(line, ""), "]") {
			return roots
		}
	}
	return nil // never closed, so Codex will not read it either
}
