package usage

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// maxCodexHomes is the most Codex homes listed, the active one included.
const maxCodexHomes = 16

// CodexHome is one Codex home Marshal shows limits for.
type CodexHome struct {
	Dir    string // resolved absolute dir (EvalSymlinks); key, never displayed
	Label  string // "~/.codex-2"; base name if outside userHome; email components redacted
	Active bool   // the home workers use (CODEX_HOME or ~/.codex)
	// Refresh is whether Marshal may start codex app-server in this home:
	// the active home, or another signed in as an account no other listed
	// home is. A home whose account cannot be told apart is read only.
	Refresh bool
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
//
// Each account is listed once: a home whose id_token names the same user
// and workspace as a home already listed (a copy of ~/.codex holds the same
// refresh token) is skipped. Labels are unique: two that redact alike get
// " (2)", " (3)" ….
func CodexHomes(userHome, active string) []CodexHome {
	var homes []CodexHome
	seen := map[string]bool{}
	accounts := map[[sha256.Size]byte]bool{}
	labels := map[string]bool{}
	add := func(h CodexHome) {
		seen[h.Dir] = true
		homes = append(homes, h)
	}
	if strings.TrimSpace(active) == "" && userHome != "" {
		active = filepath.Join(userHome, ".codex")
	}
	if strings.TrimSpace(active) != "" {
		dir := resolvedDir(active)
		if acct := readCodexAccount(active); acct.SignedIn && acct.hasID {
			accounts[acct.identity] = true
		}
		add(CodexHome{Dir: dir, Label: codexHomeLabel(userHome, active, dir), Active: true, Refresh: true})
	}
	if userHome == "" {
		return homes
	}
	entries, err := os.ReadDir(userHome)
	if err != nil {
		return homes
	}
	type extra struct {
		home CodexHome
		acct codexAccount
	}
	var extras []extra
	for _, e := range entries {
		name := e.Name()
		if name != ".codex" && !strings.HasPrefix(name, ".codex-") {
			continue
		}
		literal := filepath.Join(userHome, name)
		if info, err := os.Stat(literal); err != nil || !info.IsDir() {
			continue
		}
		acct := readCodexAccount(literal)
		if !acct.SignedIn {
			continue
		}
		dir := resolvedDir(literal)
		extras = append(extras, extra{CodexHome{Dir: dir, Label: codexHomeLabel(userHome, literal, dir)}, acct})
	}
	sort.SliceStable(extras, func(i, j int) bool { return extras[i].home.Label < extras[j].home.Label })
	// Assign duplicate suffixes by directory, independent of which home is active.
	byDir := make(map[string]string, len(extras)+len(homes))
	for _, x := range extras {
		if _, listed := byDir[x.home.Dir]; !listed {
			byDir[x.home.Dir] = x.home.Label
		}
	}
	for _, h := range homes {
		byDir[h.Dir] = h.Label
	}
	dirs := make([]string, 0, len(byDir))
	for dir := range byDir {
		dirs = append(dirs, dir)
	}
	sort.Strings(dirs)
	// Reserve literal labels before generating suffixes.
	for _, label := range byDir {
		labels[label] = true
	}
	assigned := map[string]bool{}
	for _, dir := range dirs {
		label := byDir[dir]
		if assigned[label] {
			byDir[dir] = uniqueLabel(labels, label)
		}
		assigned[label] = true
	}
	for i := range homes {
		homes[i].Label = byDir[homes[i].Dir]
	}
	for _, x := range extras {
		if len(homes) >= maxCodexHomes {
			break
		}
		if seen[x.home.Dir] {
			continue
		}
		// The same account in two homes (a copy of a home, or a second
		// sign-in) is listed once, first by label: a copy holds the same
		// refresh token, and a refresh there could spend the active home's.
		if x.acct.hasID {
			if accounts[x.acct.identity] {
				continue
			}
			accounts[x.acct.identity] = true
		}
		x.home.Label = byDir[x.home.Dir]
		x.home.Refresh = x.acct.hasID
		add(x.home)
	}
	return homes
}

// CodexHomeID identifies a resolved state directory without exposing its path.
func CodexHomeID(dir string) string {
	if dir == "" {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(resolvedDir(dir))))
}

// CodexHomeByLabel is the listed home shown as label ("~/.codex-2"), the
// name a person chooses a home by. Labels are unique among homes
// (CodexHomes), and a label is never a path: a home is only ever chosen
// among the listed ones.
func CodexHomeByLabel(homes []CodexHome, label string) (CodexHome, bool) {
	label = strings.TrimSpace(label)
	if label == "" {
		return CodexHome{}, false
	}
	for _, h := range homes {
		if h.Label == label {
			return h, true
		}
	}
	return CodexHome{}, false
}

// ResolveCodexHome accepts a listed label or an existing path to a listed home.
// Labels take precedence because they can look like paths.
func ResolveCodexHome(homes []CodexHome, userHome, value string) (CodexHome, error) {
	value = strings.TrimSpace(value)
	if home, ok := CodexHomeByLabel(homes, value); ok {
		return home, nil
	}
	path := value
	prefix, rel, _ := strings.Cut(value, "/")
	switch prefix {
	case "~", "$HOME", "${HOME}":
		if userHome == "" {
			return CodexHome{}, errors.New("Marshal could not find your home directory to expand the Codex home path.")
		}
		path = userHome + string(filepath.Separator) + rel
	}
	if !filepath.IsAbs(path) {
		return CodexHome{}, errors.New("Use a Codex home label from the Team view, an absolute path, or a path starting with ~/ or $HOME/.")
	}
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return CodexHome{}, errors.New("The Codex home path does not exist.")
	}
	if err != nil {
		return CodexHome{}, errors.New("Marshal could not access the Codex home path.")
	}
	if !info.IsDir() {
		return CodexHome{}, errors.New("The Codex home path must point to a directory.")
	}
	dir, err := filepath.EvalSymlinks(path)
	if err != nil {
		return CodexHome{}, errors.New("Marshal could not resolve the Codex home path.")
	}
	for _, home := range homes {
		if home.Dir == dir {
			return home, nil
		}
	}
	return CodexHome{}, errors.New("The directory is not a listed Codex home. Choose a Codex home shown in the Team view.")
}

// uniqueLabel is label, or label with " (2)", " (3)" … when a listed home
// already has it (two homes whose names redact alike); it records the result.
func uniqueLabel(used map[string]bool, label string) string {
	out := label
	for n := 2; used[out]; n++ {
		out = label + " (" + strconv.Itoa(n) + ")"
	}
	used[out] = true
	return out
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

// ProviderHomeLabel names a limit reader's home without exposing an absolute path.
func ProviderHomeLabel(userHome, dir string) string {
	if dir == "" {
		return ""
	}
	return codexHomeLabel(userHome, dir, dir)
}

// codexHomeLabel names a home for a person: "~/" and its path under
// userHome, as given (literal) or resolved; otherwise its base name. It is
// never an absolute path. A path component containing an email is redacted.
func codexHomeLabel(userHome, literal, resolved string) string {
	parts := strings.Split(rawCodexHomeLabel(userHome, literal, resolved), "/")
	for i, part := range parts {
		if !strings.Contains(part, "@") {
			continue
		}
		switch {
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

func rawCodexHomeLabel(userHome, literal, resolved string) string {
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
