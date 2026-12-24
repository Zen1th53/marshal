package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/Zen1th53/marshal/internal/buildversion"
	"github.com/Zen1th53/marshal/internal/chattransport/acp"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/marshal/driver/acpworker"
)

// claudeWorkersOverACP and codexWorkersOverACP say whether the workers of the
// default edition use the ACP adapter where the conversations with that provider
// do. What needs an answer in a given form, such as a plan or a review, does not
// start through a worker's driver and stays on the command line.
const (
	claudeWorkersOverACP = true
	codexWorkersOverACP  = true
)

// routeWorkers gives the workers of a provider their way over its adapter.
func routeWorkers(drivers map[string]driver.Driver, tell func(line string)) {
	for provider, on := range map[string]bool{"claude": claudeWorkersOverACP, "codex": codexWorkersOverACP} {
		if d, ok := drivers[provider].(driver.Native); ok && on {
			d.Route = (&workerRoutes{provider: provider, tell: tell}).route
			drivers[provider] = d
		}
	}
}

// workerRoutes runs the workers of one provider over its ACP adapter. Whatever
// is in the way of that leaves the worker on its command line, and Activity says
// why.
type workerRoutes struct {
	provider string
	tell     func(line string) // may be nil

	// A run starts many workers. A reason is told once until an adapter opens
	// again, and a notice about an adapter once.
	mu      sync.Mutex
	last    string
	noticed map[string]bool
}

func (r *workerRoutes) name() string {
	return map[string]string{"claude": "Claude Code", "codex": "Codex"}[r.provider]
}

func (r *workerRoutes) route(ctx context.Context, req driver.Request, binary string, args, env []string) (*driver.Route, error) {
	adapters := acpAdapters.Load()
	if adapters == nil || *adapters == nil || hostEdition() == hostEditionGoverned || !(*adapters).Wanted(r.provider) {
		return nil, nil
	}
	if !filepath.IsAbs(binary) {
		// Without its name the adapter would use a program of its own.
		r.direct("the installed " + r.name() + " was not found")
		return nil, nil
	}
	self, err := os.Executable()
	if err != nil {
		r.direct(err.Error())
		return nil, nil
	}
	about := acpworker.Adapter{Marshal: buildversion.Version, Env: []string{"CLAUDE_CODE_EXECUTABLE=" + binary}, Without: []string{"CLAUDE_CODE_EXECUTABLE"}}
	if r.provider == "codex" {
		if about, err = codexWorkerOverACP(req.Worktree, args, env); err != nil {
			r.direct(err.Error())
			return nil, nil
		}
	}
	a, err := (*adapters).Adapter(ctx, r.provider, ACPAdapterWish{CLI: binary, Progress: r.progress()})
	if err == nil && a == nil {
		err = errors.New("no ACP adapter was found")
	}
	if err != nil {
		var problem *ACPAdapterProblem
		switch {
		case ctx.Err() != nil:
			return nil, err
		case errors.As(err, &problem):
			r.reason(problem.Line)
		default:
			r.direct(err.Error())
		}
		return nil, nil
	}
	about.Version, about.Command, about.Env = a.Version, append([]string{a.Binary}, a.Command...), append(about.Env, a.Env...)
	made, err := acpworker.Args(about, append([]string{binary}, args...))
	if err != nil {
		a.close()
		r.direct(err.Error())
		return nil, nil
	}
	r.notice(a.Notices)
	run := &workerRun{routes: r, adapter: a}
	return &driver.Route{Binary: self, Args: made, Line: run.line, Done: run.done}, nil
}

