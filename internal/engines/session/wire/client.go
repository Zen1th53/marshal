package wire

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"sync"
)

const (
	// maxFrame bounds one line from the engine.
	maxFrame = 16 << 20
	// maxUnsent bounds the answers that wait because the engine does not read.
	maxUnsent = 256

	// The codes that Marshal gives or understands.
	InvalidParams  = -32602
	MethodNotFound = -32601
	NotSignedIn    = -32000
	NotThere       = -32002
	LimitReached   = -32003
)

var (
	// ErrNotSent means that no byte of a message was offered to the engine.
	// After any other write error the engine may have acted on it.
	ErrNotSent = errors.New("not sent")
	ErrLost    = errors.New("the connection to the engine ended")
)

// Error is the engine's own refusal, or ours of its request.
type Error struct {
	Code    int64  `json:"code"`
	Message string `json:"message"`
	// Data is what the engine adds to its refusal. Marshal's own have none.
	Data json.RawMessage `json:"data,omitempty"`
}

// Error is for a log. It can hold codes and raw words of the engine, so it is not
// for a screen.
func (e *Error) Error() string { return "the engine refused: " + e.Message }

// Handler gets what the engine sends. Its methods, and the function given to
// Client.Start, run one at a time on the reading goroutine, in the order the
// engine wrote the messages. They must not wait for a write.
type Handler interface {
	// Request gets a request with its ID. It returns an error for the engine,
	// or nil when the request is answered elsewhere.
	Request(id json.RawMessage, method string, params json.RawMessage) *Error
	Notification(method string, params json.RawMessage)
}

// Client is one connection to one engine process.
type Client struct {
	stdin  io.WriteCloser
	broken func()        // called when a write failed
	slot   chan struct{} // held by the one writer
	lost   chan struct{} // closed when nothing more is received

	mu     sync.Mutex
	last   int64
	calls  map[int64]func(json.RawMessage, error)
	unsent int
	dead   bool // input ended or a write failed
}

// New makes the connection. broken is called when a write failed.
func New(stdin io.WriteCloser, broken func()) *Client {
	return &Client{
		stdin: stdin, broken: broken,
		slot: make(chan struct{}, 1), lost: make(chan struct{}),
		calls: map[int64]func(json.RawMessage, error){},
	}
}

