package tmux

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// Control multiplexes the Board's periodic queries and status formats over
// one client. It neither sizes the session nor receives pane output. Only
// callers explicitly opting in use this transport. Input, launch and other
// actions retain their normal argv and timeout semantics.
type Control struct {
	mu      sync.Mutex
	parent  context.Context
	session string
	client  *controlClient
	retry   time.Time
}

type controlClient struct {
	cmd     *exec.Cmd
	in      io.WriteCloser
	replies chan controlReply
	done    chan struct{}
	cancel  context.CancelFunc
}
type controlReply struct {
	out []byte
	err error
}

type controlKey struct{}

func (c *Control) Context(ctx context.Context) context.Context {
	if c == nil {
		return ctx
	}
	return context.WithValue(ctx, controlKey{}, c)
}

// ClientsFilter excludes only our own observer from lists of operator terminals.
func (c *Control) ClientsFilter(args []string) []string {
	if c == nil {
		return args
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return append(args, "-f", fmt.Sprintf("#{!=:#{client_pid},%d}", c.client.cmd.Process.Pid))
}

func StartControl(parent context.Context, session string) (*Control, error) {
	client, err := startClient(parent, session)
	if err != nil {
		return nil, err
	}
	return &Control{parent: parent, session: session, client: client}, nil
}

func startClient(parent context.Context, session string) (*controlClient, error) {
	if err := requireTarget(session); err != nil {
		return nil, err
	}
	bin, err := FindBinary()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(parent)
	cmd := exec.CommandContext(ctx, bin, "-C", "attach-session", "-E", "-f", "ignore-size,no-output", "-t", ExactSession(session))
	in, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		in.Close()
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		cancel()
		return nil, err
	}
	c := &controlClient{cmd: cmd, in: in, replies: make(chan controlReply), done: make(chan struct{}), cancel: cancel}
	go func() {
		defer close(c.done)
		readControl(ctx, out, c.replies)
		cancel()
		_ = cmd.Wait()
	}()
	wait, stop := context.WithTimeout(ctx, queryTimeout)
	defer stop()
	if _, err = c.receive(wait); err != nil {
		c.close()
		return nil, err
	}
	return c, nil
}

func (c *Control) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.parent = nil
	c.client.close()
}

func (c *controlClient) close() {
	c.cancel()
	<-c.done
}

// Ignore asynchronous notifications between responses. A boundary must
// match all three fields of the opening line, not just a "%end" prefix.
func readControl(ctx context.Context, r io.Reader, replies chan<- controlReply) {
	s := bufio.NewScanner(r)
	const limit = 8 << 20
	s.Buffer(nil, limit)
	var id string
	var body bytes.Buffer
	for s.Scan() {
		line := s.Text()
		if id == "" {
			if rest, ok := strings.CutPrefix(line, "%begin "); ok {
				id = rest
			}
			continue
		}
		if line != "%end "+id && line != "%error "+id {
			if body.Len()+len(line) >= limit {
				return
			}
			body.WriteString(line)
			body.WriteByte('\n')
			continue
		}
		reply := controlReply{out: body.Bytes()}
		if strings.HasPrefix(line, "%error ") {
			reply.err = errors.New("tmux control command failed")
		}
		select {
		case replies <- reply:
		case <-ctx.Done():
			return
		}
		id = ""
		body = bytes.Buffer{}
	}
}

func (c *controlClient) receive(ctx context.Context) ([]byte, error) {
	select {
	case <-c.done:
		return nil, io.EOF
	case <-ctx.Done():
		c.cancel()
		return nil, ctx.Err()
	case reply := <-c.replies:
		return reply.out, reply.err
	}
}

func controlLine(args []string) string {
	if len(args) == 0 {
		return ""
	}
	switch args[0] {
	case "display-message", "capture-pane", "show-options":
	case "set-option":
		if len(args) != 5 || args[1] != "-t" || (args[3] != "status-format[0]" && args[3] != "status-format[1]") {
			return ""
		}
	default:
		return ""
	}
	var b strings.Builder
	for i, arg := range args {
		if strings.ContainsAny(arg, "\x00\r\n") {
			return ""
		}
		if i > 0 {
			b.WriteByte(' ')
		}
		// Single quoted tmux words suppress variable, comment and command
		// parsing. Quote a literal apostrophe outside the quoted sections.
		b.WriteByte('\'')
		b.WriteString(strings.ReplaceAll(arg, "'", "'\\''"))
		b.WriteByte('\'')
	}
	b.WriteByte('\n')
	return b.String()
}

func (c *Control) run(parent context.Context, line string) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.parent == nil || c.parent.Err() != nil {
		return nil, context.Canceled
	}
	select {
	case <-c.client.done:
		// A cancelled monitor or a timeout can interrupt the protocol.
		// Reconnect rather than forking a command on every subsequent tick.
		if time.Now().Before(c.retry) {
			return nil, io.EOF
		}
		c.retry = time.Now().Add(10 * time.Second)
		client, err := startClient(c.parent, c.session)
		if err != nil {
			return nil, err
		}
		c.client = client
	default:
	}
	return c.client.run(parent, line)
}

func (c *controlClient) run(parent context.Context, line string) ([]byte, error) {
	if err := parent.Err(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(parent, queryTimeout)
	defer cancel()
	// On timeout discard the whole connection, never reuse a late reply
	// for another command. Killing the process also unblocks a stuck write.
	stop := context.AfterFunc(ctx, c.cancel)
	defer stop()
	if _, err := io.WriteString(c.in, line); err != nil {
		c.cancel()
		return nil, err
	}
	return c.receive(ctx)
}
