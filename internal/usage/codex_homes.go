package usage

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// maxCodexHomes is the most Codex homes listed, the active one included.
const maxCodexHomes = 16

// CodexHome is one Codex home Marshal shows limits for.
type CodexHome struct {
	Dir    string // resolved absolute dir (EvalSymlinks); key, never displayed
	Label  string // "~/.codex-2"; base name if outside userHome
	Active bool   // the home workers use (CODEX_HOME or ~/.codex)
}

// CodexHomes is the active home first, then every other signed-in
// ChatGPT home among userHome's ".codex" and ".codex-*" entries, sorted
// by Label, at most maxCodexHomes (16). It only reads files.
//
// The active home is listed even when signed out or signed in with an API
// key, so its state still shows. Another home is listed only when it is a
// directory whose auth.json is a regular file of at most 1 MiB holding a
// ChatGPT sign-in. Marshal's own Codex homes (~/.marshal/codex_appserver
// and the credential broker's scratch homes) are not under "~/.codex*", so
// the pattern never lists them.
func CodexHomes(userHome, active string) []CodexHome {
	var homes []CodexHome
	seen := map[string]bool{}
	if strings.TrimSpace(active) == "" && userHome != "" {
		active = filepath.Join(userHome, ".codex")
	}
	if strings.TrimSpace(active) != "" {
		dir := resolvedDir(active)
		homes = append(homes, CodexHome{Dir: dir, Label: codexHomeLabel(userHome, active, dir), Active: true})
		seen[dir] = true
	}
	if userHome == "" {
		return homes
	}
	entries, err := os.ReadDir(userHome)
	if err != nil {
		return homes
	}
	var extras []CodexHome
	for _, e := range entries {
		name := e.Name()
		if name != ".codex" && !strings.HasPrefix(name, ".codex-") {
			continue
		}
		literal := filepath.Join(userHome, name)
		if info, err := os.Stat(literal); err != nil || !info.IsDir() {
			continue
		}
		if acct := readCodexAccount(literal); !acct.SignedIn {
			continue
		}
		dir := resolvedDir(literal)
		extras = append(extras, CodexHome{Dir: dir, Label: codexHomeLabel(userHome, literal, dir)})
	}
	sort.SliceStable(extras, func(i, j int) bool { return extras[i].Label < extras[j].Label })
	for _, h := range extras {
		if len(homes) >= maxCodexHomes {
			break
		}
		if seen[h.Dir] {
			continue
		}
		seen[h.Dir] = true
		homes = append(homes, h)
	}
	return homes
}

// resolvedDir is dir made absolute with its symlinks resolved, or cleaned
// when it cannot be resolved (it may not exist yet).
func resolvedDir(dir string) string {
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		return real
	}
	return filepath.Clean(dir)
}

// codexHomeLabel names a home for a person: "~/" and its path under
// userHome, as given (literal) or resolved; otherwise its base name. It is
// never an absolute path.
func codexHomeLabel(userHome, literal, resolved string) string {
	if userHome != "" {
		bases := []string{filepath.Clean(userHome)}
		if real, err := filepath.EvalSymlinks(userHome); err == nil {
			bases = append(bases, real)
		}
		for _, dir := range []string{filepath.Clean(literal), resolved} {
			for _, base := range bases {
				rel, err := filepath.Rel(base, dir)
				if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
					continue
				}
				return "~/" + filepath.ToSlash(rel)
			}
		}
	}
	if base := filepath.Base(resolved); base != "" && base != "." && base != string(filepath.Separator) {
		return base
	}
	return "codex"
}
