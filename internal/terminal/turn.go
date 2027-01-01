package terminal

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/terminal/editor"
	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

// stoppedWord stands under a reply that was stopped.
const (
	stoppedWord = "Stopped"
	between     = " · "
)

// stoppedFacts reports whether a line of facts says already that the reply was
// stopped.
func stoppedFacts(e screen.Entry) bool {
	return e.Kind == screen.Facts && strings.HasPrefix(e.Text, stoppedWord)
}

// talk is what is said in one place: in the conversation, or in one job of the
// functions. The window shows one at a time.
type talk struct {
	conversation string // where the next message goes, "" for a new one
	entries      []screen.Entry
	facts        map[int]Facts       // of the lines of facts, by the key of their entry
	buttons      map[int]Button      // of failures, in the same way
	signIns      map[int]SignInPlace // as well
	turn         *turn               // nil while no reply is coming
	trouble      bool                // the last reply failed
	limited      bool                // with trouble: a used-up limit was all that was wrong
	progress     string              // what is being done before the reply can begin
	job          *job                // nil for the conversation
	last         Message             // the last one that was sent here
	turns        map[int]string      // what Needs calls a turn, by the key of its message
	cut          cutOff              // the last reply, when Marshal ended before it did
	beside       *talk               // the reply of the second model, while a turn of both is coming
	exchanges    map[int]Exchange    // of the lines above the words of an exchange, by the key of their entry
	heads        map[int]head        // of the names over replies, by the key of their entry
}

// turn is a reply that is coming.
type turn struct {
	held     bool   // Marshal kept the message back, so no engine was asked
	excused  bool   // the failure says why there is no reply: a limit or a sign-in
	id       string // shared by both replies, including when only the second answers
	cut      bool   // Marshal ended before the reply was complete
	cancel   context.CancelFunc
	closed   chan struct{} // the stream has ended
	since    time.Time
	shown    time.Time // since when it is on this screen
	followed bool      // it was not begun here: the end of its context does not stop it
	left     bool      // nobody follows it any more
	began    bool      // something of the reply is on the screen
	ended    bool      // Finished or Failed has come
	resend   bool      // send the same message after the stream closes
	stopped  bool      // by a click here
	halted   bool      // somebody stopped it, says its end
	thinking bool
	told     bool      // something has come of its stream
	silent   bool      // but the engine itself has said and done nothing yet; see life.go
	wrote    time.Time // when the last piece of text came
	thought  string    // what it has thought and no entry has yet
	open     Exchange  // the exchange whose words are coming; see discussion.go
	openAt   int       // and the key of its line
	over     bool      // its last exchange has ended and nothing has come since
	closedAt int       // the last key when it ended: what is said later does not join its words
	handed   time.Time // of the main turn: when the last exchange began or ended

	restingSince time.Time
	rested       time.Duration

	withdrawn map[string]bool
	starts    map[int]*startSettings
	why       map[int]*editor.Text // what the user began to write with a no, by the key of the card
	writing   bool                 // text was the last thing to come
	asked     []questionOnCard
	pending   map[int]*string // local answers awaiting a result or a stream event, by card
	no        bool            // the user said no, and nothing new has come since
	refused   map[int]bool    // steps that were under way at a no, by key
	clicked   map[int]*click  // by card: the answers given here that are not known to have arrived, and those given elsewhere that are not told yet
	steps     map[string]int  // the keys of the steps, by the ID that the engine gave them
	you       int             // the key of the message it answers
	todo      []ToDoStep      // the engine's own list
	helpers   []ToDoStep      // those that the engine gave work to
	hint      string          // why nothing comes just now, until something does

	// These are for a turn while two models are chosen; see two.go.
	by      *head // whose reply it is; nil while one model is chosen
	unasked bool  // only the second is to answer, so nothing comes here
	ending  bool  // this one of the two was stopped by a click
	itself  bool  // it had ended before anybody stopped it
}

// click is how a reply stood when a question was answered here, or was found to be answered
// elsewhere. The one who asked can have heard it, and gone on, long before the window knows
// that the answer has arrived, or what it was.
type click struct {
	steps map[int]bool // what was under way, or was only told as left out since, by key
	quiet bool         // nothing new has come since
	gone  bool         // the question was seen closed before the receipt of the click here
}

type questionOnCard struct {
	entry   int // its key
	id      string
	choices []QuestionChoice
	at      time.Time // when it was asked, or zero
}

// send gives what is written to the conversation, or lets it wait there for the
// end of the reply that is coming.
func (w *window) send() { w.sendDraft(false) }

func (w *window) sendDraft(plan bool) {
	if !w.ready() {
		return
	}
	m := Message{PlanTree: plan, Text: w.written(), Files: w.files, To: w.who}
	m.Discuss = w.discuss && w.who == Both && w.paired()
	if w.treeMessage(&m) {
		w.discuss = w.discuss && w.written() != "" // taken, so the click is spent
		return
	}
	w.choosing = false
	w.emptyBox()
	if w.covers() {
		w.page = nil
	}
	spent := !w.busy // else the message goes back into the box, with what was asked for it
	w.sendMessage(m)
	w.discuss = w.discuss && !spent
}

func (w *window) sendMessage(m Message) {
	if w.busy {
		w.again(m.Text)
		w.files = m.Files
		return
	}
	k := w.main
	m.Conversation = k.conversation
	if k.turn != nil {
		w.hold()
		m = w.withChoice(m) // as it is chosen now
		w.unsent = false
		w.enqueue(m)
		w.look(k)
		return
	}
	w.dispatch(m)
}

