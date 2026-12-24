// Package acp speaks the Agent Client Protocol, version 1: JSON-RPC 2.0 with
// one message per line on the pipes of an agent process. It knows no provider.
// An adapter gives it the command to run and the facts it knows beforehand.
package acp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

const (
	// maxFrame bounds one line from the agent.
	maxFrame = 16 << 20
	// maxUnsent bounds the answers that wait because the agent does not read.
	maxUnsent = 256

	codeInvalidParams  = -32602
	codeMethodNotFound = -32601
	codeSignIn         = -32000
	codeQuota          = -32003
)

var (
	// errNotSent means that no byte of a message was offered to the agent.
	// After any other write error the agent may have acted on it.
	errNotSent = errors.New("not sent")
	errLost    = errors.New("the connection to the agent ended")
)

// rpcError is the agent's own refusal, or ours of an agent request.
type rpcError struct {
	Code    int64  `json:"code"`
	Message string `json:"message"`
	// Data is what the agent adds to its refusal. Marshal's own have none.
	Data json.RawMessage `json:"data,omitempty"`
}

// Error adds the reason that an adapter puts beside a bare "Internal error":
// without it the screen could not say what is wrong.
func (e *rpcError) Error() string {
	text := fmt.Sprintf("%s (%d)", chattransport.OneLine(e.Message, 240), e.Code)
	var more struct {
		Details string `json:"details"`
	}
	if json.Unmarshal(e.Data, &more) == nil && strings.TrimSpace(more.Details) != "" {
		text += ": " + chattransport.OneLine(more.Details, 400)
	}
	return text
}

// handler gets what the agent sends. Its methods, and the function given to
// client.start, run one at a time on the reading goroutine, in the order the
// agent wrote the messages. They must not wait for a write.
type handler interface {
	// request gets a request with its ID. It returns an error for the agent,
	// or nil when the request is answered elsewhere.
	request(id json.RawMessage, method string, params json.RawMessage) *rpcError
	notification(method string, params json.RawMessage)
}

// client is one connection to one agent process.
type client struct {
	stdin  io.WriteCloser
	broken func()        // called when a write failed
	slot   chan struct{} // held by the one writer
	lost   chan struct{} // closed when nothing more is received

	mu     sync.Mutex
	last   int64
	calls  map[int64]func(json.RawMessage, error)
	unsent int
	dead   bool // a write failed, so the next line could join half a line
}

func newClient(stdin io.WriteCloser, broken func()) *client {
	return &client{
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
	Error   *rpcError       `json:"error,omitempty"`
}

// start sends a request and returns once it is written. then gets the reply on
// the reading goroutine, so it is never seen before a message the agent wrote
// first. When the connection ends without a reply, then is not called.
// still, when set, is asked at the last moment; false withdraws the request.
func (c *client) start(ctx context.Context, method string, params any, still func() bool, then func(json.RawMessage, error)) error {
	c.mu.Lock()
	c.last++
	id := c.last
	c.calls[id] = then
	c.mu.Unlock()
	err := c.write(ctx, outgoing{ID: strconv.AppendInt(nil, id, 10), Method: method, Params: params}, still)
	if errors.Is(err, errNotSent) {
		c.mu.Lock()
		delete(c.calls, id)
		c.mu.Unlock()
	}
	return err
}

// call sends a request and waits for its reply.
func (c *client) call(ctx context.Context, method string, params any) (result json.RawMessage, err error) {
	var got json.RawMessage
	err = c.exchange(ctx, method, params, nil, func(raw json.RawMessage, err error) error {
		got = raw
		return err
	})
	if err != nil {
		return nil, err // got may still be written
	}
	return got, nil
}

// exchange sends a request and waits until then has handled the reply on the
// reading goroutine. It returns the error of then. When it stops waiting
// earlier, then can still run.
func (c *client) exchange(ctx context.Context, method string, params any, still func() bool, then func(json.RawMessage, error) error) error {
	handled := make(chan error, 1)
	err := c.start(ctx, method, params, still, func(result json.RawMessage, err error) { handled <- then(result, err) })
	if err != nil {
		return err
	}
	select {
	case err := <-handled:
		return err
	case <-ctx.Done():
		return ctx.Err()
	case <-c.lost:
		select {
		case err := <-handled: // it came just before the end
			return err
		default:
			return errLost
		}
	}
}

func (c *client) notify(ctx context.Context, method string, params any, still func() bool) error {
	return c.write(ctx, outgoing{Method: method, Params: params}, still)
}

// answer sends the result of an agent request and waits until it is written.
func (c *client) answer(ctx context.Context, id json.RawMessage, result any, still func() bool) error {
	return c.write(ctx, outgoing{ID: id, Result: result}, still)
}

// answerLater answers without waiting. It reports false when the agent has not
// read the answers it already got.
func (c *client) answerLater(id json.RawMessage, result any, refusal *rpcError) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.unsent >= maxUnsent {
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

func notSent(err error) error { return fmt.Errorf("%w: %w", errNotSent, err) }

// write puts one line on stdin. A write cannot be taken back, so after ctx ends
// it goes on by itself and its outcome is unknown to the caller.
func (c *client) write(ctx context.Context, message outgoing, still func() bool) error {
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
		return notSent(errLost)
	}
	c.mu.Lock()
	dead := c.dead
	c.mu.Unlock()
	select {
	case <-c.lost:
		dead = true
	default:
	}
	if dead {
		<-c.slot
		return notSent(errLost)
	}
	if still != nil && !still() {
		<-c.slot
		return notSent(errors.New("it was no longer wanted"))
	}
	done := make(chan error, 1)
	go func() {
		_, err := c.stdin.Write(append(line, '\n'))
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

// read handles everything the agent says until its output ends. The error is
// nil when the agent simply ended it.
func (c *client) read(stdout io.Reader, h handler) error {
	defer close(c.lost)
	lines := bufio.NewScanner(stdout)
	lines.Buffer(make([]byte, 64<<10), maxFrame)
	for lines.Scan() {
		if err := c.receive(bytes.TrimSpace(lines.Bytes()), h); err != nil {
			return err
		}
	}
	if errors.Is(lines.Err(), bufio.ErrTooLong) {
		// It may have been the end of a turn, so it cannot be skipped.
		return errors.New("the agent sent a message that is too large")
	}
	return lines.Err()
}

func (c *client) receive(line []byte, h handler) error {
	var in struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
		Result json.RawMessage `json:"result"`
		Error  *rpcError       `json:"error"`
	}
	// Some agents print other text between the messages.
	if len(line) == 0 || json.Unmarshal(line, &in) != nil {
		return nil
	}
	hasID := len(in.ID) > 0 && !absent(in.ID)
	switch {
	case in.Method != "" && !hasID:
		h.notification(in.Method, in.Params)
	case in.Method != "":
		if refusal := h.request(in.ID, in.Method, in.Params); refusal != nil && !c.answerLater(in.ID, nil, refusal) {
			return errors.New("the agent does not read the answers to its requests")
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
			then(nil, errors.New("the agent sent a reply without a result"))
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
