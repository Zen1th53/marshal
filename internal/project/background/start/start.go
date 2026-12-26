package start

import (
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
)

// Order says what to start.
type Order struct {
	Program string
	Args    []string
	Folder  string // where it runs
	Log     string // the file for what it prints
}

// Started is a program that was started.
type Started struct {
	Ended <-chan struct{} // closed when it has ended
	log   string
	from  int64
}

const longestLog = 1 << 20 // bytes; a longer one is begun anew

// Start starts the program apart from this terminal: closing the terminal, or
// this program, does not end it.
func Start(o Order) (*Started, error) {
	if info, err := os.Stat(o.Log); err == nil && info.Size() > longestLog {
		_ = os.Truncate(o.Log, 0)
	}
	log, err := os.OpenFile(o.Log, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	defer log.Close()
	from, err := log.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(o.Program, o.Args...)
	cmd.Dir, cmd.Env = o.Folder, environment(os.Environ(), o.Folder)
	cmd.Stdout, cmd.Stderr = log, log // without Stdin it reads nothing
	if err := apart(cmd); err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		_ = cmd.Wait()
	}()
	return &Started{Ended: ended, log: o.Log, from: from}, nil
}

// prefix is what Marshal prints before a sentence for the user.
const prefix = "marshal: "

// Said is the last sentence for the user that the program printed, or "".
func (s *Started) Said() string {
	f, err := os.Open(s.log)
	if err != nil {
		return ""
	}
	defer f.Close()
	data, _ := io.ReadAll(io.NewSectionReader(f, s.from, longestLog))
	said := ""
	for line := range strings.Lines(string(data)) {
		if text, ok := strings.CutPrefix(strings.TrimSpace(line), prefix); ok {
			said = text
		}
	}
	return said
}

// ofTheTerminal are variables that belong to the terminal, the service or the
// engine's session in which Marshal was called. The program outlives them, and
// what it starts must not take itself for a part of them.
var ofTheTerminal = []string{
	"TMUX", "TMUX_PANE", "STY", "PWD", "OLDPWD",
	"INVOCATION_ID", "JOURNAL_STREAM", "NOTIFY_SOCKET", "XPC_SERVICE_NAME",
	"CLAUDECODE", "CLAUDE_CODE_CHILD_SESSION", "CLAUDE_CODE_SESSION_ID", "CLAUDE_CODE_SESSION_ATTENDED",
	"CLAUDE_CODE_CHILD_NOTES_DIR", "CLAUDE_CODE_MESSAGING_SOCKET", "CLAUDE_CODE_MESSAGING_TOKEN",
	"CLAUDE_CODE_BRIDGE_SESSION_ID", "CLAUDE_PID",
}

func environment(all []string, folder string) []string {
	all = slices.DeleteFunc(slices.Clone(all), func(one string) bool {
		name, _, _ := strings.Cut(one, "=")
		return slices.Contains(ofTheTerminal, name)
	})
	return append(all, "PWD="+folder)
}
