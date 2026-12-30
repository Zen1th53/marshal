package marshal

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/architecture"
	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/memory"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/settings"
	"github.com/Zen1th53/marshal/internal/work"
)

// What an earlier Marshal left in the project: its conversations stand in the
// windows' lists beside the present ones, and can be read. So can one that was held
// with an engine itself, when the user looks for it.

// earlierMark begins the id of an earlier conversation. No present one has a
// slash in its id.
const earlierMark = "earlier/"

// errEarlier refuses what would change an earlier conversation.
var errEarlier = errors.New("This conversation was not held in this Marshal, so it can only be read.")

// earlier is what was found, and all that Marshal says beside the replies.
type earlier struct {
	over chan struct{} // closed when all is read and the settings are taken over
	left chan struct{} // closed when nobody listens any more whether an earlier Marshal runs

	records *project.Project // keeps the notices that stay until they are put away

	// Only the start and then readEarlier have these two.
	runs    []notice  // what was said of its Auto runs that did not end
	offered []offered // its work that a notice leads to
	rest    []notice  // what an earlier start said of other things

	mu     sync.Mutex
	all    []conversation.Summary
	away   map[string]bool                // the IDs of notices that the user has put away
	mapped sync.Once                      // the map was looked for
	notes  []notice                       // all that was said, in order
	more   chan struct{}                  // closed when another one has come; nil while nobody waits for that
	only   map[string]conversation.Origin // what was found that only its engine can read, by ID
}

// notice is something that Marshal says beside the replies. One with an ID takes the place of
// the one before with this ID, and without a text it only takes that one back.
type notice struct {
	id, text string
	lines    []string           // a list under the text
	leads    leads              // where its button leads
	branch   string             // the only one that toBranches is about, or empty
	away     bool               // without a text: the user has put it away in the terminal, so only the page takes it back
	keep     bool               // the next start tells it again, until it is put away or taken back
	work     []work.EarlierWork // what it offers, for the next start
	forgets  bool               // what a Forget means, which the terminal says before older ones
}

// A kept notice is a record with its ID as the key, because its branch tells it only once.
const noticeKind = "notice"

type keptNotice struct {
	Text  string
	Lines []string           `json:",omitempty"`
	Leads leads              `json:",omitempty"`
	Work  []work.EarlierWork `json:",omitempty"` // of offered
}

type leads int

const ( // kept in records: a new one goes to the end
	nowhere leads = iota
	toSettings
	toMemory
	toBranches
)

// The IDs of the notices that change.
const (
	earlierWork     = "earlier-work"
	earlierMemories = "earlier-memories"
	earlierSettings = "earlier-settings"
	earlierTasks    = "earlier-tasks"
	earlierSaid     = "earlier-said/" // and the sentence, for one that stays true
)

// isOpenInOlder is said for as long as it is so.
var isOpenInOlder = notice{id: "earlier-open", text: "An older Marshal has this folder open too."}

// readEarlier reads what is there, takes it over once, and then listens whether an earlier
// Marshal starts or ends, and whether its work was taken in here, until life ends.
func (r *root) readEarlier() {
	defer close(r.before.left)
	changes, works := r.opened.EarlierRuns(r.life), r.work.Changed(r.life)
	runs := <-changes // the first one comes at once
	if runs {
		r.before.say(isOpenInOlder) // its work is told as held, and lookAgain comes when it ends
	} else {
		r.lookAgain(true)
	}
	for _, n := range r.before.rest { // after the work, which waits for the user
		r.before.say(n)
	}
	r.lookAtTasks()
	held := r.settleEarlier(runs)
	settled := r.takeEarlierSettings() // it can ask an engine
	r.takeEarlierMemories(settled)     // only now: they may have been switched off
	close(r.before.over)
	for changes != nil || works != nil {
		select {
		case _, more := <-works:
			if !more {
				works = nil
				continue
			}
			r.lookAtTasks()
			if !runs { // else its work is not among the branches
				r.lookAgain(false)
			}
			continue
		case now, more := <-changes:
			if !more {
				changes = nil
				continue
			}
			runs = now
		}
		r.work.OlderOpen(runs) // before lookAgain, which asks for the branches
		if runs {
			r.before.say(isOpenInOlder)
			for _, o := range r.before.offered { // its work is not to be taken in half done
				n := o.notice()
				n.leads = nowhere
				r.before.say(n)
			}
			continue
		}
		for _, n := range append(held, isOpenInOlder) {
			r.before.say(notice{id: n.id})
		}
		r.lookAgain(true) // the earlier one can have merged or delivered in between
		held = r.settleEarlier(false)
		r.takeEarlierMemories(settled)
	}
}

