package conversation

import (
	"cmp"
	"context"
	"errors"
	"time"

	"github.com/Zen1th53/marshal/internal/conversation/compose"
	"github.com/Zen1th53/marshal/internal/conversation/pair"
	"github.com/Zen1th53/marshal/internal/conversation/reply"
	"github.com/Zen1th53/marshal/internal/conversation/session"
	"github.com/Zen1th53/marshal/internal/conversation/voice"
)

// adviser is the reply of the second model while it runs. It has nothing in common with
// the lead's but the stream to the windows.
type adviser struct {
	policy   Replay
	live     *running
	facts    Facts
	thinking bool
	mode     string // the one that only reads and plans
}

func (a *adviser) tell(ev Event) {
	if ev.Kind == Thinking {
		a.thinking = ev.On
	}
	ev.Conversation, ev.Turn, ev.Voice = a.live.conversation, a.live.turn, SeatSecond
	a.live.told.Add(ev)
}

// advise gets the reply of the second model. lead are the facts that name the lead.
func (h *Head) advise(stop context.Context, live *running, m Message, isNew bool, lead Facts) SecondReply {
	a := &adviser{live: live, facts: h.factsOfSecond(m.Second, live)}
	a.tell(Event{Kind: VoiceStarted, Facts: a.facts})
	a.tell(Event{Kind: Progress, Text: sendingLine})
	stop, end := context.WithCancelCause(stop)
	defer end(nil)
	result, key := h.consult(stop, end, a, m, isNew, lead)
	if why := leftIn(stop, result); why != nil {
		result.Stopped, result.Failure, result.Useless = false, why.sentence, !why.passing
		result.Button, result.SignIn, result.Limit, result.Missing, result.AccountGone = nil, nil, nil, false, false
	}
	if a.thinking {
		a.tell(Event{Kind: Thinking})
	}

	r := SecondReply{
		State: TurnFinished, Notes: result.Notes, Steps: steps(result.Steps), EngineSession: key, ReplayRevision: a.policy.Revision,
		Reply: convertParts(result.Parts, func(string) (string, string) { return "", "" }), Facts: facts(result, a.facts, m.Second.Model),
	}
	ended := Event{Kind: VoiceEnded, Facts: r.Facts}
	switch {
	case result.Stopped:
		r.State, r.EndedByMarshal = TurnStopped, !live.stoppedByUser(SeatSecond)
		r.CutOff = r.EndedByMarshal
		ended.Stopped, ended.EndedByMarshal = true, r.EndedByMarshal
	case result.Failure != "":
		r.State, r.Failure, r.Button, r.SignIn = TurnFailed, result.Failure, (*Button)(result.Button), (*SignIn)(result.SignIn)
		r.Missing, ended.Missing = result.Missing, result.Missing
		r.AccountGone, ended.AccountGone = result.AccountGone, result.AccountGone
		r.Useless, ended.Useless = result.Useless, result.Useless
		r.Limited, ended.Limited = result.Limit != nil, result.Limit != nil
		ended.Text, ended.Button, ended.SignIn = r.Failure, r.Button, r.SignIn
	}
	if r.State == TurnFailed && m.Who == SeatSecond {
		h.holdWaiting(live)
	}
	live.ended(SeatSecond)
	a.tell(ended)
	return r
}

// consult sends the message to the second model's own session and follows its reply.
func (h *Head) consult(stop context.Context, end context.CancelCauseFunc, a *adviser, m Message, isNew bool, lead Facts) (result reply.Result, key string) {
	attempts := 0
prepare:
	attempts++
	earlier, err := h.earlier(m.Conversation, a.live.turn, isNew)
	if err != nil {
		return failed(err), ""
	}
	p := h.replay(m.Second.Engine)
	if !maySend(p, a.live, m, earlier, false) {
		return reply.Result{Failure: withheld}, ""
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
	if introducing {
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
		text = voice.IntroduceAs(pair.Role(leads), known, before, inFront(state, again, m.aboutFor(p)), m.Text)
	} else {
		text = voice.Say(inFront(state, h.missed(SeatSecond, earlier), again, m.aboutFor(p), pair.Reminder(leads)), m.Text)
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
		return reply.Result{Failure: withheld}, ""
	}
	if omitted := total - len(earlier); introducing && omitted > 0 {
		note(privacyNotice(omitted))
	}
	s.Noted = true

	word := firstWord{tell: a.tell}
	result = reply.Run(stop, reply.Engine{
		Send: func(ctx context.Context) <-chan reply.Event {
			s.Introduced, s.Told = true, work
			heard := a.live.silence.Second.Begin(h.processProbe(s.Handle))
			events := h.needs.Engine.Send(ctx, s.Handle, EngineMessage{ReplayRevision: p.Revision, Text: text, Files: m.Files})
			word.sent()
			return incoming(ctx, h.guarded(a.mode, s.Handle, end, events, heard))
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
// question to the user, and the reply goes on. When that is not possible, when it leaves
// its mode, or when a step has changed a file without asking, the reply is ended. A no to a
// plan can make the engine write the next plan, and so on without an end, so the first one is
// its advice and at a second one the reply is over.
func (h *Head) guarded(mode string, handle Session, end context.CancelCauseFunc, in <-chan Event, heard func()) <-chan Event {
	out := make(chan Event)
	go func() {
		defer close(out)
		planned, enough := false, false
		var steps pair.Steps
		for ev := range in {
			heard()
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
			case Withdrawn:
				continue // its questions never go to a window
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
					out <- Event{Kind: TextPiece, Text: "\n\n" + ev.Question.Plan + "\n\n"}
				}
				go func() { // the engine may tell more before it takes the answer
					if no == "" || h.needs.Engine.Answer == nil || h.needs.Engine.Answer(handle, ev.Question.ID, no) != nil {
						end(&leftRole{sentence: "The second model asked for something that it may not do and could not be told no, so Marshal stopped its reply."})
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
		if t.SecondReply == nil || t.Second == nil {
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
