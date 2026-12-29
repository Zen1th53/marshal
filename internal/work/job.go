package work

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/work/language"
	"github.com/Zen1th53/marshal/internal/work/plain"
	"github.com/Zen1th53/marshal/internal/work/review"
	"github.com/Zen1th53/marshal/internal/work/steps"
)

// patience is how long an engine may take to end its reply after a stop, and how
// long a reader may take for one event after it.
var patience = 5 * time.Second

// job is one plan, build or review that runs. It keeps its events, so it never
// waits for a reader, and a run can be watched again from its start.
type job struct {
	repair       func(said string) string // next order after checking the first result
	branch       string
	orderedFiles []string
	scope        TreeHead // set before opening a worker
	about
	id     string
	ctx    context.Context // ended when it was stopped
	cancel context.CancelFunc
	began  time.Time

	mu      sync.Mutex
	events  []Event
	ended   bool
	final   *kept         // unsaved final record, retried on the next read
	done    chan struct{} // closed when ended
	grown   chan struct{} // closed and replaced when events or ended change
	session Session       // nil when none is open

	admitted time.Time          // when a worker took a place
	waits    string             // why it has not started yet
	asked    []Question         // what the engine waits for
	agreed   bool               // the user has said Yes to its start
	left     *unanswered        // a question that the engine did not wait for, asked again here
	place    *unanswered        // the question where in the tree it belongs
	allowed  []string           // files that the user let the engine change when it asked
	start    chan<- startAnswer // takes the answer whether it may start; nil when nobody is asked that
	heard    time.Time          // the last sign of life
	silent   bool
	still    time.Time       // as Run.Still
	under    map[string]bool // the steps of the engine that have begun and not ended
	helpers  []Activity      // those that the engine gave work to
	printed  int             // how much Output and Change its events have, in bytes

	mode   Mode           // the permission mode that its session was in last
	over   string         // why Marshal itself ended it
	cutAt  int            // after how many minutes it was ended for its time, or 0
	closed bool           // that was the end of Marshal
	with   EngineChoice   // who does it, as it is settled
	named  []plain.Folder // how a reviewer's findings name files
	then   func()         // what follows once it has ended
	key    string         // names its session for the engine
	mailbox
}

// about says what a job is.
type about struct {
	what    string // as in Happening
	run     string // the run it is about; a build is a run itself
	title   string
	chat    bool   // ordered in the chat
	keep    bool   // its events are kept for Watch after its end
	stays   bool   // it waits for words from its start
	account string // see Opening.Account
	terms   Terms

	// A build that has no place in the tree yet, so there is no run of it: what it is to do, and
	// when the words of that were written. unborn is guarded by the lock of the job.
	unborn bool
	task   Task
	said   time.Time
}

func newID() string {
	b := make([]byte, 4)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// closedWords is how something ended that the end of Marshal cut off.
const closedWords = "ended before it was done, because Marshal was closed."

// begin runs do as a job. What do returns is the last event. Ending ctx stops the
// job.
func (h *Head) begin(ctx context.Context, a about, do func(context.Context, *job) Event) (*job, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return nil, errors.New("Marshal is closing.")
	}
	inner, cancel := context.WithCancel(ctx)
	j := &job{about: a, id: newID(), ctx: inner, cancel: cancel, began: time.Now(), done: make(chan struct{}), grown: make(chan struct{}), heard: time.Now()}
	j.talk = a.stays
	j.poke, j.hurry = make(chan struct{}, 1), make(chan struct{}, 1)
	if a.what == "build" {
		j.run = j.id
		j.waits = "Waiting to start."
	}
	h.jobs[j.id] = j
	h.wait.Add(1)
	go func() {
		defer h.wait.Done()
		defer cancel()
		first := "started"
		if a.terms.ask {
			first = asksWords
		}
		if a.what != "build" || a.terms.ask {
			h.note(j.id, j.about, first)
			h.tell(j.about, first)
		}
		last := do(inner, j)
		if last.Stopped {
			last.Text = cmp.Or(last.Text, j.why())
			last.Closed = j.cutOff()
		}
		how := "finished"
		switch {
		case last.Kind == Failed:
			how = "failed: " + last.Text
		case last.Closed:
			how = closedWords
		case last.Stopped && last.Text == saidNo:
			how = noWords
		case last.Stopped:
			how = "stopped"
		}
		born := !j.isUnborn()
		if born { // else it is only an order that did not begin
			h.note(j.id, j.about, how) // before it counts as ended, so that its receipt is never without its end
		}
		j.end(last)
		if !a.keep || !born {
			h.mu.Lock()
			delete(h.jobs, j.id)
			h.mu.Unlock()
		}
		h.wake()
		if born {
			h.tell(j.about, how)
		}
		if j.then != nil {
			j.then()
		}
	}()
	return j, nil
}

