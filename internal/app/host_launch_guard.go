package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/acp"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
)

// What the provider itself has to refuse goes into its launch, because the host
// hears only of what the provider asks about: an owner's own rule can allow a
// command without a question. Every way to a conversation passes here: a new one,
// one that goes on in a new host, and the work of a worker taken over.

// claudeDeniesRoot gives a conversation of the owner's own the deny rules against
// commands as root and against reading the owner's credential. The Marshal's launch comes with them.
func claudeDeniesRoot(l *HostLaunch) error {
	if slices.ContainsFunc(l.Args, func(a string) bool { return a == "--settings" || strings.HasPrefix(a, "--settings=") }) {
		return fmt.Errorf("%w: a conversation with Claude Code takes no settings of its own here", model.ErrInvalid)
	}
	settings, err := json.Marshal(map[string]any{"permissions": map[string]any{"deny": append(marshal.ClaudeRootDenyRules(), marshal.ClaudeOperatorDenyRules()...)}})
	l.Args = append(l.Args, "--settings", string(settings))
	return err
}

// CodexRootRule adds Marshal's rule against commands as root to the folder that
// Codex works in, for one conversation. note says why it does not hold there, or
// is empty. The package that knows Codex's rules files sets it.
var CodexRootRule func(dir string, args []string, trusted bool) (remove func(), note string)

func openOwnCodex(l HostLaunch, o chattransport.DriverOptions) (chattransport.SessionDriver, error) {
	o.Runner = heldRunner{Runner: hostRunner(o.Runner), hold: func(context.Context) (func(), []string, error) {
		if CodexRootRule == nil {
			return func() {}, nil, nil
		}
		remove, note := CodexRootRule(l.dir, l.Args, HostTrustsCodexProject())
		if note != "" && l.note != nil {
			l.note(note)
		}
		return remove, nil, nil
	}}
	return openCodex(l, o)
}

// agyTakesTheGuard refuses agy as the Marshal in a project whose own hooks file
// has the place of Marshal's: nothing else keeps it from the private state.
func agyTakesTheGuard(l *HostLaunch) error {
	if err := agyTakesNoOptions(l); err != nil {
		return err
	}
	return agyGuardRefusal(l.Role, agyGuardFits(l.dir))
}

func agyGuardRefusal(role HostRole, err error) error {
	if err == nil || role != HostRoleMarshal {
		return nil
	}
	reason := "Marshal could not add its guard for agy in " + agyHooksFile + ", so agy cannot be the Marshal here."
	if errors.Is(err, errOwnAgyHooks) {
		reason = "agy cannot be the Marshal in this project: Marshal keeps agy out of its private files with " + agyHooksFile + ", and the project has one of its own."
	}
	return &HostRefusal{Reason: reason, SwitchTo: []string{"claude", "codex"}}
}

func openGuardedAgy(l HostLaunch, o chattransport.DriverOptions) (chattransport.SessionDriver, error) {
	o.Runner = heldRunner{Runner: hostRunner(o.Runner), hold: func(ctx context.Context) (func(), []string, error) {
		role := []string{AgyGuardRoleVar + "=" + string(l.Role), AgyGuardToolsVar + "=" + strings.Join(l.agyOwnTools(), ",")}
		release, err := holdAgyGuard(ctx, l.dir, l.root)
		if err == nil {
			return release, role, nil
		}
		if refused := agyGuardRefusal(l.Role, err); refused != nil {
			return nil, nil, refused
		}
		if l.note != nil {
			l.note("sudo is not blocked by agy itself in this conversation: Marshal could not add its guard in " + agyHooksFile + ". Decline a sudo prompt there.")
		}
		return func() {}, role, nil
	}}
	return openAgy(l, o)
}

// agyOwnTools are the names that agy gives the tools of Marshal's server.
func (l HostLaunch) agyOwnTools() []string {
	if l.Tools == nil {
		return nil
	}
	var names []string
	for _, tool := range l.Tools.Names {
		names = append(names, acp.AgyToolName(l.server, tool))
	}
	return names
}

// heldRunner keeps something in place for as long as each process runs.
type heldRunner struct {
	chattransport.Runner
	hold func(context.Context) (release func(), env []string, err error)
}

func (r heldRunner) Start(ctx context.Context, binary, dir string, args, env []string) (chattransport.Process, error) {
	release, more, err := r.hold(ctx)
	if err != nil {
		return nil, err
	}
	if len(env) == 0 && len(more) > 0 {
		env = NativeChatProcessEnv(nil) // the process would have inherited it
	}
	process, err := r.Runner.Start(ctx, binary, dir, args, append(slices.Clone(env), more...))
	if err != nil {
		release()
		return nil, err
	}
	go func() {
		_ = process.Wait()
		release()
	}()
	return process, nil
}
