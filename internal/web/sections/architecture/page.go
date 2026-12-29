package architecture

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	levelsShown = 200 // parts that are drawn from inside
	filesShown  = 500 // files of a part that are named
	stepsShown  = 8
)

type fields = map[string]any

// Page keeps the map as it was read last, and what is being done with it.
type Page struct {
	needs   Needs
	around  Around
	ctx     context.Context
	changed func()
	running sync.WaitGroup

	reading  sync.Mutex // one reading of the map at a time
	mu       sync.Mutex
	version  int
	state    string // "loading", "none", "map" or "failed"
	trouble  string
	snapshot fields
	report   *Report
	compared string // the digest that the report is about
	draft    bool   // nobody has accepted the newest map yet
	busy     string // "conform" or "accept"
	indexed  bool
	index    *IndexLine
	drawing  *drawing
	next     int
}

// drawing is a map on its way, and why the last one did not come.
type drawing struct {
	part     string // the name of the part that is read; empty for a map
	state    string // "running", "stopped", "failed", or "same": the map came out as it was
	progress string
	thinking bool
	steps    []Activity
	question *Question
	card     string
	no       bool     // the user said No, and nothing has followed yet
	refused  []string // the steps that were under way then
	failure  string
	said     string   // the last sentence of a drawing that ended well
	last     string   // the line of progress just before that end, such as what was left out
	worked   bool     // something of the engine has come
	lines    []string // all lines of progress
	news     bool     // the line of progress that stands was told only after the engine had worked
	button   Button
	started  time.Time
	cancel   context.CancelFunc
	who      Builder // empty when nobody told
}

// New makes the page.
func New(needs Needs, around Around) *Page {
	return &Page{needs: needs, around: around, changed: func() {}, state: "loading"}
}

// Begin reads the map that is there. It never reads the code.
func (p *Page) Begin(ctx context.Context, changed func()) {
	p.ctx, p.changed = ctx, changed
	if p.needs.Show != nil {
		p.beside(p.load)
		p.running.Add(1)
		go p.look()
	}
}

// every is how often the page looks whether another window has changed the map.
const every = 3 * time.Second

// look reads the map again when it was drawn, accepted or brought back elsewhere.
func (p *Page) look() {
	defer p.running.Done()
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-p.ctx.Done():
			return
		case <-tick.C:
		}
		p.mu.Lock()
		mine := p.busy != "" || p.underway() || p.state == "loading" // that reads it at its end
		p.mu.Unlock()
		if mine || !p.old() {
			continue
		}
		p.load()
		p.changed()
	}
}

// old reports whether the map is another one than the page shows.
func (p *Page) old() bool {
	p.reading.Lock()
	defer p.reading.Unlock()
	now, err := p.needs.Show(Look{})
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case errors.Is(err, ErrNoMap):
		return p.state != "none"
	case err != nil:
		return false // what is shown stays
	}
	return p.state != "map" || p.snapshot["digest"] != now.Digest || p.snapshot["revision"] != now.Revision || p.snapshot["accepted"] != now.Accepted
}

// Wait returns when nothing of the page runs any more.
func (p *Page) Wait() { p.running.Wait() }

func (p *Page) beside(f func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ctx.Err() != nil {
		return
	}
	p.running.Add(1)
	go func() {
		defer p.running.Done()
		f()
		p.changed()
	}()
}