// offered is work of an earlier Marshal that a notice leads to.
type offered struct {
	text string
	work []work.EarlierWork
}

// earlierRun and its ID name the notice of an Auto run that did not end.
const earlierRun = "earlier-run/"

const workIsLeft = "This work of the older Marshal is not merged into your branch yet."

func (o offered) notice() notice {
	n := notice{id: earlierWork + "/" + o.work[0].Branch, text: o.text, leads: toBranches, keep: true, work: o.work}
	if len(o.work) == 1 {
		n.branch = o.work[0].Branch
	}
	if len(o.work) > 1 || o.text == workIsLeft {
		n.lines = convert(o.work, func(w work.EarlierWork) string { return w.Title })
	}
	return n
}

// tellKept says again what an earlier start said and nobody has put away. The runs and the work
// wait for lookAgain, which knows whether it is still so, and the rest comes after them.
func (r *root) tellKept() {
	all, _ := r.opened.List(noticeKind) // one that cannot be read is not told
	r.before.mu.Lock()
	defer r.before.mu.Unlock()
	for _, one := range all {
		var k keptNotice
		if json.Unmarshal(one.Bytes, &k) != nil {
			continue
		}
		n := notice{id: one.Key, text: k.Text, lines: k.Lines, leads: k.Leads, keep: true}
		switch {
		case len(k.Work) > 0:
			r.before.offered = append(r.before.offered, offered{k.Text, k.Work})
		case strings.HasPrefix(n.id, earlierRun):
			r.before.runs = append(r.before.runs, n)
		default:
			r.before.rest = append(r.before.rest, n)
		}
	}
}

// lookAgain puts right what was said of the runs and the work before. The work branch tells of
// each only once. all says again what is still so; else only what was taken in or merged since
// is taken back.
func (r *root) lookAgain(all bool) {
	if all && len(r.before.runs) > 0 {
		unfinished := r.opened.Earlier().Unfinished
		r.before.runs = slices.DeleteFunc(r.before.runs, func(n notice) bool {
			if slices.ContainsFunc(unfinished, func(x project.EarlierRun) bool { return n.id == earlierRun+x.ID }) {
				r.before.say(n)
				return false
			}
			r.before.say(notice{id: n.id})
			return true
		})
	}
	// What is left of one that the user has put away would come back under another ID.
	r.before.offered = slices.DeleteFunc(r.before.offered, func(o offered) bool { return r.before.isAway(o.notice().id) })
	if len(r.before.offered) == 0 {
		return
	}
	there, err := r.work.Branches(context.Background())
	if err != nil {
		return // it stays without a button
	}
	var still []offered
	for _, o := range r.before.offered {
		id, was := o.notice().id, len(o.work)
		o.work = slices.DeleteFunc(o.work, func(w work.EarlierWork) bool {
			return !slices.ContainsFunc(there, func(b work.Branch) bool { return b.Name == w.Branch })
		})
		if len(o.work) < was {
			o.text = workIsLeft
		}
		if len(o.work) == 0 || o.notice().id != id {
			r.before.say(notice{id: id})
		}
		if len(o.work) > 0 {
			if all || len(o.work) < was {
				r.before.say(o.notice())
			}
			still = append(still, o)
		}
	}
	r.before.offered = still
}

// lookAtTasks puts right what is said of the tasks that came over, as long as it stands there.
func (r *root) lookAtTasks() {
	said := r.before.textOf(earlierTasks)
	if said == "" {
		return
	}
	if now, err := r.work.EarlierTasks(); err == nil && now != said {
		r.before.say(notice{id: earlierTasks, text: now, keep: now != ""})
	}
}

