package logs

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Needs is what this section needs from outside. It may be nil: then nothing is
// kept that could be shown.
type Needs struct {
	// LastLines are the last n lines of the project's journal, the newest at the
	// end. It is asked every few seconds while a page may look.
	LastLines func(n int) ([]Line, error)
}

// Line is one line of the journal.
type Line struct {
	Time time.Time
	Text string // a short plain sentence
	Kind string // a word that groups lines; may be empty
}

const (
	shown = 200             // lines on the page
	every = 3 * time.Second // the journal is written by other parts of Marshal
)

// Page keeps the lines that are shown now.
type Page struct {
	needs   Needs
	changed func()
	running sync.WaitGroup

	mu      sync.Mutex
	lines   []Line
	trouble string
	seen    int // lines that have left the list, so that a line keeps its number
}

// New makes the page.
func New(needs Needs) *Page { return &Page{needs: needs} }

// Begin reads the journal until ctx ends.
func (p *Page) Begin(ctx context.Context, changed func()) {
	p.changed = changed
	if p.needs.LastLines == nil {
		return
	}
	p.running.Add(1)
	go func() {
		defer p.running.Done()
		tick := time.NewTicker(every)
		defer tick.Stop()
		for {
			p.Look()
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	}()
}

// Wait returns when nothing of the page runs any more.
func (p *Page) Wait() { p.running.Wait() }

// Look reads the journal once.
func (p *Page) Look() {
	if p.needs.LastLines == nil {
		return
	}
	lines, err := p.needs.LastLines(shown)
	trouble := ""
	if err != nil {
		trouble = err.Error()
	}
	p.mu.Lock()
	same := trouble == p.trouble && slices.EqualFunc(lines, p.lines, equal)
	if !same {
		p.seen += passed(p.lines, lines)
		p.lines, p.trouble = lines, trouble
	}
	p.mu.Unlock()
	if !same {
		p.changed()
	}
}

func equal(a, b Line) bool { return a.Text == b.Text && a.Kind == b.Kind && a.Time.Equal(b.Time) }

// passed is how many lines of the old list stand before the first of the new.
func passed(old, now []Line) int {
	if len(now) == 0 {
		return len(old)
	}
	for i := range old {
		if equal(old[i], now[0]) {
			return i
		}
	}
	return len(old)
}

// Frame is what the page draws: the newest first.
func (p *Page) Frame() any {
	p.mu.Lock()
	defer p.mu.Unlock()
	return map[string]any{"ready": p.needs.LastLines != nil, "trouble": p.trouble}
}

// Activity are the lines in the form the carried page draws, the newest first.
func (p *Page) Activity() []map[string]any {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]map[string]any, 0, len(p.lines))
	for i := len(p.lines) - 1; i >= 0; i-- {
		l := p.lines[i]
		at := l.Time.UTC().Format(time.RFC3339Nano)
		out = append(out, map[string]any{"id": "line-" + strconv.Itoa(p.seen+i), "at": at, "last": at,
			"kind": l.Kind, "text": l.Text, "detail": "", "count": 0, "tone": tone(l)})
	}
	return out
}

// tone colours what went wrong and what was finished.
func tone(l Line) string {
	kind := strings.ToLower(l.Kind)
	switch {
	case strings.Contains(kind, "fail"), strings.Contains(kind, "error"), strings.Contains(l.Text, " failed: "):
		return "bad"
	case strings.Contains(kind, "warn"):
		return "warn"
	}
	return ""
}

// Read has nothing more to tell than the frame.
func (p *Page) Read(func(string) string) any { return nil }

// Do offers no button.
func (p *Page) Do(string, json.RawMessage) any {
	return map[string]any{"status": "refused", "text": "This is not offered here."}
}