// load reads every level of the map, all of one revision.
func (p *Page) load() {
	p.reading.Lock()
	defer p.reading.Unlock()
	var levels map[string]Drawing
	var err error
	for try := 0; try < 3; try++ {
		if levels, err = levelsOf(p.needs.Show); !errors.Is(err, ErrMapChanged) {
			break
		}
	}
	var history []Revision
	if err == nil && p.needs.History != nil {
		history, _ = p.needs.History()
	}
	indexed := p.needs.Indexed == nil || p.needs.Indexed()
	var functions map[string][]PartFunction
	if err == nil && p.needs.Functions != nil {
		functions, _ = p.needs.Functions()
	}
	var courses []Course
	if err == nil && p.needs.Logic != nil {
		courses, _ = p.needs.Logic()
	}
	m := beside{}
	if err == nil {
		m = p.beyond()
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.trouble, p.indexed = "", indexed
	switch {
	case errors.Is(err, ErrNoMap):
		p.state, p.snapshot = "none", nil
	case err != nil:
		p.state, p.trouble = "failed", err.Error()
	default:
		if p.needs.LastReport != nil {
			p.report = m.report
		} else if levels[""].Digest != p.compared {
			p.report = nil
		}
		p.state, p.snapshot = "map", assemble(levels, history, p.report, m.problems)
		if len(m.builders) > 0 {
			p.snapshot["builders"] = m.builders
		}
		if len(functions) > 0 {
			p.snapshot["functions"] = functions
		}
		if drawn := logic(courses); drawn != nil {
			p.snapshot["logic"] = drawn
		}
		p.draft = !levels[""].Accepted
	}
	p.version++
}

// beside is what stands on the map without being drawn.
type beside struct {
	report   *Report
	problems []Problem
	builders map[string]Builder
}

// beyond reads that. What cannot be read is left out: the map counts without it.
func (p *Page) beyond() (m beside) {
	if p.needs.LastReport != nil {
		if report, found, err := p.needs.LastReport(p.ctx); found && err == nil {
			m.report = &report
		}
	}
	if p.needs.Problems != nil {
		m.problems, _ = p.needs.Problems()
	}
	if p.needs.Builders != nil {
		m.builders, _ = p.needs.Builders()
	}
	return m
}

func levelsOf(show func(Look) (Drawing, error)) (map[string]Drawing, error) {
	top, err := show(Look{})
	if err != nil {
		return nil, err
	}
	levels := map[string]Drawing{"": top}
	for wait := top.Parts; len(wait) > 0 && len(levels) <= levelsShown; {
		box := wait[0]
		wait = wait[1:]
		if _, seen := levels[box.ID]; box.Inner == 0 || seen {
			continue
		}
		in, err := show(Look{Inside: box.ID})
		if err != nil {
			return nil, err
		}
		if in.Digest != top.Digest || in.Revision != top.Revision {
			return nil, ErrMapChanged
		}
		levels[box.ID] = in
		wait = append(wait[:len(wait):len(wait)], in.Parts...)
	}
	return levels, nil
}

// assemble makes the form in which the page draws a map.
func assemble(levels map[string]Drawing, history []Revision, report *Report, problems []Problem) fields {
	top := levels[""]
	layouts, groups, parts, connections := fields{}, fields{}, map[string]fields{}, fields{}
	own := fields{}
	for inside, d := range levels {
		view, arrange := "architecture", joinedView
		if inside != "" {
			view, arrange = "sub:"+inside, layeredView
		}
		ids, names, here := []string{}, map[string]string{}, map[string]bool{}
		for _, b := range d.Parts {
			ids = append(ids, b.ID)
			names[b.ID], here[b.ID] = b.Name, true
			if b.ID == inside {
				// It stands for the files that belong to no part in it. The part itself is
				// told on the level around it.
				own[b.ID] = fields{"name": b.Name, "file_count": b.Files}
				continue
			}
			parts[b.ID] = fields{"name": b.Name, "purpose": b.Does, "kind": "", "parent": inside, "file_count": b.Files}
		}
		lines := []layoutConn{}
		for _, l := range d.Lines {
			if !here[l.From] || !here[l.To] {
				continue
			}
			l.Label = once(l.Label)
			lines = append(lines, layoutConn{l.ID, l.From, l.To, l.Label})
			origin := "extracted"
			if l.Stated {
				origin = "stated"
			}
			connections[l.ID] = fields{"from": l.From, "to": l.To, "carries": l.Label, "origin": origin, "stated": l.Stated}
		}
		layouts[view] = arrange(ids, lines, names)
		named := []fields{}
		for _, a := range d.Areas {
			named = append(named, fields{"id": a.ID, "name": a.Name, "parts": a.Parts})
		}
		groups[view] = named
	}
	out := fields{"title": top.Title, "purpose": "", "notice": "", "layouts": layouts, "groups": groups, "parts": parts, "own": own,
		"connections": connections, "revision": top.Revision, "digest": top.Digest, "accepted": top.Accepted,
		"revisions": append([]Revision{}, history...)}
	if !top.Accepted {
		out["proposal"] = fields{"revision": top.Revision}
	}
	if report != nil || len(problems) > 0 {
		found, conform := findings(report, problems)
		out["findings"] = found
		if report != nil {
			out["conform"] = conform
		}
	}
	return out
}

// findings puts what differs at its places. A difference that is followed stands
// there as it is now, instead of as the comparison found it.
func findings(report *Report, problems []Problem) (map[string][]fields, fields) {
	at := map[string][]fields{}
	if report == nil {
		report = &Report{}
	}
	open, unknown := 0, 0
	put := func(f Finding) fields {
		place := f.Part
		if place == "" {
			place = f.Line
		}
		where := f.File
		if f.At > 0 {
			where += ":" + strconv.Itoa(f.At)
		}
		severity := "warning"
		if f.Unknown {
			severity = "info"
		}
		one := fields{"title": f.Text, "severity": severity, "status": "open", "evidence": where, "unknown": f.Unknown}
		at[place] = append(at[place], one)
		return one
	}
	for i, f := range report.Findings {
		if f.Unknown {
			unknown++
		} else {
			open++
		}
		if f.Unknown || len(problems) == 0 {
			put(f)["id"] = "difference-" + strconv.Itoa(i+1)
		}
	}
	for _, x := range problems {
		one := put(x.Finding)
		one["id"], one["status"], one["followed"] = x.ID, x.State, true
		if !x.Since.IsZero() {
			one["since"] = x.Since.Format(time.RFC3339)
		}
	}
	conform := fields{"matches": report.Matches, "differences": open, "unknown": unknown, "old": report.Old}
	if !report.Made.IsZero() {
		conform["made"] = report.Made.Format(time.RFC3339)
	}
	return at, conform
}

// Frame is what the page draws at once. The map itself is read on its own when
// its version has changed.
func (p *Page) Frame() any {
	said, leads := p.around.Said(), p.leads()
	p.mu.Lock()
	defer p.mu.Unlock()
	n := p.needs
	out := fields{
		"ready": n.Show != nil, "version": p.version, "state": p.state, "trouble": p.trouble, "busy": p.busy, "indexed": p.indexed, "talks": said,
		"can": map[string]bool{"index": n.Index != nil, "create": n.CreateWith != nil, "accept": n.Accept != nil, "point": n.Point != nil, "talk": n.Point != nil, "order": n.Point != nil && p.around.Order != nil,
			"conform": n.Conform != nil, "earlier": n.ShowAt != nil, "restore": n.Restore != nil, "find": n.Find != nil, "uses": n.Uses != nil, "search": n.Search != nil,
			"related": n.Related != nil, "overview": n.Overview != nil, "lines": n.Lines != nil,
			"readpart": n.ReadPartWith != nil, "inside": n.Inside != nil, "files": n.Files != nil, "plan": n.Problems != nil && n.PlanProblem != nil, "builder": n.Builders != nil && n.ChooseBuilder != nil},
	}
	if p.index != nil {
		out["index"] = fields{"text": p.index.Text, "done": p.index.Done, "total": p.index.Total, "finished": p.index.Finished, "failed": p.index.Failed}
	}
	// Who would draw is only said where that one really does.
	if leads.Engine != "" {
		if n.CreateWith != nil {
			out["draws"] = leads
		}
		if n.ReadPartWith != nil {
			out["reads"] = leads
		}
	}
	if d := p.drawing; d != nil {
		steps := []fields{}
		for _, s := range d.steps {
			steps = append(steps, fields{"title": s.Title, "state": s.State})
		}
		one := fields{"part": d.part, "state": d.state, "progress": d.progress, "thinking": d.thinking, "steps": steps, "failure": d.failure, "said": d.said, "last": d.last, "button": d.button, "started": d.started}
		if d.who.Engine != "" {
			one["who"] = d.who
		}
		if d.question != nil {
			one["question"] = fields{"id": d.card, "text": d.question.Text, "reason": strings.TrimSpace(d.question.Reason), "plan": strings.TrimSpace(d.question.Plan), "choices": d.question.Choices}
		}
		out["drawing"] = one
	}
	return out
}

// Question is the one that waits while a map is drawn.
func (p *Page) Question() (text string, asks bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.underway() || p.drawing.question == nil {
		return "", false
	}
	return p.drawing.question.Text, true
}

// Draft reports whether a drawn map waits for the user's Accept.
func (p *Page) Draft() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.state == "map" && p.draft && p.needs.Accept != nil && !p.underway()
}

