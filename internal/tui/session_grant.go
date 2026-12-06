package tui

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// Manual session grants (default edition, docked Marshal chat). The owner's
// A on a permission ask allows later asks like it for the rest of the chat
// session, as the provider CLI's own "always allow" does. What "like it"
// means is decided here, and it is never wider than what the owner saw:
//
//   - a shell command by its first two words ("go test ./a" allows
//     "go test ./b"), never a chained or wrapped command, never a Git
//     write, and only an exact repeat when the second word is an option or
//     the command runs whatever comes after it ("go run", "npm exec");
//   - a file tool for files inside the project, except MARSHAL's state and
//     agent, tool and hook configuration; a file anywhere else asks;
//   - a web fetch for the same host;
//   - an MCP tool by its name; any other tool only for the same input.
//
// A grant only ever saves the owner an ask he already answered: whatever
// it does not cover asks again, and nothing is refused.

// sessionGrantScope is what a Manual session grant made from ask covers:
// key, or once (why this ask is allowed once and makes no grant).
type sessionGrantScope struct {
	key  string
	once string
}

const (
	grantOnceGit     = "a Git write asks each time"
	grantOnceWrapped = "a chained or wrapped command asks each time"
	grantOnceFile    = "a file outside the project, or a settings or state file, asks each time"
	grantOnceUnread  = "MARSHAL could not read what this call does, so it asks each time"
)

// sessionGrantFor is the scope of a Manual session grant for ask in the
// project at root.
func sessionGrantFor(ask chattransport.PermissionAsk, root string) sessionGrantScope {
	tool := strings.TrimSpace(ask.ToolName)
	if tool == "" {
		return sessionGrantScope{once: grantOnceUnread}
	}
	if askIsGitWrite(ask) {
		return sessionGrantScope{once: grantOnceGit}
	}
	low := strings.ToLower(tool)
	switch {
	case isShellPermissionTool(tool):
		command, ok := askShellCommand(ask)
		if !ok {
			return sessionGrantScope{once: grantOnceUnread}
		}
		key, ok := shellGrantKey(command)
		if !ok {
			return sessionGrantScope{once: grantOnceWrapped}
		}
		return sessionGrantScope{key: tool + "\x00" + key}
	case fileWriteTools[low]:
		target, ok := askTargetPath(ask)
		if !ok {
			return sessionGrantScope{once: grantOnceUnread}
		}
		rel, inside := projectRelPath(root, target)
		if !inside || marshal.OpenScopeExcluded(rel) {
			return sessionGrantScope{once: grantOnceFile}
		}
		return sessionGrantScope{key: tool + "\x00project"}
	case fileReadTools[low]:
		target, ok := askTargetPath(ask)
		if !ok {
			// A search with no path looks in the project.
			return sessionGrantScope{key: tool + "\x00project"}
		}
		if rel, inside := projectRelPath(root, target); inside {
			if first, _, _ := strings.Cut(strings.ToLower(rel), "/"); first == ".marshal" || first == ".marshal-extreme" || first == ".git" {
				return sessionGrantScope{once: grantOnceFile}
			}
			return sessionGrantScope{key: tool + "\x00project"}
		}
		return sessionGrantScope{key: tool + "\x00path\x00" + filepath.Clean(target)}
	case low == "webfetch" || low == "web_fetch" || low == "fetch":
		host := askURLHost(ask)
		if host == "" {
			return sessionGrantScope{once: grantOnceUnread}
		}
		return sessionGrantScope{key: tool + "\x00host\x00" + host}
	case low == "websearch" || low == "web_search" || strings.HasPrefix(low, "mcp__"):
		return sessionGrantScope{key: tool}
	}
	sum := sha256.Sum256(ask.Input)
	return sessionGrantScope{key: tool + "\x00input\x00" + hex.EncodeToString(sum[:])}
}

