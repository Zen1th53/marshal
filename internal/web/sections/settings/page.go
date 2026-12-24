package settings

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"
)

// Needs is what this section needs from outside. Each may be nil: then the
// section, or the button, is not offered.
type Needs struct {
	// Settings are all controls as they are now. It may take seconds.
	Settings func(ctx context.Context) ([]Group, error)
	// Set chooses an option, by its ID.
	Set func(ctx context.Context, id, option string) error
	// ShowItem and MoveItem arrange the items of the status line.
	ShowItem func(item string, on bool) error
	MoveItem func(item string, earlier bool) error
	// OnlyHere gives this project its own value, or takes it back.
	OnlyHere func(id string, own bool) error
	// Reset brings a setting back to its default; "" brings back all.
	Reset func(id string) error
	// History are the last changes, the newest first. It is asked for a press.
	History func() ([]Past, error)
	// SetTestCommand keeps a command that the user wrote for the tests of this
	// project; an empty one leaves it to Marshal again.
	SetTestCommand func(command string) error
	// Look tells how the page looks: the present look first, then every change.
	// Without it each browser keeps its own.
	Look func(ctx context.Context) <-chan Look
}

// Past is one change of a setting. Was and Is are in words.
type Past struct {
	At       time.Time `json:"at"`
	Title    string    `json:"title"`
	Was      string    `json:"was"`
	Is       string    `json:"is"`
	By       string    `json:"by"`       // where it was changed, in words
	OnlyHere bool      `json:"onlyHere"` // for this project only
}

// Look is how the page looks.
type Look struct {
	Appearance string   `json:"appearance"` // "system", "dark" or "light"
	Navigation string   `json:"navigation"` // "menu" or "icons"
	StatusLine []string `json:"statusLine"` // what is on, in order: the IDs in line, below
}

// Group is a heading with its settings.
type Group struct {
	Heading  string    `json:"heading"`
	Settings []Setting `json:"settings"`
}

// Setting is one control as it is now.
type Setting struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Why        string `json:"why"`
	Kind       string `json:"kind"` // Choose, OnOff or Items
	Parts      []Part `json:"parts"`
	Items      []Item `json:"items"`
	Words      string `json:"words"` // the present value in words
	Default    bool   `json:"default"`
	From       string `json:"from"` // "default", "user" or "project"
	PerProject bool   `json:"perProject"`
	Note       string `json:"note"`
	OwnText    bool   `json:"ownText"` // the user can also write a value, for SetTestCommand
}

// The kinds of a Setting.
const (
	Choose = "choice" // one option in each part is chosen
	OnOff  = "on-off" // one part with the options "on" and "off"
	Items  = "items"  // each item is on or off and can be moved
)

// Part is a row of options.
type Part struct {
	Title   string   `json:"title"`
	Options []Option `json:"options"`
	// About tells what an option does, by its ID, in one line. It may be nil.
	About map[string]string `json:"about"`
}

// Option is one thing to press.
type Option struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Chosen bool   `json:"chosen"`
}

// Item is one thing the status line can show, in the order of the line.
type Item struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	On      bool   `json:"on"`
	Earlier bool   `json:"earlier"` // it can be moved that way
	Later   bool   `json:"later"`
}

// Page keeps the settings as they were read last.
type Page struct {
	needs   Needs
	ctx     context.Context
	changed func()
	running sync.WaitGroup
	after   func() // called when a setting may have changed

	mu             sync.Mutex
	groups         []Group
	trouble        string
	loading, again bool
	version        int
	look           *Look
}

// New makes the page.
func New(needs Needs) *Page { return &Page{needs: needs, changed: func() {}} }

// AfterChange names what is called when a setting may have changed, here or in
// another window. Call it before Begin.
func (p *Page) AfterChange(f func()) { p.after = f }

func (p *Page) told() {
	p.load()
	if p.after != nil {
		p.after()
	}
}

// Begin reads the settings and follows the look until ctx ends.
func (p *Page) Begin(ctx context.Context, changed func()) {
	p.ctx, p.changed = ctx, changed
	p.load()
	if p.needs.Look == nil {
		return
	}
	p.running.Add(1)
	go func() {
		defer p.running.Done()
		looks := p.needs.Look(ctx)
		for {
			var look Look
			var more bool
			select {
			case <-ctx.Done():
				return
			case look, more = <-looks:
			}
			if !more {
				return
			}
			p.mu.Lock()
			first := p.look == nil
			p.look = &look
			p.mu.Unlock()
			p.changed()
			// Another window can have changed any of them.
			if !first {
				p.told()
			}
		}
	}()
}

// Wait returns when nothing of the page runs any more.
func (p *Page) Wait() { p.running.Wait() }

