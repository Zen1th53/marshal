package conversation

import (
	"cmp"
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Zen1th53/marshal/internal/conversation/compose"
	"github.com/Zen1th53/marshal/internal/conversation/limit"
	"github.com/Zen1th53/marshal/internal/conversation/pair"
	"github.com/Zen1th53/marshal/internal/conversation/reply"
	"github.com/Zen1th53/marshal/internal/conversation/session"
	"github.com/Zen1th53/marshal/internal/conversation/voice"
)

// adviser is the second model while a turn runs. It has nothing in common with the lead's
// reply but the stream to the windows.
type adviser struct {
	policy   Replay
	live     *running
	facts    Facts
	thinking bool
	mode     string // the one that only reads and plans

	model   string           // the id of its model
	came    SecondReply      // what came in the rounds before the present one
	spoke   *session.Session // the one that has the user's message
	failed  *reply.Result    // why it said no more
	context reply.Context    // the last that was told
}

func (a *adviser) tell(ev Event) {
	if ev.Kind == Thinking {
		a.thinking = ev.On
	}
	ev.Conversation, ev.Turn, ev.Voice = a.live.conversation, a.live.turn, SeatSecond
	a.live.told.Add(ev)
}

func (h *Head) newAdviser(live *running, v *Voice) *adviser {
	a := &adviser{live: live, facts: h.factsOfSecond(v, live), model: v.Model}
	a.came = SecondReply{State: TurnStopped, CutOff: true, EndedByMarshal: true, Facts: a.facts} // until it is over
	return a
}

// advise gets the reply of the second model to the user. lead are the facts that name the lead.
func (h *Head) advise(stop context.Context, live *running, m Message, isNew bool, lead Facts) SecondReply {
	a := h.newAdviser(live, m.Second)
	a.tell(Event{Kind: VoiceStarted, Facts: a.facts})
	a.tell(Event{Kind: Progress, Text: sendingLine})
	result, _ := h.ask(stop, a, m, isNew, lead, nil)
	a.add(result)
	if result.Failure != "" {
		a.failed = &result
	}
	r, ended := a.ends(result.Stopped)
	if r.State == TurnFailed {
		h.holdWaiting(live)
	}
	live.ended(SeatSecond)
	a.tell(ended)
	return r
}

// ask sends one message to the second model and gets what it says. late says that the time
// for it was over.
func (h *Head) ask(stop context.Context, a *adviser, m Message, isNew bool, lead Facts, r *asking) (result reply.Result, late bool) {
	stop, end := context.WithCancelCause(stop)
	defer end(nil)
	result, a.came.EngineSession = h.consult(stop, end, a, m, isNew, lead, r)
	if why := leftIn(stop, result); why != nil {
		result.Stopped, result.Failure, result.Useless = false, why.sentence, !why.passing
		result.Button, result.SignIn, result.Limit, result.Missing, result.AccountGone = nil, nil, nil, false, false
	}
	if a.thinking {
		a.tell(Event{Kind: Thinking})
	}
	h.noteLimit(*m.Second, result)
	return result, result.Stopped && context.Cause(stop) == errLate
}

// noteLimit remembers until when a model has no limit left as the adviser.
func (h *Head) noteLimit(v Voice, result reply.Result) {
	h.mu.Lock()
	defer h.mu.Unlock()
	key := Voice{Engine: v.Engine, Account: v.Account, Model: v.Model}
	switch {
	case result.Limit != nil && !result.Limit.Until.IsZero():
		if h.limits == nil {
			h.limits = map[Voice]time.Time{}
		}
		h.limits[key] = result.Limit.Until
	case result.Failure == "" && !result.Stopped:
		delete(h.limits, key)
	}
}

// stillLimited says why a model is not asked for its advice while its limit is known to be
// reached, or "".
func (h *Head) stillLimited(v Voice, title string) string {
	h.mu.Lock()
	until := h.limits[Voice{Engine: v.Engine, Account: v.Account, Model: v.Model}]
	h.mu.Unlock()
	if now := time.Now(); until.After(now) {
		return "The usage limit of " + title + " is reached until " + limit.Clock(until, now) + ", so it was not asked."
	}
	return ""
}

