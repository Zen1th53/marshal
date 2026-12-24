//go:build governed

package app

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

// pipeClaude is one synthetic Claude Code process.
type pipeClaude struct {
	argvRunner
	out  *io.PipeWriter
	from *io.PipeReader
	in   chan string
	gone chan struct{}
	once sync.Once
	rest string
	mu   sync.Mutex
}

func (p *pipeClaude) Start(_ context.Context, _, _ string, args, _ []string) (chattransport.Process, error) {
	p.args = args
	return p, nil
}

func (p *pipeClaude) Stdin() io.WriteCloser { return p }

func (p *pipeClaude) Stdout() io.Reader { return p.from }

func (p *pipeClaude) Wait() error { <-p.gone; return nil }

func (p *pipeClaude) Kill() error { return p.Close() }

func (p *pipeClaude) Close() error {
	p.once.Do(func() { close(p.gone); _ = p.out.Close() })
	return nil
}

func (p *pipeClaude) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	lines := strings.Split(p.rest+string(b), "\n")
	p.rest = lines[len(lines)-1]
	for _, line := range lines[:len(lines)-1] {
		p.in <- line
	}
	return len(b), nil
}

// reply waits for the answer to a request.
func (p *pipeClaude) reply(t *testing.T, id string) string {
	t.Helper()
	for end := time.After(30 * time.Second); ; {
		select {
		case line := <-p.in:
			if strings.Contains(line, `"control_response"`) && strings.Contains(line, `"`+id+`"`) {
				return line
			}
		case <-end:
			t.Fatalf("no answer to %s", id)
		}
	}
}

func TestClaudeAsksOnItsPipe(t *testing.T) {
	p := &pipeClaude{in: make(chan string, 256), gone: make(chan struct{})}
	p.from, p.out = io.Pipe()
	d, err := openClaude(HostLaunch{}, chattransport.DriverOptions{Runner: p, Generation: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	asked := make(chan chattransport.PermissionAsk, 8)
	go func() {
		for o := range d.Events() {
			if o.Ask != nil && o.Generation == 4 {
				asked <- *o.Ask
			}
		}
	}()
	if err := d.Start(t.Context(), chattransport.Session{Binary: "claude"}); err != nil {
		t.Fatal(err)
	}
	if err := d.Send(t.Context(), chattransport.Turn{ID: "turn", Text: "work", Owner: true}, chattransport.Delivery{}); err != nil {
		t.Fatal(err)
	}
	next := func() chattransport.PermissionAsk {
		select {
		case ask := <-asked:
			return ask
		case <-time.After(30 * time.Second):
			t.Fatal("the request never came")
			return chattransport.PermissionAsk{}
		}
	}
	say := func(lines ...string) {
		w := bufio.NewWriter(p.out)
		for _, line := range lines {
			_, _ = w.WriteString(line + "\n")
		}
		_ = w.Flush()
	}
	use := func(call string) []string {
		return []string{
			`{"type":"assistant","message":{"id":"m-` + call + `","content":[{"type":"tool_use","id":"` + call + `","name":"Bash","input":{"command":"make"}}]}}`,
			`{"type":"control_request","request_id":"r-` + call + `","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"make"},"tool_use_id":"` + call + `"}}`,
		}
	}
	say(use("yes")...)
	if err := d.Decide(t.Context(), next(), chattransport.Decision{Allow: true}); err != nil {
		t.Fatal(err)
	}
	if got := p.reply(t, "r-yes"); !strings.Contains(got, `"allow"`) || !strings.Contains(got, `"command":"make"`) {
		t.Errorf("%s", got)
	}
	say(use("no")...)
	if err := d.Decide(t.Context(), next(), chattransport.Decision{Message: "not now"}); err != nil {
		t.Fatal(err)
	}
	if got := p.reply(t, "r-no"); !strings.Contains(got, `"deny"`) || !strings.Contains(got, "not now") {
		t.Errorf("%s", got)
	}
	// Anything else that Claude asks for is still refused by the driver.
	say(`{"type":"control_request","request_id":"r-other","request":{"subtype":"hook_callback"}}`)
	if got := p.reply(t, "r-other"); !strings.Contains(got, `"error"`) {
		t.Errorf("%s", got)
	}
	// One that Claude takes back gets no answer.
	say(use("gone")...)
	ask := next()
	say(`{"type":"control_cancel_request","request_id":"r-gone"}`)
	say(`{"type":"control_request","request_id":"r-last","request":{"subtype":"hook_callback"}}`)
	p.reply(t, "r-last")
	pipe := json.RawMessage(ask.Input)
	if !strings.Contains(string(pipe), "make") {
		t.Errorf("%s", pipe)
	}
}