// withChoice says in a message which engine it is for.
func (w *window) withChoice(m Message) Message {
	m = w.withSecond(m)
	// With a choice everything goes along that the window shows, also the effort that is usual
	// with the chosen model: an open engine would go on with the one it had before. A message
	// that is sent always has a choice; see hold.
	if w.picks > 0 || w.paired() {
		c := w.present()
		m.Engine, m.Model, m.Effort = c.EngineID, c.ModelID, c.Effort
	}
	if id := w.permissionID(); id != "" { // it means nothing without its engine
		m.Engine, m.Permission = w.allowed.engine, id
	}
	return m
}

// dispatch sends a message now.
func (w *window) dispatch(m Message) {
	w.hold()
	w.startMessage(w.withChoice(m))
}

func (w *window) startMessage(m Message) {
	k := w.main
	w.unsent, w.next = false, nextOf(m)
	begins := w.allowed.begins
	if m.Conversation == "" {
		begins = ""
		if w.listing == 0 { // else what it begins in may be changing; see beginsIn
			begins = w.permission().ID
		}
	}
	w.allowed = allowed{engine: w.present().EngineID, id: m.Permission, begins: begins}
	you := w.addYou(k, m.Text, m.Files, w.clock(w.now()))
	k.last = m
	w.look(k)
	ctx, cancel := context.WithCancel(w.ctx)
	t := &turn{cancel: cancel, you: you}
	w.begin(k, t, func() <-chan Event { return w.needs.Send(ctx, m) })
	w.asks(k, t, w.present(), m.Second, m.To)
}

// begin reads a stream into a talk, to its end, also after a stop.
func (w *window) begin(k *talk, t *turn, stream func() <-chan Event) {
	t.closed, t.silent = make(chan struct{}), true
	if t.since.IsZero() {
		t.since = w.now()
	}
	t.shown = w.now()
	k.turn, k.trouble, k.limited, w.moved = t, false, false, w.now() // Stop now stands in the place of Send
	w.updateWorkClock(k)
	go func() {
		defer w.closeOnPanic()
		defer close(t.closed)
		if events := stream(); events != nil {
			for e := range events {
				w.post(func() { w.take(k, t, e) })
			}
		}
		w.post(func() { w.end(k, t) })
	}()
}

// stop ends the running reply of a talk.
func (w *window) stop(k *talk) {
	t := k.turn
	if t == nil || t.stopped {
		return
	}
	var tell func() error
	conversation, id := k.conversation, t.id
	if t.followed && k.job == nil {
		if !w.stoppable(k) {
			return
		}
		tell = func() error { return w.needs.StopReply(w.ctx, conversation, id) }
	} else if k.job != nil && k.job.id != "" && w.needs.Work.StopJob != nil {
		id := k.job.id
		tell = func() error { w.needs.Work.StopJob(id); return nil }
	} else if t.followed {
		return
	}
	t.stopped, k.progress = true, ""
	if k.beside != nil {
		k.beside.turn.stopped = true
	}
	if k == w.main {
		w.setup = ""
	}
	if tell == nil {
		if k.job != nil || conversation == "" || id == "" || w.needs.StopReply == nil {
			t.cancel()
			return
		}
		// Said first, so that it is not taken for a window that was closed.
		w.later(func() func() {
			w.needs.StopReply(w.ctx, conversation, id) // the end of the context stops it in any case
			t.cancel()
			return func() {}
		})
		return
	}
	w.later(func() func() {
		err := tell()
		return func() {
			if err != nil && k.turn == t {
				t.stopped, t.resend, w.first = false, false, ""
				if k.beside != nil {
					k.beside.turn.stopped = false
				}
				w.notice = "The reply could not be stopped."
			}
		}
	})
}

// stoppable reports whether a click here can end the running reply.
func (w *window) stoppable(k *talk) bool {
	switch {
	case k.turn == nil:
		return false
	case !k.turn.followed:
		return true
	case k.job != nil:
		return w.needs.Work.StopJob != nil
	}
	return w.needs.StopReply != nil && k.turn.id != "" && k.conversation != ""
}

func (w *window) add(k *talk, e screen.Entry) *screen.Entry {
	w.lastKey++
	e.Key = w.lastKey
	k.entries = append(k.entries, e)
	return &k.entries[len(k.entries)-1]
}

// addYou adds what the user has said and returns the key of the entry.
func (w *window) addYou(k *talk, text string, files []File, at string) int {
	k.settle() // after another message nothing can be sent again
	if k == w.main {
		w.dropOffers()
	}
	entry := screen.Entry{Kind: screen.You, At: at, Text: text}
	for _, f := range files {
		entry.Files = append(entry.Files, f.Name)
	}
	return w.add(k, entry).Key
}

func (w *window) addDuringReply(k *talk, text string, files []File, at string) {
	w.addYou(k, text, files, at)
	k.entries[len(k.entries)-1].Note = "Sent while the reply was in progress."
}

// say adds an entry of the reply; the first one carries the time.
func (w *window) say(k *talk, e screen.Entry) *screen.Entry {
	if t := k.turn; t.by != nil {
		t.began = true
		if last := len(k.entries) - 1; last >= 0 && k.entries[last].Kind == screen.You {
			w.addHead(k, *t.by, "") // the user has said something in between
		}
	} else if !t.began {
		t.began = true
		e.At = w.clock(w.now())
	}
	return w.add(k, e)
}