// wake lets the runs that wait look again whether they can start.
func (h *Head) wake() {
	h.mu.Lock()
	defer h.mu.Unlock()
	close(h.moved)
	h.moved = make(chan struct{})
	h.changed()
}

// refuse is the stream of something that could not start.
func refuse(sentence string) <-chan Event {
	out := make(chan Event, 1)
	out <- Event{Kind: Failed, Text: sentence}
	close(out)
	return out
}

// why says why Marshal itself ended the job, or nothing.
func (j *job) why() string {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.over
}

// cutOff reports whether that was the end of Marshal.
func (j *job) cutOff() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.closed
}

func (j *job) does(with EngineChoice) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.with = with
}

func (j *job) tell(e Event) { j.add(e, false) }
func (j *job) end(e Event)  { j.add(e, true) }

func (j *job) add(e Event, last bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.ended {
		return // nothing comes after the last event
	}
	e.Job = j.id
	if e.Kind == ActivityStep && e.Activity.Output != "" {
		var cut bool
		e.Activity.Output, cut = steps.Ending(e.Activity.Output, mostOutput)
		e.Activity.Cut = e.Activity.Cut || cut
		j.printed += len(e.Activity.Output)
	}
	if e.Kind == ActivityStep && e.Activity.Change != "" {
		e.Activity.Change = steps.Shortened(e.Activity.Change, mostOutput)
		j.printed += len(e.Activity.Change)
	}
	j.events = append(j.events, e)
	if j.printed > mostPrinted {
		j.events, j.printed = thinned(j.events, mostPrinted/2)
	}
	j.ended = last
	if last {
		close(j.done)
	}
	close(j.grown)
	j.grown = make(chan struct{})
}

// What the events of one job keep at most of what its commands printed and of what was
// changed, in bytes: of one step, and of all. They stay as long as this Marshal runs.
const (
	mostOutput  = 64 << 10
	mostPrinted = 4 << 20
)

// thinned leaves out what the oldest steps printed and changed, until the rest is at most
// most bytes. The list is a new one, because a reader may be at the old one.
func thinned(events []Event, most int) (all []Event, left int) {
	all = slices.Clone(events)
	full := false
	for i := len(all) - 1; i >= 0; i-- {
		a := &all[i].Activity
		if a.Output == "" && (a.Change == "" || a.Change == steps.NoChange) {
			continue
		}
		if full = full || left+len(a.Output)+len(a.Change) > most; full {
			a.Cut = a.Cut || a.Output != ""
			if a.Output = ""; a.Change != "" {
				a.Change = steps.NoChange
			}
			continue
		}
		left += len(a.Output) + len(a.Change)
	}
	return all, left
}

func (j *job) step(id, title string, state ActivityState) {
	j.tell(Event{Kind: ActivityStep, Activity: Activity{ID: "marshal-" + id, Title: title, State: state}})
}

// watch streams the events from the first one on. When ctx ends, the stream ends
// at once, or, toEnd, still brings what is left to a reader who reads.
func (j *job) watch(ctx context.Context, toEnd bool) <-chan Event {
	out := make(chan Event)
	go func() {
		defer close(out)
		for sent := 0; ; {
			j.mu.Lock()
			fresh, ended, grown := j.events[sent:], j.ended, j.grown
			j.mu.Unlock()
			for _, e := range fresh {
				select {
				case out <- e:
				case <-ctx.Done():
					if !toEnd {
						return
					}
					select {
					case out <- e:
					case <-time.After(patience):
						return
					}
				}
			}
			sent += len(fresh)
			if ended {
				return
			}
			if toEnd {
				<-grown // the end of ctx ends the job, and its last events come still
				continue
			}
			select {
			case <-grown:
			case <-ctx.Done():
				return
			}
		}
	}()
	return out
}

func (h *Head) job(id string) *job {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.jobs[id]
}