// add puts what came in one round behind what came before.
func (a *adviser) add(result reply.Result) {
	a.came.Notes = append(a.came.Notes, result.Notes...)
	if result.Steps != nil {
		a.came.Steps = steps(result.Steps)
	}
	a.came.Reply = append(a.came.Reply, a.parts(result)...)
	a.came.ReplayRevision = a.policy.Revision
	in, out := a.came.Facts.TokensIn+result.Facts.TokensIn, a.came.Facts.TokensOut+result.Facts.TokensOut
	if result.Context != (reply.Context{}) {
		a.context = result.Context
	}
	result.Facts.TokensIn, result.Facts.TokensOut, result.Context = in, out, a.context
	a.came.Facts = facts(result, a.came.Facts, a.model)
}

func (a *adviser) parts(result reply.Result) []Part {
	return convertParts(result.Parts, func(string) (string, string) { return "", "" })
}

// errLate is why a round of the adviser ends when it takes too long.
var errLate = errors.New("the time for this round is over")

// ends is the whole reply and its last event.
func (a *adviser) ends(stopped bool) (SecondReply, Event) {
	r := a.came
	r.State, r.CutOff, r.EndedByMarshal = TurnFinished, false, false
	r.Facts.Duration = time.Since(r.Facts.Sent)
	ended := Event{Kind: VoiceEnded, Facts: r.Facts}
	switch result := a.failed; {
	case stopped:
		r.State, r.EndedByMarshal = TurnStopped, !a.live.stoppedByUser(SeatSecond)
		r.CutOff = r.EndedByMarshal
		ended.Stopped, ended.EndedByMarshal = true, r.EndedByMarshal
	case result != nil:
		r.State, r.Failure, r.Button, r.SignIn = TurnFailed, result.Failure, (*Button)(result.Button), (*SignIn)(result.SignIn)
		r.Missing, ended.Missing = result.Missing, result.Missing
		r.AccountGone, ended.AccountGone = result.AccountGone, result.AccountGone
		r.Useless, ended.Useless = result.Useless, result.Useless
		r.Held, ended.Held = result.Held, result.Held
		r.Limited, ended.Limited = result.Limit != nil, result.Limit != nil
		ended.Text, ended.Button, ended.SignIn = r.Failure, r.Button, r.SignIn
	}
	return r, ended
}

// asking is one round of a discussion for the adviser; nil where it answers the user.
type asking struct {
	text   string        // what it is told
	first  bool          // text goes with the user's message
	hold   *pair.Hold    // takes out its verdict
	within time.Duration // how long it may take, from the sending
	sent   bool          // it went out
	plan   atomic.Value  // the plan that it wrote as its advice, a string
}

// toLead are the words of the adviser that are said to the lead: those after its last step, for
// what stands before is about its own reading. A plan is its advice too. Where nothing comes
// after a step all of it counts, but not when it was still reading as its time was over.
func (r *asking) toLead(parts []Part, late bool) string {
	if plan, _ := r.plan.Load().(string); plan != "" {
		for n, p := range parts {
			if at := strings.Index(p.Text, plan); at >= 0 {
				return textOf(append([]Part{{Text: p.Text[at:]}}, parts[n+1:]...))
			}
		}
		return textOf(parts) // rather too much than without the advice
	}
	said := textOf(parts[afterSteps(parts):])
	if late {
		return said
	}
	return cmp.Or(said, textOf(parts))
}

