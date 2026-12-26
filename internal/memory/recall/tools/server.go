package tools

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
)

// Server offers the two memory tools over MCP, or only memory_recall when Remember is nil.
type Server struct {
	Kinds  []string                              // the kinds of memory an engine can choose from
	Recall func(question string) (string, error) // the question may be empty
	// Remember gets in replaces the title of the note that this one takes the place
	// of, as the engine wrote it, or "".
	Remember func(title, body, kind, replaces string) (string, error)
}

// versions of the protocol that this server speaks, the newest first.
var versions = []string{"2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"}

const (
	parseError     = -32700
	invalidRequest = -32600
	unknownMethod  = -32601
	invalidParams  = -32602
)

type request struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

type response struct {
	Version string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *failure        `json:"error,omitempty"`
}

type failure struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// answer answers one message; nil when the message needs no answer.
func (s Server) answer(ctx context.Context, message []byte) []byte {
	reply := response{Version: "2.0", ID: json.RawMessage("null")}
	var r request
	if err := json.Unmarshal(message, &r); err != nil {
		reply.Error = &failure{parseError, "this message cannot be read"}
		if json.Valid(message) {
			reply.Error = &failure{invalidRequest, "this is not a single request"}
		}
	} else if len(r.ID) == 0 {
		return nil
	} else {
		reply.ID = r.ID
		reply.Result, reply.Error = s.do(ctx, r)
	}
	data, err := json.Marshal(reply)
	if err != nil { // only plain values are put in a reply
		return nil
	}
	return data
}

func (s Server) do(ctx context.Context, r request) (any, *failure) {
	switch r.Method {
	case "":
		return nil, &failure{invalidRequest, "the method is missing"}
	case "initialize":
		var asked struct {
			Version string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(r.Params, &asked) // without a version it gets the newest
		version := versions[0]
		if slices.Contains(versions, asked.Version) {
			version = asked.Version
		}
		guide := Guide
		if s.Remember == nil {
			guide = ReadingGuide
		}
		return map[string]any{
			"protocolVersion": version,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]string{"name": "marshal-memory", "title": "Project memory", "version": "1"},
			"instructions":    guide,
		}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return map[string]any{"tools": s.list()}, nil
	case "tools/call":
		return s.call(ctx, r.Params)
	}
	return nil, &failure{unknownMethod, "unknown method " + r.Method}
}

// Serve answers messages, one per line, until in ends or ctx is cancelled. After
// a cancel one read of in may still wait; it ends when in is closed.
func (s Server) Serve(ctx context.Context, in io.Reader, out io.Writer) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	lines := make(chan []byte)
	ended := make(chan error, 1)
	go func() {
		reader := bufio.NewReader(in)
		for {
			line, err := reader.ReadBytes('\n')
			if line = bytes.TrimSpace(line); len(line) > 0 {
				select {
				case lines <- line:
				case <-ctx.Done():
					return
				}
			}
			if err != nil {
				ended <- err
				return
			}
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-ended:
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		case line := <-lines:
			if reply := s.answer(ctx, line); reply != nil {
				if _, err := out.Write(append(reply, '\n')); err != nil {
					return err
				}
			}
		}
	}
}
