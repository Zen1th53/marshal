package marshal

import (
	"cmp"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/memory"
	"github.com/Zen1th53/marshal/internal/project"
)

// storeOfMemory is where the memory branch keeps its records, answered by the project
// branch. It is all that the tool server of an engine needs.
func storeOfMemory(opened *project.Project) memory.Needs {
	lock := func() (func(), error) {
		folder, err := opened.Place("locks")
		if err != nil {
			return nil, err
		}
		return lockFile(filepath.Join(folder, "memory.lock"))
	}
	return memory.Needs{SourceTurns: sourceOfNote, Lock: lock, Store: memory.Store{
		Put: func(m memory.Record) error { return opened.Put(project.Record(m)) },
		Get: func(kind, key string) (memory.Record, bool, error) {
			p, found, err := opened.Get(kind, key)
			return memory.Record(p), found, err
		},
		List: func(kind string) ([]memory.Record, error) {
			all, err := opened.List(kind)
			return convert(all, func(p project.Record) memory.Record { return memory.Record(p) }), err
		},
		Delete: opened.Delete,
	}}
}

func (r *root) needsOfMemory() memory.Needs {
	n := storeOfMemory(r.opened)
	n.Conversations = r.lastTalks
	n.CopiedFrom = r.conversation.CopiedFrom
	return n
}

// lastTalks are the last conversations, without what was said before something was forgotten.
func (r *root) lastTalks(most int) ([]memory.Talk, error) {
	all, err := r.conversation.Conversations() // the pinned ones first
	slices.SortStableFunc(all, func(a, b conversation.Summary) int { return b.Last.Compare(a.Last) })
	var talks []memory.Talk
	may := r.replayFor("")
	for _, s := range all[:min(len(all), most)] {
		c, bad := r.conversation.Open(s.ID)
		if bad != nil {
			err = cmp.Or(err, bad)
			continue
		}
		one := memory.Talk{ID: s.ID, Title: s.Title, Last: s.Last}
		for _, t := range c.Turns {
			from := append([]string{t.ID}, t.Sources...)
			oldest := t.Facts.Sent
			if !t.QueuedAt.IsZero() {
				oldest = t.QueuedAt
			}
			if len(t.Sources) > 0 {
				oldest = oldestOf(from)
			}
			told := memory.TalkTurn{Engine: t.Engine, Asked: t.Text, Answered: answerOf(t), Sources: from, Oldest: oldest}
			if may.Allow(from, told.Oldest, told.Asked, told.Answered) {
				one.Turns = append(one.Turns, told)
			}
		}
		talks = append(talks, one)
	}
	return talks, err
}

// answerOf is the text of a reply, "" while it is coming. What the lead said to its adviser is
// no answer to the user.
func answerOf(t conversation.Turn) string {
	if t.State == conversation.TurnRunning {
		return ""
	}
	var said []string
	toAdviser := false
	for _, p := range t.Reply {
		if p.Exchange != nil {
			toAdviser = p.Exchange.Result == conversation.ExchangeAsked
		}
		if p.Text != "" && !toAdviser {
			said = append(said, p.Text)
		}
	}
	return strings.Join(said, "\n")
}

// known is what a new engine session of a conversation is told first: what is
// remembered, and the last conversations without its own one. Nothing when the settings
// say so.
func (r *root) known(conversation, engine string) string {
	r.introduces(conversation)
	return r.knownWith(r.memory.ForNewSession, conversation, engine)
}

// knownForSecond is known for the second of two models, which can only look in the memory.
func (r *root) knownForSecond(conversation, engine string) string {
	r.introduces(conversation + ofSecond)
	return r.knownWith(r.memory.ForSecond, conversation, engine)
}

func (r *root) knownWith(remembered func(limit int) (string, error), conversation, engine string) string {
	if now, _ := r.settings.Values(); !now.Memory {
		return ""
	}
	kept, _ := remembered(knownMost) // both texts are good also with an error
	last, _ := r.memory.LastConversations(conversation, engine, 4000)
	return strings.TrimSpace(kept + "\n\n" + last) // both are only what engines may be told
}

// ofSecond is behind the name of a conversation for what its second model was introduced with.
const ofSecond = "/second"

// introduces remembers what is kept just before an introduction is written. What is kept
// while it is being written then comes with the next message and is not lost.
func (r *root) introduces(key string) {
	conversation := strings.TrimSuffix(key, ofSecond)
	_, told, _ := r.memory.Since(memory.Told{}, conversation, knownMost)
	r.talks.mu.Lock()
	defer r.talks.mu.Unlock()
	r.talks.introduced[key] = told
}

// introducedWith is what introduces remembered, once: known is false when the session got no
// introduction, or got it with a message that never reached it.
func (r *root) introducedWith(t *talk) (told memory.Told, known bool) {
	key := t.conversation
	if t.advises {
		key += ofSecond
	}
	r.talks.mu.Lock()
	defer r.talks.mu.Unlock()
	told, known = r.talks.introduced[key]
	delete(r.talks.introduced, key)
	return told, known
}

// withMemory puts before a message what its session does not know yet of the memory, such as
// what the user kept since the last one.
func (r *root) withMemory(t *talk, text string) string {
	introduction, introduced := r.introducedWith(t)
	if now, _ := r.settings.Values(); !now.Memory {
		return text
	}
	if introduced {
		t.told = introduction
	}
	news, told, _ := r.memory.Since(t.told, t.conversation, knownMost) // both are good also with an error
	t.told = told
	if news == "" {
		return text
	}
	return news + "\n\n" + text
}

// knownMost is how many characters of the memories an engine is told.
const knownMost = 3000

// knownFor is what a session of the work branch is told: what fits its task.
func (r *root) knownFor(task string) string {
	if now, _ := r.settings.Values(); !now.Memory {
		return ""
	}
	found, _ := r.memory.Recall(task, knownMost)
	if found.Text == "" {
		return ""
	}
	return "What this project remembers and what fits the task:\n" + found.Text
}

// wishes are the kept wishes of the user, for a worker, a plan or a review to find in them in
// which language to write; empty when there is none.
func (r *root) wishes() string {
	if now, _ := r.settings.Values(); !now.Memory {
		return ""
	}
	_, told, err := r.memory.Introduction(knownMost) // what engines may be told
	all, bad := r.memory.Search("")
	if err != nil || bad != nil {
		return ""
	}
	var wishes []string
	for _, m := range all {
		if m.Kind == memory.Preference && slices.Contains(told, m.Title) {
			wishes = append(wishes, "“"+m.Title+": "+m.Body+"”")
		}
	}
	if len(wishes) == 0 {
		return ""
	}
	return "All kept wishes of the user: " + strings.Join(wishes, " ") + " When none of them is about the language, write in the language of the user's order."
}

// remembered are the titles of the memories that a new conversation is told.
func (r *root) remembered() ([]string, error) {
	_, titles, err := r.memory.Introduction(knownMost)
	return titles, err
}