// Stop ends one plan, build or review. It returns at once; the stream ends with
// Finished and Stopped. What a worker made so far is kept in its branch.
func (h *Head) Stop(jobID string) {
	if j := h.job(jobID); j != nil {
		j.cancel()
	}
}

// StopAll ends every plan, build, review and check that runs here, and says how
// many there were. What the workers made so far is kept in their branches.
func (h *Head) StopAll() int {
	jobs := h.running()
	for _, j := range jobs {
		j.cancel()
	}
	return len(jobs)
}

// running are the jobs that have not ended, the oldest first.
func (h *Head) running() []*job {
	h.mu.Lock()
	defer h.mu.Unlock()
	var jobs []*job
	for _, j := range h.jobs {
		j.mu.Lock()
		if !j.ended {
			jobs = append(jobs, j)
		}
		j.mu.Unlock()
	}
	slices.SortFunc(jobs, func(a, b *job) int { return a.began.Compare(b.began) })
	return jobs
}

// Answer passes the clicked choice of a question on. The text of an error is a
// sentence for the user.
func (h *Head) Answer(jobID, question, choice string) error {
	j := h.job(jobID)
	if j == nil {
		return errors.New("This question is not open any more.")
	}
	if j.clicked(question, startAnswer{choice: choice}) || j.placed(question, choice) || j.answers(question, choice) {
		return nil
	}
	j.mu.Lock()
	s, again := j.session, j.left != nil && j.left.ID == question
	at := slices.IndexFunc(j.asked, func(q Question) bool { return q.ID == question })
	var q Question
	if at >= 0 {
		q = j.asked[at]
	}
	j.mu.Unlock()
	if s == nil || at < 0 || again {
		return errors.New("This question is not open any more.")
	}
	if err := h.needs.Engine.Answer(s, question, choice); err != nil {
		return err
	}
	j.mu.Lock()
	j.allow(q, choice)
	j.mu.Unlock()
	h.removeQuestion(j, question)
	return nil
}

// question is one that waits for the user, or nil.
func (j *job) question(id string) *Question {
	j.mu.Lock()
	defer j.mu.Unlock()
	for _, q := range j.asked {
		if q.ID == id {
			return &q
		}
	}
	return nil
}

func (h *Head) removeQuestion(j *job, question string) {
	j.mu.Lock()
	j.asked = slices.DeleteFunc(j.asked, func(q Question) bool { return q.ID == question })
	j.heard = time.Now()
	if len(j.asked) == 0 && j.session != nil { // it may have ended meanwhile
		h.awake.Works(j.id, true)
	}
	j.mu.Unlock()
	h.changed()
}

// chosenFor is who does a job. The order of a conversation is complete.
func (h *Head) chosenFor(j *job, role Role, c EngineChoice) (EngineChoice, error) {
	if j.terms.Exact && c.Engine != "" {
		return c, nil
	}
	return h.settledFor(role, c)
}

// settledFor is settled with the user's own choice for workers before the rest.
func (h *Head) settledFor(role Role, c EngineChoice) (EngineChoice, error) {
	if role == Worker && h.needs.Worker != nil {
		usual := h.needs.Worker(c.Engine)
		c.Engine = cmp.Or(c.Engine, usual.Engine)
		if usual.Engine == "" || c.Engine == usual.Engine {
			c.Model = cmp.Or(c.Model, usual.Model)
			if c.Model == usual.Model {
				c.Effort = cmp.Or(c.Effort, usual.Effort)
			}
		}
	}
	return h.settled(c)
}

// settled fills in what an order leaves open, from Needs.Start. A model belongs
// to its engine and an effort to its model, so they are taken only together.
func (h *Head) settled(c EngineChoice) (EngineChoice, error) {
	if h.needs.Start != nil && (c.Engine == "" || c.Model == "" || c.Effort == "") {
		start := h.needs.Start()
		c.Engine = cmp.Or(c.Engine, start.Engine)
		if c.Engine == start.Engine {
			c.Model = cmp.Or(c.Model, start.Model)
			if c.Model == start.Model {
				c.Effort = cmp.Or(c.Effort, start.Effort)
			}
		}
	}
	if c.Engine == "" {
		return c, errors.New("No engine is chosen for this work yet.")
	}
	return c, nil
}

