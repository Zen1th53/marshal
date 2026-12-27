package git

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"syscall"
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
	// Hooks are left out: a worker shares the repository with the user and could
	// have written one, and a hook may wait for somebody at a keyboard.
	flags := []string{"-c", "core.hooksPath=/dev/null", "-c", "core.quotePath=false"}
	return run(ctx, dir, more, input, append(flags, args...))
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
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = append(surroundings(), more...)
	if input != "" {
		cmd.Stdin = strings.NewReader(input)
	}
	var out, says limited
	cmd.Stdout, cmd.Stderr = &out, &says
	// A git that is asked to end removes its lock files. A killed one leaves them.
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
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
		return out.text.String(), says.text.String(), exit.ExitCode()
	}
	return out.text.String(), err.Error(), -1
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
	return append(env, "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "LC_ALL=C")
}
