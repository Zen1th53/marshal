package app

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Zen1th53/marshal/internal/autolayer/cards"
	"github.com/Zen1th53/marshal/internal/autolayer/detect"
	"github.com/Zen1th53/marshal/internal/statepath"
)

// noticeTimeout bounds one desktop notice. The tools answer at once unless the
// desktop is stuck.
const noticeTimeout = 5 * time.Second

// notifierTools are the programs that can show a desktop notice, with the
// arguments each one takes. At most one of them is used on any system.
var notifierTools = []struct {
	id   string
	args func(title, body string) []string
}{
	{"osascript", func(title, body string) []string {
		// The texts are arguments, never part of the script, so nothing in
		// them can run.
		return []string{
			"-e", "on run argv",
			"-e", "display notification (item 2 of argv) with title (item 1 of argv)",
			"-e", "end run",
			"--", title, body,
		}
	}},
	{"notify-send", func(title, body string) []string {
		// A text that starts with "-" is no option.
		return []string{"-a", "MARSHAL", "--", title, body}
	}},
}

// DesktopNotifier shows desktop notices with the tool this machine has. It
// looks for the tool once, at the first notice, and that look runs no command.
// It never installs anything. It may be used by several goroutines.
type DesktopNotifier struct {
	host  detect.Host
	start func(ctx context.Context, path string, args ...string) error

	turnMu   sync.Mutex
	turnRoot string
	turn     *os.File

	once sync.Once
	path string
	args func(title, body string) []string
	err  error
}

// NewDesktopNotifier returns the notifier of the running machine.
func NewDesktopNotifier() *DesktopNotifier {
	return &DesktopNotifier{
		// Without a Runner the facts are read from files and PATH alone.
		host: detect.ThisHost(nil),
		start: func(ctx context.Context, path string, args ...string) error {
			cmd := exec.CommandContext(ctx, path, args...)
			cmd.WaitDelay = time.Second // a child of the tool may hold its output
			return cmd.Run()
		},
	}
}

// noticeTurnFile is locked by the window that shows a project's notices.
const noticeTurnFile = "notices.lock"

// HasTurn reports whether this window shows the notices of the project at root.
// Every window sees the same events, so only one of them speaks: the first that
// has something to say, until it closes. When that cannot be told, all of them do.
func (n *DesktopNotifier) HasTurn(root string) bool {
	n.turnMu.Lock()
	defer n.turnMu.Unlock()
	if n.turn != nil && n.turnRoot == root {
		return true
	}
	if root == "" {
		return true
	}
	path := statepath.Path(root, noticeTurnFile)
	if statepath.CheckPath(root, path) != nil {
		return true
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return true
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = file.Close()
		return !errors.Is(err, syscall.EWOULDBLOCK)
	}
	if n.turn != nil {
		_ = n.turn.Close()
	}
	n.turn, n.turnRoot = file, root
	return true
}

// Notify shows one notice. It returns a *MissingNotifierError when this machine
// has no tool for it, and nil without a notice on a system where Marshal knows
// no such tool.
func (n *DesktopNotifier) Notify(ctx context.Context, title, body string) error {
	n.once.Do(n.find)
	if n.err != nil || n.path == "" {
		return n.err
	}
	ctx, cancel := context.WithTimeout(ctx, noticeTimeout)
	defer cancel()
	return n.start(ctx, n.path, n.args(title, body)...)
}

func (n *DesktopNotifier) find() {
	facts := detect.Detect(context.Background(), n.host)
	for _, candidate := range notifierTools {
		tool, _ := facts.Tool(candidate.id)
		switch tool.State {
		case detect.Present:
			n.path, n.args, n.err = tool.Path, candidate.args, nil
			return
		case detect.Missing:
			if card, ok := cards.For(facts, candidate.id); ok {
				n.err = &MissingNotifierError{Card: card}
			}
		case detect.Unknown:
			n.err = errors.New(tool.Why)
		}
	}
}

// MissingNotifierError says that this machine has no tool for desktop notices.
// Card is what the user can do about it.
type MissingNotifierError struct{ Card cards.Card }

// Error is the text for the user: what is missing, then one line per step.
func (e *MissingNotifierError) Error() string {
	lines := []string{"Desktop notices are not shown: " + e.Card.Name + " is not installed"}
	if e.Card.Command != "" {
		lines = append(lines, "- To get them, run this yourself: "+e.Card.Command)
	} else {
		lines = append(lines, "- No install command for this computer: "+e.Card.NoCommand)
		if e.Card.Page != "" {
			lines = append(lines, "- Its page: "+e.Card.Page)
		}
	}
	if e.Card.Command != "" || e.Card.Page != "" {
		lines = append(lines, "- Marshal uses it the next time you open Marshal")
	}
	return strings.Join(lines, "\n")
}