// consult sends a message to the second model's own session and follows its reply.
func (h *Head) consult(stop context.Context, end context.CancelCauseFunc, a *adviser, m Message, isNew bool, lead Facts, r *asking) (result reply.Result, key string) {
	attempts := 0
prepare:
	attempts++
	earlier, err := h.earlier(m.Conversation, a.live.turn, isNew)
	if err != nil {
		return failed(err), ""
	}
	p := h.replay(m.Second.Engine)
	if !h.stillPermitted(a.live) || !maySend(p, a.live, m, earlier, false) {
		return failed(errHeld), ""
	}
	a.policy = p
	origin := originFor(p, originOf(m, earlier))
	s, err := h.quietSession(stop, a, m, h.resumeSecond(earlier, *m.Second, p))
	total := len(earlier)
	earlier = historyFor(p, earlier)
	if stop.Err() != nil {
		return reply.Result{Stopped: true}, ""
	}
	if err != nil {
		return failed(err), ""
	}
	if !s.Noted && s.From.Session != "" && h.needs.Engine.Resumed != nil && h.needs.Engine.Resumed(s.Handle) {
		s.Introduced = true
	}
	introducing := !s.Introduced
	goesOn := r != nil && !r.first && s == a.spoke // it has the user's message
	leads := pair.Model{Engine: lead.Engine, Name: lead.Model}
	var notes []string
	note := func(sentence string) {
		if sentence != "" {
			notes = append(notes, sentence)
			a.tell(Event{Kind: Note, Text: sentence})
		}
	}
	work := ""
	if h.needs.Work != nil {
		work = p.Text(h.needs.Work())
	}
	state, text := compose.State(s.Told, work), ""
	again := ""
	if a.live.again {
		again = pair.Again
	}
	role, reminder, round := pair.Role(leads), pair.Reminder(leads, true), ""
	if r != nil {
		role, reminder, round = pair.Adviser(leads), pair.Reminder(leads, false), r.text
	}
	switch {
	case goesOn:
		text = r.text
	case introducing:
		told := append(convert(importsFor(p, m.Before), toReplySaid), said(earlier)...)
		if origin != nil {
			engine, _ := h.titles(origin.Engine, origin.Account, "")
			told = origin.tell(engine, told)
		}
		before, whole := reply.Before(told, contextOfSecond(earlier, *m.Second))
		if !whole {
			note(shorterHistory)
		}
		known := ""
		if h.needs.KnownForSecond != nil {
			known = introduction(p, h.needs.KnownForSecond(m.Conversation, m.Second.Engine))
		}
		known = inFront(known, h.previous(p, m.Conversation, m.Second.Engine))
		text = voice.IntroduceAs(role, known, before, inFront(state, again, m.aboutFor(p), round), m.Text)
	default:
		text = voice.Say(inFront(state, h.missed(SeatSecond, earlier), again, m.aboutFor(p), reminder, round), m.Text)
	}
	if !s.Noted && h.needs.Engine.Notes != nil {
		for _, sentence := range h.needs.Engine.Notes(s.Handle) {
			note(sentence)
		}
	}
	// Opening a session or collecting project history can take time.
	if h.replay(m.Second.Engine).Revision != p.Revision {
		h.seconds.Drop(m.Conversation)
		if attempts < 3 {
			goto prepare
		}
		return failed(errHeld), ""
	}
	if omitted := total - len(earlier); introducing && omitted > 0 {
		note(privacyNotice(omitted))
	}
	s.Noted = true
	a.live.permit(m.Second.Engine, p)

	files, hold := m.Files, (*pair.Hold)(nil)
	if goesOn {
		files = nil
	}
	if r != nil {
		hold = r.hold
	}
	word := firstWord{tell: a.tell}
	result = reply.Run(stop, reply.Engine{
		Send: func(ctx context.Context) <-chan reply.Event {
			if !goesOn {
				s.Introduced, s.Told, a.spoke = true, work, s
			}
			heard := a.live.silence.Second.Begin(h.processProbe(s.Handle))
			events := h.needs.Engine.Send(ctx, s.Handle, EngineMessage{ReplayRevision: p.Revision, Text: text, Files: files})
			word.sent()
			if r != nil {
				r.sent = true
				late := time.AfterFunc(r.within, func() { end(errLate) })
				context.AfterFunc(ctx, func() { late.Stop() })
			}
			return incoming(ctx, holding(h.guarded(a.mode, s.Handle, end, events, heard, r), hold))
		},
		Cancel: func() error { return h.needs.Engine.Cancel(s.Handle) },
		SoFar:  func(now reply.Result) { a.soFar(notes, now) },
		Every:  h.every,
	}, func(ev reply.Event) { word.pass(fromReply(ev)) })
	a.live.silence.Second.End()
	result.Notes = append(notes, result.Notes...)
	key = h.used(h.seconds, m.Conversation, s, result, introducing)
	if leftIn(stop, result) != nil { // it does not keep to what it may do
		h.seconds.Drop(m.Conversation)
		key = ""
	}
	return result, key
}

