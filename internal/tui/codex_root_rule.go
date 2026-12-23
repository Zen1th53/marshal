package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/hostgit"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/statepath"
)

// Codex has no launch option for a command rule: it reads every *.rules file
// in the .codex/rules folder of a project it trusts, and the strictest rule
// wins. So a Codex session that keeps the person's own approval settings gets
// a rules file of its own there, which refuses commands run as root, for as
// long as the session lasts. The person's rules files are never opened.

const (
	codexRulePrefix = "marshal-session-"
	codexRuleMarker = "# Written by Marshal for one Codex session and removed when it ends.\n"
)

// codexRuleHeader follows the marker: the Marshal process that wrote the file
// and how many of .codex/rules and .codex it had to create for it.
var codexRuleHeader = regexp.MustCompile(`^# marshal-pid=(\d+) folders=([0-2])\n`)

// codexRuleMu keeps one session's cleanup of the folders apart from another
// one's use of them.
var codexRuleMu sync.Mutex

// readCodexRule reads a rules file Marshal wrote. ok is false for any other
// file, whatever its name; exact is false when more was put in it since.
func readCodexRule(path string) (pid, folders int, exact, ok bool) {
	name := filepath.Base(path)
	if !strings.HasPrefix(name, codexRulePrefix) || filepath.Ext(name) != ".rules" || filepath.Base(filepath.Dir(path)) != "rules" {
		return 0, 0, false, false
	}
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() || info.Size() > 64<<10 {
		return 0, 0, false, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, 0, false, false
	}
	rest, marked := strings.CutPrefix(string(data), codexRuleMarker)
	header := codexRuleHeader.FindStringSubmatch(rest)
	if !marked || header == nil {
		return 0, 0, false, false
	}
	pid, _ = strconv.Atoi(header[1])
	folders, _ = strconv.Atoi(header[2])
	return pid, folders, rest[len(header[0]):] == marshal.CodexRootDenyRule(), true
}

// isCodexSessionRule reports a rules file that is exactly what Marshal wrote,
// which is no change to the project.
func isCodexSessionRule(path string) bool {
	_, _, exact, ok := readCodexRule(path)
	return ok && exact
}

// writeCodexRule creates the session's rules file under root. It refuses a
// .codex that leads elsewhere or is a Codex home, where the rule would reach
// the person's other Codex sessions, and a file Git would offer to commit.
func writeCodexRule(root, home string) (string, error) {
	codexRuleMu.Lock()
	defer codexRuleMu.Unlock()
	base := filepath.Join(root, ".codex")
	rules := filepath.Join(base, "rules")
	folders := 0
	for _, dir := range []string{rules, base} {
		info, err := os.Lstat(dir)
		switch {
		case errors.Is(err, os.ErrNotExist):
			folders++
		case err != nil:
			return "", err
		case !info.IsDir():
			return "", fmt.Errorf("%s is not a folder", dir)
		}
	}
	if info, err := os.Stat(base); err == nil {
		homes := []string{home}
		if user, err := os.UserHomeDir(); err == nil {
			homes = append(homes, filepath.Join(user, ".codex"))
		}
		for _, h := range homes {
			if other, err := os.Stat(h); err == nil && os.SameFile(info, other) {
				return "", errors.New("the project's .codex is a Codex home")
			}
		}
	}
	if err := excludeCodexRules(root); err != nil {
		return "", err
	}
	// A folder an earlier session created goes with the last session.
	for _, path := range codexRuleFiles(root) {
		if _, earlier, _, ok := readCodexRule(path); ok {
			folders = max(folders, earlier)
		}
	}
	if err := os.MkdirAll(rules, 0o755); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(rules, codexRulePrefix+"*.rules")
	if err != nil {
		return "", err
	}
	_, err = f.WriteString(fmt.Sprintf("%s# marshal-pid=%d folders=%d\n%s", codexRuleMarker, os.Getpid(), folders, marshal.CodexRootDenyRule()))
	if err = errors.Join(err, f.Close()); err != nil {
		_ = os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

func codexRuleFiles(root string) []string {
	entries, _ := os.ReadDir(filepath.Join(root, ".codex", "rules"))
	var paths []string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), codexRulePrefix) {
			paths = append(paths, filepath.Join(root, ".codex", "rules", entry.Name()))
		}
	}
	return paths
}

