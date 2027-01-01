package git

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

// Run runs git in dir. out is what it printed, unchanged; says is what it
// complained about. code is its exit code, or -1 when it did not run to its end.
func Run(ctx context.Context, dir string, args ...string) (out, says string, code int) {
	return start(ctx, dir, nil, "", args)
}

// Fed is Run with a text that git reads.
func Fed(text string) func(ctx context.Context, dir string, args ...string) (out, says string, code int) {
	return func(ctx context.Context, dir string, args ...string) (string, string, int) {
		return start(ctx, dir, nil, text, args)
	}
}

// With is Run with a list of files of its own, kept in the file index, so that the
// user's own list is not touched.
func With(index string) func(ctx context.Context, dir string, args ...string) (out, says string, code int) {
	return func(ctx context.Context, dir string, args ...string) (string, string, int) {
		return start(ctx, dir, []string{"GIT_INDEX_FILE=" + index}, "", args)
	}
}

func start(ctx context.Context, dir string, more []string, input string, args []string) (out, says string, code int) {
	// The repository can supply commands even for status and reading a diff.
	flags := []string{"--no-pager", "-c", "core.hooksPath=/dev/null", "-c", "core.quotePath=false",
		"-c", "core.fsmonitor=false", "-c", "submodule.recurse=false", "-c", "status.submoduleSummary=false",
		"-c", "log.showSignature=false", "-c", "commit.gpgSign=false", "-c", "merge.verifySignatures=false",
		"-c", "maintenance.auto=false", "-c", "gc.auto=0", "-c", "credential.helper="}
	// Ask Git itself to resolve includes, conditional includes and worktree
	// settings. Read only names. Never proceed with an incomplete list.
	probe := append(flags, "config", "--includes", "--null", "--name-only", "--list")
	names, says, code := run(ctx, dir, more, "", probe)
	if code != 0 {
		return "", says, code
	}
	flags, ok := overrides(flags, names)
	if !ok {
		return "", "Git could not safely override a repository setting.", -1
	}
	if len(args) > 0 && args[0] == "--literal-pathspecs" {
		flags = append(flags, args[0])
		args = args[1:]
	}
	if len(args) > 0 {
		flags = append(flags, args[0])
		switch args[0] {
		case "diff", "diff-tree", "log", "show":
			flags = append(flags, "--no-ext-diff", "--no-textconv", "--ignore-submodules=dirty")
		case "status":
			// A nested repository has its own configuration.
			flags = append(flags, "--ignore-submodules=dirty")
		case "worktree":
			// Marshal's add ends in <path> <commit>. The new gitdir and
			// branch can activate different includeIf rules. Read those
			// settings before populating the empty index.
			if len(args) >= 4 && args[1] == "add" {
				flags = append(flags, "add", "--no-checkout")
				out, says, code = run(ctx, dir, more, input, append(flags, args[2:]...))
				if code != 0 {
					return out, says, code
				}
				return Run(ctx, args[len(args)-2], "read-tree", "-m", "-u", "HEAD")
			}
		}
		args = args[1:]
	}
	return run(ctx, dir, more, input, append(flags, args...))
}

// Subsection names are case-sensitive and may contain dots. Use -c even
// on older Git versions that silently ignore GIT_CONFIG_COUNT.
func overrides(flags []string, names string) ([]string, bool) {
	for key := range strings.SplitSeq(names, "\x00") {
		section, _, _ := strings.Cut(key, ".")
		last := strings.LastIndexByte(key, '.')
		if last <= len(section) {
			continue
		}
		field := key[last+1:]
		value := ""
		switch {
		case section == "hook" && field == "command":
			key = key[:last] + ".enabled"
			value = "false"
		case section == "branch" && field == "mergeoptions":
			// Do not let a branch request a different strategy or signing.
		case section == "merge" && field == "driver":
			// Report a conflict rather than silently accept a custom merge.
			value = "exit 1"
		default:
			continue
		}
		if strings.Contains(key, "=") { // -c splits at the first equals sign.
			return nil, false
		}
		flags = append(flags, "-c", key+"="+value)
	}
	return flags, true
}

// Nameless reports whether git refuses to make a commit in dir because it does not know
// whose it is. Git itself is asked, because it also takes a name from elsewhere than its
// settings. It is false when git did not run.
func Nameless(ctx context.Context, dir string, run func(context.Context, string, ...string) (string, string, int)) bool {
	for _, who := range []string{"GIT_AUTHOR_IDENT", "GIT_COMMITTER_IDENT"} {
		if _, _, code := run(ctx, dir, "var", who); code > 0 {
			return true
		}
	}
	return false
}

// Most is how much of what git prints is read, in bytes. More of it ends git.
const Most = 16 << 20

// TooMuch is what Run says then, with the code -1.
const TooMuch = "This is more than Marshal reads at once (16 MB)."

type limited struct {
	text bytes.Buffer // not embedded: its ReadFrom would go around Write
	full bool
}

func (l *limited) Write(p []byte) (int, error) {
	if l.text.Len()+len(p) > Most {
		l.full = true
		return 0, errors.New(TooMuch)
	}
	return l.text.Write(p)
}

func run(ctx context.Context, dir string, more []string, input string, args []string) (string, string, int) {
	cmd := gitCommand(ctx, args)
	cmd.Dir = dir
	cmd.Env = append(surroundings(), more...)
	if input != "" {
		cmd.Stdin = strings.NewReader(input)
	}
	var out, says limited
	cmd.Stdout, cmd.Stderr = &out, &says
	cmd.WaitDelay = 10 * time.Second
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case out.full || says.full:
		return "", TooMuch, -1
	case err == nil:
		return out.text.String(), says.text.String(), 0
	case errors.Is(err, exec.ErrNotFound):
		return "", "Git is not installed on this computer.", -1
	case errors.As(err, &exit):
		return out.text.String(), diagnostic(says.text.String()), exit.ExitCode()
	}
	return out.text.String(), err.Error(), -1
}

// Git runs a bare program directly and a command with arguments through a
// shell. Keep the missing program's name without showing the command line.
var missingProgram = regexp.MustCompile(`(?m)(?:^error: cannot run |: |^)([a-zA-Z0-9_./+-]+): (?:No such file or directory|command not found|not found)$`)

func diagnostic(says string) string {
	if strings.Contains(says, "clean filter ") || strings.Contains(says, "smudge filter ") {
		if match := missingProgram.FindStringSubmatch(says); match != nil {
			return "Git could not find the filter program " + match[1] + "."
		}
	}
	return says
}

// surroundings are Marshal's own variables without those that point git to
// another repository. Marshal can itself be started from inside a git command.
func surroundings() []string {
	var env []string
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		keep := !strings.HasPrefix(name, "GIT_") ||
			strings.HasPrefix(name, "GIT_AUTHOR_") || strings.HasPrefix(name, "GIT_COMMITTER_") ||
			name == "GIT_CONFIG_GLOBAL" || name == "GIT_CONFIG_SYSTEM" || name == "GIT_CONFIG_NOSYSTEM"
		if keep {
			env = append(env, entry)
		}
	}
	return append(env, "GIT_TERMINAL_PROMPT=0", "GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL=",
		"GIT_EDITOR=false", "GIT_SEQUENCE_EDITOR=false", "GIT_SSH_COMMAND=false", "GIT_ASKPASS=false", "GIT_OPTIONAL_LOCKS=0", "LC_ALL=C")
}