// quietSession returns the session of the second model, in the mode of its engine that
// only reads and plans. It is opened in that mode where the mode is known before. An engine
// that names no such mode, or does not go into it, gets no message: nothing else keeps it
// from changing something.
func (h *Head) quietSession(stop context.Context, a *adviser, m Message, from session.Resume) (*session.Session, error) {
	if !h.canTwo() {
		return nil, errNoTwo
	}
	v := m.Second
	choice := v.choice(a.policy)
	say := func(line string) {
		if line != "" {
			a.tell(Event{Kind: Progress, Text: line})
		}
	}
	// A new conversation names its second itself, and an old one can have one that would not
	// be taken now, so it is looked at here too.
	if may := h.Advising(v.Engine); !may.Possible {
		h.closeSecond(m.Conversation)
		return nil, &leftRole{sentence: may.Text}
	}
	s, err := h.seconds.Get(stop, m.Conversation, choice, h.readingMode(v.Engine), from, say)
	if err != nil {
		return nil, err
	}
	now := h.needs.Engine.Modes(s.Handle)
	mode, ok := least(now.List)
	if !ok {
		h.seconds.Drop(m.Conversation)
		return nil, &leftRole{sentence: pair.Unfit(a.facts.Engine)}
	}
	if now.Now != mode {
		s.Mode = "" // so that it is set, whatever was known before
		if s, err = h.seconds.Get(stop, m.Conversation, choice, mode, from, say); err != nil {
			return nil, err
		}
		if h.needs.Engine.Modes(s.Handle).Now != mode {
			h.seconds.Drop(m.Conversation)
			return nil, errors.New(a.facts.Engine + " did not go into the permission mode in which it only reads and plans, so it was not asked.")
		}
	}
	a.mode = mode
	return s, nil
}

// leftRole is why Marshal itself ends a reply of the second model, or does not ask it.
type leftRole struct {
	sentence string
	sure     bool // it counts also when the engine ended its reply before it could be stopped
	passing  bool // it may go well the next time
}

func (l *leftRole) Error() string { return l.sentence }

// leftIn is why a reply of the second does not count as one, or nil.
func leftIn(stop context.Context, result reply.Result) *leftRole {
	var why *leftRole
	if errors.As(context.Cause(stop), &why) && (result.Stopped || why.sure) {
		return why
	}
	return nil
}

