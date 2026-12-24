//go:build governed

// Package codexrpc speaks the wire protocol of `codex app-server`: one JSON
// message per line, in both directions. It frames messages, matches replies to
// requests and bounds what it holds. It starts no process, keeps no session and
// decides no approval; its owner does.
package codexrpc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

var (
	// ErrNotSent means that no byte of the message was written, so the server
	// cannot have acted on it. Any other error of Request, except *Error,
	// leaves open whether the server acted.
	ErrNotSent = errors.New("not sent to Codex")
	// ErrLost means that the connection ended. It never comes back.
	ErrLost = errors.New("the connection to Codex ended")
	// ErrClosed is ErrLost after Close.
	ErrClosed = fmt.Errorf("%w: closed by Marshal", ErrLost)
	// ErrFrameTooLarge is ErrLost after a line over the limit. The line may
	// have been a reply or the end of a turn, so it cannot be skipped.
	ErrFrameTooLarge = fmt.Errorf("%w: a message was too large", ErrLost)
	// ErrProtocol is ErrLost after a line that breaks the protocol.
	ErrProtocol = fmt.Errorf("%w: a message broke the protocol", ErrLost)
	// ErrBacklog is ErrLost after more messages waited than the client holds.
	ErrBacklog = fmt.Errorf("%w: too many messages were waiting", ErrLost)
	// ErrAnswered refuses a second answer to one server request.
	ErrAnswered = errors.New("the request was already answered")
)

// limits bounds what one connection holds in memory.
type limits struct {
	frame  int // bytes of one line from the server
	unread int // bytes of messages waiting for Next
	unsent int // messages waiting to be written
}

var defaultLimits = limits{frame: 32 << 20, unread: 64 << 20, unsent: 256}

// messageOverhead is charged per waiting message, so that very small ones are
// bounded too.
const messageOverhead = 512

// Client is one connection. All methods may be called from any goroutine.
type Client struct {
	stdin   io.WriteCloser
	handled []string
	limits  limits

	out    chan *frame
	wake   chan struct{} // a message may be waiting
	lost   chan struct{} // closed with err: nothing more can be sent
	ended  chan struct{} // closed: nothing more will be received
	lastID atomic.Int64

	mu     sync.Mutex
	err    error // why the connection ended
	calls  map[int64]chan reply
	inbox  []Message
	unread int
	thread string
	silent bool // ended is closed
}

type reply struct {
	result json.RawMessage
	err    error
}

// New starts a connection on the pipes of a running server. handled names the
// server requests the owner answers; every other request is answered with an
// error at once, because the server waits for an answer.
//
// The connection ends when stdout does. A process started by the server can
// keep stdout open, so the owner also calls Close once the server has exited.
func New(stdin io.WriteCloser, stdout io.Reader, handled ...string) *Client {
	return newClient(stdin, stdout, defaultLimits, handled)
}

func newClient(stdin io.WriteCloser, stdout io.Reader, l limits, handled []string) *Client {
	c := &Client{
		stdin:   stdin,
		handled: slices.Clone(handled),
		limits:  l,
		out:     make(chan *frame, l.unsent),
		wake:    make(chan struct{}, 1),
		lost:    make(chan struct{}),
		ended:   make(chan struct{}),
		calls:   make(map[int64]chan reply),
	}
	go c.write()
	go c.read(stdout)
	return c
}

// Request sends a request and waits for its reply. The error is a *Error when
// the server refused, matches ErrNotSent when nothing was sent, and otherwise
// means that the outcome is unknown.
func (c *Client) Request(ctx context.Context, method string, params any) (json.RawMessage, error) {
	id := c.lastID.Add(1)
	f, err := newFrame(id, method, params)
	if err != nil {
		return nil, err
	}
	answered := make(chan reply, 1)
	if err := c.enqueue(ctx, f, id, answered); err != nil {
		return nil, fmt.Errorf("%s: %w", method, err)
	}
	var r reply
	select {
	case r = <-answered:
	case <-ctx.Done():
		if c.forget(id) {
			r.err = ctx.Err()
		} else {
			r = <-answered // it arrived at the same moment
		}
	}
	var refused *Error
	if r.err != nil && !errors.As(r.err, &refused) {
		r.err = f.unsent(r.err)
	}
	if r.err != nil {
		return nil, fmt.Errorf("%s: %w", method, r.err)
	}
	return r.result, nil
}

// Notify sends a message that has no reply and waits until it is written.
func (c *Client) Notify(ctx context.Context, method string, params any) error {
	f, err := newFrame(0, method, params)
	if err != nil {
		return err
	}
	if err := c.send(ctx, f); err != nil {
		return fmt.Errorf("%s: %w", method, err)
	}
	return nil
}

