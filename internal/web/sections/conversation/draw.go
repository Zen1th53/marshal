package conversation

import (
	"slices"
	"strconv"
	"strings"
	"time"
)

type fields = map[string]any

// reasonLabel stands before what an engine says about its question: its own words
// are no fact.
const reasonLabel = "The engine says"

// Card names what the buttons on the page belong to: the question, or the page.
func (c *Chat) Card() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.card()
}

func (c *Chat) card() string {
	if asked := c.open.asked; asked != nil {
		return asked.card
	}
	return c.open.page
}

// Draw returns the parts of the frame that belong to the conversation.
func (c *Chat) Draw(sign func(card, action string) string, sayMax int) map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := c.open
	e := c.engineOf(t)
	m := modelOf(e, t.model)
	effort := effortOf(m, t.effort)
	r := t.running()

	card := c.card()
	tokens := fields{"say": sign(card, "say")}
	run, attention := "ready", fields(nil)
	var decision any
	if r != nil {
		run = "working"
	}
	if t.asked != nil {
		title := "Marshal asks · " + lead(t.asked.Text)
		run = "needs-you"
		attention = fields{"remaining": 0}
		choices := []fields{}
		for i, choice := range t.asked.Choices {
			key, value := strconv.Itoa(i+1), "ask:"+strconv.Itoa(i)
			choices = append(choices, fields{"id": "card.choose", "value": value, "key": key, "label": choice.Label, "no": choice.No, "onlyWords": onlyWords(t.asked.Question, choice)})
			tokens["choice:card.choose/"+value] = sign(card, "choice:card.choose/"+value)
		}
		first := fields{"text": t.asked.Text}
		if plan := strings.TrimSpace(t.asked.Plan); plan != "" {
			first["plan"] = plan
		}
		lines := []fields{first}
		if why := strings.TrimSpace(t.asked.Reason); why != "" {
			lines = append(lines, fields{"label": reasonLabel, "text": why})
		}
		decision = fields{
			"kind": "ask", "title": title, "summary": "One press sends your answer.",
			"lines":    lines,
			"revision": card, "choices": choices,
			// Whether a No can say why.
			"words": c.needs.AnswerWith != nil,
			"since": stamp(t.asked.since),
		}
	}

	facts := fields{
		"generation": 1, "provider": e.ID,
		"model": fields{"current": m.ID, "chosenBy": chosenBy(t.chosen), "options": modelOptions(e)},
		"level": fields{"current": effort, "chosenBy": chosenBy(t.leveled), "options": levelsOf(e, m)},
		"mode":  c.drawMode(t, e),
		"can":   fields{"stop": true, "files": c.uploads != "", "find": c.needs.Files != nil, "copy": c.needs.Copy != nil},
	}
	if name := c.lastName(t, e, m); name != "" {
		facts["model"].(fields)["name"] = name
	}
	marshal := fields{"provider": e.ID, "model": m.ID, "effort": effort, "inUse": r != nil}
	c.drawTwo(t, facts, marshal)
	if t.size > 0 {
		facts["context"] = fields{"used": t.used, "size": t.size}
		marshal["contextUsed"], marshal["contextWindow"] = t.used, t.size
	}
	if r != nil {
		current := fields{"id": r.id, "state": "running", "startedAt": stamp(r.started)}
		if at := r.retryAt(); !at.IsZero() && t.asked == nil {
			current["retryAt"] = stamp(at)
		}
		facts["turn"] = current
	}
	if list := c.commandsOf(t, e); list != nil {
		facts["commands"] = list
	}
	engines := fields{}
	for _, other := range c.engines {
		first := modelOf(other, "")
		one := fields{
			"model": fields{"options": modelOptions(other)}, "coming": c.coming(other),
			"level": fields{"options": levelsOf(other, first)},
		}
		if c.needs.Two != nil {
			if says := c.advisingOf(other.ID).Text; says != "" {
				one["advises"] = says
			}
			one["unfit"] = c.unfit(other.ID) != ""
		}
		engines[other.ID] = one
	}
	if coming := c.coming(e); coming != "" {
		facts["coming"] = coming
	}
	from := max(0, len(t.turns)-turnsShown)
	turns := c.drawTurns(t.turns[from:])
	if n := len(turns); n > 0 {
		// Only the last failure is worth a sign-in.
		last := t.turns[len(t.turns)-1]
		c.addSignIn(last, turns[n-1], last.second != nil && last.second.state != "failed")
		if last.second != nil {
			c.addSignIn(last.second, turns[n-1]["second"].(map[string]any), !last.absent && last.state != "failed")
		}
	}
	if r != nil {
		waits := r.waitsFor(t.asked)
		if waits != "" {
			turns[len(turns)-1]["waits"] = waits
		}
		r.drawResting(t.asked, turns[len(turns)-1])
		if t.asked != nil {
			r.holdSteps(t.asked, turns[len(turns)-1])
		}
	}
	c.drawPresses(t, turns)
	thread := fields{"turns": turns}
	if len(t.turns) == 0 && c.trouble != "" {
		thread["note"] = c.trouble
	}
	status := fields{}
	if t.size > 0 {
		status["contextPct"] = percent(t.used, t.size)
	}
	if p := c.project; p.Branch != "" {
		status["repository"] = fields{"path": p.Folder, "branch": p.Branch, "dirty": p.Dirty, "added": p.Added, "removed": p.Removed, "pullRequest": p.PullRequest}
	}
	if last := t.last(); last != nil && !last.started.IsZero() && (r != nil || !last.untimed) {
		turn := fields{"startedAt": stamp(last.started)}
		if end := last.ended(); r == nil && !end.IsZero() {
			turn["endedAt"] = stamp(end)
		}
		status["turn"] = turn
	}
	if all, speed := t.spent(); all > 0 {
		status["tokens"] = all
		if speed > 0 {
			status["rate"] = speed
		}
	}
	console := fields{"run": run, "status": status}
	if attention != nil {
		console["attention"] = attention
	}
	if t.pointed != nil {
		facts["about"] = t.pointed.name
	}
	// By kept the page keeps what is written and not sent; id is another one each time a
	// conversation is opened.
	talking := fields{"id": t.page, "kept": t.kept, "oldest": from + 1, "queue": c.drawWaiting(t), "facts": facts}
	// The page may have loaded turns from before this frame when nothing was forgotten yet.
	var marked []string
	for _, r := range t.turns[:from] {
		if r.marked {
			marked = append(marked, r.id)
		}
	}
	if len(marked) > 0 {
		talking["withheld"] = marked
	}
	if t.empty() && c.last.ID != "" {
		talking["last"] = fields{"id": c.last.ID, "title": strings.Join(strings.Fields(c.last.Title), " ")}
	}
	return fields{
		"dismissed":    c.dismissed,
		"notices":      append([]string{}, c.notices...),
		"told":         c.drawTold(),
		"act":          fields{"card": card, "tokens": tokens, "sayMax": sayMax},
		"top":          fields{"project": c.project.Name},
		"console":      console,
		"thread":       thread,
		"conversation": talking,
		"marshal":      marshal,
		"engines":      engines,
		"decision":     decision,
		"folder":       c.project.Folder,
	}
}

