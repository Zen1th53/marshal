package marshal

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/memory"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/work"
)

// What the user forgets reaches no engine again. Nobody can tell in which other words, or in
// which language, the same thing was said before, nor which engine repeated it. So after a
// Forget no engine is told what was said before it, and no session from before it goes on.
// The user still sees every conversation. Kept memories are told as before.

// forgetting is held by whoever forgets, and read by whoever gives words to an engine, so
// that nothing written with the old permission goes out after the click.
type forgetting struct {
	mu    sync.RWMutex
	since time.Time // the last Forget, zero when there was none

	ours sync.Mutex
	made map[[sha256.Size]byte]bool // texts without a source that this Marshal made since then
}

const (
	forgottenKind = "forgotten"
	forgottenKey  = "last"
)

// staysForgotten are the records that outlast a saved copy: what was forgotten since it was
// made is not brought back by it, and neither is its title.
func (r *root) staysForgotten() []project.Stay {
	gone := project.Stay{Kind: "memory-gone", Removes: "memory", Within: tookOver, Tells: memory.TellsForgottenTitle}
	if r.everForgot() { // until then all of it is the user's, and there is nothing to tell
		gone.Lines = namesMemory
	}
	return []project.Stay{
		gone,
		{Kind: "memory-excluded", Removes: "memory", Within: tookOver},
		{Kind: forgottenKind},
	}
}

// everForgot is also true when that cannot be read. Earlier versions did not all write down when
// it was, but the list has no title of one that was forgotten.
func (r *root) everForgot() bool {
	all, err := r.memory.Gone()
	return err != nil || !r.lastForgotten().IsZero() || slices.ContainsFunc(all, func(g memory.Gone) bool { return g.Title == "" })
}

// namesMemory finds the lines in which earlier versions named a memory that was kept or
// forgotten. Which of them is forgotten by now the line does not tell. A dropped one keeps its name.
func namesMemory(l project.Line) bool {
	return l.Kind == "memory" && (strings.HasSuffix(l.Here, "” was kept.") || strings.HasSuffix(l.Here, "” was forgotten."))
}

// readForgetting finds out when the user forgot something last. When that cannot be read,
// everything said until now is held back.
func (r *root) readForgetting() {
	one, found, err := r.opened.Get(forgottenKind, forgottenKey)
	if err == nil && found {
		err = json.Unmarshal(one.Bytes, &r.forgot.since)
	}
	if err != nil {
		r.forgot.since = time.Now()
		r.note("memory", "When a memory was last forgotten could not be read, so engines are not told what was said before now.")
	}
}

func (r *root) forgetMemory(id, why string, seen time.Time) error {
	err := r.noteMemory(id, "forgotten", func() error {
		r.forgot.mu.Lock()
		defer r.forgot.mu.Unlock()
		before, now := r.forgot.since, time.Now()
		if r.keepForgetting(now) != nil { // first, so that a sudden end leaves nothing open
			return errors.New("The memory was not forgotten, because Marshal could not save that. Try again.")
		}
		if err := r.memory.Forget(id, why, seen); err != nil {
			_ = r.keepForgetting(before)
			return err
		}
		r.forgot.since = now
		r.forgot.ours.Lock()
		defer r.forgot.ours.Unlock()
		r.forgot.made = nil
		return nil
	})
	if err == nil {
		r.before.say(notice{forgets: true, text: memory.ForgetNotice + " It may have been said in other words too, so engines are not told anything that was said before now. You still see all your conversations. " + r.staysAfterForget()})
		if r.before.isAway(withheldNotes) { // this Forget can withhold others than those that the user has read of
			r.before.say(notice{id: withheldNotes})
		}
		r.tellWithheld()
		r.cleanCopies(true)
	}
	return err
}

// staysAfterForget says what a Forget does with the saved copies, and where the words can still
// be after it.
func (r *root) staysAfterForget() string {
	const engines = "The files that the engines keep on this computer can still hold these words, and are not Marshal's to clean."
	of, unsure := r.ownCopies()
	switch {
	case unsure:
		return "Marshal takes this memory out of the saved copies of this project too, and tells you which it cannot clean. " + engines
	case of == 1:
		return "Marshal takes this memory out of the saved copy of this project too, and tells you if it cannot. " + engines
	case of > 1:
		return fmt.Sprintf("Marshal takes this memory out of the %d saved copies of this project too, and tells you which it cannot clean. ", of) + engines
	}
	return engines
}

