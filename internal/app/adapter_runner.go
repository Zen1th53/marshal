package app

import (
	"bytes"
	"context"
	"os"
	"slices"

	"github.com/Zen1th53/marshal/internal/adapter"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
)

// adapterRunner runs what Marshal asks a model with the command line of Claude
// Code or Codex over the ACP adapter: a worker of the governed run, the check of
// a worker, the question which model is in use. What starts no model, such as
// --version, --help or the list of models, stays on the command line.
type adapterRunner struct {
	adapter.ProcessRunner
	routes *workerRoutes
}

// overAdapters puts the adapter of a provider under a client of its command
// line. Another provider, and the governed edition, keep the runner as it is.
func overAdapters(provider string, base adapter.ProcessRunner, tell func(line string)) adapter.ProcessRunner {
	if hostEdition() == hostEditionGoverned || provider != "claude" && provider != "codex" {
		return base
	}
	return adapterRunner{base, &workerRoutes{provider: provider, tell: tell}}
}

// asksModel reports whether a command line of the provider starts a model. The
// help of a subcommand does not.
func asksModel(provider string, args []string) bool {
	if len(args) > 0 && args[len(args)-1] == "--help" {
		return false
	}
	if provider == "codex" {
		return len(args) > 0 && args[0] == "exec"
	}
	return slices.Contains(args, "-p")
}

func (r adapterRunner) Run(ctx context.Context, c adapter.Command) (adapter.ProcessResult, error) {
	if !asksModel(r.routes.provider, c.Args) {
		return r.ProcessRunner.Run(ctx, c)
	}
	env := c.Env
	if env == nil {
		env = os.Environ()
	}
	route, err := r.routes.route(ctx, driver.Request{Worktree: c.Dir}, c.Path, c.Args, env)
	if err != nil {
		return adapter.ProcessResult{ExitCode: -1}, err
	}
	if route == nil {
		return r.ProcessRunner.Run(ctx, c)
	}
	c.Path, c.Args = route.Binary, route.Args
	var rest []byte // of the line that is being printed
	observer := c.OutputObserver
	c.OutputObserver = func(stream string, data []byte) {
		if stream == "stdout" {
			rest = append(rest, data...)
			for {
				line, more, ended := bytes.Cut(rest, []byte("\n"))
				if !ended {
					break
				}
				route.Line(line)
				rest = more
			}
		}
		if observer != nil {
			observer(stream, data)
		}
	}
	result, err := r.ProcessRunner.Run(ctx, c)
	code := -1
	if exit := knownExit(ctx, result, err); exit != nil {
		code = *exit
	}
	route.Done(code)
	return result, err
}
