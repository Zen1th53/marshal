package lookup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/architecture/lookup/server"
)

// The father describes its own tools with these.
type (
	Tool     = server.Tool
	Argument = server.Argument
	Call     = server.Call
)

// patience is how long an agent waits for the first index. What is read by then
// stays, and the next question goes on from there.
var patience = 45 * time.Second

// begin builds the index at an agent's first question.
func (x *Index) begin(ctx context.Context) error {
	if x.Ready() {
		return nil
	}
	short, cancel := context.WithTimeout(ctx, patience)
	defer cancel()
	_, err := x.Refresh(short, nil)
	if err != nil && ctx.Err() == nil && short.Err() != nil {
		return errors.New("the project is being read for the first time and this takes longer; ask again")
	}
	return err
}

// indexed lets a tool wait for the index.
func (x *Index) indexed(t Tool) Tool {
	run := t.Run
	t.Run = func(ctx context.Context, c Call) (string, error) {
		if err := x.begin(ctx); err != nil {
			return "", err
		}
		return run(ctx, c)
	}
	return t
}

// Handle answers one MCP message; nil means that it gets no answer.
func (x *Index) Handle(ctx context.Context, message []byte) []byte {
	return x.server().Handle(ctx, message)
}

// Serve speaks MCP over a pair of streams until in ends.
func (x *Index) Serve(ctx context.Context, in io.Reader, out io.Writer) error {
	return x.server().Serve(ctx, in, out)
}

func (x *Index) server() *server.Server {
	name := server.Argument{Name: "query", About: "The exact name; Type.Method works too", Needed: true}
	paged := []server.Argument{{Name: "offset", About: "Where the page begins", Number: true}, {Name: "max_records", About: "Places on a page, at most 200", Number: true}}
	with := func(own ...server.Argument) []server.Argument { return append(own, paged...) }
	page := func(c server.Call) Page { return Page{Offset: c.Number("offset"), Limit: c.Number("max_records")} }
	tools := []Tool{
		{Name: "project_overview", About: "The project's folders with code: package, size, what it is for.", Arguments: with(),
			Run: func(ctx context.Context, c server.Call) (string, error) { return write(x.Overview(ctx, page(c))) }},
		{Name: "find_symbol", About: "Where a function, type, method, constant or variable is defined, with its code.", Arguments: with(name),
			Run: func(ctx context.Context, c server.Call) (string, error) {
				return write(x.Find(ctx, c.Text("query"), page(c)))
			}},
		{Name: "references", About: "Every line on which a name is used.", Arguments: with(name),
			Run: func(ctx context.Context, c server.Call) (string, error) {
				return write(x.Uses(ctx, c.Text("query"), page(c)))
			}},
		{Name: "related_files", About: "Files to look at together with a file: its tests, what it imports, what imports it.",
			Arguments: with(server.Argument{Name: "path", About: "Relative to the project folder", Needed: true}),
			Run: func(ctx context.Context, c server.Call) (string, error) {
				return write(x.Related(ctx, c.Text("path"), page(c)))
			}},
		{Name: "project_search", About: "Plain text search in names, paths and lines.",
			Arguments: with(server.Argument{Name: "query", About: "The text", Needed: true}),
			Run: func(ctx context.Context, c server.Call) (string, error) {
				return write(x.Search(ctx, c.Text("query"), page(c)))
			}},
		{Name: "code_context", About: "A name's code and the first lines that use it, in one answer.", Arguments: []server.Argument{name}, Run: x.context},
	}
	for i := range tools {
		tools[i] = x.indexed(tools[i])
	}
	tools = append(tools,
		Tool{Name: "code_expand", About: "Exactly these lines of a file.", Arguments: []server.Argument{
			{Name: "path", About: "Relative to the project folder", Needed: true},
			{Name: "from", About: "The first line, counted from 1", Number: true, Needed: true},
			{Name: "to", About: "The last line; without it, to the end", Number: true}},
			Run: func(_ context.Context, c server.Call) (string, error) {
				p, err := x.Lines(c.Text("path"), c.Number("from"), c.Number("to"))
				return write(Answer{Places: []Place{p}, Total: 1}, err)
			}})
	return &server.Server{Name: "marshal-lookup", Tools: append(tools, x.needs.Tools...)}
}

func (x *Index) context(ctx context.Context, c server.Call) (string, error) {
	defined, err := write(x.Find(ctx, c.Text("query"), Page{}))
	if err != nil {
		return "", err
	}
	used, err := write(x.Uses(ctx, c.Text("query"), Page{}))
	if err != nil {
		return "", err
	}
	return "DEFINED (more with find_symbol)\n" + defined + "\nUSED (more with references)\n" + used, nil
}

// mostWritten is how many bytes one answer to an agent has, more or less.
const mostWritten = 20_000

// write puts an answer into numbered lines for an agent. What does not fit is left
// for the next page.
func write(a Answer, err error) (string, error) {
	if err != nil {
		return "", err
	}
	if len(a.Places) == 0 {
		return "Nothing found.\n", nil
	}
	var b strings.Builder
	for i, p := range a.Places {
		text := writePlace(p)
		if i > 0 && b.Len()+len(text) > mostWritten {
			a.Next = a.offset + i
			break
		}
		b.WriteString(text)
	}
	if a.Next > 0 {
		fmt.Fprintf(&b, "%d places in all; the next page has offset %d.\n", a.Total, a.Next)
	}
	if a.Note != "" {
		b.WriteString(a.Note + "\n")
	}
	return b.String(), nil
}

func writePlace(p Place) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s:%d-%d", p.File, p.From, p.To)
	if p.Name != "" && p.Name != p.File {
		fmt.Fprintf(&b, "  %s %s", p.Kind, p.Name)
	}
	b.WriteByte('\n')
	if p.Kind == "folder" {
		b.WriteString("  " + p.Text + "\n")
		return b.String()
	}
	next := p.From
	for line := range strings.SplitSeq(p.Text, "\n") {
		if b.Len() > mostWritten {
			p.Cut = true
			break
		}
		if len(line) > 500 {
			line = strings.ToValidUTF8(line[:500], "") + " (cut)"
		}
		fmt.Fprintf(&b, "%6d  %s\n", next, line)
		next++
	}
	if p.Cut {
		fmt.Fprintf(&b, "  (goes on: code_expand from %d)\n", next)
	}
	return b.String()
}