const withheldNotes = "withheld-memories"

// tellWithheld names the kept memories that engines are not told since something was forgotten.
// A yes of the user after that, such as a changed word, lets engines be told again.
func (r *root) tellWithheld() {
	kept, _ := r.memory.Search("") // what cannot be read is not named
	n := notice{id: withheldNotes}
	for _, m := range kept {
		if m.Withheld {
			n.lines = append(n.lines, m.Title)
		}
	}
	if len(n.lines) > 0 {
		n.leads = toMemory
		n.text = "Engines are not told these kept memories, because they may repeat something you forgot. To have one told again, press Tell engines again beside it in Memory, or change its words and save it."
	} else if r.before.textOf(withheldNotes) == "" {
		return
	}
	r.before.say(n)
}

// thenWithheld does something with the kept memories and then says what is withheld now.
func (r *root) thenWithheld(err error) error {
	if err == nil && !r.lastForgotten().IsZero() {
		r.tellWithheld()
	}
	return err
}

func (r *root) keepForgetting(at time.Time) error {
	if at.IsZero() {
		return r.opened.Delete(forgottenKind, forgottenKey)
	}
	data, err := json.Marshal(at)
	if err != nil {
		return err
	}
	return r.opened.Put(project.Record{Kind: forgottenKind, Key: forgottenKey, Bytes: data, Time: at})
}

// lastForgotten is when the user last forgot something, zero when they never did.
func (r *root) lastForgotten() time.Time {
	r.forgot.mu.RLock()
	defer r.forgot.mu.RUnlock()
	return r.forgot.since
}

// replayRevision names what engines may be told now. It is empty when that cannot be read.
func (r *root) replayRevision() string {
	p, err := r.memory.Replay()
	if err != nil {
		return ""
	}
	return cmp.Or(p.Revision, neverForgotten)
}

// neverForgotten is the replayRevision while nothing was forgotten.
const neverForgotten = "all"

// replayFor is the permission to tell an engine what was said before. It is the same for
// every engine; whose work is told to whom stands in the memory branch.
func (r *root) replayFor(string) conversation.Replay {
	r.forgot.mu.RLock()
	revision, since := r.replayRevision(), r.forgot.since
	r.forgot.mu.RUnlock()
	repeats := r.repeatsForgotten()
	if revision == "" || repeats == nil {
		return conversation.Replay{}
	}
	// A text about the project has no date of its own. So it is told only when this Marshal
	// made it since then, and when it has no forgotten words.
	return conversation.Replay{Revision: revision, AllowText: func(text string) bool {
		return since.IsZero() || r.isOurs([]string{text}) && !repeats(text)
	}, Allow: func(sources []string, oldest time.Time, texts ...string) bool {
		if since.IsZero() {
			return revision == neverForgotten
		}
		if len(sources) == 0 {
			return r.isOurs(texts)
		}
		if oldest.IsZero() {
			oldest = oldestOf(sources)
		}
		return oldest.After(since)
	}}
}

// mayTell says whether engines may be told now what was written at that time, zero when that is
// not known. Nobody can tell from the words alone, see above.
func (r *root) mayTell(said time.Time, _ ...string) bool {
	r.forgot.mu.RLock()
	defer r.forgot.mu.RUnlock()
	return r.replayRevision() != "" && (r.forgot.since.IsZero() || said.After(r.forgot.since))
}

// oldestOf is when the first of these turns was written, zero when one does not tell. The ID
// of a turn begins with its time.
func oldestOf(turns []string) (oldest time.Time) {
	for _, id := range turns {
		at, err := time.Parse(turnTime, id[:min(len(id), len(turnTime))])
		if err != nil {
			return time.Time{}
		}
		if oldest.IsZero() || at.Before(oldest) {
			oldest = at
		}
	}
	return oldest
}

const turnTime = "20060102-150405"

// makes remembers a text without a source that was made of what engines may be told now, and
// returns it.
func (r *root) makes(text string) string {
	if text == "" || r.lastForgotten().IsZero() {
		return text
	}
	r.forgot.ours.Lock()
	defer r.forgot.ours.Unlock()
	if r.forgot.made == nil {
		r.forgot.made = map[[sha256.Size]byte]bool{}
	}
	r.forgot.made[sha256.Sum256([]byte(text))] = true
	return text
}

