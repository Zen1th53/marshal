package marshal

import (
	"cmp"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/memory"
	"github.com/Zen1th53/marshal/internal/project"
)

// storeOfMemory is where the memory branch keeps its records, answered by the project
// branch. It is all that the tool server of an engine needs.
func storeOfMemory(opened *project.Project) memory.Needs {
	return memory.Needs{Store: memory.Store{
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

// lastTalks are the last conversations.
func (r *root) lastTalks(most int) ([]memory.Talk, error) {
	all, err := r.conversation.Conversations() // the pinned ones first
	slices.SortStableFunc(all, func(a, b conversation.Summary) int { return b.Last.Compare(a.Last) })
	var talks []memory.Talk
	for _, s := range all[:min(len(all), most)] {
		c, bad := r.conversation.Open(s.ID)
		if bad != nil {
			err = cmp.Or(err, bad)
			continue
		}
		talks = append(talks, memory.Talk{ID: s.ID, Title: s.Title, Last: s.Last, Turns: convert(c.Turns, func(t conversation.Turn) memory.TalkTurn {
			return memory.TalkTurn{Engine: t.Engine, Asked: t.Text, Answered: answerOf(t)}
		})})
	}
	return talks, err
}

// answerOf is the text of a reply, "" while it is coming.
func answerOf(t conversation.Turn) string {
	if t.State == conversation.TurnRunning {
		return ""
	}
	var said []string
	for _, p := range t.Reply {
		if p.Text != "" {
			said = append(said, p.Text)
		}
	}
	return strings.Join(said, "\n")
}

// known is what a new engine session of a conversation is told first: what is
// remembered, and the last conversations without its own one. Nothing when the settings
// say so.
func (r *root) known(conversation, engine string) string {
	return r.knownWith(r.memory.ForNewSession, conversation, engine)
}

// knownForSecond is known for the second of two models, which can only look in the memory.
func (r *root) knownForSecond(conversation, engine string) string {
	return r.knownWith(r.memory.ForSecond, conversation, engine)
}

func (r *root) knownWith(remembered func(limit int) (string, error), conversation, engine string) string {
	if now, _ := r.settings.Values(); !now.Memory {
		return ""
	}
	kept, _ := remembered(knownMost) // both texts are good also with an error
	last, _ := r.memory.LastConversations(conversation, engine, 4000)
	return strings.TrimSpace(kept + "\n\n" + last)
}

// withMemory puts before a message what its session does not know yet of the memory, such as
// what the user kept since the last one.
func (r *root) withMemory(t *talk, text string) string {
	first := !t.sent && !t.introduced // then its introduction has just told it all
	t.sent = true
	if now, _ := r.settings.Values(); !now.Memory {
		return text
	}
	news, told, _ := r.memory.Since(t.told, t.conversation, knownMost) // both are good also with an error
	t.told = told
	if first || news == "" {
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

// remembered are the titles of the memories that a new conversation is told.
func (r *root) remembered() ([]string, error) {
	text, err := r.memory.ForNewSession(knownMost)
	if err != nil {
		return nil, err
	}
	all, err := r.memory.Search("")
	var titles []string
	for _, m := range all {
		// Each stands there whole, on a line of its own, or it found no room and is not told.
		if strings.Contains("\n"+text+"\n", "\n- ["+string(m.Kind)+"] "+m.Title+": "+strings.ReplaceAll(m.Body, "\n", "\n  ")+"\n") {
			titles = append(titles, m.Title)
		}
	}
	return titles, err
}