// take puts one event of the reply on the screen.
func (w *window) take(k *talk, t *turn, e Event) {
	if t.left || k.turn != t {
		return
	}
	if e.Conversation != "" && k.job == nil {
		k.conversation = e.Conversation
		if k == w.main && !t.followed { // it is the one that the message was for
			w.next.Conversation = e.Conversation
		}
		w.nameQueue(e.Conversation)
		if k == w.main && w.untold {
			w.untold = false
			w.tellPair()
		}
	}
	if e.Job != "" && k.job != nil {
		k.job.id, k.job.told = e.Job, true
	}
	if e.Turn != "" {
		t.id = e.Turn
	}
	k.name(t.you, e.Turn)
	t.told = true
	if k.beside != nil {
		k.beside.turn.told = true
	}
	if e.Second || t.unasked && (e.Kind == Failed || e.Kind == Progress) {
		if k == w.main {
			w.takeSecond(k, t, e)
		}
		return
	}
	if t.ended {
		return
	}
	planningFailed := false
	if v := w.tree; k == w.main && v != nil && (e.TreePlan != nil || v.planning) {
		v.revision++
		defer w.refreshPending()
		switch e.Kind {
		case Progress:
			if !t.stopped {
				v.hidden, v.planning, v.progress, v.failure = false, true, e.Text, ""
			}
			return
		case Finished, Failed:
			planningFailed = e.Kind == Failed && !t.stopped
			v.planning, v.progress = false, ""
			if planningFailed {
				v.failure, v.hidden = e.Text, false
			}
			if e.Kind == Finished && e.TreePlan != nil && !t.stopped && !e.Stopped {
				v.hidden, v.Plan, v.progress, v.failure = false, e.TreePlan, e.Text, ""
			}
		}
	}
	t.hears(k, e, w.now())
	switch e.Kind {
	case Progress:
		if !t.stopped {
			k.progress = oneLine(e.Text)
		}
		return
	case Answered:
		at := slices.IndexFunc(t.asked, func(q questionOnCard) bool { return q.id == e.QuestionID })
		if at >= 0 && e.Answer == "" {
			delete(t.pending, t.asked[at].entry)
			w.reopen(k, t, t.asked[at].entry)
		} else if at >= 0 {
			w.answered(k, t, t.asked[at], e.Answer, e.Words)
		}
		return
	case PermissionChanged:
		if k == w.main {
			w.permissionChanged(e.Permission)
		} else if k.job != nil && e.Permission != "" {
			k.job.permission = e.Permission
		}
		return
	case AddedMessage:
		t.writing = false
		w.addDuringReply(k, e.Text, e.Files, w.clock(w.now()))
		return
	case ToDo:
		if len(e.Steps) != len(t.todo) {
			w.moved = w.now() // what stands below it moves
		}
		t.todo = e.Steps
		return
	case Helpers:
		if len(e.Steps) != len(t.helpers) {
			w.moved = w.now()
		}
		t.helpers = e.Steps
		return
	case Retry:
		t.hint = oneLine(e.Text)
		return
	case Quiet:
		t.hint = quietWords(e)
		return
	case Context:
		if k == w.main {
			if e.Used > 0 && e.Size > 0 {
				w.full = fmt.Sprintf("context %d%%", min(max(100*e.Used/e.Size, 1), 100))
			}
		}
		return
	}
	// In a conversation it is told that the engine thinks before anything is made ready for
	// it, so the first such event says nothing about the progress.
	if e.Kind != Thinking || !e.On && e.Text == "" {
		w.keepThought(k, t)
	}
	if e.Kind != Thinking || e.Text != "" || t.thinking || k.job != nil {
		k.progress, t.hint = "", ""
		if k == w.main {
			w.setup = ""
		}
	}
	t.writing = false
	switch e.Kind {
	case TextPiece, Thinking, Activity, Question:
		t.over = false
	}
	switch e.Kind {
	case Exchanged:
		t.thinking = false
		w.headAnswered(k, t, e.Facts.Model) // told at the end of a round of the adviser
		w.exchange(k, t, e.Exchange)
	case TextPiece:
		t.writing, t.thinking = true, false
		if last := len(k.entries) - 1; last >= 0 && k.entries[last].Kind == screen.Reply && t.began && k.entries[last].Key > t.closedAt {
			k.entries[last].Text += e.Text
			k.entries[last].Rev++
		} else if strings.TrimSpace(e.Text) != "" {
			t.goesOn()
			w.say(k, screen.Entry{Kind: screen.Reply, Text: e.Text})
		}
	case WrittenAnew:
		k.takeBack(e.Text)
	case Thinking:
		t.thinking = e.On
		t.thought += e.Text
	case Activity:
		t.thinking = false
		w.step(k, t, e.StepID, PastActivity{Title: e.Title, Output: e.Output, Change: e.Change, State: e.State, Took: e.Took})
	case Question:
		t.thinking = false
		w.question(k, t, e)
	case Note:
		if e.Text != "" {
			w.say(k, screen.Entry{Kind: screen.Facts, Text: e.Text})
		}
	case Finished:
		if k.job != nil && k.job.what == "build" && e.Stopped && strings.HasSuffix(e.Text, "nothing was started.") {
			k.job.unstarted = e.Text
		}
		w.keepToDo(k, t)
		w.closeExchange(k, t)
		t.ended, t.halted, t.itself = true, e.Stopped, !t.stopped && !e.Stopped
		if t.by != nil {
			w.headAnswered(k, t, e.Facts.Model)
			e.Facts = t.by.facts(e.Facts)
			w.moved = w.now() // its moving line goes, and buttons come
		}
		if k == w.main {
			w.tokens = e.Facts
		}
		e.Facts.Model, t.cut = w.stoodFor(e.Facts), e.EndedByMarshal
		stopped := t.stopped || t.halted && !e.EndedByMarshal
		if k.job != nil && k.job.unstarted != "" {
			stopped = false // The explanation follows instead of a generic stop.
		}
		w.sayFacts(k, e.Facts, stopped)
		if t.itself && !e.EndedByMarshal && !(k.job != nil && k.job.what == "check") {
			w.works(w.engineOf(k, t))
		}
		if e.EndedByMarshal && !t.stopped {
			w.sayEndedByMarshal(k)
		}
		w.tellSilence()
	case Failed:
		w.keepToDo(k, t)
		w.closeExchange(k, t)
		t.ended, t.itself, t.held = true, !t.stopped && !t.ending, e.Held
		w.headAnswered(k, t, e.Facts.Model)
		t.excused = e.Limited || e.SignIn != nil
		switch {
		case t.stopped:
		case t.ending:
			t.halted = true
		case t.no && e.Button == nil && e.SignIn == nil && strings.TrimSpace(e.Text) != "":
			// The engine left off because of the no. That is no failure.
			if !k.saidInCard(e.Text) {
				w.say(k, screen.Entry{Kind: screen.Reply, Text: e.Text})
			}
		default:
			if planningFailed {
				k.trouble = true
			} else {
				w.fail(k, e.Text, e.Button, e.SignIn)
			}
			k.limited = e.Limited
			if k.job != nil {
				k.job.limited, k.job.accountGone = e.Limit != nil, e.AccountGone
				w.meets(e.Limit, w.now())
			}
			w.fellSilent(k, t, w.silenceOf(t))
		}
		w.tellSilence()
	}
}

