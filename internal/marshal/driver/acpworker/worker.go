// Package acpworker runs a worker of Claude Code or Codex over its ACP adapter.
// The worker's process is then Marshal's own program in a role of its own: it
// talks with the adapter and prints the record that the provider's command line
// would print. So all that reads a worker's output reads the same as before.
//
// When the adapter opens no session, the process becomes the command line that
// Marshal would have started without an adapter. Once the task has been sent,
// that never happens: the task must not be done twice.
package acpworker

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/acp"
)

const role = "__marshal_acp_worker"

// AdapterEnded is the exit code when the adapter ended during the task.
const AdapterEnded = 70

// openWait bounds the time until a session is open.
const openWait = 60 * time.Second

// Adapter is how the adapter is started.
type Adapter struct {
	Marshal string   `json:"marshal"` // Marshal's version, told to the adapter
	Version string   `json:"version"`
	Command []string `json:"command"`
	// Env is what the adapter gets besides the environment of the worker, and
	// Without names what it does not get from there.
	Env     []string `json:"env,omitempty"`
	Without []string `json:"without,omitempty"`
	// Codex is the task of a Codex worker; without it the worker is Claude Code.
	Codex *Codex `json:"codex,omitempty"`
}

func init() {
	if len(os.Args) > 3 && os.Args[1] == role {
		os.Exit(run(os.Args[2], os.Args[3:], os.Stdout, os.Stderr))
	}
}

// Args are the arguments with which Marshal's program runs the worker that the
// command line cli describes.
func Args(a Adapter, cli []string) ([]string, error) {
	about, err := json.Marshal(a)
	if err != nil {
		return nil, err
	}
	return append([]string{role, string(about)}, cli...), nil
}

// Connection is the first line of a worker's output. It says how the worker
// reaches its provider.
type Connection struct {
	Type    string `json:"type"`
	Subtype string `json:"subtype"`
	// Adapter is its version, or empty for the provider's command line.
	Adapter string `json:"adapter,omitempty"`
	// Reason says why the adapter was not used.
	Reason string `json:"reason,omitempty"`
	// NotAdapter: the reason is not the version of the adapter.
	NotAdapter bool `json:"not_adapter,omitempty"`
}

const connectionMark = "marshal_connection"

// ReadConnection reads a line of a worker's output, which is mostly another one.
func ReadConnection(line []byte) (c Connection, ok bool) {
	if !bytes.Contains(line, []byte(connectionMark)) || json.Unmarshal(line, &c) != nil {
		return Connection{}, false
	}
	return c, c.Type == "system" && c.Subtype == connectionMark
}

func connected(stdout io.Writer, c Connection) {
	c.Type, c.Subtype = "system", connectionMark
	line, _ := json.Marshal(c)
	_, _ = stdout.Write(append(line, '\n'))
}

// TurnDone reports whether the line ends a turn without an error.
func TurnDone(line []byte) bool {
	var event struct {
		Type  string `json:"type"`
		Error bool   `json:"is_error"`
	}
	if !bytes.Contains(line, []byte(`"result"`)) && !bytes.Contains(line, []byte(`"turn.completed"`)) || json.Unmarshal(line, &event) != nil {
		return false
	}
	return event.Type == "result" && !event.Error || event.Type == "turn.completed"
}

// run is the worker's process.
func run(about string, cli []string, stdout, stderr io.Writer) int {
	var a Adapter
	var why error = notCarried("the launch of the ACP adapter")
	if json.Unmarshal([]byte(about), &a) == nil && len(a.Command) > 0 {
		work := runClaude
		if a.Codex != nil {
			work = runCodex
		}
		var code int
		if code, why = work(a, cli, stdout, stderr); why == nil {
			return code
		}
	}
	c := Connection{Reason: chattransport.OneLine(strings.TrimPrefix(why.Error(), chattransport.ErrRefused.Error()+": "), 300)}
	var fit notCarried
	c.NotAdapter = errors.As(why, &fit) || errors.Is(why, acp.ErrSignIn) || errors.Is(why, chattransport.ErrNotOffered) || errors.Is(why, acp.ErrNotOwnersMode)
	connected(stdout, c)
	err := become(cli, os.Environ())
	_, _ = fmt.Fprintf(stderr, "start %s: %v\n", cli[0], err)
	return 1
}