// open opens a session. What the engine says until it is open goes to the reader.
func (h *Head) open(ctx context.Context, j *job, role Role, folder string, choice EngineChoice, env []string, resume string) (Session, error) {
	var mu sync.Mutex
	opened := false
	defer func() { mu.Lock(); opened = true; mu.Unlock() }()
	say := func(line string) {
		mu.Lock()
		defer mu.Unlock()
		if line != "" && !opened { // a late line would stand in the reply
			h.hear(j)
			j.tell(Event{Kind: Progress, Text: line})
		}
	}
	opening := Opening{Role: role, Folder: folder, Engine: choice, Account: j.account, Mode: j.terms.Mode, Say: say, Env: env, Resume: resume}
	if role == Worker && j.scope.Folder != "" {
		return h.needs.OpenWorker(ctx, opening, j.scope)
	}
	return h.needs.Engine.OpenFor(ctx, opening)
}

// modeOf is the permission mode of a job's session, or the last one it was in. A
// change is told in the job's stream.
func (h *Head) modeOf(j *job) Mode {
	j.mu.Lock()
	s, last := j.session, j.mode
	j.mu.Unlock()
	if s == nil || h.needs.Engine.Mode == nil {
		return last
	}
	now := h.needs.Engine.Mode(s)
	if now == (Mode{}) {
		return last
	}
	j.mu.Lock()
	changed := j.mode != now
	j.mode = now
	j.mu.Unlock()
	if changed {
		j.tell(Event{Kind: ModeIs, Mode: now})
	}
	return now
}