var fileWriteTools = map[string]bool{
	"write": true, "edit": true, "multiedit": true, "notebookedit": true, "apply_patch": true, "patch": true,
	"delete": true, "remove": true, "write_file": true, "edit_file": true, "create_file": true, "str_replace_editor": true, "replace": true,
}

var fileReadTools = map[string]bool{
	"read": true, "glob": true, "grep": true, "ls": true, "list": true, "notebookread": true, "read_file": true, "list_dir": true, "view": true,
}

// askTargetPath is the file or folder a file tool's input names.
func askTargetPath(ask chattransport.PermissionAsk) (string, bool) {
	var input map[string]any
	if json.Unmarshal(ask.Input, &input) != nil {
		return "", false
	}
	for _, key := range []string{"file_path", "filePath", "notebook_path", "path", "target_file", "filename"} {
		if v, ok := input[key].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v), true
		}
	}
	return "", false
}

// askURLHost is the host a fetch tool's input names, lower case.
func askURLHost(ask chattransport.PermissionAsk) string {
	var input struct {
		URL string `json:"url"`
	}
	if json.Unmarshal(ask.Input, &input) != nil {
		return ""
	}
	u, err := url.Parse(strings.TrimSpace(input.URL))
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

// projectRelPath is target relative to the project root, and whether it is
// inside it: by its spelling, and, where the folder exists, with links
// resolved, so a link in the project that leads out of it does not count.
func projectRelPath(root, target string) (string, bool) {
	if root == "" || target == "" || strings.HasPrefix(target, "~") {
		return "", false
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(root, target)
	}
	inside := func(base, p string) (string, bool) {
		rel, err := filepath.Rel(base, p)
		if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			return "", false
		}
		return filepath.ToSlash(rel), true
	}
	target = filepath.Clean(target)
	rel, ok := inside(filepath.Clean(root), target)
	if !ok {
		return "", false
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return rel, true
	}
	// The nearest folder that exists decides where the file really is.
	for dir := filepath.Dir(target); ; dir = filepath.Dir(dir) {
		real, err := filepath.EvalSymlinks(dir)
		if err == nil {
			if real != realRoot {
				if _, ok := inside(realRoot, real); !ok {
					return "", false
				}
			}
			break
		}
		if dir == filepath.Dir(dir) {
			break
		}
	}
	return rel, true
}

// plainShellWord reports a word with nothing the shell rewrites: no quote,
// escape, expansion, glob or brace.
var plainShellWord = regexp.MustCompile(`^[A-Za-z0-9_@%+:,./-]+$`)

// interpreterCommand is a program that runs the code it is given.
var interpreterCommand = regexp.MustCompile(`^(python|pypy|perl|ruby|node|nodejs|deno|php|lua|luajit|tclsh|wish|rscript|osascript|pwsh|powershell)[0-9.]*$`)

// wrapperCommands run another command, or code, given in their arguments:
// their first two words say nothing about what runs.
var wrapperCommands = map[string]bool{
	"sh": true, "bash": true, "zsh": true, "fish": true, "dash": true, "ksh": true, "csh": true, "tcsh": true, "ash": true,
	"env": true, "sudo": true, "doas": true, "su": true, "xargs": true, "eval": true, "exec": true, "nohup": true, "time": true,
	"command": true, "builtin": true, "nice": true, "ionice": true, "timeout": true, "watch": true, "setsid": true, "stdbuf": true,
	"busybox": true, "toybox": true, "find": true, "fd": true, "parallel": true, "chroot": true, "nsenter": true, "unshare": true,
	"ssh": true, "sshpass": true, "docker": true, "podman": true, "kubectl": true, "flock": true, "script": true, "strace": true,
	"awk": true, "gawk": true, "mawk": true, "source": true, ".": true, "caffeinate": true, "arch": true,
}