// settleEarlier settles the mode, the work and the memories with their branches, and reads
// the conversations. Each branch tells what it has taken only once. held is what is true only
// while the earlier Marshal has the folder open.
func (r *root) settleEarlier(runs bool) (held []notice) {
	found := r.opened.Earlier()
	if !found.Found {
		return nil
	}
	a := r.work.TakeEarlier(context.Background(), work.Earlier{
		Mode: found.Mode, Held: runs,
		Auto: convert(found.Unfinished, func(x project.EarlierRun) work.EarlierRun { return work.EarlierRun{ID: x.ID, Branches: x.Branches} }),
		Finished: convert(found.Waiting, func(x project.EarlierTask) work.EarlierFinished {
			return work.EarlierFinished{Title: x.Title, Branch: x.Branch}
		}),
		Tasks: convert(found.Planned, func(x project.EarlierPlanned) work.EarlierTask { return work.EarlierTask(x) }),
	})
	for i, sentence := range a.Notes {
		r.noteHere("earlier", "Something of an older Marshal was found.", sentence) // it can name a task
		n := notice{id: sentence, text: sentence}
		switch {
		case a.Marks[i].WhileOpen:
			held = append(held, n)
		case a.Marks[i].Run != "":
			n.id, n.keep = earlierRun+a.Marks[i].Run, true
			r.before.runs = append(r.before.runs, n)
		case a.Marks[i].Tasks:
			if r.before.isAway(earlierTasks) { // more tasks are news
				r.before.say(notice{id: earlierTasks})
			}
			n.id, n.keep = earlierTasks, true
		case a.Marks[i].Again:
			n.id = "" // that start knows how it went
		default:
			n.id, n.keep = earlierSaid+sentence, true
		}
		r.before.say(n)
	}
	if len(a.Work) > 0 {
		o := offered{cmp.Or(a.WorkText, "The work of the unfinished Auto run can be looked at."), a.Work}
		r.noteHere("earlier", "Work of an older Marshal is not merged.", o.text)
		r.before.say(o.notice())
		r.before.offered = append(r.before.offered, o)
	}
	r.before.mu.Lock()
	r.before.all = convert(found.Conversations, func(c project.EarlierConversation) conversation.Summary {
		return conversation.Summary{ID: earlierMark + c.ID, Title: c.Title, Last: c.Time}
	})
	r.before.mu.Unlock()
	return held
}

// takeEarlierMemories takes over what the project remembered. No conversation is told of it
// before the user's "no" to that has come over too; settled says that all settings have. Else
// the next start tries again.
func (r *root) takeEarlierMemories(settled bool) {
	known := r.opened.EarlierKnown()
	if now, _ := r.settings.Values(); known.Memory == "off" && now.Memory && !settled {
		return
	}
	taken, err := r.memory.TakeOlder(convert(known.Memories, func(m project.EarlierMemory) memory.Older { return memory.Older(m) }))
	if err != nil {
		r.note("earlier", "Not all memories of an older Marshal are here: "+err.Error())
	}
	if taken.Sentence != "" {
		r.note("earlier", taken.Sentence)
		n := notice{id: earlierMemories, text: taken.Sentence, keep: true}
		if taken.Waiting > 0 {
			n.leads = toMemory
		}
		r.before.say(n)
	}
}

// takeEarlierSettings takes over what the user chose in an earlier Marshal, once, and reports
// whether all of it is settled. It can ask an engine for its models, so the windows do not
// wait for it.
func (r *root) takeEarlierSettings() bool {
	user, err := r.project.EarlierSettings()
	if err != nil { // the next start tries again
		r.note("earlier", "The settings of the earlier Marshal could not be read.")
		return false
	}
	known := r.opened.EarlierKnown() // an earlier Marshal called Antigravity "agy" as well
	w := known.Work
	more := &settings.EarlierMore{
		Updates: user.Updates, Movement: user.Movement, GoneOfUser: user.Other,
		Memory: known.Memory, Notices: known.Notices, Unread: known.Unread,
		WorkersAtOnce: w.AtOnce, WorkerMinutes: w.Minutes,
		WorkerSilence:   settings.Limit{Chosen: w.NeverSilent || w.Silent > 0, Most: w.Silent},
		WorkersOfEngine: map[string]int{}, Workers: map[string]settings.Start{},
		WorkersOff: convert(w.Off, fromWebEngineID), Leads: cmp.Or(fromWebEngineID(known.Leads), r.leading()),
		TestCommand: w.TestCommand, Gone: w.Other,
	}
	for engine, n := range w.OfEngine {
		more.WorkersOfEngine[fromWebEngineID(engine)] = n
	}
	for engine, s := range w.Models {
		more.Workers[fromWebEngineID(engine)] = settings.Start{Model: s.Model, Effort: s.Effort}
	}
	if user.CodexHome != "" {
		// One that is not found is told as not here.
		more.Accounts = map[string]string{"codex": cmp.Or(r.engines.EarlierAccount(user.CodexHome), user.CodexHome)}
	}
	start := known.Start
	start.Engine = fromWebEngineID(start.Engine)
	taken, err := r.settings.TakeOver(context.Background(), settings.Earlier{CrashReports: user.CrashReports,
		OpenWeb: user.OpenWeb, Appearance: user.Appearance, Start: settings.Start(start), More: more, Heat: r.earlierHeat()})
	all := taken.Sentences() // also with an error: what was done is not told again
	for _, sentence := range all {
		r.noteHere("earlier", "The settings of the earlier Marshal were looked at.", sentence) // the values stay out of a report
	}
	if len(all) > 0 {
		before := r.before.linesOf(earlierSettings) // an earlier start may have done a part, and can say a thing again
		all = append(before, slices.DeleteFunc(all, func(s string) bool { return slices.Contains(before, s) })...)
		r.before.say(notice{id: earlierSettings, text: "This is what became of your settings of the earlier Marshal.", lines: all, leads: toSettings, keep: true})
	}
	if err != nil {
		r.note("earlier", err.Error())
	}
	return err == nil
}

