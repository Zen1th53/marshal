package app

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/acp"
)

// A mode of the ACP adapter can be something else on Marshal's own connection.
// "read-only" of the Codex adapter is the sandbox there: a setting of the launch
// that no list of modes has. This file keeps such a choice of the owner in force
// whichever connection a process gets.

// optionSandbox keeps the choice among the others of a conversation. It stands
// beside the mode, because the owner can choose one of the modes that Marshal's
// own connection does list, and the sandbox still has to hold.
const optionSandbox chattransport.Option = "sandbox"

// hostLaunchModes gives, for each provider that needs it, the launch options that
// put a mode of its adapter in force on Marshal's own connection. They come last,
// where they replace earlier ones. nil: the mode is not a launch setting.
var hostLaunchModes = map[string]func(mode string) []string{
	"codex": func(mode string) []string {
		if mode != acp.CodexReadOnly && mode != acp.CodexWorkspaceWrite {
			return nil
		}
		return []string{"-c", fmt.Sprintf("sandbox_mode=%q", mode)}
	},
}

// errModeLost: the owner's mode is not in force, so nothing may be sent.
var errModeLost = errors.New("the mode you chose is not in force, so the agent gets no messages")

func (o hostedOptions) launchMode(mode string) []string {
	if o.modes == nil || mode == "" {
		return nil
	}
	return o.modes(mode)
}

// keptMode is the owner's choice that is a launch setting, with its options. The
// rules choose the mode of a confined Marshal.
func (d *hostedDriver) keptMode() (mode string, args []string) {
	if d.rules.confined {
		return "", nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	mode = d.wanted[optionSandbox]
	return mode, d.launchMode(mode)
}

// overAdapter reports that the present process runs over an adapter.
func (d *hostedDriver) overAdapter() bool {
	b := d.bridged()
	if b == nil {
		return false
	}
	run := b.current()
	return run != nil && run.adapter != nil
}

// keepMode tells the driver below, before a process starts, what Marshal's own
// connection has to be started with. The session is for a driver that has no
// other connection.
func (d *hostedDriver) keepMode(s *chattransport.Session) {
	mode, args := d.keptMode()
	if b := d.bridged(); b != nil {
		b.mu.Lock()
		b.mode, b.modeArgs = mode, args
		b.mu.Unlock()
	} else if s != nil {
		s.Args = append(slices.Clone(s.Args), args...)
	}
}

// settledMode is the mode to choose in a process that has just started, when it
// would be mode without the choice that keepMode has brought along.
func (d *hostedDriver) settledMode(mode string) string {
	kept, _ := d.keptMode()
	switch {
	case kept == "":
		return mode
	case d.overAdapter():
		return kept
	case d.launchMode(mode) != nil:
		return "" // in force since the launch, and no mode here
	}
	return mode
}

// modeLost is the refusal to go on when the owner's mode is not in force after a
// start where nothing else holds it, or nil.
func (d *hostedDriver) modeLost(value, now string) error {
	if value == now || d.bridged() == nil {
		return nil
	}
	kept, _ := d.keptMode()
	d.mu.Lock()
	owners := d.wanted[chattransport.OptionMode] == value
	d.mu.Unlock()
	switch over := d.overAdapter(); {
	case over && kept == value:
	case !over && owners && d.modes == nil:
	default:
		return nil
	}
	if now == "" {
		now = "one that it does not name"
	}
	return fmt.Errorf("%w: you chose %s, and %s uses %s. Try again, or open a new conversation", errModeLost, value, d.rules.name(), now)
}

// keeping adds the owner's mode to a launch over Marshal's own connection, and
// says so in the line that tells why this connection is used.
func (d *bridgedDriver) keeping(s chattransport.Session, lines []string) (chattransport.Session, []string) {
	d.mu.Lock()
	mode, args := d.mode, d.modeArgs
	d.mu.Unlock()
	if len(args) == 0 {
		return s, lines
	}
	s.Args = append(slices.Clone(s.Args), args...)
	if n := len(lines); n > 0 {
		lines = slices.Clone(lines)
		lines[n-1] += fmt.Sprintf(" It stays %s, as you chose.", mode)
	}
	return s, lines
}

// notKept names the owner's mode in the error of a start that did not confirm
// it, and why the adapter was not used.
func (d *bridgedDriver) notKept(err error, lines []string) error {
	d.mu.Lock()
	mode := d.mode
	d.mu.Unlock()
	if mode == "" || !errors.Is(err, chattransport.ErrUnqualified) {
		return err
	}
	return fmt.Errorf("%s%s was not started, because the mode you chose, %s, has to stay in force: %w", strings.Join(append(lines, ""), " "), d.name(), mode, err)
}