// load reads the settings beside the page. One reading runs at a time.
func (p *Page) load() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.needs.Settings == nil || p.ctx.Err() != nil {
		return
	}
	if p.loading {
		p.again = true
		return
	}
	p.loading = true
	p.running.Add(1)
	go func() {
		defer p.running.Done()
		for more := true; more; {
			groups, err := p.needs.Settings(p.ctx)
			p.mu.Lock()
			p.trouble = ""
			if err != nil {
				p.trouble = err.Error()
			}
			if len(groups) > 0 || err == nil {
				p.groups = groups
			}
			p.version++
			more = p.again && p.ctx.Err() == nil
			p.again, p.loading = false, more
			p.mu.Unlock()
			p.changed()
		}
	}()
}

// Look is how the page looks, or nil while each browser keeps its own.
func (p *Page) Look() *Look {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.look
}

// Frame is what the page draws.
func (p *Page) Frame() any {
	p.mu.Lock()
	defer p.mu.Unlock()
	return map[string]any{
		"ready": p.needs.Settings != nil, "loading": p.loading, "trouble": p.trouble, "version": p.version, "groups": p.groups,
		"can": map[string]bool{"set": p.needs.Set != nil, "items": p.needs.ShowItem != nil, "move": p.needs.MoveItem != nil,
			"here": p.needs.OnlyHere != nil, "reset": p.needs.Reset != nil, "history": p.needs.History != nil, "command": p.needs.SetTestCommand != nil},
	}
}

// Read lists the last changes.
func (p *Page) Read(ask func(string) string) any {
	if ask("what") != "history" || p.needs.History == nil {
		return map[string]any{"status": "refused", "text": "This is not offered here."}
	}
	past, err := p.needs.History()
	if err != nil {
		return map[string]any{"status": "refused", "text": err.Error()}
	}
	return map[string]any{"status": "done", "past": append([]Past{}, past...)}
}

// Do carries out one press.
func (p *Page) Do(action string, body json.RawMessage) any {
	var q struct {
		ID     string `json:"id"`
		Option string `json:"option"`
		On     bool   `json:"on"`
		Text   string `json:"text"`
	}
	err := json.Unmarshal(body, &q)
	n := p.needs
	switch {
	case err != nil:
		err = errors.New("The request could not be read.")
	case action == "reload":
	case action == "set" && n.Set != nil:
		err = n.Set(p.ctx, q.ID, q.Option)
	case action == "item" && n.ShowItem != nil:
		err = n.ShowItem(q.ID, q.On)
	case action == "move" && n.MoveItem != nil:
		err = n.MoveItem(q.ID, q.On)
	case action == "here" && n.OnlyHere != nil:
		err = n.OnlyHere(q.ID, q.On)
	case action == "command" && n.SetTestCommand != nil:
		err = n.SetTestCommand(strings.TrimSpace(q.Text))
	case action == "reset" && n.Reset != nil:
		err = n.Reset(q.ID)
	default:
		err = errors.New("This is not offered here.")
	}
	if action == "reload" {
		p.load()
	} else {
		p.told()
	}
	if err != nil {
		return map[string]any{"status": "refused", "text": err.Error()}
	}
	return map[string]any{"status": "done"}
}

// The items of the status line, and what the page calls them.
var line = [][2]string{{"project", "path"}, {"engine", "engine"}, {"turn", "turn"}, {"context", "ctx"}, {"limits", "limits"}, {"clock", "time"},
	{"branch", "branch"}, {"workers", "workers"}, {"resets", "resets"}, {"tokens", "tokens"}, {"speed", "rate"}}

// usualItems is how many of them stand on the line when nobody chose, from the first.
const usualItems = 5

// StatusLine is the arrangement of the status line for the carried page: what is
// on in its order, then the rest.
func (p *Page) StatusLine() any {
	p.mu.Lock()
	defer p.mu.Unlock()
	usual := []map[string]any{}
	for i, item := range line {
		usual = append(usual, map[string]any{"id": item[1], "enabled": i < usualItems})
	}
	layout, on := []map[string]any{}, map[string]bool{}
	for _, id := range p.look.StatusLine {
		for _, item := range line {
			if item[0] == id && !on[id] {
				on[id] = true
				layout = append(layout, map[string]any{"id": item[1], "enabled": true})
			}
		}
	}
	for _, item := range line {
		if !on[item[0]] {
			layout = append(layout, map[string]any{"id": item[1], "enabled": false})
		}
	}
	return map[string]any{"revision": p.version, "preference": map[string]any{"layout": layout},
		"presets": []map[string]any{{"id": "usual", "name": "Usual", "suggested": true, "layout": usual}}}
}