// earlierHeat is what the user chose about a hot computer in an earlier Marshal, and nil when
// that is not known now; the next start then looks again.
func (r *root) earlierHeat() *settings.Heat {
	chosen, err := r.project.HeatGuard()
	if err == nil && chosen != project.UsualHeatGuard { // then it matters whether this computer tells degrees
		ctx, stop := context.WithTimeout(r.life, 10*time.Second)
		defer stop()
		_, err = r.computer.now(ctx)
	}
	if err != nil {
		return nil
	}
	return (*settings.Heat)(&chosen)
}

// earlierMap takes over the map that was accepted in an earlier Marshal, once and only
// when somebody looks at the map: it lists the files of the project.
func (r *root) earlierMap() {
	r.before.mapped.Do(func() {
		if _, err := r.mapped.Map(); !errors.Is(err, architecture.ErrNoMap) {
			return
		}
		old := r.opened.EarlierKnown().Map
		if old == nil {
			return
		}
		taken, err := r.mapped.TakeEarlier(context.Background(), architecture.EarlierMap{Purpose: old.Purpose, Accepted: old.Accepted, Rules: old.Rules,
			Parts: convert(old.Parts, func(x project.EarlierPart) architecture.EarlierPart { return architecture.EarlierPart(x) }),
			Lines: convert(old.Lines, func(x project.EarlierLine) architecture.EarlierLine { return architecture.EarlierLine(x) })})
		if err != nil {
			r.note("earlier", "The map of the earlier Marshal could not be taken over: "+err.Error())
		} else if taken {
			r.note("earlier", "The map of the earlier Marshal was taken over.")
		}
	})
}

// tell adds a sentence for the windows, the open ones too.
func (e *earlier) tell(sentence string) { e.say(notice{text: sentence}) }

// say is tell for a notice. One that the user has put away stays away until it is taken back.
func (e *earlier) say(n notice) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if n.text == "" {
		delete(e.away, n.id)
		e.forget(n.id)
	} else if n.id != "" && e.away[n.id] {
		return
	}
	if n.keep {
		data, err := json.Marshal(keptNotice{n.text, n.lines, n.leads, n.work})
		if err == nil {
			_ = e.records.Put(project.Record{Kind: noticeKind, Key: n.id, Bytes: data}) // else it is told only now
		}
	}
	e.add(n)
}

// forget does not tell it at the next start. It needs mu, as add does.
func (e *earlier) forget(id string) { _ = e.records.Delete(noticeKind, id) }

// isAway reports whether the user has put a notice away.
func (e *earlier) isAway(id string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.away[id]
}

// textOf is the text of a notice that stands there, empty when there is none.
func (e *earlier) textOf(id string) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, n := range slices.Backward(e.notes) {
		if n.id == id {
			return n.text
		}
	}
	return ""
}

// linesOf are the lines of a notice that stands there, nil when there is none.
func (e *earlier) linesOf(id string) []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, n := range slices.Backward(e.notes) {
		if n.id == id {
			return slices.Clone(n.lines)
		}
	}
	return nil
}

