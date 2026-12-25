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
// windows' lists beside the present ones, and can be read. So can one that was held
// with an engine itself, when the user looks for it.

// earlierMark begins the id of an earlier conversation. No present one has a
// slash in its id.
const earlierMark = "earlier/"

// beforeMark begins the ID that the page gets for a turn that is not kept in this Marshal. Its
// place comes after it, which is the same in the conversation that goes on from it.
const beforeMark = "before/"

// errEarlier refuses what would change an earlier conversation.
var errEarlier = errors.New("This conversation was not held in this Marshal, so it can only be read.")

// earlier is what was found.
type earlier struct {
	over chan struct{} // closed when all is read and the settings are taken over

	mu     sync.Mutex
	all    []conversation.Summary
	mapped sync.Once     // the map was looked for
	notes  []string      // sentences about it for the user
	more   chan struct{} // closed when another one has come; nil while nobody waits for that
}

// isOpenElsewhere is said when another Marshal has the project open.
const isOpenElsewhere = "Marshal is already open in this folder, in another window or terminal."

// readEarlier reads what is there, once, and settles the mode with the work branch.
func (r *root) readEarlier() {
	defer close(r.before.over)
	defer r.takeEarlierSettings() // the last thing, because it can ask an engine
	runs := r.opened.EarlierRunning()
	if runs {
		r.before.tell("An older Marshal still has this folder open.")
	}
	if is, _ := openElsewhere(r.opened); is {
		r.before.tell(isOpenElsewhere)
	}
	found := r.opened.Earlier()
	if !found.Found {
		return
	}
	var branches []string
	for _, run := range found.Unfinished {
		if !runs { // else its runs can still go on there; a later start tells of those that did not
			branches = append(branches, run.Branches...)
		}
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
	r.before.all = convert(found.Conversations, func(c project.EarlierConversation) conversation.Summary {
		return conversation.Summary{ID: earlierMark + c.ID, Title: c.Title, Last: c.Time}
	})
	r.before.mu.Unlock()
	for _, sentence := range notes {
		r.before.tell(sentence)
	}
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
	taken, err := r.settings.TakeOver(context.Background(), settings.Earlier{CrashReports: user.CrashReports,
		OpenWeb: user.OpenWeb, Appearance: user.Appearance, Start: settings.Start(start)})
	for _, name := range taken.Names {
		r.note("earlier", "Taken over from the earlier Marshal: "+name+".")
	}
	for _, sentence := range taken.Left {
		r.note("earlier", sentence)
		r.before.tell(sentence)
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
func (e *earlier) tell(sentence string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.notes = append(e.notes, sentence)
	if e.more != nil {
		close(e.more)
		e.more = nil
	}
}

// told gives a window the sentences that are there and then each new one, until ctx
// ends.
func (r *root) told(ctx context.Context) <-chan string {
	out := make(chan string)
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
			for _, sentence := range left {
				select {
				case out <- sentence:
					given++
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
		if len(c.Before) == 0 {
			return c.Turns, err
		}
		// They get no ID, like those of an earlier conversation.
		return append(convert(c.Before, func(s conversation.Said) conversation.Turn {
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

func (r *root) copyConversation(id, before string) (conversation.Copied, error) {
	if isEarlier(id) || strings.HasPrefix(before, beforeMark) {
		return conversation.Copied{}, errEarlier
	}
	return r.conversation.Copy(id, before)
}

// elsewhere are the conversations that the user held with an engine itself in this
// folder, without the sessions of this Marshal's own conversations.
func (r *root) elsewhere() ([]project.EngineConversation, []string) {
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
	return r.opened.LookForConversations(func(engine, session string) bool { return ours[engine+" "+session] })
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
