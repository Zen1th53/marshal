package memory

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"time"
)

// Needs is what this section needs from outside. Each may be nil: then the
// section, or the button, is not offered. A list can be good although there is
// an error; the error is then shown above it.
type Needs struct {
	// Waiting are the proposals that wait for the user.
	Waiting func() ([]Candidate, error)
	// Changed gives a sign, until ctx ends, whenever Waiting, or the kept memories that
	// Search gives, may have another answer: also after a change of another window or of
	// an engine. Nil: the page asks both every two seconds.
	Changed func(ctx context.Context) <-chan struct{}
	// Search finds kept memories; "" gives all, the newest first.
	Search func(text string) ([]Memory, error)
	// Propose makes a proposal in the user's name. Kind is one of the kinds below.
	Propose func(title, body, kind string) error

	// ChooseSeen answers a proposal with the ID of one of its choices, EditSeen changes a
	// memory and Forget takes it away. seen is the Changed of the memory as the user saw it:
	// when it was changed since, they do nothing and the error says so. why may be empty.
	// For a replacement, target and targetSeen identify the displayed kept memory.
	ChooseSeen func(id, choice string, seen time.Time, target string, targetSeen time.Time) error
	EditSeen   func(id, title, body, kind string, seen time.Time) error
	Forget     func(id, why string, seen time.Time) error
	// Stays says in whole sentences what a Forget does with the saved copies, and where the
	// words of the memory can still be after it. It is asked when the user is asked whether to forget one.
	Stays func() string

	// History is what happened to a memory, the oldest first. BringBack gives it
	// the text of the Before of the step with this At again.
	History   func(id string) ([]Step, error)
	BringBack func(id string, at time.Time) error
	// Gone are the memories that went, the last one first.
	Gone func() ([]Gone, error)
	// WriteFile gives all kept memories as a file, for another project. LookInFile
	// says what is in such a file, and TakeFromFile keeps those with these IDs and
	// says how many are new.
	WriteFile    func() (name string, content []byte, err error)
	LookInFile   func(content []byte) ([]InFile, error)
	TakeFromFile func(content []byte, ids []string) (int, error)
	// NotTold lists what one engine did and another is not told of in its first
	// message. Tell changes one of these, or for every reader when reader is "".
	NotTold func() ([]Hidden, error)
	Tell    func(reader, author string, told bool) error
	// TellAgain lets engines be told a memory that is Withheld. seen is as in EditSeen.
	TellAgain func(id string, seen time.Time) error
}

// The kinds of a memory.
const (
	Decision   = "decision"
	Fact       = "fact"
	Preference = "preference"
	Warning    = "warning"
)

// Memory is one memory.
type Memory struct {
	ID           string    `json:"id"`
	Title        string    `json:"title"`
	Body         string    `json:"body"`
	Kind         string    `json:"kind"`
	By           string    `json:"by"`           // "user" or "agent"
	Conversation string    `json:"conversation"` // where it was proposed; may be empty
	Made         time.Time `json:"made"`
	Changed      time.Time `json:"changed"`
	// Withheld: it is kept, but engines are not told it, because it may repeat one that
	// the user forgot.
	Withheld bool `json:"withheld"`
}

// Candidate is a proposal with its answers.
type Candidate struct {
	Memory
	Choices []Choice `json:"choices"`
	// Replaces is the kept memory whose place it takes; nil when there is none.
	Replaces *Memory `json:"replaces"`
}

// Choice is one answer.
type Choice struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// Text is what a memory says, or said once.
type Text struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	Kind  string `json:"kind"`
}

// Step is one thing that happened to a memory. What is "proposed", "kept",
// "changed", "replaced", "brought back", "taken over" or "from a file".
type Step struct {
	What         string    `json:"what"`
	At           time.Time `json:"at"`
	By           string    `json:"by"`           // "user", "agent" or empty
	Conversation string    `json:"conversation"` // where the text was proposed; may be empty
	Before       *Text     `json:"before"`       // what it said until then; nil when the text stayed
}

// Gone is what stays of a memory that was dropped or forgotten.
type Gone struct {
	Title string    `json:"title"` // empty when it was forgotten
	Kind  string    `json:"kind"`
	By    string    `json:"by"`
	Kept  bool      `json:"kept"` // false: it was only a proposal
	Why   string    `json:"why"`  // the user's reason; may be empty
	At    time.Time `json:"at"`
}