// excludeCodexRules keeps the session files out of git status, also when the
// project is a folder inside its repository.
func excludeCodexRules(root string) error {
	pattern := ".codex/rules/" + codexRulePrefix + "*.rules"
	top, err := hostgit.Root(root)
	if err != nil {
		if _, statErr := os.Lstat(filepath.Join(root, ".git")); statErr == nil {
			return err
		}
		return nil // no repository, nothing to commit to
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(top, realRoot)
	if err != nil {
		return err
	}
	if rel != "." {
		// The folder's name is not a pattern.
		pattern = regexp.MustCompile(`[\\*?\[\]]`).ReplaceAllString(filepath.ToSlash(rel), `\$0`) + "/" + pattern
	}
	excludeFromGit(top, pattern)
	// The project's own .gitignore can bring a file back that is excluded here.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	check, err := hostgit.Command(ctx, top, "check-ignore", "-q", "--", filepath.Join(realRoot, ".codex", "rules", codexRulePrefix+"0.rules"))
	if err != nil {
		return err
	}
	if err := check.Run(); err != nil {
		return fmt.Errorf("the rules file cannot be kept out of git: %w", err)
	}
	return nil
}

// removeCodexRule removes this session's rules file, and the folders Marshal
// created for it once they are empty.
func (d *briefingDir) removeCodexRule() {
	if d == nil || d.codexRule == "" {
		return
	}
	deleteCodexRule(d.codexRule)
	d.codexRule = ""
}

func deleteCodexRule(path string) {
	codexRuleMu.Lock()
	defer codexRuleMu.Unlock()
	_, folders, _, ok := readCodexRule(path)
	if !ok || os.Remove(path) != nil {
		return
	}
	// os.Remove leaves a folder that still holds something.
	dir := filepath.Dir(path)
	for ; folders > 0 && os.Remove(dir) == nil; folders-- {
		dir = filepath.Dir(dir)
	}
}

// adoptedCodexRule is the owner of a surviving session's rules file, so it is
// removed when that session ends. It is nil when the session has none.
func adoptedCodexRule(root, name string) *briefingDir {
	path := filepath.Join(root, ".codex", "rules", name)
	if name == "" || !slices.Contains(codexRuleFiles(root), path) {
		return nil
	}
	return &briefingDir{codexRule: path}
}

// sweepCodexRules removes the rules files a crash left behind: the Marshal
// that wrote the file is gone, and so is the session recorded with it.
func sweepCodexRules(root string) {
	paths := codexRuleFiles(root)
	if len(paths) == 0 {
		return
	}
	inUse := map[string]bool{}
	records, _ := filepath.Glob(filepath.Join(globEscape(root), statepath.DirName, "tmux-panes", "*.json"))
	for _, path := range records {
		var record agentRecord
		data, err := os.ReadFile(path)
		if err == nil && json.Unmarshal(data, &record) == nil && record.CodexRule != "" {
			inUse[record.CodexRule] = inUse[record.CodexRule] || pidRunning(record.PanePID) || pidRunning(record.Supervisor.PID)
		}
	}
	for _, path := range paths {
		if pid, _, _, ok := readCodexRule(path); ok && !inUse[filepath.Base(path)] && !pidRunning(pid) {
			deleteCodexRule(path)
		}
	}
}

// RemoveEndedCodexRules sweeps after the control centre's session was closed.
// Sessions that session held can outlast Marshal by a moment, so they get one.
func RemoveEndedCodexRules(root string) {
	for end := time.Now().Add(time.Second); ; time.Sleep(50 * time.Millisecond) {
		sweepCodexRules(root)
		if len(codexRuleFiles(root)) == 0 || time.Now().After(end) {
			return
		}
	}
}

func globEscape(path string) string {
	return regexp.MustCompile(`[\\*?\[]`).ReplaceAllString(path, `\$0`)
}

func pidRunning(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// codexFlagSet reports a Codex option in any spelling: -s x, -sx, --sandbox x
// or --sandbox=x.
func codexFlagSet(args []string, short, long string) bool {
	for _, arg := range args {
		if arg == "--" {
			return false
		}
		if strings.HasPrefix(arg, short) || arg == long || strings.HasPrefix(arg, long+"=") {
			return true
		}
	}
	return false
}

// codexSandboxedWithoutAsking reports a launch in which Codex asks nobody and
// its sandbox holds, so no command can become root.
func codexSandboxedWithoutAsking(args []string) bool {
	if !marshalConfigMatches(args, "approval_policy", `"never"`) || codexFlagSet(args, "-a", "--ask-for-approval") ||
		codexArgsHave(args, "--approve-for-me", "--dangerously-bypass-approvals-and-sandbox", "--yolo") {
		return false
	}
	if codexFlagSet(args, "-s", "--sandbox") {
		at := slices.Index(args, "--sandbox")
		return at >= 0 && at+1 < len(args) && args[at+1] == "workspace-write"
	}
	return marshalConfigMatches(args, "sandbox_mode", `"workspace-write"`)
}

// denyRootToCodex gives a Codex session or chat the rule that refuses commands
// run as root, and tells the owner in one line when it does not hold there. It
// returns the directory that owns the rules file and removes it with the
// session.
func (w *Workspace) denyRootToCodex(provider, root string, args, env []string, dir *briefingDir) *briefingDir {
	return w.denyRootToTrustedCodex(provider, root, args, env, dir, false)
}

// denyRootToTrustedCodex is denyRootToCodex for a launch in which Marshal
// itself says that the project is trusted, if trusted is set.
func (w *Workspace) denyRootToTrustedCodex(provider, root string, args, env []string, dir *briefingDir, trusted bool) *briefingDir {
	if canonicalNeutralProvider(provider) != "codex" || codexSandboxedWithoutAsking(args) || dir != nil && dir.codexRule != "" {
		return dir
	}
	path, note, err := addCodexRootRule(root, args, env, trusted)
	if err != nil {
		w.logTUIError("Codex rule against commands run as root", err)
	}
	if path != "" {
		if dir == nil {
			dir = &briefingDir{provider: provider}
		}
		dir.codexRule = path
	}
	if note != "" {
		w.RecordActivity(note)
	}
	return dir
}

// The host adds the same rule to a conversation of the owner's own, also where
// Codex asks nobody: a rule of the project can take a command out of the sandbox.
func init() {
	app.CodexRootRule = func(dir string, args []string, trusted bool) (func(), string) {
		path, note, _ := addCodexRootRule(dir, args, nil, trusted)
		if path == "" {
			return func() {}, note
		}
		return func() { deleteCodexRule(path) }, note
	}
}

// addCodexRootRule writes the rules file for one launch that works in root. note
// says in one line when the rule does not hold there.
func addCodexRootRule(root string, args, env []string, trusted bool) (path, note string, err error) {
	home := codexHomeFromEnv(root, env)
	if home == "" {
		home, _ = codexHomeIn(root, os.Getenv("CODEX_HOME"))
	}
	trust := codexProjectTrust(root, home, args)
	if trusted {
		trust = "trusted"
	}
	why := ""
	switch {
	case codexWorksElsewhere(args):
		why = ": it works in another folder"
	case trust == "untrusted":
		why = ": Codex does not trust this project"
	default:
		if path, err = writeCodexRule(root, home); err != nil {
			why = ": Marshal could not add its rule in .codex/rules"
			break
		}
		if trust != "trusted" {
			// Codex reads the rule once the person accepts its trust question.
			why = " unless Codex trusts this project"
		}
	}
	if why != "" {
		note = "sudo is not blocked in this Codex chat" + why + ". Decline a sudo prompt there."
	}
	return path, note, err
}

// codexWorksElsewhere reports a launch the person pointed at another folder,
// where Codex does not read this project's rules.
func codexWorksElsewhere(args []string) bool {
	return codexFlagSet(args, "-C", "--cd") || codexArgsHave(args, "--worktree", "--remote")
}

// codexSystemConfig is Codex's configuration for the whole computer. Tests
// replace it.
var codexSystemConfig = "/etc/codex/config.toml"

// codexProjectTrust is the trust_level Codex has on record for root, "" for
// none. The person's config.toml is read over the one of the whole computer and
// the profile a launch names over both, and the folder itself comes before its
// repository, as in Codex.
func codexProjectTrust(root, home string, args []string) string {
	levels := map[string]string{}
	readCodexTrust(codexSystemConfig, levels)
	readCodexTrust(filepath.Join(home, "config.toml"), levels)
	// A profile is a plain name, as in Codex: never a path out of its home.
	if profile := codexProfileArg(args); profile != "" && !strings.Contains(profile, "..") && !strings.ContainsAny(profile, `/\`) {
		readCodexTrust(filepath.Join(home, profile+".config.toml"), levels)
	}
	folders := []string{root}
	if top, err := hostgit.Root(root); err == nil {
		folders = append(folders, top)
		if common := gitCommonDir(top); filepath.Base(common) == ".git" {
			folders = append(folders, filepath.Dir(common))
		}
	}
	for _, folder := range folders {
		if resolved, err := filepath.EvalSymlinks(folder); err == nil && levels[resolved] != "" {
			return levels[resolved]
		}
		if level := levels[filepath.Clean(folder)]; level != "" {
			return level
		}
	}
	return ""
}

func codexProfileArg(args []string) string {
	for i, arg := range args {
		if arg == "--" {
			break
		}
		if (arg == "-p" || arg == "--profile") && i+1 < len(args) {
			return args[i+1]
		}
		if name, ok := strings.CutPrefix(arg, "--profile="); ok {
			return name
		}
		if name, ok := strings.CutPrefix(arg, "-p"); ok && name != "" {
			return strings.TrimPrefix(name, "=")
		}
	}
	return ""
}

var (
	codexProjectTable = regexp.MustCompile(`^\[\s*projects\s*\.\s*("(?:[^"\\]|\\.)*"|'[^']*')\s*\]\s*(?:#.*)?$`)
	codexTrustLevel   = regexp.MustCompile(`^trust_level\s*=\s*["'](\w+)["']\s*(?:#.*)?$`)
)

// readCodexTrust adds the [projects."<folder>"] trust levels of a Codex
// configuration file, in the form Codex itself writes them.
func readCodexTrust(path string, levels map[string]string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	folder := ""
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			folder = ""
			if table := codexProjectTable.FindStringSubmatch(line); table != nil {
				folder = strings.Trim(table[1], "'")
				if name, err := strconv.Unquote(table[1]); err == nil {
					folder = name
				}
			}
		} else if level := codexTrustLevel.FindStringSubmatch(line); level != nil && folder != "" {
			levels[folder] = level[1]
		}
	}
}