// Follow limits the events Next returns to one thread. Events that name no
// thread are still returned. It applies to events that already wait, so it can
// be called once the server has named the thread. Requests of other threads
// are always returned: the server waits for their answers.
func (c *Client) Follow(threadID string) {
	c.mu.Lock()
	c.thread = threadID
	c.mu.Unlock()
}

// Next returns the server's events and requests in the order they were sent.
// Messages received before the connection ended are returned before its error.
func (c *Client) Next(ctx context.Context) (Message, error) {
	for {
		m, ok, err := c.take()
		if ok || err != nil {
			return m, err
		}
		select {
		case <-c.wake:
		case <-c.ended:
		case <-ctx.Done():
			return Message{}, ctx.Err()
		}
	}
}

func (c *Client) take() (Message, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for len(c.inbox) > 0 {
		m := c.inbox[0]
		c.inbox[0] = Message{}
		c.inbox = c.inbox[1:]
		c.unread -= m.size
		if m.Request == nil && c.thread != "" && m.ThreadID != "" && m.ThreadID != c.thread {
			continue
		}
		if len(c.inbox) > 0 {
			c.signal() // for another reader
		}
		return m, true, nil
	}
	if c.silent {
		return Message{}, false, c.err
	}
	return Message{}, false, nil
}

// Lost is closed when nothing more can be sent. Err then says why.
func (c *Client) Lost() <-chan struct{} { return c.lost }

// Err is why the connection ended, or nil while it works.
func (c *Client) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

// Close ends the connection: it closes the server's stdin and fails every
// waiting request. It does not stop the server.
func (c *Client) Close() { c.stop(ErrClosed, true) }

// stop records the first reason, fails every waiting request and closes stdin.
// With silent set nothing more is received either.
func (c *Client) stop(cause error, silent bool) {
	c.mu.Lock()
	first := c.err == nil
	if first {
		c.err = cause
		close(c.lost)
		for id, answered := range c.calls {
			answered <- reply{err: cause}
			delete(c.calls, id)
		}
	}
	if silent && !c.silent {
		c.silent = true
		close(c.ended)
	}
	c.mu.Unlock()
	if first {
		// Also releases a write that the server does not read.
		_ = c.stdin.Close()
	}
}

// read is the only reader of stdout. It waits neither for the owner nor for
// stdin, so a reply always gets through.
func (c *Client) read(stdout io.Reader) {
	lines := bufio.NewScanner(stdout)
	lines.Buffer(make([]byte, min(64<<10, c.limits.frame+1)), c.limits.frame+1)
	for lines.Scan() {
		if err := c.receive(lines.Bytes()); err != nil {
			c.stop(err, true)
			break
		}
	}
	switch err := lines.Err(); {
	case errors.Is(err, bufio.ErrTooLong):
		c.stop(ErrFrameTooLarge, true)
	case err != nil:
		c.stop(fmt.Errorf("%w: reading: %w", ErrLost, err), true)
	default:
		c.stop(fmt.Errorf("%w: %w", ErrLost, io.EOF), true)
	}
	// A server that is told to stop must not hang on a full pipe.
	_, _ = io.Copy(io.Discard, stdout)
}

func (c *Client) receive(line []byte) error {
	line = bytes.TrimSpace(line)
	if len(line) == 0 {
		return nil
	}
	in, err := parseFrame(line)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrProtocol, err)
	}
	if in.Method == "" {
		return c.settle(in)
	}
	if in.ID != nil && !slices.Contains(c.handled, in.Method) {
		return c.refuse(in)
	}
	m := Message{Method: in.Method, Params: in.Params, size: len(line) + messageOverhead}
	m.ThreadID, m.TurnID = scope(in.Params)
	if in.Method == turnDiff && len(line) > diffLimit {
		m.Params, m.size = nil, messageOverhead // every change of a file sends all of it again
	}
	if in.ID != nil {
		m.Request = &ServerRequest{client: c, id: in.ID}
	}
	return c.deliver(m)
}