// Snapshot is the whole map; nil while there is none.
func (p *Page) Snapshot() any {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.snapshot == nil {
		return nil
	}
	return p.snapshot
}

// earlier reads one revision of the history for the page.
func (p *Page) earlier(revision int) any {
	if p.needs.ShowAt == nil || revision <= 0 {
		return refused(errors.New("This is not offered here."))
	}
	levels, err := levelsOf(func(l Look) (Drawing, error) { return p.needs.ShowAt(revision, l) })
	if err != nil {
		return refused(err)
	}
	return fields{"status": "done", "map": assemble(levels, nil, nil, nil)}
}

// Read looks something up in the code, or reads an earlier revision.
func (p *Page) Read(ask func(string) string) any {
	number := func(name string) int { n, _ := strconv.Atoi(ask(name)); return max(0, n) }
	if ask("what") == "revision" {
		return p.earlier(number("number"))
	}
	if ask("what") == "inside" && p.needs.Inside != nil {
		read, found, err := p.needs.Inside(ask("text"))
		if err != nil {
			return refused(err)
		}
		out := fields{"status": "done", "read": found, "old": read.Old}
		if found && !read.Made.IsZero() {
			out["made"] = read.Made.Format(time.RFC3339)
		}
		return out
	}
	if ask("what") == "files" && p.needs.Files != nil {
		names, err := p.needs.Files(ask("text"), ask("own") != "")
		if err != nil {
			return refused(err)
		}
		return fields{"status": "done", "files": names[:min(len(names), filesShown)], "total": len(names)}
	}
	n, text, offset := p.needs, ask("text"), number("offset")
	var answer Answer
	var err error
	switch what := ask("what"); {
	case what == "find" && n.Find != nil:
		answer, err = n.Find(p.ctx, text, offset)
	case what == "uses" && n.Uses != nil:
		answer, err = n.Uses(p.ctx, text, offset)
	case what == "search" && n.Search != nil:
		answer, err = n.Search(p.ctx, text, offset)
	case what == "related" && n.Related != nil:
		answer, err = n.Related(p.ctx, text, offset)
	case what == "overview" && n.Overview != nil:
		answer, err = n.Overview(p.ctx, offset)
	case what == "lines" && n.Lines != nil:
		place, err := n.Lines(text, number("from"), number("to"))
		if err != nil {
			return refused(err)
		}
		return fields{"status": "done", "place": place}
	default:
		err = errors.New("This is not offered here.")
	}
	if err != nil {
		return refused(err)
	}
	return fields{"status": "done", "answer": answer}
}