// ended is when the last reply of a turn came to its end.
func (r *turn) ended() time.Time {
	if r.second != nil && !r.second.untimed && r.second.finished.After(r.finished) {
		return r.second.finished
	}
	return r.finished
}

func (c *Chat) addSignIn(r *turn, drawn map[string]any, beside bool) {
	if in := c.drawSignIn(r); in != nil {
		drawn["signIn"] = in
		if beside {
			in["beside"] = true // the other model has the message already
		}
		if in["state"] != "failed" {
			delete(drawn, "button")
		}
	}
}

// spent are the tokens of the last reply that told them, and how many it wrote
// in a second; 0 is not known. It needs mu.
func (t *talk) spent() (tokens, speed int) {
	for _, r := range slices.Backward(t.turns) {
		f := r.facts
		if tokens = f.TokensIn + f.TokensOut; tokens > 0 {
			return tokens, r.rate()
		}
	}
	return 0, 0
}

func (r *turn) rate() int {
	if took := r.took().Seconds(); took >= 1 {
		return int(float64(r.facts.TokensOut)/took + .5)
	}
	return 0
}

// percent is how full a conversation is, the one figure of every place: rounded
// down, and at least 1 once something is in it.
func percent(used, size int) int {
	if used <= 0 {
		return 0
	}
	return min(max(100*used/size, 1), 100)
}