// InFile is one memory in a file.
type InFile struct {
	ID    string    `json:"id"`
	Title string    `json:"title"`
	Body  string    `json:"body"`
	Kind  string    `json:"kind"`
	Made  time.Time `json:"made"`
	Known bool      `json:"known"` // the project has it already
}

// Hidden: what the engine Author did is not told to the engine Reader, or to none
// when Reader is "".
type Hidden struct {
	Reader string `json:"reader"`
	Author string `json:"author"`
}

// Page keeps what waits for the user.
type Page struct {
	needs   Needs
	ctx     context.Context
	changed func()
	forgot  func()
	running sync.WaitGroup

	asking  sync.Mutex // one question to the store at a time, so the last answer counts
	mu      sync.Mutex
	waiting []Candidate
	trouble string
	version int      // grows when the kept memories may have changed
	read    string   // what was read last, only to compare it
	kept    []string // the IDs of the kept memories, as they were read last
}

// every is how often the page looks for what another window has changed.
const every = 2 * time.Second

// New makes the page.
func New(needs Needs) *Page { return &Page{needs: needs, changed: func() {}, forgot: func() {}} }

// AfterForget names what is called when a kept memory has gone, whichever window forgot it.
// Call it before Begin.
func (p *Page) AfterForget(f func()) { p.forgot = f }

// Begin asks what waits.
func (p *Page) Begin(ctx context.Context, changed func()) {
	p.ctx, p.changed = ctx, changed
	p.Again()
	if p.needs.Waiting != nil {
		p.running.Add(1)
		go p.look()
	}
}

// look hears what nobody tells: a memory that was proposed, answered or changed in
// another window or by an engine.
func (p *Page) look() {
	defer p.running.Done()
	if p.needs.Changed != nil {
		for range p.needs.Changed(p.ctx) {
			if p.ask(false) {
				p.changed()
			}
		}
		return
	}
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-p.ctx.Done():
			return
		case <-tick.C:
		}
		if p.ask(false) {
			p.changed()
		}
	}
}

// Wait returns when nothing of the page runs any more.
func (p *Page) Wait() { p.running.Wait() }

// Again asks once more, beside the page: the engine's tools run in another
// process, which tells nobody.
func (p *Page) Again() {
	if p.needs.Waiting == nil || p.ctx.Err() != nil {
		return
	}
	p.running.Add(1)
	go func() {
		defer p.running.Done()
		p.ask(true)
		p.changed()
	}()
}

// ask reads what waits, and reports whether that is new. With always the kept
// memories count as changed even when they look the same.
func (p *Page) ask(always bool) bool {
	if p.needs.Waiting == nil {
		return false
	}
	fresh, gone := p.readAll(always)
	if gone {
		p.forgot()
	}
	return fresh
}

// readAll does that, and reports as well whether a kept memory has gone.
func (p *Page) readAll(always bool) (fresh, gone bool) {
	p.asking.Lock()
	defer p.asking.Unlock()
	waiting, err := p.needs.Waiting()
	var kept []Memory
	var unread error
	if p.needs.Search != nil {
		kept, unread = p.needs.Search("")
	}
	trouble := ""
	if err != nil {
		trouble = err.Error()
	}
	seen, _ := json.Marshal([]any{waiting, kept, trouble})
	p.mu.Lock()
	defer p.mu.Unlock()
	if unread == nil {
		ids := make([]string, len(kept))
		for i, m := range kept {
			ids[i] = m.ID
		}
		gone = slices.ContainsFunc(p.kept, func(id string) bool { return !slices.Contains(ids, id) })
		p.kept = ids
	}
	if !always && string(seen) == p.read {
		return false, gone
	}
	p.read, p.trouble = string(seen), trouble
	p.waiting = waiting
	p.version++
	return true, gone
}

// Frame is what the page draws.
func (p *Page) Frame() any {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := p.needs
	return map[string]any{
		"ready": n.Waiting != nil || n.Search != nil, "waiting": append([]Candidate{}, p.waiting...), "trouble": p.trouble, "version": p.version,
		"can": map[string]bool{"choose": n.ChooseSeen != nil, "propose": n.Propose != nil, "edit": n.EditSeen != nil,
			"delete": n.Forget != nil, "history": n.History != nil, "bringback": n.BringBack != nil, "gone": n.Gone != nil,
			"write": n.WriteFile != nil, "take": n.LookInFile != nil && n.TakeFromFile != nil, "told": n.NotTold != nil && n.Tell != nil,
			"tellagain": n.TellAgain != nil},
	}
}