type request struct {
	Conversation string `json:"conversation"`
	Selection
	Name     string `json:"name"`
	Words    string `json:"words"`
	Question string `json:"question"`
	Choice   string `json:"choice"`
	Builder
	On bool `json:"on"`
}

// Do carries out one press.
func (p *Page) Do(action string, body json.RawMessage) any {
	var q request
	if json.Unmarshal(body, &q) != nil {
		return refused(errors.New("The request could not be read."))
	}
	n := p.needs
	switch {
	case action == "reload" && n.Show != nil:
		p.beside(p.load)
	case action == "index" && n.Index != nil:
		return p.readCode()
	case action == "create" && n.CreateWith != nil:
		who := p.leads()
		return p.draw("", who, func(ctx context.Context) <-chan Event { return n.CreateWith(ctx, q.Words, who) })
	case action == "readpart" && n.ReadPartWith != nil && q.ID != "":
		who := p.leads()
		return p.draw(q.Name, who, func(ctx context.Context) <-chan Event { return n.ReadPartWith(ctx, q.ID, who) })
	case action == "plan" && n.PlanProblem != nil:
		if err := n.PlanProblem(q.ID, q.On); err != nil {
			return refused(err)
		}
		p.beside(p.load)
	case action == "builder" && n.ChooseBuilder != nil:
		if err := n.ChooseBuilder(q.ID, q.Builder); err != nil {
			return p.failed(err)
		}
		p.beside(p.load)
	case action == "stop":
		p.mu.Lock()
		if p.underway() {
			p.drawing.cancel()
		}
		p.mu.Unlock()
	case action == "saidseen":
		p.closeSaid()
	case action == "answer" && n.Answer != nil:
		return p.answer(q.Question, q.Choice)
	case action == "accept" && n.Accept != nil:
		return p.once("accept", func() error {
			err := n.Accept(q.Revision, q.Digest)
			if err == nil {
				p.closeSaid()
			}
			return err
		})
	case action == "restore" && n.Restore != nil && q.Revision > 0:
		p.mu.Lock()
		underway := p.underway()
		p.mu.Unlock()
		if underway {
			return refused(errors.New("A map is being drawn. Wait for its end or stop it."))
		}
		return p.once("restore", func() error { return n.Restore(q.Revision) })
	case action == "conform" && n.Conform != nil:
		return p.once("conform", func() error {
			p.mu.Lock()
			digest, _ := p.snapshot["digest"].(string)
			p.mu.Unlock()
			report, err := n.Conform(p.ctx, "")
			if err == nil {
				p.mu.Lock()
				p.report, p.compared = &report, digest
				p.mu.Unlock()
			}
			return err
		})
	case action == "talk" && n.Point != nil:
		return p.hand(q, false)
	case action == "order" && n.Point != nil && p.around.Order != nil:
		return p.hand(q, true)
	case action == "point" && n.Point != nil:
		pointed, err := n.Point(p.ctx, q.Selection, q.Words)
		if err != nil {
			return p.failed(err)
		}
		if why := p.around.Pointed(q.Conversation, q.Name, pointed.Text); why != "" {
			return refused(errors.New(why))
		}
		return fields{"status": "done", "gone": append([]string{}, pointed.Gone...)}
	default:
		return refused(errors.New("This is not offered here."))
	}
	return fields{"status": "done"}
}