func chosenBy(user bool) string {
	if user {
		return "owner"
	}
	return "default"
}

// drawMode shows the permission modes of e, only with the names it gives. Where
// nothing was chosen the engine's own start mode counts. It needs mu.
func (c *Chat) drawMode(t *talk, e Engine) fields {
	current := c.modeOf(t, e)
	var options []fields // nil while they are not known
	if e.Modes != nil {
		options = []fields{}
	}
	if current == "" {
		current = e.startMode()
	}
	for _, m := range e.Modes {
		options = append(options, fields{"id": m.ID, "name": m.Name, "meaning": m.About})
	}
	return fields{"current": current, "chosenBy": chosenBy(t.modes[e.ID].next), "options": options}
}

// coming says why the models of an engine are not known yet; empty when they are, or
// when nobody asks for them now. It needs mu.
func (c *Chat) coming(e Engine) string {
	if len(e.Models) > 0 {
		return ""
	}
	if e.Models != nil {
		return e.Coming // none yet, and something is still being done for them
	}
	if e.Coming != "" || !c.looking {
		return e.Coming
	}
	return "Marshal is asking the engine for them. The first time this can take a minute."
}

// levelsOf are the thinking levels of a model; nil while they are not known.
func levelsOf(e Engine, m Model) []fields {
	if !e.levels(m) {
		return nil
	}
	options := effortOptions(m)
	for _, option := range options {
		if option["id"] == m.Effort {
			option["isDefault"] = true
		}
	}
	return options
}

// modelOptions is nil while the models are not known.
func modelOptions(e Engine) []fields {
	if e.Models == nil {
		return nil
	}
	out := []fields{}
	for _, m := range e.Models {
		one := fields{"id": m.ID, "name": m.Name, "meaning": m.Meaning}
		if m.Efforts != nil {
			one["efforts"] = effortOptions(m)
		}
		out = append(out, one)
	}
	return out
}

func effortOptions(m Model) []fields {
	out := []fields{}
	for _, e := range m.Efforts {
		out = append(out, fields{"id": e.ID, "name": e.Name, "meaning": ""})
	}
	return out
}

func (r *turn) why() string {
	if why := strings.TrimSpace(r.failure); why != "" {
		return why
	}
	return "The engine stopped before it was done"
}

// ended closes a sentence.
func ended(why string) string {
	if !strings.ContainsAny(why[len(why)-1:], ".!?") && !strings.HasSuffix(why, "…") {
		why += "."
	}
	return why
}

// advice says why a reply ended early, and what to do about it.
func (r *turn) advice() string {
	why := ended(r.why())
	if r.state != "failed" {
		return why
	}
	if r.missing || r.held {
		return why // it is not here the next time either, or is kept back again
	}
	return why + " Send your message again."
}

// waitsFor says what a running reply waits for, when the engine does not work now: the
// user, or a limit, which a line of progress tells.
func (r *turn) waitsFor(asked *question) string {
	if asked != nil {
		return "Waiting for your answer"
	}
	if b := r.now(); b != nil && b.kind == "progress" && waitsForLimit(b.text) {
		return "Waiting"
	}
	return ""
}

// holdSteps lets the clocks of the steps stand while a question waits for the user.
func (r *turn) holdSteps(asked *question, drawn fields) {
	for i, b := range r.blocks {
		if b.kind == "tool_use" && b.state == "running" && !b.started.IsZero() {
			drawn["blocks"].([]fields)[i]["tookMs"] = max(0, latest(asked.since, b.started).Sub(b.started)-b.waited).Milliseconds()
		}
	}
}

// commandsOf are the engine's own functions; nil while they are not known.
func (c *Chat) commandsOf(t *talk, e Engine) []fields {
	known, told := c.commands[e.ID]
	if !told && t.early() {
		known, told = c.commands[""]
	}
	if !told {
		known = e.Commands
	}
	if known == nil {
		return nil
	}
	out := []fields{}
	for _, one := range known {
		if name := strings.TrimPrefix(strings.TrimSpace(one.Name), "/"); name != "" {
			out = append(out, fields{"name": name, "description": one.About, "hint": one.Hint})
		}
	}
	return out
}