// putAway is the click on a notice in one of the windows. One that was taken back meanwhile
// is over, and the next one with its ID is new.
func (e *earlier) putAway(id string, inTerminal bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, n := range slices.Backward(e.notes) {
		if n.id != id {
			continue
		}
		if n.text != "" {
			if e.away == nil {
				e.away = map[string]bool{}
			}
			e.away[id] = true
			e.forget(id)
			e.add(notice{id: id, away: inTerminal})
		}
		return
	}
}

// add needs mu.
func (e *earlier) add(n notice) {
	e.notes = append(e.notes, n)
	if e.more != nil {
		close(e.more)
		e.more = nil
	}
}

// told gives a window the notices that are there and then each new one, until ctx ends. One
// that another has taken the place of already is left out, but not that it was taken back.
func (r *root) told(ctx context.Context) <-chan notice {
	out := make(chan notice)
	go func() {
		defer close(out)
		for given := 0; ; {
			r.before.mu.Lock()
			left := slices.Clone(r.before.notes[given:])
			if r.before.more == nil {
				r.before.more = make(chan struct{})
			}
			more := r.before.more
			r.before.mu.Unlock()
			given += len(left)
			for i, n := range left {
				taken := n.text == "" && !n.away // a window that has put it away shows no other one before it hears this
				if n.id != "" && slices.ContainsFunc(left[i+1:], func(later notice) bool {
					return later.id == n.id && (!taken || later.text == "" && !later.away)
				}) {
					continue
				}
				select {
				case out <- n:
				case <-ctx.Done():
					return
				}
			}
			select {
			case <-more:
			case <-ctx.Done():
				return
			}
		}
	}()
	return out
}

func (e *earlier) conversations() []conversation.Summary {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.all)
}

func isEarlier(id string) bool { return strings.HasPrefix(id, earlierMark) }

// earlierNote is the word beside an earlier conversation in both windows.
func earlierNote(id string) string {
	if isEarlier(id) {
		return "earlier version"
	}
	return ""
}

// conversations lists the present and the earlier conversations: the pinned ones, then
// the last used first.
func (r *root) conversations() ([]conversation.Summary, error) {
	all, err := r.conversation.Conversations()
	all = append(all, r.before.conversations()...)
	slices.SortStableFunc(all, func(a, b conversation.Summary) int {
		switch {
		case a.Pinned && !b.Pinned:
			return -1
		case b.Pinned && !a.Pinned:
			return 1
		}
		return b.Last.Compare(a.Last)
	})
	return all, err
}

// find looks in the present conversations and in the earlier ones.
func (r *root) find(ctx context.Context, text string) ([]conversation.Found, error) {
	found, err := r.conversation.Find(ctx, text)
	for _, f := range r.opened.FindEarlier(ctx, text) {
		found = append(found, conversation.Found{Conversation: earlierMark + f.ID, Title: f.Title, Excerpt: f.Excerpt, Last: f.Time})
	}
	return found, err
}

// turns are the turns of a present or an earlier conversation, oldest first, with
// those that a present one went on from.
func (r *root) turns(id string) ([]conversation.Turn, error) {
	if !isEarlier(id) {
		c, err := r.conversation.Open(id)
		if len(c.Before) == 0 {
			return c.Turns, err
		}
		// They get no ID, like those of an earlier conversation.
		return append(convert(c.Before, func(s conversation.Said) conversation.Turn {
			t := conversation.Turn{Text: s.User, State: conversation.TurnFinished, Withheld: s.Withheld}
			if s.Reply != "" {
				t.Reply = []conversation.Part{{Text: s.Reply}}
			}
			return t
		}), c.Turns...), err
	}
	if o, _, is := r.onlyIn(id); is {
		// Both windows send the next message to the engine of the last turn.
		return []conversation.Turn{{Engine: o.Engine, State: conversation.TurnFinished, Reply: []conversation.Part{{
			Text: "Only the engine can read what was said here. Write a message, and it goes on from there in a new conversation."}}}}, nil
	}
	said, err := r.opened.EarlierTurns(strings.TrimPrefix(id, earlierMark))
	var turns []conversation.Turn
	for _, s := range said {
		if s.Speaker == "user" || len(turns) == 0 {
			turns = append(turns, conversation.Turn{State: conversation.TurnFinished, Facts: conversation.Facts{Sent: s.Time}})
		}
		last := &turns[len(turns)-1]
		if s.Speaker == "user" {
			last.Text = s.Text
		} else {
			last.Reply = append(last.Reply, conversation.Part{Text: s.Text})
		}
		last.Withheld = !r.mayTell(last.Facts.Sent)
	}
	return turns, err
}