// runnerPrefixes run the program or package named after them: a grant made
// from one covers only the same command again.
var runnerPrefixes = map[string]bool{
	"go run": true, "go generate": true, "cargo run": true, "npm exec": true, "npm x": true, "npx": true, "pnpx": true, "bunx": true,
	"pnpm exec": true, "pnpm dlx": true, "yarn exec": true, "yarn dlx": true, "bun x": true, "bun run": true, "deno run": true,
	"uv run": true, "uvx": true, "pipx run": true, "gh api": true, "curl": true, "wget": true,
}

// programOptions are options that name a program to run, whatever the
// command: a command carrying one is covered only by the same command.
var programOptions = []string{"-exec", "--exec", "-execdir", "-toolexec", "--toolexec", "-ok", "--pre", "--rsh", "--to-command", "--use-compress-program", "--checkpoint-action", "--upload-pack", "--receive-pack"}

func namesProgram(fields []string) bool {
	for _, f := range fields[1:] {
		name, _, _ := strings.Cut(f, "=")
		for _, opt := range programOptions {
			if name == opt {
				return true
			}
		}
	}
	return false
}

// shellGrantKey is what a session grant made from command covers, or false
// when the command chains or wraps others and no grant may be made from it,
// or decide it.
func shellGrantKey(command string) (string, bool) {
	s := strings.TrimSpace(command)
	if s == "" || strings.ContainsAny(s, ";|&`<>\n\r") || strings.Contains(s, "$(") {
		return "", false
	}
	fields := strings.Fields(s)
	first := fields[0]
	// A leading NAME=value, a quoted or escaped command name ("sh", \sh)
	// or one the shell expands is not the name of what runs.
	if !plainShellWord.MatchString(first) || strings.Contains(first, "=") {
		return "", false
	}
	base := strings.ToLower(path.Base(first))
	if wrapperCommands[base] || interpreterCommand.MatchString(base) {
		return "", false
	}
	exact := "=" + strings.Join(fields, " ")
	if base == "git" {
		sub, _, ok := gitSubcommand(fields)
		if !ok {
			return "", false
		}
		if sub == "" {
			return exact, true
		}
		return "git " + sub, true
	}
	if len(fields) == 1 {
		if runnerPrefixes[base] {
			return exact, true
		}
		return first, true
	}
	second := fields[1]
	if strings.HasPrefix(second, "-") || !plainShellWord.MatchString(second) || runnerPrefixes[base] || runnerPrefixes[base+" "+strings.ToLower(second)] || namesProgram(fields) {
		// An option, or a word the shell rewrites, in second place says
		// nothing about what the rest does: only the same command again.
		return exact, true
	}
	return first + " " + second, true
}

// gitSubcommand finds the subcommand of a git command line and its
// arguments, past Git's global options. ok is false for a line that is not
// plain git, or that sets configuration or the program path on the command
// line (-c, --config-env, --exec-path=): those can make any subcommand run
// anything.
func gitSubcommand(fields []string) (sub string, args []string, ok bool) {
	if len(fields) == 0 || strings.ToLower(path.Base(fields[0])) != "git" {
		return "", nil, false
	}
	for i := 1; i < len(fields); i++ {
		f := fields[i]
		switch {
		case f == "-c" || f == "--config-env" || strings.HasPrefix(f, "--config-env=") || strings.HasPrefix(f, "--exec-path="):
			return "", nil, false
		case f == "-C" || f == "--git-dir" || f == "--work-tree" || f == "--namespace" || f == "--super-prefix":
			i++
		case strings.HasPrefix(f, "-"):
		default:
			if !plainShellWord.MatchString(f) {
				return "", nil, false
			}
			return strings.ToLower(f), fields[i+1:], true
		}
	}
	return "", nil, true
}