// takeBack takes the end of what the engine has said away, because it writes it anew.
func (k *talk) takeBack(text string) {
	last := len(k.entries) - 1
	for last >= 0 && k.entries[last].Kind == screen.Thought {
		last--
	}
	if last < 0 || k.entries[last].Kind != screen.Reply {
		return
	}
	if e := &k.entries[last]; e.Text != text {
		e.Text = strings.TrimSuffix(e.Text, text)
		e.Rev++
		return
	}
	k.entries = slices.Delete(k.entries, last, last+1)
}

const declined = "declined" // beside a step that a no has stopped

// step shows a step, or how a step that was begun goes on or has ended.
func (w *window) step(k *talk, t *turn, id string, a PastActivity) {
	title, output, state, note := stepWords(a.Title), a.Output, stepState(a.State), ""
	if a.Took >= time.Second { // less is not worth reading
		note = took(a.Took)
	}
	if state == screen.Failed && t.by != nil && t.by.second && changesFiles(title, a.Change) {
		state = screen.Refused // it only reads: its own mode has said no before anybody was asked
	}
	if state == screen.Refused {
		note = declined
	}
	goesOn := func(s *screen.Entry) {
		if state == screen.Failed && t.refused[s.Key] {
			state, note = screen.Refused, declined
		}
		s.Text, s.State, s.Note = title, state, note
		if output != "" {
			s.Output = output
		}
		if a.Change != "" {
			s.Change = a.Change
		}
		s.Rev++
	}
	if s := k.entry(t.steps[id]); id != "" && s != nil && s.Kind == screen.Step {
		goesOn(s)
		return
	}
	if id == "" && (state != screen.Started || output != "") { // with an output it is the same step, further on
		for i := len(k.entries) - 1; i >= 0 && k.entries[i].Kind != screen.You && k.entries[i].Kind != screen.Named; i-- {
			if s := &k.entries[i]; s.Kind == screen.Step && s.State == screen.Started && s.Text == title {
				goesOn(s)
				return
			}
		}
	}
	if state == screen.Failed && t.no {
		state, note = screen.Refused, declined
	} else if state != screen.Failed {
		t.goesOn()
	}
	s := w.say(k, screen.Entry{Kind: screen.Step, Text: title, Note: note, State: state, Output: output, Change: a.Change})
	for _, c := range t.clicked {
		if c.quiet && state == screen.Failed {
			c.steps[s.Key] = true
		}
	}
	s.All.ID = numbered(showWhole, s.Key)
	if id != "" {
		if t.steps == nil {
			t.steps = map[string]int{}
		}
		t.steps[id] = s.Key
	}
}

const noQuestion = "This question is no longer open."

// notOpen reports whether an answer was refused because its question is closed already.
func notOpen(err error) bool {
	said := sentence(err)
	return strings.HasSuffix(said, "question is no longer open.") || strings.HasSuffix(said, "question is not open any more.")
}

type startSettings struct {
	choice int
	with   pick
}