// settle hands a reply to its request. The reply to a request that was given
// up is dropped.
func (c *Client) settle(in incoming) error {
	id, err := strconv.ParseInt(string(in.ID), 10, 64)
	if err != nil || id < 1 || id > c.lastID.Load() {
		return fmt.Errorf("%w: a reply names no request", ErrProtocol)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	answered, waiting := c.calls[id]
	if !waiting {
		return nil
	}
	delete(c.calls, id)
	r := reply{result: in.Result}
	if in.Error != nil {
		r.err = in.Error
	}
	answered <- r
	return nil
}

func (c *Client) refuse(in incoming) error {
	f, err := encode(answer{ID: in.ID, Error: &Error{
		Code:    CodeMethodNotFound,
		Message: "unsupported method: " + chattransport.OneLine(in.Method, errorTextLimit),
	}})
	if err != nil {
		return fmt.Errorf("%w: %w", ErrProtocol, err)
	}
	select {
	case <-c.lost:
		return nil // no answer can be sent; events may still follow
	default:
	}
	select {
	case c.out <- f:
		return nil
	default:
		return ErrBacklog
	}
}

func (c *Client) deliver(m Message) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.silent {
		return nil
	}
	if len(c.inbox) > 0 && c.unread+m.size > c.limits.unread {
		return ErrBacklog
	}
	c.inbox = append(c.inbox, m)
	c.unread += m.size
	c.signal()
	return nil
}

func (c *Client) signal() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

// write is the only writer of stdin.
func (c *Client) write() {
	for {
		select {
		case <-c.lost:
			return
		case f := <-c.out:
			if !f.state.CompareAndSwap(queued, writing) {
				continue // withdrawn
			}
			if n, err := c.stdin.Write(f.line); err != nil {
				if n == 0 {
					f.state.Store(queued) // its sender may say "not sent"
				}
				// The server's last words may still be in stdout.
				c.stop(fmt.Errorf("%w: writing: %w", ErrLost, err), false)
				return
			}
			close(f.written)
		}
	}
}

// frame is one line for the server.
type frame struct {
	line    []byte
	state   atomic.Int32
	written chan struct{}
}

const (
	queued int32 = iota
	writing
	withdrawn
)

func newFrame(id int64, method string, params any) (*frame, error) {
	message := outgoing{ID: id, Method: method}
	if params != nil {
		raw, err := json.Marshal(params)
		if err != nil {
			return nil, fmt.Errorf("%s: %w: %w", method, ErrNotSent, err)
		}
		message.Params = raw
	}
	return encode(message)
}

func encode(message any) (*frame, error) {
	line, err := json.Marshal(message)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNotSent, err)
	}
	return &frame{line: append(line, '\n'), written: make(chan struct{})}, nil
}

// unsent takes the frame back when it was not written yet, and says so in err.
func (f *frame) unsent(err error) error {
	if f.state.CompareAndSwap(queued, withdrawn) {
		return fmt.Errorf("%w: %w", ErrNotSent, err)
	}
	return err
}

// enqueue hands a frame to the writer. A request is registered in the same
// step, so it cannot miss the end of the connection.
func (c *Client) enqueue(ctx context.Context, f *frame, id int64, answered chan reply) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("%w: %w", ErrNotSent, err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err != nil {
		return fmt.Errorf("%w: %w", ErrNotSent, c.err)
	}
	select {
	case c.out <- f:
	default:
		return fmt.Errorf("%w: too many messages wait to be sent", ErrNotSent)
	}
	if answered != nil {
		c.calls[id] = answered
	}
	return nil
}

// send queues a frame and waits until it is written.
func (c *Client) send(ctx context.Context, f *frame) error {
	if err := c.enqueue(ctx, f, 0, nil); err != nil {
		return err
	}
	select {
	case <-f.written:
		return nil
	case <-ctx.Done():
		return f.unsent(ctx.Err())
	case <-c.lost:
		select {
		case <-f.written:
			return nil
		default:
			return f.unsent(c.Err())
		}
	}
}

func (c *Client) forget(id int64) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, waiting := c.calls[id]
	delete(c.calls, id)
	return waiting
}

// ServerRequest is a question the server waits on. It takes one answer.
type ServerRequest struct {
	client   *Client
	id       json.RawMessage
	answered atomic.Bool
}

// Respond answers with a result. When the error matches ErrNotSent the request
// is still open and can be answered again.
func (r *ServerRequest) Respond(ctx context.Context, result any) error {
	raw, err := json.Marshal(result)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrNotSent, err)
	}
	return r.answer(ctx, answer{ID: r.id, Result: raw})
}

// Reject answers with an error, under the same rules as Respond.
func (r *ServerRequest) Reject(ctx context.Context, code int64, message string) error {
	return r.answer(ctx, answer{ID: r.id, Error: &Error{Code: code, Message: message}})
}

func (r *ServerRequest) answer(ctx context.Context, a answer) error {
	f, err := encode(a)
	if err != nil {
		return err
	}
	if !r.answered.CompareAndSwap(false, true) {
		return ErrAnswered
	}
	err = r.client.send(ctx, f)
	if errors.Is(err, ErrNotSent) {
		r.answered.Store(false)
	}
	return err
}