// guarded lets the second model only advise. Whatever it asks is answered no without a
// question to the user, and the reply goes on. When that is not possible while the question
// is open, when it leaves its mode, or when a step has changed a file without asking, the
// reply is ended. A no to a plan can make the engine write the next plan, and so on without
// an end, so the first one is its advice and at a second one the reply is over.
func (h *Head) guarded(mode string, handle Session, end context.CancelCauseFunc, in <-chan Event, heard func(), r *asking) <-chan Event {
	out := make(chan Event)
	go func() {
		defer close(out)
		planned, enough := false, false
		var steps pair.Steps
		open := refusals{}
		defer open.over(end)
		for ev := range in {
			heard()
			switch ev.Kind {
			case Withdrawn:
				open.takenBack(ev.Question.ID)
				continue // its questions never go to a window
			case Finished, Failed:
				open.over(end)
			}
			if ev.Kind == ActivityStep && ev.Activity.State == ActivityDone && ev.Activity.Change != "" {
				out <- ev // the user sees what it did
				end(&leftRole{sentence: pair.Wrote, sure: true})
				continue
			}
			if enough {
				if ev.Kind == Finished || ev.Kind == Failed {
					out <- Event{Kind: Finished, Facts: ev.Facts}
				}
				continue
			}
			switch ev.Kind {
			case ModeChanged:
				if ev.PermissionMode != "" && ev.PermissionMode != mode {
					end(&leftRole{sentence: "The second model left the permission mode in which it only reads and plans, so Marshal stopped its reply.", sure: true})
				}
				continue
			case ActivityStep:
				ended := ev.Activity.State == ActivityDone || ev.Activity.State == ActivityFailed
				declined := steps.Told(cmp.Or(ev.Activity.ID, ev.Activity.Title), ev.Activity.Title, ev.Activity.Output, ended, ev.Activity.State == ActivityFailed)
				ev.Activity.Declined = ev.Activity.State == ActivityFailed && (ev.Activity.Declined || declined)
			case TextPiece:
				steps.Said()
			case Asked:
				if ev.Question.Plan != "" && planned {
					enough = true
					deaf := &leftRole{sentence: "The second model did not end its reply, so Marshal stopped it.", passing: true}
					late := time.AfterFunc(h.patience, func() { end(deaf) })
					defer late.Stop()
					go func() { // the engine withdraws the question itself
						if h.needs.Engine.Cancel(handle) != nil {
							end(deaf)
						}
					}()
					continue
				}
				steps.No()
				no := ""
				for _, c := range ev.Question.Choices {
					if c.No {
						no = c.ID
					}
				}
				if ev.Question.Plan != "" { // its advice stands there
					planned = true
					if r != nil {
						shown := pair.NewHold(false) // as it stands in the reply, without a verdict
						r.plan.Store(strings.TrimSpace(shown.Add(ev.Question.Plan) + shown.Flush()))
					}
					out <- Event{Kind: TextPiece, Text: "\n\n" + ev.Question.Plan + "\n\n"}
				}
				if no == "" || h.needs.Engine.Answer == nil {
					end(notRefused())
					continue
				}
				asked := open.add(ev.Question.ID)
				go func() { // the engine may tell more before it takes the answer
					if h.needs.Engine.Answer(handle, ev.Question.ID, no) != nil {
						asked.wait(h.grace, end)
					}
				}()
				continue
			}
			out <- ev // incoming reads to the end
		}
	}()
	return out
}

// resumeSecond is the session of the second model's last reply, when it is the same engine.
func (h *Head) resumeSecond(earlier []Turn, v Voice, p Replay) session.Resume {
	for n := len(earlier) - 1; n >= 0; n-- {
		t := earlier[n]
		if t.SecondReply == nil || t.Second == nil || heard(t.SecondReply.Reply) && !t.SecondReply.reached() {
			continue
		}
		if p.Revision == "" || t.SecondReply.ReplayRevision != p.Revision {
			return session.Resume{}
		}
		last := session.Talk{Engine: t.Second.Engine, Account: t.Second.Account, Session: t.SecondReply.EngineSession, Sent: t.Facts.Sent}
		return session.Which(last, session.Talk{}, v.Engine, v.Account, h.broughtBack())
	}
	return session.Resume{}
}

// contextOfSecond is contextSize for the second model.
func contextOfSecond(earlier []Turn, v Voice) int {
	for n := len(earlier) - 1; n >= 0; n-- {
		t := earlier[n]
		if t.Second != nil && t.SecondReply != nil && t.Second.Engine == v.Engine && t.Second.Model == v.Model && t.SecondReply.Facts.ContextSize > 0 {
			return t.SecondReply.Facts.ContextSize
		}
	}
	return 0
}