func (w *window) startOptions(key int) {
	k := w.holder(key)
	t := k.turn
	if t == nil || t.starts[key] == nil || k.entry(key) == nil || k.entry(key).Answer != "" {
		w.notice = noQuestion
		return
	}
	settings := t.starts[key]
	w.openSheet(&sheet{title: "Start work", wide: true, back: w.closePage, why: key, rows: func(int) []row {
		if k.turn != t || k.entry(key) == nil || k.entry(key).Answer != "" {
			return []row{title(noQuestion)}
		}
		rows := settings.with.rows(w)
		return append(rows, push("Start", func() {
			w.closePage()
			w.answerQuestion(key, settings.choice, "")
		}))
	}})
}

// question shows a card, or closes the one that is there already when another
// window has answered it.
func (w *window) question(k *talk, t *turn, e Event) {
	defer w.updateWorkClock(k)
	if t.withdrawn[e.QuestionID] {
		return
	}
	if e.Withdrawn {
		if t.withdrawn == nil {
			t.withdrawn = map[string]bool{}
		}
		t.withdrawn[e.QuestionID] = true
		for _, q := range t.asked {
			if q.id != e.QuestionID {
				continue
			}
			if w.page != nil && w.page.sheet != nil && w.page.sheet.why == q.entry && w.page.sheet.field == nil {
				w.closePage()
				w.notice = noQuestion
			}
			if t.pending[q.entry] != nil {
				w.notice = noQuestion
			}
			delete(t.pending, q.entry)
			delete(t.starts, q.entry)
			k.entries = slices.DeleteFunc(k.entries, func(card screen.Entry) bool { return card.Key == q.entry })
			w.moved = w.now()
		}
		return
	}
	at := slices.IndexFunc(t.asked, func(q questionOnCard) bool { return q.id == e.QuestionID })
	if at < 0 {
		text, plan := askWords(e.Text, e.Plan)
		card := w.say(k, screen.Entry{Kind: screen.Question, Text: text, Plan: plan, Changes: showsChange(text), More: reasonWords(e.Reason)})
		card.All.ID = numbered(showWhole, card.Key)
		if strings.TrimSpace(plan) != "" {
			e.Choices = planChoices(e.Choices)
			card.Choices = planButtons(card.Key, e.Choices, w.takesWords(k))
		} else {
			card.Choices = answerButtons(card.Key, e.Choices, w.takesWords(k))
		}
		start := slices.IndexFunc(e.Choices, func(c QuestionChoice) bool { return c.ID == e.StartID })
		if k.job != nil && w.needs.Work.AnswerJobWith != nil && e.StartID != "" && start >= 0 {
			if t.starts == nil {
				t.starts = map[int]*startSettings{}
			}
			t.starts[card.Key] = &startSettings{choice: start, with: pick{choice: e.StartWith}}
			card.Choices = append(card.Choices, screen.Button{ID: numbered("startOptions.", card.Key), Label: "Engine and permissions"})
		}
		at = len(t.asked)
		t.asked = append(t.asked, questionOnCard{card.Key, e.QuestionID, e.Choices, e.At})
		t.goesOn()
		if w.at == k && e.Answer == "" {
			if w.covers() && !w.page.written() && w.page != w.quitting {
				w.closePage() // an open list would hide the question
			}
			w.moved = w.now()
			w.screen.Follow()
		}
		if k == w.main && e.Answer == "" {
			w.askLimits() // it can be about a used-up one, and then the old figures are wrong
		}
	}
	if e.Answer != "" {
		w.answered(k, t, t.asked[at], e.Answer, e.Words)
	}
}

// reopen opens a card again, because its answer did not reach the engine.
func (w *window) reopen(k *talk, t *turn, key int) {
	card := k.entry(key)
	if card == nil || card.Answer == "" {
		return
	}
	w.notice = "Your answer did not arrive. The question is open again."
	card.Answer, card.No = "", false
	w.updateWorkClock(k)
	card.Rev++
	t.no, t.refused, w.moved = false, nil, w.now()
	delete(t.clicked, key) // what is under way at the next answer counts
}

// answered closes a card with the choice of that ID and what the user wrote with it. A card that
// was closed without a choice still takes the one that is told later.
func (w *window) answered(k *talk, t *turn, q questionOnCard, given, words string) {
	card := k.entry(q.entry)
	c := t.clicked[q.entry]
	if card == nil || card.Answer != "" && t.pending[q.entry] == nil && (c == nil || given == "") {
		return
	}
	if c == nil { // it was answered somewhere else
		c = &click{steps: k.underWay(), quiet: true}
	}
	delete(t.pending, q.entry)
	delete(t.clicked, q.entry)
	card.Answer = "Answered"
	if card.Plan != "" {
		card.Whole = false // it was read
	}
	card.Rev++
	w.moved = w.now()
	if k.job != nil { // with its answer it goes on; askJobs says so if it does not
		k.job.standing = ""
	}
	w.updateWorkClock(k)
	choice := slices.IndexFunc(q.choices, func(c QuestionChoice) bool { return c.ID == given })
	if choice < 0 {
		if t.clicked == nil {
			t.clicked = map[int]*click{}
		}
		t.clicked[q.entry] = c
		return
	}
	card.Answer = withTheWords(cmp.Or(strings.TrimSpace(q.choices[choice].Label), card.Answer), words)
	if !saysNo(q.choices, choice) {
		return
	}
	card.No = true
	t.no = t.no || c.quiet // the receipt of an earlier no can come after that of a later one
	if t.refused == nil {
		t.refused = map[int]bool{}
	}
	for key := range c.steps { // the one who asked can have left it out before its answer was known to have arrived
		t.refused[key] = true
		if s := k.entry(key); s != nil && s.State == screen.Failed {
			s.State, s.Note = screen.Refused, declined
			s.Rev++
		}
	}
}