// codexWorkerOverACP turns the command line of a Codex worker into its task over
// the adapter. The sandbox is that of the command line: the worktree, the named
// folders and what the owner's own configuration adds. The adapter knows no mode
// in which nobody is asked and the sandbox holds, so Codex asks and the worker's
// process refuses.
func codexWorkerOverACP(worktree string, args, env []string) (acpworker.Adapter, error) {
	refuse := func(err error) (acpworker.Adapter, error) { return acpworker.Adapter{}, err }
	if len(args) < 2 || args[0] != "exec" || args[1] != "--json" {
		return refuse(notCarried("another command than exec"))
	}
	l := HostLaunch{Role: HostRoleSession, Provider: "codex", root: worktree, dir: worktree, Env: env}
	var briefs []string
	for i := 2; i < len(args); i++ {
		switch args[i] {
		case "-": // the task is on the standard input
			briefs = append(briefs, "")
			continue
		case "--ephemeral", "--ignore-user-config":
			// The adapter has neither: such a session is kept with Codex's others
			// and has the owner's configuration, as every other worker's.
			continue
		}
		if !strings.HasPrefix(args[i], "-") {
			briefs = append(briefs, args[i])
			continue
		}
		name, value, joined := strings.Cut(args[i], "=")
		if !joined {
			if i++; i == len(args) {
				return refuse(notCarried("the option " + name + " without a value"))
			}
			value = args[i]
		}
		switch name {
		case "-C", "--cd":
			if value != worktree {
				return refuse(notCarried("another folder than the worktree"))
			}
		case "--add-dir":
			l.Folders = append(l.Folders, value)
		default:
			l.Args = append(l.Args, name, value)
		}
	}
	if len(briefs) != 1 || strings.TrimSpace(briefs[0]) == "" && !slices.Contains(args, "-") {
		return refuse(notCarried("a launch without one task"))
	}
	if given := codexSetting(l.Args, "sandbox_mode", "-s", "--sandbox"); len(given) != 1 || given[0] != acp.CodexWorkspaceWrite {
		return refuse(notCarried("a worker without its own sandbox"))
	}
	if _, err := readCodexOwn(&l); err != nil {
		return refuse(notCarried("a Codex configuration that Marshal cannot read"))
	}
	if _, err := pinCodexSandbox(&l, ""); err != nil {
		return refuse(err)
	}
	config, err := codexSettings(l.Args)
	if err != nil {
		return refuse(err)
	}
	for _, key := range []string{"default_permissions", "permissions", "profile", "approval_policy"} {
		if _, set := config[key]; set {
			return refuse(notCarried("the Codex setting " + key))
		}
	}
	config["approval_policy"], config["approvals_reviewer"] = "on-request", "user"
	if err := codexNamesTrust(l, config); err != nil {
		return refuse(err)
	}
	task := &acpworker.Codex{Brief: briefs[0], Mode: acp.CodexWorkspaceWrite, Folders: l.Folders}
	for key, to := range map[string]*string{"model": &task.Model, "model_reasoning_effort": &task.Level} {
		if value, set := config[key]; set {
			name, text := value.(string)
			if !text || name == "" {
				return refuse(notCarried("the Codex setting " + key + "=" + codexSettingText(value)))
			}
			*to = name
			delete(config, key)
		}
	}
	settings, err := json.Marshal(config)
	if err != nil {
		return refuse(notCarried("a number among the Codex settings"))
	}
	return acpworker.Adapter{Marshal: buildversion.Version, Codex: task, Without: slices.Clone(codexAdapterVars),
		Env: []string{"CODEX_CONFIG=" + string(settings), "INITIAL_AGENT_MODE=" + task.Mode}}, nil
}

func (r *workerRoutes) progress() func(string) {
	last := ""
	return func(title string) {
		r.mu.Lock()
		news := title != last
		last = title
		r.mu.Unlock()
		if news {
			r.say(title)
		}
	}
}

func (r *workerRoutes) direct(why string) {
	r.reason(fmt.Sprintf("%s workers are running on Marshal's own connection: %s.", r.name(), strings.TrimRight(why, ".")))
}

func (r *workerRoutes) reason(line string) {
	r.mu.Lock()
	news := line != r.last
	r.last = line
	r.mu.Unlock()
	if news {
		r.say(line)
	}
}

func (r *workerRoutes) notice(lines []string) {
	for _, line := range lines {
		r.mu.Lock()
		news := !r.noticed[line]
		if r.noticed == nil {
			r.noticed = map[string]bool{}
		}
		r.noticed[line] = true
		r.mu.Unlock()
		if news {
			r.say(line)
		}
	}
}

func (r *workerRoutes) say(line string) {
	if r.tell != nil && line != "" {
		r.tell(line)
	}
}

// workerRun follows one worker for the record of its adapter.
type workerRun struct {
	routes  *workerRoutes
	adapter *ACPAdapter
	named   bool // the worker said how it reaches Claude Code
	opened  bool
	counted bool
}

func (w *workerRun) line(line []byte) {
	a := w.adapter
	if !w.named {
		c, ok := acpworker.ReadConnection(line)
		if !ok {
			return
		}
		w.named = true
		if w.opened = c.Adapter != ""; w.opened {
			w.routes.forget()
			if a.Opened != nil {
				a.Opened()
			}
			return
		}
		// The version is then not used again, and the line names the next one.
		cause := errors.New(c.Reason)
		if !c.NotAdapter && a.Failed != nil {
			w.routes.say(a.Failed(cause))
		}
		if a.Explain != nil {
			if line := a.Explain(cause); line != "" {
				w.routes.reason(line)
				return
			}
		}
		w.routes.direct(fmt.Sprintf("the ACP adapter %s did not open the session (%s)", a.Version, c.Reason))
		return
	}
	if w.opened && !w.counted && acpworker.TurnDone(line) {
		if w.counted = true; a.TurnDone != nil {
			a.TurnDone()
		}
	}
}

// forget lets the next reason be told again, also when it is the same.
func (r *workerRoutes) forget() {
	r.mu.Lock()
	r.last = ""
	r.mu.Unlock()
}

func (w *workerRun) done(code int) {
	if w.opened && code == acpworker.AdapterEnded && w.adapter.TurnCrashed != nil {
		w.routes.say(w.adapter.TurnCrashed())
	}
	w.adapter.close()
}