func (r *root) isOurs(texts []string) bool {
	r.forgot.ours.Lock()
	defer r.forgot.ours.Unlock()
	for _, text := range texts {
		if text != "" && !r.forgot.made[sha256.Sum256([]byte(text))] {
			return false
		}
	}
	return true
}

// withoutForgotten leaves out the lines about the work that repeat what was forgotten.
func (r *root) withoutForgotten(text string) string {
	if r.lastForgotten().IsZero() {
		return text
	}
	repeats := r.repeatsForgotten()
	if repeats == nil {
		return ""
	}
	var kept []string
	left := false
	for line := range strings.Lines(text) {
		if !repeats(line) {
			kept = append(kept, line)
		} else {
			left = true
		}
	}
	if left {
		kept = append(kept, "(Some lines about the work are left out here, because they come close to what the user has forgotten.)\n")
	}
	return strings.Join(kept, "")
}

// repeatsForgotten finds forgotten words in a text, whatever its age. It is nil when they
// cannot be read.
func (r *root) repeatsForgotten() func(text string) bool {
	p, err := r.memory.Replay()
	if err != nil {
		return nil
	}
	return func(text string) bool { return !p.Allow([]string{"text"}, time.Now(), text) }
}

// ifStill does something with an engine unless a memory was forgotten since the words for it
// were put together. Nothing can be forgotten while it is done, so it must not take long.
func (r *root) ifStill(revision string, do func()) bool {
	r.forgot.mu.RLock()
	defer r.forgot.mu.RUnlock()
	if revision == "" || revision != r.replayRevision() {
		return false
	}
	do()
	return true
}

const (
	forgottenMeanwhile = "You have just forgotten a memory, so this was not sent. Send it again."
	forgottenUnread    = "Marshal cannot read the list of forgotten memories, so nothing was sent to the engine."
)

// whyNotSent is what the user reads when ifStill was false.
func (r *root) whyNotSent(meanwhile string) string {
	if r.replayRevision() == "" {
		return forgottenUnread
	}
	return meanwhile
}

// sendIfStill gives a message of a conversation to its engine.
func (r *root) sendIfStill(ctx context.Context, t *talk, m conversation.EngineMessage) (events <-chan conversation.Event) {
	if !r.ifStill(m.ReplayRevision, func() {
		m.Text = r.withStarted(r.withPlace(r.withMemory(t, m.Text)), m.Text)
		events = r.withModes(t, r.engines.Send(ctx, t.session, toEngineMessage(m)))
	}) {
		out := make(chan conversation.Event, 1)
		out <- conversation.Event{Kind: conversation.Failed, Text: r.whyNotSent(forgottenMeanwhile)}
		close(out)
		return out
	}
	return events
}

// The name that a worker's session is kept under also says what the engine had been told, so
// that no session from before a Forget is opened again.

const toldMark = "\n"

func keyOfWorker(session, revision string) string {
	if session == "" || revision == neverForgotten {
		return session
	}
	return session + toldMark + revision
}

// sessionOfWorker is the engine's own name of a session that may go on.
func (r *root) sessionOfWorker(key string) (session string, may bool) {
	session, revision, _ := strings.Cut(key, toldMark)
	return session, key == "" || cmp.Or(revision, neverForgotten) == r.replayRevision()
}

// sendWorker is sendIfStill for a session of the work branch.
func (r *root) sendWorker(ctx context.Context, w worker, m work.Message) <-chan work.Event {
	var events <-chan engines.Event
	text := m.Text
	if w.role == work.Planner || w.role == work.Designer {
		text = r.withOwnBranch(text)
	}
	if !r.ifStill(w.revision, func() {
		events = r.engines.Send(ctx, w.session, engines.Message{
			Text: text, Steps: true,
			Files: convert(m.Files, func(f work.File) engines.File { return engines.File{Path: f.Path, Name: f.Name} }),
		})
	}) {
		out := make(chan work.Event, 1)
		out <- work.Event{Kind: work.Failed, Text: r.whyNotSent("You have forgotten a memory since this worker began, so nothing more is sent to it. Let the work go on, and a new worker takes over.")}
		close(out)
		return out
	}
	return relay(events, r.measured(w, toWorkEvent))
}

// sourceOfNote is the source of every proposed memory: the proposal itself. In which turns
// the same was said is not known, so forgetting it holds back all turns before.
func sourceOfNote(string) (sources []string, oldest time.Time) {
	now := time.Now()
	return []string{"note/" + now.UTC().Format(time.RFC3339Nano)}, now
}