// goesOn notes that something new has come: what fails from now on is no part of a no before it.
func (t *turn) goesOn() {
	t.no = false
	for _, c := range t.clicked {
		c.quiet = false
	}
}

// underWay are the steps that have begun and not ended, by key.
func (k *talk) underWay() map[int]bool {
	all := map[int]bool{}
	for _, e := range k.entries {
		if e.Kind == screen.Step && e.State == screen.Started {
			all[e.Key] = true
		}
	}
	return all
}

// withTheWords is an answer with what the user wrote with it.
func withTheWords(answer, words string) string {
	if words = oneLine(words); words == "" {
		return answer
	}
	return answer + ": " + words
}

func (k *talk) entry(key int) *screen.Entry {
	for i := range k.entries {
		if k.entries[i].Key == key {
			return &k.entries[i]
		}
	}
	if k.beside != nil {
		return k.beside.entry(key)
	}
	return nil
}

func (w *window) sayFacts(k *talk, f Facts, stopped bool) {
	text := w.factsLine(f)
	if text == "" {
		return
	}
	if stopped {
		text = stoppedWord + between + text
	}
	e := w.say(k, screen.Entry{Kind: screen.Facts, Text: text})
	if k.facts == nil {
		k.facts = map[int]Facts{}
	}
	k.facts[e.Key] = f
	e.Choices = replyButtons(e.Key)
	if t := k.turn; t.by != nil && t.by.second && k == w.main.beside {
		w.offerAdvice(e.Key, !t.cut)
	}
}

// reasonWords is why an engine asks. They are its own words, so they are no fact.
func reasonWords(reason string) string {
	if reason = strings.TrimSpace(reason); reason == "" {
		return ""
	}
	return "The engine says why: “" + reason + "”"
}

func (w *window) fail(k *talk, sentence string, b *Button, at *SignInPlace) {
	if strings.TrimSpace(sentence) == "" {
		sentence = "The reply broke off."
	}
	k.trouble = true
	entry := w.say(k, screen.Entry{Kind: screen.Trouble, Text: sentence})
	if (sentence == stalePlace || sentence == uncommittedPlace) && w.needs.Tree.Map != nil {
		entry.Choices = []screen.Button{{ID: "treeMap", Label: "Open the map"}}
	}
	if at != nil && w.needs.SignInAt != nil {
		label := "Sign in"
		if name := w.engineTitle(at.Engine); name != "" {
			label += " to " + name
		}
		entry.Choices = []screen.Button{{ID: numbered(signInHere, entry.Key), Label: label}}
		if k.signIns == nil {
			k.signIns = map[int]SignInPlace{}
		}
		k.signIns[entry.Key] = *at
		w.moved = w.now()
	}
	if b == nil || strings.TrimSpace(b.Title) == "" || w.needs.Press == nil {
		return
	}
	entry.Choices = append(entry.Choices, screen.Button{ID: numbered(pressButton, entry.Key), Label: b.Title})
	if k.buttons == nil {
		k.buttons = map[int]Button{}
	}
	k.buttons[entry.Key] = *b
	w.moved = w.now()
}

// press passes the click on a button that somebody else has offered on.
func (w *window) press(b Button) {
	if w.needs.Press == nil {
		return
	}
	w.later(func() func() {
		say := w.needs.Press(w.ctx, b)
		return func() {
			if say != "" {
				w.notice = say
			}
		}
	})
}

// end closes the turn when its stream is closed.
func (w *window) end(k *talk, t *turn) {
	t.cancel()
	if t.left || k.turn != t {
		return
	}
	lost := w.endOf(k, t)
	good := !t.halted && !k.trouble
	if b := k.beside; b != nil {
		lost = w.endOf(b, b.turn) || lost
		w.tellSilence()
		w.silent = nil
		// What waits goes on when one of the two has answered.
		good = good && t.ended && !t.unasked || b.turn.ended && !b.turn.halted && !b.trouble
		k.limited = (k.limited || !k.trouble) && (b.limited || !b.trouble) // nothing else went wrong
		k.trouble = !good && (k.trouble || b.trouble)
		k.join(b)
	}
	k.progress = ""
	k.turn = nil
	if w.at == k || w.page == nil { // the end of other work moves nothing on an open page
		w.moved = w.now()
	}
	if k == w.main {
		if v := w.tree; v != nil && v.planning {
			v.planning, v.progress = false, ""
		}
		w.freed = w.now() // Send is back in the place of Stop
	}
	if !t.stopped {
		w.count(k.trouble)
	}
	if k.job != nil {
		w.jobEnded(k, t)
		return
	}
	w.setup = ""
	w.refresh()
	w.askLimits()
	w.askMemories()
	w.askResults()
	w.askItems()
	w.askQueue()
	if lost && k == w.main { // the end was missed: it is saved by now
		w.openAgain(k.conversation)
	}
	if t.resend && (!t.followed || t.halted) && w.ctx.Err() == nil {
		m := k.last
		m.Conversation = k.conversation
		w.startMessage(m)
		return
	}
	w.catchUp()
	w.sendNext(!t.stopped && good && !lost)
}