// closeSaid takes away what the last drawing said at its end.
func (p *Page) closeSaid() {
	p.mu.Lock()
	if p.drawing != nil && (p.drawing.state == "finished" || p.drawing.state == "same") {
		p.drawing = nil
	}
	p.mu.Unlock()
	p.changed()
}

// once carries out what must not run twice, and reads the map again.
func (p *Page) once(name string, f func() error) any {
	p.mu.Lock()
	if p.busy != "" {
		p.mu.Unlock()
		return refused(errors.New("This is being done already."))
	}
	p.busy = name
	p.mu.Unlock()
	p.changed()
	err := f()
	p.mu.Lock()
	p.busy = ""
	p.mu.Unlock()
	if err != nil {
		p.changed()
		return p.failed(err)
	}
	p.load()
	p.changed()
	return fields{"status": "done"}
}

// failed tells a changed map from every other failure, and reads it again.
func (p *Page) failed(err error) any {
	if !errors.Is(err, ErrMapChanged) {
		return refused(err)
	}
	p.beside(p.load)
	return fields{"status": "refused", "state": "changed", "text": ErrMapChanged.Error()}
}

// Running reports whether the map is being drawn or the code is being read.
func (p *Page) Running() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.underway() || p.index != nil && !p.index.Finished && !p.index.Failed
}

func (p *Page) readCode() any {
	p.mu.Lock()
	if p.index != nil && !p.index.Finished && !p.index.Failed {
		p.mu.Unlock()
		return refused(errors.New("The code is being read already."))
	}
	p.index = &IndexLine{Text: "Reading the code"}
	p.mu.Unlock()
	p.beside(func() {
		for line := range p.needs.Index(p.ctx) {
			p.mu.Lock()
			p.index = &line
			p.mu.Unlock()
			p.changed()
		}
		p.mu.Lock()
		if !p.index.Finished && !p.index.Failed {
			p.index = &IndexLine{Text: "The reading ended before it was done.", Failed: true}
		}
		p.mu.Unlock()
		if p.needs.Show != nil {
			p.load()
		}
	})
	p.changed()
	return fields{"status": "done"}
}

// underway needs mu.
func (p *Page) underway() bool { return p.drawing != nil && p.drawing.state == "running" }

