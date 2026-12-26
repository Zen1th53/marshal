package tools

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
	"sync"
)

// Process is a running tool server that speaks over its input and output.
type Process interface {
	Input() io.WriteCloser
	Output() io.ReadCloser
	Stop() error
}

// Client is the connection to one tool server.
type Client struct {
	process Process
	lost    chan struct{} // closed when the server says nothing more

	mu    sync.Mutex
	last  int
	calls map[string]chan answer
}

type answer struct {
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Message string `json:"message"`
	} `json:"error"`
}

var errLost = errors.New("The tool server ended.")

// Open agrees on the protocol with a server that has just started. It stops the server
// when that fails. An error is a sentence, here and in Call, or the end of ctx.
func Open(ctx context.Context, p Process) (*Client, error) {
	c := &Client{process: p, lost: make(chan struct{}), calls: map[string]chan answer{}}
	go c.listen()
	_, err := c.ask(ctx, "initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": struct{}{},
		"clientInfo": map[string]string{"name": "marshal-played", "version": "1"}})
	if err == nil {
		err = c.write(map[string]any{"method": "notifications/initialized"})
	}
	if err != nil {
		_ = c.Close()
		return nil, err
	}
	return c, nil
}

// Call uses a tool. failed says that the tool itself reports a failure, which text tells.
func (c *Client) Call(ctx context.Context, tool string, arguments map[string]any) (text string, failed bool, err error) {
	raw, err := c.ask(ctx, "tools/call", map[string]any{"name": tool, "arguments": arguments})
	if err != nil {
		return "", false, err
	}
	var in struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
		Failed bool `json:"isError"`
	}
	if json.Unmarshal(raw, &in) != nil {
		return "", false, errors.New("The tool server gave an answer that cannot be read.")
	}
	var all []string
	for _, part := range in.Content {
		if part.Text != "" {
			all = append(all, part.Text)
		}
	}
	return strings.Join(all, "\n"), in.Failed, nil
}

// Close ends the server.
func (c *Client) Close() error { return c.process.Stop() }

func (c *Client) write(message map[string]any) error {
	message["jsonrpc"] = "2.0"
	data, err := json.Marshal(message)
	if err != nil {
		return err
	}
	if _, err := c.process.Input().Write(append(data, '\n')); err != nil {
		return errLost
	}
	return nil
}

func (c *Client) ask(ctx context.Context, method string, params any) (json.RawMessage, error) {
	got := make(chan answer, 1)
	c.mu.Lock()
	c.last++
	id := strconv.Itoa(c.last)
	c.calls[id] = got
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.calls, id)
		c.mu.Unlock()
	}()
	if err := c.write(map[string]any{"id": json.RawMessage(id), "method": method, "params": params}); err != nil {
		return nil, err
	}
	var a answer
	select {
	case a = <-got:
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-c.lost:
		select {
		case a = <-got: // it came just before the end
		default:
			return nil, errLost
		}
	}
	if a.Error != nil {
		return nil, errors.New("The tool server refused: " + a.Error.Message)
	}
	return a.Result, nil
}

func (c *Client) listen() {
	defer close(c.lost)
	defer c.process.Output().Close()
	lines := bufio.NewReader(c.process.Output())
	for {
		line, err := lines.ReadBytes('\n')
		var in struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			answer
		}
		if json.Unmarshal(line, &in) == nil && in.Method == "" {
			c.mu.Lock()
			if got := c.calls[string(in.ID)]; got != nil {
				got <- in.answer
				delete(c.calls, string(in.ID))
			}
			c.mu.Unlock()
		}
		if err != nil {
			return
		}
	}
}