// endOf closes one reply when its stream is closed. It returns true when this window has
// missed its end.
func (w *window) endOf(k *talk, t *turn) bool {
	if t.unasked {
		return false
	}
	w.keepThought(k, t)
	w.keepToDo(k, t)
	w.closeExchange(k, t)
	lost := t.followed && !t.ended && !t.stopped
	if k.job != nil && k.job.unstarted != "" {
		w.say(k, screen.Entry{Kind: screen.Facts, Text: k.job.unstarted})
	} else if t.stopped && (t.by == nil || !t.itself) || t.halted {
		if last := len(k.entries) - 1; last < 0 || !stoppedFacts(k.entries[last]) && !(k.entries[last].Kind == screen.Trouble && k.entries[last].Text == endedByMarshal) {
			w.say(k, screen.Entry{Kind: screen.Facts, Text: stoppedWord})
		}
	} else if !t.ended && !lost {
		w.fail(k, "", nil, nil)
		w.fellSilent(k, t, w.silenceOf(t))
	}
	for i := range k.entries {
		if e := &k.entries[i]; e.Kind == screen.Question && e.Answer == "" {
			e.Answer, e.No = "Not answered", true
			e.Rev++
		}
	}
	return lost
}

// failure is the last sentence about a failure, "" when there is none.
func (k *talk) failure() string {
	for _, e := range slices.Backward(k.entries) {
		if e.Kind == screen.Trouble {
			return e.Text
		}
	}
	return ""
}

// saidInCard reports whether the last card says a sentence already, as that of a used-up
// limit does.
func (k *talk) saidInCard(sentence string) bool {
	for _, e := range slices.Backward(k.entries) {
		if e.Kind == screen.Question {
			return strings.HasPrefix(oneLine(e.Text)+" ", oneLine(sentence)+" ")
		}
	}
	return false
}

// asking returns the card of a question that is still open, or nil.
func (k *talk) asking() *screen.Entry {
	for i := len(k.entries) - 1; i >= 0; i-- {
		e := &k.entries[i]
		if e.Kind == screen.Question && e.Answer == "" {
			return e
		}
		if e.Kind == screen.You && (k.turn == nil || e.Key == k.turn.you) {
			break // what the user has said since then, to the reply or to a worker, takes no question away
		}
	}
	return nil
}

// answerQuestion gives the clicked choice back. The card closes at once, so that
// a second click cannot give a second answer.
func (w *window) answerQuestion(key, choice int, with string) {
	k := w.holder(key)
	t := k.turn
	if t == nil || t.stopped {
		w.notice = noQuestion
		return
	}
	card := k.entry(key)
	asked := slices.IndexFunc(t.asked, func(q questionOnCard) bool { return q.entry == key })
	if card == nil || asked < 0 || card.Answer != "" || choice < 0 || choice >= len(t.asked[asked].choices) {
		w.notice = noQuestion
		return
	}
	q := t.asked[asked]
	conversation, id, job := k.conversation, q.choices[choice].ID, ""
	if !w.takesWords(k) {
		with = ""
	}
	var start *Choice
	if settings := t.starts[key]; settings != nil && choice == settings.choice {
		c := settings.with.now(w)
		start = &c
	}
	onCard := with
	if k.job != nil {
		job, onCard = k.job.id, "" // a worker gets them as a message of their own, which is shown
	}
	// Close the buttons while the request is in flight. Only a confirmed
	// refusal should affect the state of running tools.
	if t.pending == nil {
		t.pending = map[int]*string{}
	}
	if t.clicked == nil {
		t.clicked = map[int]*click{}
	}
	c := &click{steps: k.underWay(), quiet: true}
	t.pending[key], t.clicked[key] = &id, c
	card.Answer = "Sending…"
	w.updateWorkClock(k)
	card.Rev++
	w.moved = w.now()
	w.later(func() func() {
		var err, untold error
		switch {
		case start != nil:
			err = w.needs.Work.AnswerJobWith(job, q.id, id, *start)
		case k.job != nil && w.needs.Work.AnswerJob != nil:
			if err = w.needs.Work.AnswerJob(job, q.id, id); err == nil && with != "" {
				untold = w.needs.Work.Tell(w.ctx, job, with)
			}
		case k.job != nil:
			err = context.Canceled // nobody takes it
		case with != "" && w.needs.AnswerWith != nil:
			err = w.needs.AnswerWith(w.ctx, conversation, q.id, id, with)
		default:
			err = w.needs.AnswerIn(w.ctx, conversation, q.id, id)
		}
		return func() {
			if t.pending[key] == &id {
				if err == nil {
					w.answered(k, t, q, id, onCard)
				} else if k.turn == t && k.job != nil && (c.gone || notOpen(err)) {
					w.answered(k, t, q, "", "") // elsewhere, and its stream tells with what
					if with != "" {
						w.again(with)
					}
					w.notice = noQuestion
					return
				} else {
					delete(t.pending, key)
					if k.turn == t {
						if sentence(err) == noQuestion {
							w.question(k, t, Event{QuestionID: q.id, Withdrawn: true})
							if with != "" {
								w.again(with)
							}
							w.notice = noQuestion
						} else {
							w.reopen(k, t, key)
							if start != nil {
								w.notice = sentence(err)
							}
						}
						return
					}
					if card := k.entry(key); card != nil {
						card.Answer, card.No = "Not answered", true
						card.Rev++
					}
				}
			}
			switch {
			case err != nil && with != "":
				w.again(with)
				w.notice = "Your answer did not arrive any more. Your words are in the box."
			case err != nil || with == "" || k.job == nil:
			case untold != nil:
				w.again(with)
				w.notice = "The worker has your answer, but not your words. They are in the box."
			case k.turn == t:
				w.add(k, screen.Entry{Kind: screen.You, At: w.clock(w.now()), Text: with})
			}
		}
	})
}

