package marshal

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/project"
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

	mu    sync.Mutex
	all   []conversation.Summary
	notes []string // not told in a reply yet
}

// readEarlier reads what is there, once, and settles the mode with the work branch.
func (r *root) readEarlier() {
	defer close(r.before.read)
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
	r.before.mu.Lock()
	defer r.before.mu.Unlock()
	r.before.notes = notes
	r.before.all = convert(found.Conversations, func(c project.EarlierConversation) conversation.Summary {
		return conversation.Summary{ID: earlierMark + c.ID, Title: c.Title, Last: c.Time}
	})
}

// notesOnce gives the sentences for the user to the first reply that asks.
func (e *earlier) notesOnce() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	notes := e.notes
	e.notes = nil
	return notes
}

func (e *earlier) conversations() []conversation.Summary {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.all)
}

func isEarlier(id string) bool { return strings.HasPrefix(id, earlierMark) }

// conversations lists the present and the earlier conversations, the last used first.
func (r *root) conversations() ([]conversation.Summary, error) {
	all, err := r.conversation.Conversations()
	all = append(all, r.before.conversations()...)
	slices.SortStableFunc(all, func(a, b conversation.Summary) int { return b.Last.Compare(a.Last) })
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

// turns are the turns of a present or an earlier conversation, oldest first.
func (r *root) turns(id string) ([]conversation.Turn, error) {
	if !isEarlier(id) {
		c, err := r.conversation.Open(id)
		return c.Turns, err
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
	m.About = strings.TrimSpace(saidBefore(turns) + "\n\n" + m.About)
	return m, nil
}

// toldAtMost is how many bytes of an earlier conversation an engine is told.
const toldAtMost = 24_000

// saidBefore writes the turns down, oldest first. When they are too long, the
// older ones are left out.
func saidBefore(turns []conversation.Turn) string {
	var blocks []string
	for _, t := range turns {
		if t.Text != "" {
			blocks = append(blocks, "The user said:\n"+t.Text)
		}
		for _, p := range t.Reply {
			blocks = append(blocks, "The Marshal replied:\n"+p.Text)
		}
	}
	if len(blocks) == 0 {
		return ""
	}
	text, head := strings.Join(blocks, "\n\n"), "This goes on from a conversation with an earlier version of Marshal. What was said there, oldest first:\n\n"
	if cut := len(text) - toldAtMost; cut > 0 {
		for !utf8.RuneStart(text[cut]) {
			cut++
		}
		text, head = text[cut:], head+"[The beginning was left out here.]\n\n"
	}
	return head + text
}