func stamp(at time.Time) string { return at.UTC().Format(time.RFC3339Nano) }

func (c *Chat) drawTurns(turns []*turn) []map[string]any {
	out := []map[string]any{}
	for _, r := range turns {
		t := drawTurn(r)
		c.drawSecond(r, t)
		out = append(out, t)
	}
	return out
}

func drawTurn(r *turn) map[string]any {
	blocks := []fields{}
	now := r.now()
	for _, b := range r.blocks {
		at := fields{"id": b.id, "kind": b.kind, "state": b.state, "text": b.text}
		if b.kind == "progress" || b.kind == "retry" {
			at["kind"], at["note"] = "note", b.kind
		}
		if b.exchange != nil {
			at["exchange"] = "heading"
		} else if b.outcome {
			at["exchange"] = "outcome"
		}
		if b.quiet > 0 && b.state == "running" {
			at["quiet"] = quietWords(b.quiet)
		}
		if b.command != "" {
			at["command"] = b.command
		}
		if b.output != "" || b.change != "" {
			at["hasOutput"], at["outputCut"], at["change"] = true, b.cut, b.change != ""
		}
		if !b.started.IsZero() {
			at["at"] = stamp(b.started.Add(b.waited))
			if b.state != "running" {
				at["tookMs"] = b.took.Milliseconds()
			}
		}
		if b == now && inLine(b) {
			at["inLine"] = true
		}
		blocks = append(blocks, at)
	}
	t := fields{"id": r.id, "kept": r.kept, "old": r.old, "state": r.state, "prompt": r.prompt, "blocks": blocks, "engine": r.engine, "model": r.model}
	if len(r.after) > 0 {
		t["after"] = r.after
	}
	if r.withheld {
		t["withheld"] = true
	}
	if r.idle {
		t["unchanged"] = true
	}
	if len(r.steps) > 0 {
		t["steps"] = r.drawSteps()
	}
	if name := r.with.shownName(); name != "" {
		t["about"] = name
	}
	if r.facts.Engine != "" {
		t["engine"] = r.facts.Engine
	}
	if r.facts.Model != "" {
		t["model"] = r.facts.Model
	}
	// The engine's word for its default does not say which model answered.
	if r.real != "" && (r.facts.Model == "" || r.facts.Model == r.model || strings.HasPrefix(strings.ToLower(r.facts.Model), "default")) {
		t["model"] = r.real
	}
	if r.thinking {
		t["thinking"] = true
	}
	if r.goes() {
		t["does"] = r.does()
		if since := r.silent(); !since.IsZero() {
			t["silentSince"], t["heard"] = stamp(since), r.heard
			if r.processAlive != nil {
				t["processAlive"] = *r.processAlive
			}
		}
	}
	// The page writes text out that comes in blocks, but not that of another window, nor
	// what still comes after Stop.
	if r.followed || r.stopping {
		t["atOnce"] = true
	}
	if !r.started.IsZero() {
		t["startedAt"] = stamp(r.started)
	}
	if !r.finished.IsZero() && !r.untimed {
		t["finishedAt"] = stamp(r.finished)
		if r.discusses() {
			t["tookMs"] = r.took().Milliseconds()
		}
	}
	if r.facts.TokensIn > 0 {
		t["inputTokens"] = r.facts.TokensIn
	}
	if r.facts.TokensOut > 0 {
		t["outputTokens"] = r.facts.TokensOut
		if speed := r.rate(); speed > 0 {
			t["rate"] = speed
		}
	}
	if r.cut != "" {
		t["cut"] = r.cut
	}
	if r.state == "failed" || r.failure != "" {
		t["advice"] = r.advice()
		t["failure"] = r.failure
		t["limited"] = r.limited || r.held || usageLimit(r.failure) // that is no fault to report
		if r.missing {
			t["missing"] = true
		}
		if r.button.Title != "" {
			t["button"] = fields{"title": r.button.Title, "address": r.button.Address}
		}
	}
	return t
}