type outgoing struct {
	Version string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  any             `json:"params,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *Error          `json:"error,omitempty"`
}

// Start sends a request and returns once it is written. then gets the reply on
// the reading goroutine, so it is never seen before a message the engine wrote
// first. When the connection ends without a reply, then is not called.
func (c *Client) Start(ctx context.Context, method string, params any, then func(json.RawMessage, error)) error {
	id, err := c.start(ctx, method, params, then, nil)
	if err != nil {
		c.forget(id)
	}
	return err
}

func (c *Client) start(ctx context.Context, method string, params any, then func(json.RawMessage, error), still func() bool) (int64, error) {
	c.mu.Lock()
	c.last++
	id := c.last
	c.mu.Unlock()
	// A reply cannot belong to a call still waiting behind another writer.
	register := func() bool {
		if still != nil && !still() {
			return false
		}
		c.mu.Lock()
		if c.dead {
			c.mu.Unlock()
			return false
		}
		c.calls[id] = then
		c.mu.Unlock()
		return true
	}
	err := c.write(ctx, outgoing{ID: strconv.AppendInt(nil, id, 10), Method: method, Params: params}, register)
	return id, err
}

func (c *Client) forget(id int64) {
	c.mu.Lock()
	delete(c.calls, id)
	c.mu.Unlock()
}

// Call sends a request and waits for its reply.
func (c *Client) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	return c.CallWhile(ctx, method, params, nil, nil)
}

// CallWhile checks still just before writing. If supplied, apply consumes a
// successful reply on the reader before any later notifications can overtake it.
// A write can finish after ctx ends, so apply stays registered until the reply
// arrives or the connection closes.
func (c *Client) CallWhile(ctx context.Context, method string, params any, still func() bool, apply func(json.RawMessage) error) (json.RawMessage, error) {
	type reply struct {
		result json.RawMessage
		err    error
	}
	got := make(chan reply, 1)
	id, err := c.start(ctx, method, params, func(result json.RawMessage, err error) {
		if err == nil && apply != nil {
			err = apply(result)
		}
		got <- reply{result, err}
	}, still)
	if apply == nil {
		defer c.forget(id)
	}
	if err != nil {
		return nil, err
	}
	select {
	case r := <-got:
		return r.result, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-c.lost:
		select {
		case r := <-got: // it came just before the end
			return r.result, r.err
		default:
			return nil, ErrLost
		}
	}
}

// Notify sends a message without a reply. still is asked at the last moment;
// false withdraws the message.
func (c *Client) Notify(ctx context.Context, method string, params any, still func() bool) error {
	return c.write(ctx, outgoing{Method: method, Params: params}, still)
}

// Answer answers without waiting. It reports false when the engine has not
// read the answers it already got.
func (c *Client) Answer(id json.RawMessage, result any, refusal *Error) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.dead || c.unsent >= maxUnsent {
		return false
	}
	c.unsent++
	go func() {
		_ = c.write(context.Background(), outgoing{ID: id, Result: result, Error: refusal}, nil)
		c.mu.Lock()
		c.unsent--
		c.mu.Unlock()
	}()
	return true
}

func notSent(err error) error { return fmt.Errorf("%w: %w", ErrNotSent, err) }

// write puts one line on stdin. A write cannot be taken back, so after ctx ends
// it goes on by itself and its outcome is unknown to the caller.
func (c *Client) write(ctx context.Context, message outgoing, still func() bool) error {
	message.Version = "2.0"
	line, err := json.Marshal(message)
	if err != nil {
		return notSent(err)
	}
	if err := ctx.Err(); err != nil {
		return notSent(err)
	}
	select {
	case c.slot <- struct{}{}:
	case <-ctx.Done():
		return notSent(ctx.Err())
	case <-c.lost:
		return notSent(ErrLost)
	}
	c.mu.Lock()
	dead := c.dead
	c.mu.Unlock()
	if dead {
		<-c.slot
		return notSent(ErrLost)
	}
	if err := ctx.Err(); err != nil {
		<-c.slot
		return notSent(err)
	}
	if still != nil && !still() {
		<-c.slot
		return notSent(errors.New("it was no longer wanted"))
	}
	done := make(chan error, 1)
	go func() {
		n, err := c.stdin.Write(append(line, '\n'))
		if err == nil && n != len(line)+1 {
			err = io.ErrShortWrite
		}
		if err != nil {
			c.mu.Lock()
			c.dead = true
			c.mu.Unlock()
		}
		<-c.slot
		done <- err
		if err != nil {
			c.broken()
		}
	}()
	select {
	case err = <-done:
	case <-ctx.Done():
		select {
		case err = <-done:
		default:
			err = ctx.Err()
		}
	}
	return err
}

// Read handles everything the engine says until its output ends. The error is
// nil when the engine simply ended it.
func (c *Client) Read(stdout io.Reader, h Handler) error {
	defer func() {
		c.mu.Lock()
		c.dead = true
		clear(c.calls)
		close(c.lost)
		c.mu.Unlock()
	}()
	lines := bufio.NewScanner(stdout)
	lines.Buffer(make([]byte, 64<<10), maxFrame)
	for lines.Scan() {
		if err := c.receive(bytes.TrimSpace(lines.Bytes()), h); err != nil {
			return err
		}
	}
	if errors.Is(lines.Err(), bufio.ErrTooLong) {
		// It may have been the end of a turn, so it cannot be skipped.
		return errors.New("the engine sent a message that is too large")
	}
	return lines.Err()
}

func (c *Client) receive(line []byte, h Handler) error {
	var in struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
		Result json.RawMessage `json:"result"`
		Error  *Error          `json:"error"`
	}
	// Some engines print other text between the messages.
	if len(line) == 0 {
		return nil
	}
	if json.Unmarshal(line, &in) != nil {
		if line[0] == '{' && bytes.Contains(line, []byte(`"jsonrpc"`)) {
			return errors.New("the engine sent a damaged message")
		}
		return nil
	}
	hasID := len(in.ID) > 0 && !absent(in.ID)
	switch {
	case in.Method != "" && !hasID:
		h.Notification(in.Method, in.Params)
	case in.Method != "":
		if refusal := h.Request(in.ID, in.Method, in.Params); refusal != nil && !c.Answer(in.ID, nil, refusal) {
			return errors.New("the engine does not read the answers to its requests")
		}
	case hasID:
		id, err := strconv.ParseInt(string(in.ID), 10, 64)
		if err != nil {
			return nil // not one of our IDs
		}
		c.mu.Lock()
		then := c.calls[id]
		delete(c.calls, id)
		c.mu.Unlock()
		if then == nil {
			return nil
		}
		switch {
		case in.Error != nil:
			then(nil, in.Error)
		case in.Result == nil:
			then(nil, errors.New("the engine sent a reply without a result"))
		default:
			then(in.Result, nil)
		}
	}
	return nil
}

// absent says whether an optional JSON value was left out.
func absent(raw json.RawMessage) bool {
	return len(raw) == 0 || bytes.Equal(raw, []byte("null"))
}
