package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"slices"
)

// Argument is one argument of a tool: a text, or a whole number from 0.
type Argument struct {
	Name, About    string
	Number, Needed bool
}

// Tool is one tool. An error of Run is shown to the agent as text.
type Tool struct {
	Name, About string
	Arguments   []Argument
	Run         func(context.Context, Call) (string, error)
}

// Call holds the checked arguments of one call.
type Call struct {
	texts   map[string]string
	numbers map[string]int
}

// Text returns a text argument, or "".
func (c Call) Text(name string) string { return c.texts[name] }

// Number returns a number argument, or 0.
func (c Call) Number(name string) int { return c.numbers[name] }

// Server offers tools that only read.
type Server struct {
	Name  string
	Tools []Tool
}

// versions are the MCP versions whose initialize and tools calls are the same
// here, the newest first.
var versions = []string{"2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"}

const mostMessage = 4 << 20

type request struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

type failure struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type response struct {
	Version string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *failure        `json:"error,omitempty"`
}

// Serve answers one message per line until in ends.
func (s *Server) Serve(ctx context.Context, in io.Reader, out io.Writer) error {
	lines := bufio.NewScanner(in)
	lines.Buffer(make([]byte, 64<<10), mostMessage)
	for lines.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		if len(bytes.TrimSpace(lines.Bytes())) == 0 {
			continue
		}
		if answer := s.Handle(ctx, lines.Bytes()); answer != nil {
			if _, err := out.Write(append(answer, '\n')); err != nil {
				return err
			}
		}
	}
	return lines.Err()
}

// Handle answers one message; nil means that it gets no answer.
func (s *Server) Handle(ctx context.Context, message []byte) []byte {
	answer := response{Version: "2.0", ID: json.RawMessage("null")}
	var r request
	if err := json.Unmarshal(message, &r); err != nil {
		answer.Error = &failure{-32700, "the message is not a JSON-RPC request"}
	} else if r.ID == nil {
		return nil // a notification
	} else {
		answer.ID = r.ID
		answer.Result, answer.Error = s.do(ctx, r)
	}
	data, err := json.Marshal(answer)
	if err != nil {
		return nil // cannot happen: only plain values are in it
	}
	return data
}

func (s *Server) do(ctx context.Context, r request) (any, *failure) {
	switch r.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(r.Params, &p)
		if !slices.Contains(versions, p.ProtocolVersion) {
			p.ProtocolVersion = versions[0]
		}
		return map[string]any{
			"protocolVersion": p.ProtocolVersion,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]string{"name": s.Name, "version": "1"},
			"instructions":    "Use these tools to find the exact place in the project instead of reading whole files.",
		}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		list := []any{}
		for _, t := range s.Tools {
			list = append(list, map[string]any{"name": t.Name, "description": t.About, "inputSchema": schema(t),
				"annotations": map[string]any{"readOnlyHint": true, "openWorldHint": false}})
		}
		return map[string]any{"tools": list}, nil
	case "tools/call":
		var p struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal(r.Params, &p); err != nil {
			return nil, &failure{-32602, "the call cannot be read"}
		}
		for _, t := range s.Tools {
			if t.Name != p.Name {
				continue
			}
			call, err := read(t, p.Arguments)
			text := ""
			if err == nil {
				text, err = t.Run(ctx, call)
			}
			if err != nil {
				text = err.Error()
			}
			return map[string]any{"content": []any{map[string]string{"type": "text", "text": text}}, "isError": err != nil}, nil
		}
		return nil, &failure{-32602, fmt.Sprintf("there is no tool %q", p.Name)}
	}
	return nil, &failure{-32601, "there is no method " + r.Method}
}

func schema(t Tool) map[string]any {
	properties, needed := map[string]any{}, []string{}
	for _, a := range t.Arguments {
		p := map[string]any{"type": "string", "description": a.About}
		if a.Number {
			p["type"], p["minimum"] = "integer", 0
		}
		properties[a.Name] = p
		if a.Needed {
			needed = append(needed, a.Name)
		}
	}
	return map[string]any{"type": "object", "properties": properties, "required": needed, "additionalProperties": false}
}

func read(t Tool, given map[string]any) (Call, error) {
	c := Call{texts: map[string]string{}, numbers: map[string]int{}}
	for _, a := range t.Arguments {
		value, ok := given[a.Name]
		delete(given, a.Name)
		if !ok || value == nil {
			if a.Needed {
				return c, fmt.Errorf("%s needs the argument %q", t.Name, a.Name)
			}
			continue
		}
		if a.Number {
			n, ok := value.(float64)
			if !ok || n != math.Trunc(n) || n < 0 || n > 1e9 {
				return c, fmt.Errorf("%q must be a whole number from 0", a.Name)
			}
			c.numbers[a.Name] = int(n)
			continue
		}
		text, ok := value.(string)
		if !ok || a.Needed && text == "" {
			return c, fmt.Errorf("%q must be a text", a.Name)
		}
		c.texts[a.Name] = text
	}
	for name := range given {
		return c, fmt.Errorf("%s has no argument %q", t.Name, name)
	}
	return c, nil
}