func (r *root) rename(id, title string) error {
	if isEarlier(id) {
		return errEarlier
	}
	return r.conversation.Rename(id, title)
}

func (r *root) delete(id string) error {
	if isEarlier(id) {
		return errEarlier
	}
	return r.conversation.Delete(id)
}

func (r *root) pin(id string, on bool) error {
	if isEarlier(id) {
		return errEarlier
	}
	return r.conversation.Pin(id, on)
}

func (r *root) copyConversation(id, before string) (conversation.Copied, error) {
	if isEarlier(id) {
		return conversation.Copied{}, errEarlier
	}
	return r.conversation.Copy(id, before)
}

// elsewhere are the conversations that the user held with an engine itself in this
// folder, without the sessions of this Marshal's own conversations.
func (r *root) elsewhere(ctx context.Context) ([]project.EngineConversation, []string) {
	ours := map[string]bool{}
	all, _ := r.conversation.Conversations()
	for _, s := range all {
		c, _ := r.conversation.Open(s.ID)
		for _, t := range c.Turns {
			ours[toWebEngineID(t.Engine)+" "+t.EngineSession] = true // the project branch says "agy" as well
			if t.Second != nil && t.SecondReply != nil {
				ours[toWebEngineID(t.Second.Engine)+" "+t.SecondReply.EngineSession] = true
			}
		}
	}
	found, notes := r.opened.LookForConversations(func(engine, session string) bool { return ours[engine+" "+session] })
	here, ok := r.opened.SessionsHere()
	if !ok { // then nobody knows which of them only the engine can read
		return found, notes
	}
	only := map[string]conversation.Origin{}
	for _, e := range r.usable() {
		name := toWebEngineID(e.Name)
		account := r.accountOf(e.Name).ID
		talks, _, failure := r.engines.Talks(ctx, e.Name, account, r.opened.Folder)
		if failure != nil {
			continue // most engines tell none, which is no news for the user
		}
		for _, t := range talks {
			if ours[name+" "+t.ID] || here(name, t.ID) {
				continue
			}
			id := onlyMark + name + "/" + t.ID
			only[earlierMark+id] = conversation.Origin{Engine: e.Name, Account: account, Session: t.ID, Title: t.Title}
			found = append(found, project.EngineConversation{ID: id, Title: t.Title, Engine: e.Title, Time: t.At})
		}
	}
	r.before.mu.Lock()
	r.before.only = only
	r.before.mu.Unlock()
	slices.SortStableFunc(found, func(a, b project.EngineConversation) int { return b.Time.Compare(a.Time) })
	return found, notes
}

// onlyMark begins, after earlierMark, the ID of a conversation that only its engine can read.
const onlyMark = "only/"

// onlyIn is the conversation that only its engine can read. is says that the ID is of
// such a one, and known that it was found since Marshal started.
func (r *root) onlyIn(id string) (o conversation.Origin, known, is bool) {
	r.before.mu.Lock()
	defer r.before.mu.Unlock()
	o, known = r.before.only[id]
	return o, known, strings.HasPrefix(id, earlierMark+onlyMark)
}

// goingOn makes a message in an earlier conversation the first one of a new
// conversation, whose engine is told what was said before.
func (r *root) goingOn(m conversation.Message) (conversation.Message, error) {
	if !isEarlier(m.Conversation) {
		return m, nil
	}
	if o, known, is := r.onlyIn(m.Conversation); is && !known {
		return m, errors.New("Look for the conversations held outside Marshal again, and open this one there.")
	} else if is {
		if !r.lastForgotten().IsZero() { // nobody can look whether it was said there
			return m, errors.New("You have forgotten a memory, and Marshal cannot read what was said in this conversation. So no engine goes on with it. Begin a new conversation.")
		}
		m.Conversation, m.Origin = "", &o
		return m, nil
	}
	turns, err := r.turns(m.Conversation)
	if err != nil {
		return m, err
	}
	id := m.Conversation
	m.Conversation = ""
	for i, t := range turns { // the conversation asks for each whether an engine may be told of it
		var said []string
		for _, p := range t.Reply {
			said = append(said, p.Text)
		}
		m.Before = append(m.Before, conversation.Said{Turn: fmt.Sprint(id, "/", i), Oldest: t.Facts.Sent, User: t.Text, Reply: strings.Join(said, "\n\n")})
	}
	return m, nil
}