// start opens the session of a worker's process.
func (a Adapter) start(d chattransport.SessionDriver, choices ...chattransport.Choice) error {
	dir, err := os.Getwd()
	if err != nil {
		return errors.Join(err, d.Close())
	}
	return a.open(context.Background(), d, chattransport.Session{Dir: dir, Env: os.Environ()}, choices...)
}

// open opens the session in the folder and the environment of s. After an error
// nothing of the adapter runs any more.
func (a Adapter) open(ctx context.Context, d chattransport.SessionDriver, s chattransport.Session, choices ...chattransport.Choice) error {
	env := slices.DeleteFunc(slices.Clone(s.Env), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return slices.Contains(a.Without, name)
	})
	s.Binary, s.Args, s.Env = a.Command[0], a.Command[1:], append(env, a.Env...)
	ctx, cancel := context.WithTimeout(ctx, openWait)
	defer cancel()
	err := d.Start(ctx, s)
	for _, c := range choices {
		if err == nil {
			err = chattransport.Configure(ctx, d, c)
		}
	}
	if err != nil {
		_ = d.Close()
	}
	return err
}

// givenBrief is the task, from the standard input when the launch has none. It
// is read when the session is open, so that nothing is taken from it in vain.
func givenBrief(brief string) (string, error) {
	if brief == "" {
		given, err := io.ReadAll(os.Stdin)
		if err != nil {
			return "", err
		}
		brief = strings.TrimSuffix(string(given), "\n")
	}
	if strings.TrimSpace(brief) == "" {
		return "", errors.New("the worker was given no task")
	}
	return brief, nil
}

// failed tells why the adapter did not finish the task, and the exit code.
func (a Adapter) failed(stderr io.Writer, err error) int {
	_, _ = fmt.Fprintf(stderr, "over the ACP adapter %s: %s\n", a.Version, chattransport.OneLine(err.Error(), 600))
	if errors.Is(err, errAdapterEnded) {
		return AdapterEnded
	}
	return 1
}

var errAdapterEnded = errors.New("the adapter ended during the task")

// notCarried is something in the launch that the adapter cannot take.
type notCarried string

func (n notCarried) Error() string { return string(n) + " cannot be used over the ACP adapter" }

// printer writes the record. It holds back what comes before the first line, the
// one about the connection.
type printer struct {
	mu     sync.Mutex
	out    io.Writer
	opened bool
	held   []byte
}

func (p *printer) open() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.opened = true
	_, _ = p.out.Write(p.held)
	p.held = nil
}

func (p *printer) write(line []byte) {
	line = append(slices.Clip(line), '\n')
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.opened {
		p.held = append(p.held, line...)
		return
	}
	_, _ = p.out.Write(line)
}

// tap stands between the adapter and Marshal's protocol and shows each line of
// the adapter to read. A line that read takes goes no further.
type tap struct {
	chattransport.Runner
	read func(line []byte) (taken bool)

	rest  *io.PipeReader // what goes on to the protocol
	ended chan struct{}
}

func (t *tap) Start(ctx context.Context, binary, dir string, args, env []string) (chattransport.Process, error) {
	p, err := t.Runner.Start(ctx, binary, dir, args, env)
	if err != nil {
		return nil, err
	}
	in, out := io.Pipe()
	t.rest, t.ended = in, make(chan struct{})
	go t.relay(p.Stdout(), out)
	return tapped{p, in}, nil
}

type tapped struct {
	chattransport.Process
	out io.Reader
}

func (p tapped) Stdout() io.Reader { return p.out }

// Diagnostics is what the adapter wrote to its error output.
func (p tapped) Diagnostics() string {
	if d, ok := p.Process.(interface{ Diagnostics() string }); ok {
		return d.Diagnostics()
	}
	return ""
}

// end waits for the last line. The driver is closed by then.
func (t *tap) end() {
	_ = t.rest.Close() // nobody reads it any more, and nothing may wait for that
	<-t.ended
}

func (t *tap) relay(from io.Reader, to *io.PipeWriter) {
	defer close(t.ended)
	lines := bufio.NewReaderSize(from, 64<<10)
	for {
		line, err := lines.ReadBytes('\n')
		if len(line) > 0 && !t.read(line) {
			_, _ = to.Write(line)
		}
		if err != nil {
			_ = to.Close()
			return
		}
	}
}