// draw follows an engine that draws a map or, with its name, reads one part.
func (p *Page) draw(part string, who Builder, events func(context.Context) <-chan Event) any {
	p.mu.Lock()
	if p.underway() {
		p.mu.Unlock()
		return refused(errors.New("An engine works on the map already. Wait for its end or stop it."))
	}
	ctx, cancel := context.WithCancel(p.ctx)
	before, had := p.snapshot["revision"].(int)
	d := &drawing{part: part, who: who, state: "running", started: time.Now(), cancel: cancel}
	p.drawing = d
	p.mu.Unlock()
	p.beside(func() {
		defer cancel()
		for e := range events(ctx) {
			p.mu.Lock()
			p.next++
			d.take(e, "ask-"+strconv.Itoa(p.next))
			p.mu.Unlock()
			p.changed()
		}
		if p.needs.Show != nil {
			p.load()
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		d.question = nil
		switch {
		case d.state == "finished" && part == "" && had && p.state == "map" && p.snapshot["revision"] == before:
			// Nothing new came, and a map that only stays would not say so.
			d.state, d.progress, d.thinking = "same", "", false
			if !d.news {
				d.last = "" // it told how the drawing began
			}
		case d.state == "finished" && p.drawing == d && (part != "" || d.said == "" && d.last == ""):
			p.drawing = nil
		case d.state == "running" && ctx.Err() == nil:
			d.state, d.failure = "failed", "The drawing ended before the map was there."
			if part != "" {
				d.failure = "The reading ended before it was done."
			}
		case ctx.Err() != nil:
			d.state, d.failure = "stopped", ""
		}
	})
	p.changed()
	return fields{"status": "done"}
}

// take adds one event. It needs the page's mu.
func (d *drawing) take(e Event, card string) {
	if e.Kind == Asked && e.Question.Withdrawn {
		if d.question != nil && d.question.ID == e.Question.ID {
			d.question = nil
		}
		return
	}
	before := d.progress
	if e.Kind != Progress {
		d.worked = d.worked || e.Kind != Finished
		d.progress = ""
	}
	switch e.Kind {
	case Thinking:
		d.thinking = e.On
	case Progress:
		d.progress, d.news = e.Text, d.worked && !slices.Contains(d.lines, e.Text)
		d.lines = append(d.lines, e.Text)
	case ActivityStep:
		if e.Activity.State != "failed" {
			d.no = false
		} else if d.no || slices.Contains(d.refused, e.Activity.key()) {
			e.Activity.State = "declined" // what the user refused did not go wrong
		}
		for i, s := range d.steps {
			if e.Activity.ID != "" && s.ID == e.Activity.ID {
				if e.Activity.Title == "" {
					e.Activity.Title = s.Title
				}
				d.steps[i] = e.Activity
				return
			}
		}
		d.steps = append(d.steps, e.Activity)
		if len(d.steps) > stepsShown {
			d.steps = d.steps[1:]
		}
	case Asked:
		q := e.Question
		d.question, d.card, d.no = &q, card, false
	case Finished:
		d.state, d.said, d.last = "finished", strings.TrimSpace(e.Text), strings.TrimSpace(before)
		if d.last == d.said {
			d.last = ""
		}
	case Failed:
		d.state, d.failure = "failed", strings.TrimSpace(e.Text)
		if at, err := url.Parse(e.Button.Address); err == nil && (at.Scheme == "https" || at.Scheme == "http") && at.Host != "" {
			d.button = e.Button
		}
	}
}

func (a Activity) key() string {
	if a.ID != "" {
		return a.ID
	}
	return a.Title
}

// say keeps whether the user refused what was asked. The page's mu is held.
func (d *drawing) say(no bool) {
	d.no = no
	for _, s := range d.steps {
		if no && s.State == "started" {
			d.refused = append(d.refused, s.key())
		}
	}
}

func (p *Page) answer(card, choice string) any {
	p.mu.Lock()
	d := p.drawing
	if !p.underway() || d.question == nil || d.card != card {
		p.mu.Unlock()
		return refused(errors.New("This question is no longer open."))
	}
	asked := d.question
	d.say(slices.ContainsFunc(asked.Choices, func(c Choice) bool { return c.ID == choice && c.No }))
	p.mu.Unlock()
	if err := p.needs.Answer(asked.ID, choice); err != nil {
		p.mu.Lock()
		d.no, d.refused = false, nil
		p.mu.Unlock()
		return refused(err)
	}
	p.mu.Lock()
	if d.question == asked {
		d.question = nil
	}
	p.mu.Unlock()
	p.changed()
	return fields{"status": "done"}
}

func refused(err error) any { return fields{"status": "refused", "text": err.Error()} }

// once is what a line says without the names that it repeats: the two parts can
// use one thing in several ways.
func once(label string) string {
	verb, names := "", label
	if rest, uses := strings.CutPrefix(label, "uses "); uses {
		verb, names = "uses ", rest
	}
	var out []string
	for _, name := range strings.Split(names, ", ") {
		if !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return verb + strings.Join(out, ", ")
}
