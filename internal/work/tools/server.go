package tools

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
)

// Argument is one argument of a tool.
type Argument struct {
	Name, About string
	Kind        Kind
	OneOf       []string // the only values it can have; empty: any
	Needed      bool
}

// Kind is the form of an argument.
type Kind int

const (
	Text   Kind = iota
	Yes         // true or false
	Number      // a whole number
	Texts       // a list of texts
)

// Tool is one tool. An error of Run is shown to the engine as text.
type Tool struct {
	Name, Title, About string
	Arguments          []Argument
	Reads              bool // it changes nothing
	Run                func(context.Context, Call) (string, error)
}

// Call holds the arguments of one call.
type Call map[string]json.RawMessage

// Text returns a text argument, or "".
func (c Call) Text(name string) (s string) {
	_ = json.Unmarshal(c[name], &s) // checked before the call
	return strings.TrimSpace(s)
}

// Yes returns a yes-or-no argument.
func (c Call) Yes(name string) (yes bool) { _ = json.Unmarshal(c[name], &yes); return }

// Number returns a number argument, or 0.
func (c Call) Number(name string) (n int) { _ = json.Unmarshal(c[name], &n); return }

// Texts returns a list. given is false when the engine left it out.
func (c Call) Texts(name string) (list []string, given bool) {
	_ = json.Unmarshal(c[name], &list)
	return list, list != nil
}

// Server offers tools over MCP.
type Server struct {
	Name, Guide string
	Tools       []Tool
}

// versions of the protocol that this server speaks, the newest first.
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

// Serve answers messages, one per line, until in ends. A tool that takes long does
// not keep the others waiting.
func (s Server) Serve(ctx context.Context, in io.Reader, out io.Writer) error {
	ctx, cancel := context.WithCancel(ctx)
	var calls sync.WaitGroup
	defer calls.Wait()
	defer cancel()
	var writing sync.Mutex
	lines := bufio.NewScanner(in)
	lines.Buffer(make([]byte, 64<<10), mostMessage)
	for lines.Scan() {
		message := bytes.Clone(bytes.TrimSpace(lines.Bytes()))
		if len(message) == 0 {
			continue
		}
		calls.Add(1)
		go func() {
			defer calls.Done()
			if answer := s.Answer(ctx, message); answer != nil {
				writing.Lock()
				defer writing.Unlock()
				_, _ = out.Write(append(answer, '\n')) // when nobody reads, in ends too
			}
		}()
	}
	return lines.Err()
}

// Answer answers one message; nil when it needs none.
func (s Server) Answer(ctx context.Context, message []byte) []byte {
	answer := response{Version: "2.0", ID: json.RawMessage("null")}
	var r request
	if err := json.Unmarshal(message, &r); err != nil {
		answer.Error = &failure{-32700, "the message is not a JSON-RPC request"}
	} else if len(r.ID) == 0 {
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

func (s Server) do(ctx context.Context, r request) (any, *failure) {
	switch r.Method {
	case "initialize":
		var asked struct {
			Version string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(r.Params, &asked) // without a version it gets the newest
		if !slices.Contains(versions, asked.Version) {
			asked.Version = versions[0]
		}
		return map[string]any{
			"protocolVersion": asked.Version,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]string{"name": s.Name, "version": "1"},
			"instructions":    s.Guide,
		}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		list := []map[string]any{}
		for _, t := range s.Tools {
			list = append(list, t.listed())
		}
		return map[string]any{"tools": list}, nil
	case "tools/call":
		var asked struct {
			Name      string `json:"name"`
			Arguments Call   `json:"arguments"`
		}
		if err := json.Unmarshal(r.Params, &asked); err != nil {
			return nil, &failure{-32602, "the call cannot be read"}
		}
		at := slices.IndexFunc(s.Tools, func(t Tool) bool { return t.Name == asked.Name })
		if at < 0 {
			return nil, &failure{-32602, "unknown tool " + asked.Name}
		}
		text, err := s.Tools[at].run(ctx, asked.Arguments)
		if err != nil {
			text = err.Error()
		}
		return map[string]any{"content": []map[string]string{{"type": "text", "text": text}}, "isError": err != nil}, nil
	}
	return nil, &failure{-32601, "unknown method " + r.Method}
}

func (t Tool) run(ctx context.Context, c Call) (string, error) {
	for _, a := range t.Arguments {
		if value, there := c[a.Name]; !there || string(value) == "null" {
			delete(c, a.Name)
			if a.Needed {
				return "", fmt.Errorf("The argument %s is missing.", a.Name)
			}
			continue
		}
		var into any = new(string)
		switch a.Kind {
		case Yes:
			into = new(bool)
		case Number:
			into = new(int)
		case Texts:
			into = new([]string)
		}
		if json.Unmarshal(c[a.Name], into) != nil {
			return "", fmt.Errorf("The argument %s has another form than its description says.", a.Name)
		}
		if text := c.Text(a.Name); a.Kind == Text && len(a.OneOf) > 0 && text != "" && !slices.Contains(a.OneOf, text) {
			return "", fmt.Errorf("The argument %s can only be: %s.", a.Name, strings.Join(a.OneOf, ", "))
		}
	}
	return t.Run(ctx, c)
}

func (t Tool) listed() map[string]any {
	properties, needed := map[string]any{}, []string{}
	for _, a := range t.Arguments {
		one := map[string]any{"description": a.About, "type": [...]string{"string", "boolean", "integer", "array"}[a.Kind]}
		if a.Kind == Texts {
			one["items"] = map[string]string{"type": "string"}
		}
		if len(a.OneOf) > 0 {
			one["enum"] = a.OneOf
		}
		properties[a.Name] = one
		if a.Needed {
			needed = append(needed, a.Name)
		}
	}
	return map[string]any{
		"name": t.Name, "title": t.Title, "description": t.About,
		"inputSchema": map[string]any{"type": "object", "properties": properties, "required": needed},
		"annotations": map[string]any{"title": t.Title, "readOnlyHint": t.Reads, "destructiveHint": false, "openWorldHint": false},
	}
}