// Read finds kept memories, or tells more of the memory for a press.
func (p *Page) Read(ask func(string) string) any {
	n := p.needs
	answer := func(name string, value any, err error) any {
		out := map[string]any{"status": "done", name: value, "trouble": ""}
		if err != nil {
			out["trouble"] = err.Error()
		}
		return out
	}
	switch what := ask("what"); {
	case what == "stays" && n.Stays != nil:
		return answer("stays", n.Stays(), nil)
	case what == "history" && n.History != nil:
		steps, err := n.History(ask("id"))
		return answer("steps", append([]Step{}, steps...), err)
	case what == "gone" && n.Gone != nil:
		gone, err := n.Gone()
		gone = append([]Gone{}, gone...)
		for i, g := range gone {
			// Earlier records can still have the name of a forgotten memory. Only a
			// proposal is dropped, and without a reason.
			if g.Kept || g.Why != "" {
				gone[i].Title = ""
			}
		}
		return answer("gone", gone, err)
	case what == "told" && n.NotTold != nil:
		hidden, err := n.NotTold()
		return answer("hidden", append([]Hidden{}, hidden...), err)
	case what == "file" && n.WriteFile != nil:
		name, content, err := n.WriteFile()
		if len(content) == 0 && err != nil {
			return refused(err)
		}
		return answer("file", map[string]any{"name": name, "content": string(content)}, err)
	case what != "":
		return refused(errors.New("This is not offered here."))
	}
	if p.needs.Search == nil {
		return map[string]any{"entries": []Memory{}}
	}
	found, err := p.needs.Search(ask("find"))
	trouble := ""
	if err != nil {
		trouble = err.Error()
	}
	return map[string]any{"entries": append([]Memory{}, found...), "trouble": trouble}
}

// Do carries out one press.
func (p *Page) Do(action string, body json.RawMessage) any {
	var q struct {
		ID     string `json:"id"`
		Choice string `json:"choice"`
		Title  string `json:"title"`
		Body   string `json:"body"`
		Kind   string `json:"kind"`

		Target     string    `json:"target"`
		TargetSeen time.Time `json:"targetSeen"`
		Seen       time.Time `json:"seen"`
		At         time.Time `json:"at"`
		Why        string    `json:"why"`
		Content    string    `json:"content"`
		IDs        []string  `json:"ids"`
		Reader     string    `json:"reader"`
		Author     string    `json:"author"`
		Told       bool      `json:"told"`
	}
	err := json.Unmarshal(body, &q)
	n := p.needs
	more := map[string]any{"status": "done"}
	switch {
	case err != nil:
		err = errors.New("The request could not be read.")
	case action == "reload":
	case action == "choose" && n.ChooseSeen != nil:
		err = n.ChooseSeen(q.ID, q.Choice, q.Seen, q.Target, q.TargetSeen)
	case action == "edit" && n.EditSeen != nil:
		err = n.EditSeen(q.ID, q.Title, q.Body, q.Kind, q.Seen)
	case action == "delete" && n.Forget != nil:
		err = n.Forget(q.ID, q.Why, q.Seen)
	case action == "bringback" && n.BringBack != nil:
		err = n.BringBack(q.ID, q.At)
	case action == "tell" && n.Tell != nil:
		err = n.Tell(q.Reader, q.Author, q.Told)
	case action == "tellagain" && n.TellAgain != nil:
		err = n.TellAgain(q.ID, q.Seen)
	case action == "look" && n.LookInFile != nil:
		var found []InFile
		found, err = n.LookInFile([]byte(q.Content))
		more["found"] = append([]InFile{}, found...)
	case action == "take" && n.TakeFromFile != nil:
		more["taken"], err = n.TakeFromFile([]byte(q.Content), q.IDs)
	case action == "propose" && n.Propose != nil:
		err = n.Propose(q.Title, q.Body, q.Kind)
	default:
		err = errors.New("This is not offered here.")
	}
	p.ask(true)
	p.changed()
	if err != nil {
		return refused(err)
	}
	return more
}

func refused(err error) any { return map[string]any{"status": "refused", "text": err.Error()} }

// Waiting are the memories that wait for the user's word.
func (p *Page) Waiting() []Candidate {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.waiting)
}

// Answers reports whether a press can answer one of them.
func (p *Page) Answers() bool { return p.needs.ChooseSeen != nil }
