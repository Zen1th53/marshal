package marshal

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"

	"github.com/Zen1th53/marshal/internal/architecture"
	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/memory"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/settings"
)

// What an earlier Marshal left in the project: its conversations stand in the
// windows' lists beside the present ones, and can be read.

// earlierMark begins the id of an earlier conversation. No present one has a
// slash in its id.
const earlierMark = "earlier/"

// errEarlier refuses what would change an earlier conversation.
var errEarlier = errors.New("This conversation is from an earlier version of Marshal, so it can only be read.")

// earlier is what was found, once read is closed.
type earlier struct {
	read chan struct{}
	over chan struct{} // closed when the settings are taken over too

	mu     sync.Mutex
	all    []conversation.Summary
	mapped sync.Once // the map was looked for
	notes  []string  // sentences about it for the user
}

// readEarlier reads what is there, once, and settles the mode with the work branch.
func (r *root) readEarlier() {
	defer close(r.before.over)
	defer r.takeEarlierSettings() // after read, so that no window waits for it
	defer close(r.before.read)
	if r.opened.EarlierRunning() {
		r.before.tell("An older Marshal still has this folder open.")
	}
	if all, _ := r.opened.Running(); slices.ContainsFunc(all, func(m project.Running) bool { return m.Same && !m.Self }) {
		r.before.tell("Marshal is already open in this folder, in another window or terminal.")
	}
	found := r.opened.Earlier()
	if !found.Found {
		return
	}
	var branches []string
	for _, run := range found.Unfinished {
		branches = append(branches, run.Branches...)
	}
	_, notes := r.work.FromEarlier(found.Mode, branches) // the mode is always Manual
	for _, sentence := range notes {
		r.note("earlier", sentence)
	}
	known := r.opened.EarlierKnown()
	taken, err := r.memory.TakeOlder(convert(known.Memories, func(m project.EarlierMemory) memory.Older { return memory.Older(m) }))
	if err != nil {
		r.note("earlier", "Not all memories of an older Marshal are here: "+err.Error())
	}
	if taken.Sentence != "" {
		r.note("earlier", taken.Sentence)
		notes = append(notes, taken.Sentence)
	}
	r.before.mu.Lock()
	defer r.before.mu.Unlock()
	r.before.notes = append(r.before.notes, notes...)
	r.before.all = convert(found.Conversations, func(c project.EarlierConversation) conversation.Summary {
		return conversation.Summary{ID: earlierMark + c.ID, Title: c.Title, Last: c.Time}
	})
}

// takeEarlierSettings takes over what the user chose in an earlier Marshal, once. It can
// ask an engine for its models, so the windows do not wait for it.
func (r *root) takeEarlierSettings() {
	user, err := r.project.EarlierSettings()
	if err != nil { // the next start tries again
		r.note("earlier", "The settings of the earlier Marshal could not be read.")
		return
	}
	start := r.opened.EarlierKnown().Start
	start.Engine = fromWebEngineID(start.Engine) // an earlier Marshal called it "agy" as well
	names, err := r.settings.TakeEarlier(context.Background(), settings.Earlier{CrashReports: user.CrashReports,
		OpenWeb: user.OpenWeb, Appearance: user.Appearance, Start: settings.Start(start)})
	for _, name := range names {
		r.note("earlier", "Taken over from the earlier Marshal: "+name+".")
	}
	if err != nil {
		r.note("earlier", err.Error())
	}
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
		taken, err := r.mapped.TakeEarlier(context.Background(), architecture.EarlierMap{Purpose: old.Purpose, Accepted: old.Accepted,
			Parts: convert(old.Parts, func(x project.EarlierPart) architecture.EarlierPart { return architecture.EarlierPart(x) }),
			Lines: convert(old.Lines, func(x project.EarlierLine) architecture.EarlierLine { return architecture.EarlierLine(x) })})
		if err != nil {
			r.note("earlier", "The map of the earlier Marshal could not be taken over: "+err.Error())
		} else if taken {
			r.note("earlier", "The map of the earlier Marshal was taken over.")
		}
	})
}

// notices are the sentences for the user, once they are known. Each window asks
// for them once; ctx is that window's.
func (r *root) notices(ctx context.Context) []string {
	select {
	case <-r.before.read:
	case <-r.leaves:
		return nil
	case <-ctx.Done():
		return nil
	}
	r.before.mu.Lock()
	defer r.before.mu.Unlock()
	return slices.Clone(r.before.notes)
}

// tell adds a sentence for the windows that ask from now on.
func (e *earlier) tell(sentence string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.notes = append(e.notes, sentence)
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

// find looks in the present conversations, and in the titles of the earlier ones.
func (r *root) find(text string) ([]conversation.Found, error) {
	found, err := r.conversation.Find(text)
	for _, s := range r.before.conversations() {
		if strings.Contains(strings.ToLower(s.Title), strings.ToLower(strings.TrimSpace(text))) {
			found = append(found, conversation.Found{Conversation: s.ID, Title: s.Title, Last: s.Last})
		}
	}
	return found, err
}

// turns are the turns of a present or an earlier conversation, oldest first, with
// those that a present one went on from.
func (r *root) turns(id string) ([]conversation.Turn, error) {
	if !isEarlier(id) {
		c, err := r.conversation.Open(id)
		if len(c.Turns) == 0 || len(c.Turns[0].Before) == 0 {
			return c.Turns, err
		}
		// They get no ID, like those of an earlier conversation: the Web window
		// tells by it that it has them already.
		return append(convert(c.Turns[0].Before, func(s conversation.Said) conversation.Turn {
			t := conversation.Turn{Text: s.User, State: conversation.TurnFinished}
			if s.Reply != "" {
				t.Reply = []conversation.Part{{Text: s.Reply}}
			}
			return t
		}), c.Turns...), err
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

// goingOn makes a message in an earlier conversation the first one of a new
// conversation, whose engine is told what was said before.
func (r *root) goingOn(m conversation.Message) (conversation.Message, error) {
	if !isEarlier(m.Conversation) {
		return m, nil
	}
	turns, err := r.turns(m.Conversation)
	if err != nil {
		return m, err
	}
	m.Conversation = ""
	m.Before = convert(turns, func(t conversation.Turn) conversation.Said {
		var said []string
		for _, p := range t.Reply {
			said = append(said, p.Text)
		}
		return conversation.Said{User: t.Text, Reply: strings.Join(said, "\n\n")}
	})
	return m, nil
}