// takesWords reports whether a no can carry words in a talk. A worker gets them as a
// message right after the no; what else is at work takes none.
func (w *window) takesWords(k *talk) bool {
	if k.job != nil {
		return k.job.what == "build" && w.needs.Work.AnswerJob != nil && w.needs.Work.Tell != nil
	}
	return w.needs.AnswerWith != nil
}

// no is the choice in the words of the button that also takes the reason. A label that is
// a whole sentence is only a no there.
func (c QuestionChoice) no() string {
	label := oneLine(c.Label)
	if word, _, _ := strings.Cut(label, " "); label == "" || strings.TrimRight(word, ",.;:") == "No" || len(label) > 24 {
		return "No"
	}
	return strings.TrimRight(label, ",.;:")
}

// openWhy asks for the words that go with a no.
func (w *window) openWhy(key, choice int) {
	k := w.holder(key)
	t := k.turn
	if t == nil {
		return
	}
	at := slices.IndexFunc(t.asked, func(q questionOnCard) bool { return q.entry == key })
	if at < 0 || choice >= len(t.asked[at].choices) {
		return
	}
	no := t.asked[at].choices[choice].no()
	button := no + " with these words"
	if no == "No" {
		button = "Say no"
	}
	title, label := no+", and say why", "What is it to know?"
	if card := k.entry(key); card != nil && strings.TrimSpace(card.Plan) != "" {
		title, label, button = "Change the plan", "What is to be different?", "Send"
	}
	text := t.why[key]
	if text == nil {
		if text = (&editor.Text{}); t.why == nil {
			t.why = map[int]*editor.Text{}
		}
		t.why[key] = text // closing the page does not lose it
	}
	send := func() {
		written := strings.TrimSpace(text.String())
		if card := k.entry(key); written != "" && (k.turn != t || card == nil || card.Answer != "") {
			w.again(written)
			w.notice = "The question does not wait any more. Your words are in the box."
			return
		}
		w.closePage()
		w.answerQuestion(key, choice, written)
	}
	w.openSheet(&sheet{why: key, title: title, wide: true, back: w.closePage, field: text, label: label, enter: send,
		rows: func(int) []row { return []row{push(button, send)} }})
}

// clickAnswer is a click on a choice of a card. Words that the user has written for a no
// on that card go with any no, also when their page was closed by the click before.
func (w *window) clickAnswer(key, choice int) {
	if p := w.page; p != nil && p.sheet != nil && p.sheet.why == key {
		w.closePage()
	}
	words := ""
	if t := w.holder(key).turn; t != nil && t.why[key] != nil {
		for _, q := range t.asked {
			if q.entry == key && choice < len(q.choices) && saysNo(q.choices, choice) {
				words = strings.TrimSpace(t.why[key].String())
			}
		}
	}
	w.answerQuestion(key, choice, words)
}

// keepThought puts what the engine has thought into the conversation, folded, before
// what comes after it.
func (w *window) keepThought(k *talk, t *turn) {
	thought := strings.TrimSpace(t.thought)
	if t.thought = ""; thought != "" {
		w.say(k, screen.Entry{Kind: screen.Thought, Text: thought}).All.ID = numbered(showWhole, w.lastKey)
	}
}

func stepState(s ActivityState) screen.StepState {
	switch s {
	case ActivityDone:
		return screen.Done
	case ActivityFailed:
		return screen.Failed
	case ActivityRefused:
		return screen.Refused
	}
	return screen.Started
}

// factsLine leaves out what is not known.
func (w *window) factsLine(f Facts) string {
	engine, model := w.named(f.Engine, f.Model)
	var parts, tokens []string
	for _, name := range []string{engine, model} {
		if name != "" {
			parts = append(parts, name)
		}
	}
	if f.TokensIn > 0 {
		tokens = append(tokens, grouped(f.TokensIn)+" tokens in")
	}
	if f.TokensOut > 0 {
		tokens = append(tokens, grouped(f.TokensOut)+" tokens out")
	}
	if len(tokens) > 0 {
		parts = append(parts, strings.Join(tokens, ", "))
	}
	switch {
	case f.Took > 0:
		parts = append(parts, took(f.Took))
	}
	return strings.Join(parts, between)
}

func grouped(n int) string {
	text := strconv.Itoa(n)
	for i := len(text) - 3; i > 0; i -= 3 {
		text = text[:i] + "," + text[i:]
	}
	return text
}

// clock is the time of a message, with the day when it is not today.
func (w *window) clock(at time.Time) string {
	if at.IsZero() {
		return ""
	}
	at, now := at.Local(), w.now().Local()
	switch {
	case at.Year() != now.Year():
		return at.Format("2 Jan 2006 15:04")
	case at.YearDay() != now.YearDay():
		return at.Format("2 Jan 15:04")
	}
	return at.Format("15:04")
}