// gitReadOnly are the subcommands that only read the repository.
var gitReadOnly = map[string]bool{
	"status": true, "diff": true, "log": true, "show": true, "rev-parse": true, "ls-files": true, "ls-tree": true,
	"blame": true, "annotate": true, "grep": true, "describe": true, "shortlog": true, "cat-file": true, "rev-list": true,
	"merge-base": true, "name-rev": true, "whatchanged": true, "version": true, "help": true, "show-ref": true,
	"for-each-ref": true, "count-objects": true, "check-ignore": true, "check-attr": true, "diff-tree": true,
	"diff-index": true, "diff-files": true, "show-branch": true, "cherry": true, "range-diff": true,
}

// gitCommandWrites reports whether a git command line can change the
// repository, its configuration or files: every subcommand outside the
// read-only ones, read-only ones told to write a file or run a program, and
// branch, tag, remote, stash, worktree, config and reflog in any but their
// listing forms. `git -C dir clean`, `git restore .` and `git pull` are
// writes; `git -C dir status` is not.
func gitCommandWrites(command string) bool {
	fields := strings.Fields(strings.TrimSpace(command))
	if len(fields) == 0 || strings.ToLower(path.Base(fields[0])) != "git" {
		return false
	}
	sub, args, ok := gitSubcommand(fields)
	if !ok {
		return true
	}
	if sub == "" {
		return false
	}
	first := ""
	if len(args) > 0 {
		first = strings.ToLower(args[0])
	}
	if gitReadOnly[sub] {
		for _, a := range args {
			if a == "--output" || strings.HasPrefix(a, "--output=") || a == "--ext-diff" || strings.HasPrefix(a, "--open-files-in-pager") || sub == "grep" && strings.HasPrefix(a, "-O") {
				return true
			}
		}
		return false
	}
	switch sub {
	case "branch":
		listing := false
		for _, a := range args {
			switch {
			case a == "--list" || a == "-l" || a == "--show-current" || a == "-a" || a == "--all" || a == "-r" || a == "--remotes" || a == "-v" || a == "-vv" || a == "--verbose":
				listing = true
			case a == "--contains" || a == "--no-contains" || a == "--merged" || a == "--no-merged" || a == "--points-at" ||
				strings.HasPrefix(a, "--sort") || strings.HasPrefix(a, "--format") || strings.HasPrefix(a, "--color") || a == "--no-color" || strings.HasPrefix(a, "--column") || a == "--no-column":
				listing = true
			case strings.HasPrefix(a, "-"):
				return true
			}
		}
		return len(args) > 0 && !listing
	case "tag":
		return len(args) > 0 && first != "-l" && first != "--list" && !strings.HasPrefix(first, "-n")
	case "remote":
		return len(args) > 0 && first != "-v" && first != "--verbose" && first != "show" && first != "get-url"
	case "stash":
		return first != "list" && first != "show"
	case "worktree":
		return first != "list"
	case "reflog":
		return len(args) > 0 && first != "show"
	case "config":
		for _, a := range args {
			switch strings.ToLower(a) {
			case "--global", "--local", "--system", "--worktree", "--show-origin", "--show-scope", "-z", "--null", "--name-only":
				continue
			case "--get", "--get-all", "--get-regexp", "--get-urlmatch", "--list", "-l", "get", "list":
				return false
			}
			return true
		}
		return true
	}
	return true
}

// manualGrantGitWrite reports a Git write no standing grant may decide in
// Manual. A plain git command line of a shell tool is read by its
// subcommand (gitCommandWrites), so `git -C dir clean` is a write and
// `git tag -l` is not; anything else is left to the older, shared detector.
// Auto and the governed edition keep the shared detector alone.
func manualGrantGitWrite(tool, command string) bool {
	if isShellPermissionTool(tool) {
		fields := strings.Fields(command)
		plain := !strings.ContainsAny(command, ";|&`<>\n\r") && !strings.Contains(command, "$(")
		if plain && len(fields) > 0 && strings.ToLower(path.Base(fields[0])) == "git" {
			return gitCommandWrites(command)
		}
	}
	return isGitWriteOrCommitTool(tool, command)
}