// keyOf is the name of a job's session for the engine, or the last one it had.
func (h *Head) keyOf(j *job, s Session) string {
	key := ""
	if h.needs.Engine.Key != nil {
		key = h.needs.Engine.Key(s)
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	j.key = cmp.Or(key, j.key)
	return j.key
}

// mostText is how much of a reply is kept, in bytes. The stream has all of it.
const mostText = 1 << 20

// converse opens a new session in folder, sends one message, passes the reply
// on, and closes the session. What the user says to a worker meanwhile is sent
// after it. The message ends with the language to write in, after everything that may
// be in another one. env is for the commands of the engine. It returns the whole text
// and the last event, which it does not pass on.
func (h *Head) converse(ctx context.Context, j *job, role Role, folder string, choice EngineChoice, spoken language.Language, m Message, env ...string) (string, Event) {
	return h.converseFrom(ctx, j, earlier{}, role, folder, choice, spoken, m, env...)
}

// earlier is a session to go on with. text is the message for it; when the engine does
// not have it any more, a new one gets the other message.
type earlier struct{ key, text string }

// converseFrom is converse in an earlier session, when there is one.
func (h *Head) converseFrom(ctx context.Context, j *job, old earlier, role Role, folder string, choice EngineChoice, spoken language.Language, m Message, env ...string) (string, Event) {
	stopped := Event{Kind: Finished, Stopped: true, Facts: Facts{Engine: choice.Engine, Model: choice.Model}}
	j.does(choice)
	h.changed()
	if ctx.Err() != nil {
		return "", stopped
	}
	if h.needs.Known != nil {
		if known := strings.TrimSpace(h.needs.Known(m.Text)); known != "" {
			m.Text += "\n\nWhat Marshal remembers of this project:\n" + known
		}
	}
	held, rule, err := h.tree()
	if err != nil {
		return "", Event{Kind: Failed, Text: err.Error()}
	}
	h.hear(j)
	s, err := h.open(ctx, j, role, folder, choice, env, old.key)
	if failure := (*Failure)(nil); old.key != "" && errors.As(err, &failure) && failure.Gone && !failure.AccountGone {
		j.step("reopen", "The engine does not have the worker's own session any more, so a new one gets its report", ActivityDone)
		old = earlier{}
		j.mu.Lock()
		j.key = ""
		j.mu.Unlock()
		_ = h.change(j.run, func(k *kept) { k.Key = "" })
		s, err = h.open(ctx, j, role, folder, choice, env, "")
	}
	if old.key != "" {
		m.Text = old.text
	}
	instruction := ""
	if held && rule != "" {
		instruction = "\n\n" + rule
	}
	if held && role == Worker && j.scope.Folder != "" {
		instruction += "\n\n" + h.workerInstruction(j.scope, j.orderedFiles)
	}
	if role == Worker && j.branch != "" {
		instruction += "\nYour Git branch is " + j.branch + ". Stay on it."
	}
	m.Text += instruction
	m.Text += "\n\n" + spoken.Remind()
	if err != nil {
		if ctx.Err() != nil {
			return "", stopped
		}
		last := Event{Kind: Failed, Text: err.Error()}
		var failure *Failure
		if errors.As(err, &failure) {
			last.AccountGone = failure.AccountGone
			last.Button, last.Limit = failure.Button, limitOf(failure.Limit, choice.Engine)
		}
		return "", last
	}
	j.mu.Lock()
	j.session = s
	j.mu.Unlock()
	if mode, key := h.modeOf(j), h.keyOf(j, s); (mode != (Mode{}) || key != "") && j.what == "build" {
		_ = h.change(j.run, func(k *kept) { k.Mode, k.Key = cmp.Or(mode, k.Mode), key }) // for another Marshal, and for after a crash
	}
	h.awake.Works(j.id, true)
	if j.what == "build" { // else the last step still speaks of the folder while it writes
		j.step("begun", "The worker has begun", ActivityDone)
	}
	defer func() {
		h.modeOf(j)
		h.keyOf(j, s) // some engines name it only with the first answer
		j.mu.Lock()
		j.session = nil
		if ctx.Err() == nil { // else nobody has answered, and whoever looks at Jobs shall not take it for that
			j.asked = nil
		}
		j.mu.Unlock()
		h.awake.Works(j.id, false)
		h.needs.Engine.Close(s)
	}()

	var text strings.Builder
	var sum Facts
	var plainly *review.Reader // the user reads along; what Marshal reads stays as it is
	if role == Reviewer {
		plainly = &review.Reader{}
	}
	for h.rest(ctx, j); ; {
		if ctx.Err() != nil {
			j.shutBox()
			return text.String(), stopped
		}
		last, open, cutOff := h.reply(ctx, j, s, m, &text, plainly, stopped)
		j.tellRest(plainly, "")
		last.Limit = limitOf(last.Limit, choice.Engine)
		sum.TokensIn += last.Facts.TokensIn
		sum.TokensOut += last.Facts.TokensOut
		sum.Duration += last.Facts.Duration
		last.Facts.TokensIn, last.Facts.TokensOut, last.Facts.Duration = sum.TokensIn, sum.TokensOut, sum.Duration
		if ctx.Err() != nil {
			j.shutBox()
			return text.String(), last
		}
		words, more := "", false
		if open != nil && role == Worker && !cutOff && last.Kind == Finished && !last.Stopped {
			words = h.askAgain(ctx, j, *open)
			more = words != "" && ctx.Err() == nil
		}
		if !more {
			words, more = h.next(ctx, j, last, cutOff)
		}
		if !more && last.Kind == Finished && !last.Stopped && ctx.Err() == nil && j.repair != nil {
			words = j.repair(text.String())
			j.repair = nil
			if words != "" && ctx.Err() == nil {
				text.WriteString(afterRepair)
				j.mu.Lock()
				j.shut = false
				j.mu.Unlock()
				more = true
			}
		}
		if !more {
			if ctx.Err() != nil {
				last = Event{Kind: Finished, Stopped: true, Facts: last.Facts}
			}
			return text.String(), last
		}
		m = Message{Text: words + instruction + "\n\n" + h.replyLanguage(spoken).Remind()}
	}
}

// afterRepair stands between what an engine wrote first and what it wrote when it was sent back.
const afterRepair = "\n\nAfter repair:\n"

// afterReport is what an engine wrote last: what stands before a repair can be settled by it.
func afterReport(report string) string {
	if _, last, ok := strings.Cut(report, afterRepair); ok {
		return last
	}
	return report
}

// limitOf is a limit with the name of the engine that it is of.
func limitOf(l *Limit, engine string) *Limit {
	if l == nil || l.Engine != "" {
		return l
	}
	named := *l
	named.Engine = engine
	return &named
}

// reply sends one message and passes the reply on. It returns its last event, the question that
// the engine left open with it, and whether the user's words have cut it off.
func (h *Head) reply(ctx context.Context, j *job, s Session, m Message, text *strings.Builder, plainly *review.Reader, stopped Event) (last Event, open *Question, cutOff bool) {
	// The engine is first asked to stop, and cut off only when it does not.
	sending, cut := context.WithCancel(context.WithoutCancel(ctx))
	defer cut()
	j.mu.Lock()
	j.heard, j.still, j.under = time.Now(), time.Time{}, map[string]bool{}
	j.mu.Unlock()
	stream := h.needs.Engine.Send(sending, s, m)
	apart := true // something else came since the last piece of text
	stop, late := ctx.Done(), (<-chan time.Time)(nil)
	for {
		select {
		case <-stop:
			stop, late = nil, time.After(patience)
			go h.needs.Engine.Cancel(s)
		case <-late:
			if ctx.Err() == nil {
				return Event{Kind: Finished, Stopped: true}, nil, true
			}
			return stopped, nil, false
		case <-j.hurry:
			cutOff = true
			if j.sendsAgain() && late == nil { // one that stands still may not hear this either
				late = time.After(patience)
			}
			go h.needs.Engine.Cancel(s)
		case e, more := <-stream:
			if e.Kind != Progress { // that can say that nothing is heard
				h.hear(j)
			}
			if e.Kind != Finished && e.Kind != Withdrawn {
				open = nil // the engine goes on after it, so it has settled that itself
			}
			switch {
			case ctx.Err() != nil && (!more || e.Kind == Finished || e.Kind == Failed):
				if more && e.Facts.Engine != "" {
					stopped.Facts = e.Facts
				}
				return stopped, nil, false
			case !more:
				return Event{Kind: Failed, Text: "The engine ended before its answer was complete."}, nil, false
			case e.Kind == Finished || e.Kind == Failed:
				return e, open, cutOff
			case e.Kind == TextPiece:
				if text.Len() < mostText {
					if apart && text.Len() > 0 {
						text.WriteString("\n")
					}
					text.WriteString(e.Text)
				}
				apart = false
				if plainly != nil {
					for _, p := range plainly.Read(e.Text) {
						j.tellPart(p)
					}
					continue
				}
			case e.Kind == ToDo || e.Kind == Progress: // it can come in the middle of a sentence
			default:
				apart = true
				j.tellRest(plainly, "\n")
				h.modeOf(j) // what the engine does or asks can change it
				if e.Kind == Withdrawn {
					open = j.question(e.Question.ID)
					h.removeQuestion(j, e.Question.ID)
				} else if e.Kind == Asked {
					e.Question.At = time.Now()
					j.mu.Lock()
					j.asked = append(j.asked, e.Question)
					h.awake.Works(j.id, false) // it waits for the user
					j.mu.Unlock()
					h.changed()
				}
			}
			j.tell(e)
			if e.Kind == ActivityStep {
				j.goesOn(e.Activity)
			}
			if e.Kind == ActivityStep && e.Activity.Helper {
				j.help(e.Activity)
			}
		}
	}
}

// tellRest tells what the reader of a review still holds back.
func (j *job) tellRest(plainly *review.Reader, end string) {
	if plainly == nil {
		return
	}
	if p := plainly.Rest(); p.Text != "" {
		p.Text += end
		j.tellPart(p)
	}
}

func (j *job) tellPart(p review.Part) {
	j.tell(Event{Kind: TextPiece, Text: p.Text, Found: findings(p.Found, j.named)})
}

// help notes a helper of the engine, or a new state of one, and tells the list.
func (j *job) help(a Activity) {
	j.mu.Lock()
	at := slices.IndexFunc(j.helpers, func(old Activity) bool { return old.ID == a.ID })
	if at < 0 {
		at = len(j.helpers)
		j.helpers = append(j.helpers, a)
	}
	a.Title = cmp.Or(a.Title, j.helpers[at].Title)
	j.helpers[at] = a
	var all []Step
	for _, one := range j.helpers {
		all = append(all, Step{Title: one.Title, State: one.State})
	}
	j.mu.Unlock()
	j.tell(Event{Kind: Helpers, Steps: all})
}

// goesOn notes whether a step of the engine is under way.
func (j *job) goesOn(a Activity) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if id := cmp.Or(a.ID, a.Title); a.State == ActivityStarted {
		j.under[id] = true
	} else {
		delete(j.under, id)
	}
}

// hear notes a sign of life.
func (h *Head) hear(j *job) {
	j.mu.Lock()
	was, still := j.silent, !j.still.IsZero()
	j.heard, j.silent, j.still = time.Now(), false, time.Time{}
	j.mu.Unlock()
	if was || still {
		h.changed()
	}
	if was {
		j.step("silent", "The worker is heard again", ActivityDone)
	}
}

func (h *Head) replyLanguage(order language.Language) language.Language {
	if h.needs.ReplyLanguage == nil {
		return order
	}
	return order.WithPreference(h.needs.ReplyLanguage())
}
