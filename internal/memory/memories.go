package memory

import (
	"errors"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/memory/recall"
	"github.com/Zen1th53/marshal/internal/memory/remember"
)

var errNotConnected = errors.New("the memory of this project is not open")

// Connect gives this branch the store of the open project. When it returns, the titles that
// earlier versions kept of forgotten memories are gone, unless Gone says that they are not.
func (h *Head) Connect(n Needs) {
	n.Store = h.counted(n.Store)
	h.needs = n
	put, get, list := n.Store.Put, n.Store.Get, n.Store.List
	h.book = &remember.Book{SourceTurns: n.SourceTurns, Store: remember.Store{
		Put: func(r remember.Record) error { return put(Record(r)) },
		Get: func(kind, key string) (remember.Record, bool, error) {
			r, ok, err := get(kind, key)
			return remember.Record(r), ok, err
		},
		List: func(kind string) ([]remember.Record, error) {
			records, err := list(kind)
			var converted []remember.Record
			for _, r := range records {
				converted = append(converted, remember.Record(r))
			}
			return converted, err
		},
		Delete: n.Store.Delete,
	}}
	h.dropEarlierTitles()
}

// Propose adds a candidate, which waits for the user. When the same text already
// waits or is kept, that memory is returned instead.
func (h *Head) Propose(t Text, by Proposer, conversation string) (Memory, error) {
	release, lockErr := h.beginChange()
	if lockErr != nil {
		return Memory{}, lockErr
	}
	defer release()

	m, err := h.book.Propose(t.Title, t.Body, string(t.Kind), string(by), conversation, "")
	return shown(m), err
}

const (
	keep = "keep"
	drop = "drop"
)

// Waiting returns the candidates, the oldest first. Those that could be read are
// returned also with an error.
func (h *Head) Waiting() ([]Candidate, error) {
	if h.book == nil {
		return nil, errNotConnected
	}
	list, err := h.book.All(false)
	var kept map[string]Memory
	var waiting []Candidate
	for _, m := range list {
		c := Candidate{Memory: shown(m), Choices: []Choice{{keep, "Keep"}, {drop, "Drop"}}}
		if m.Replaces != "" {
			if kept == nil {
				_, kept, _, _ = h.notes(false) // one that cannot be read is not shown beside it
			}
			if old, ok := kept[m.Replaces]; ok {
				c.Replaces = &old
				// Not every window shows Replaces, and the user must know it before the click.
				c.Choices[0].Label = "Keep instead of “" + short(old.Title) + "”"
			}
		}
		waiting = append(waiting, c)
	}
	return waiting, err
}

// short makes a title fit on a button.
func short(title string) string {
	if letters := []rune(title); len(letters) > 40 {
		return strings.TrimSpace(string(letters[:39])) + "…"
	}
	return title
}

// ChooseSeen carries out the choice that the user clicked for a candidate, as they
// saw it: seen is its Changed. When it was changed since then, nothing happens and the
// error says so. A zero seen is not compared.
func (h *Head) ChooseSeen(id, choice string, seen time.Time) error {
	release, lockErr := h.beginChange()
	if lockErr != nil {
		return lockErr
	}
	defer release()

	switch choice {
	case keep:
		return h.book.Keep(id, seen, nil)
	case drop:
		return h.book.Drop(id, seen)
	}
	return errors.New("this choice is not offered")
}

// KeepSeen keeps the proposal and checks the memory shown beside it.
// Pass an empty target and zero changed if no memory was shown.
func (h *Head) KeepSeen(id string, seen time.Time, target string, changed time.Time) error {
	release, lockErr := h.beginChange()
	if lockErr != nil {
		return lockErr
	}
	defer release()

	return h.book.Keep(id, seen, &remember.Target{ID: target, Changed: changed})
}

// EditSeen changes a candidate, which then still waits, or a kept memory. The text
// it had stays in its History. seen is as in ChooseSeen.
func (h *Head) EditSeen(id string, t Text, seen time.Time) error {
	release, lockErr := h.beginChange()
	if lockErr != nil {
		return lockErr
	}
	defer release()

	return h.book.Edit(id, t.Title, t.Body, string(t.Kind), seen)
}

// TellAgain carries out the click on a kept memory that is Withheld: engines are told it
// from now on. seen is as in ChooseSeen.
func (h *Head) TellAgain(id string, seen time.Time) error {
	release, lockErr := h.beginChange()
	if lockErr != nil {
		return lockErr
	}
	defer release()

	return h.book.Confirm(id, seen)
}

// ForgetNotice is shown after Forget succeeds.
const ForgetNotice = "Marshal will not send this fact again, but it cannot take back what it already sent to a provider."

// Forget removes a candidate or a kept memory with its title and all its earlier texts.
// Gone still says that there was one, with the user's reason, which may be empty. seen is
// as in ChooseSeen.
func (h *Head) Forget(id, why string, seen time.Time) error {
	release, lockErr := h.beginChange()
	if lockErr != nil {
		return lockErr
	}
	defer release()

	return h.book.Delete(id, why, seen)
}

// Search returns the kept memories that have all words of the text, the newest
// first, and every kept memory for an empty text.
func (h *Head) Search(text string) ([]Memory, error) {
	kept, byID, _, err := h.notes(false)
	return pick(recall.Search(kept, text), byID), err
}

// Recall returns the kept memories that fit a task or a question. Found.Text has
// at most limit characters, and says so when more fit than it has room for.
func (h *Head) Recall(task string, limit int) (Found, error) {
	kept, byID, _, err := h.notes(true)
	f := recall.ForTask(kept, task, limit)
	return Found{Memories: pick(f.Memories, byID), Text: f.Text}, err
}

// ForNewSession returns the text for the first message of an engine session that
// has the memory tools: when to use them, also while nothing is kept, and the kept
// memories that matter most. It has at most limit characters. It is good also with
// an error.
func (h *Head) ForNewSession(limit int) (string, error) {
	text, _, err := h.Introduction(limit)
	return text, err
}

// Introduction returns the same text as ForNewSession and the titles of
// exactly the notes in that text, in order.
func (h *Head) Introduction(limit int) (text string, titles []string, err error) {
	kept, whole, err := h.kept()
	found := recall.Introduce(kept, whole && err == nil, limit)
	for _, m := range found.Memories {
		titles = append(titles, m.Title)
	}
	return found.Text, titles, err
}

// ForSecond is ForNewSession for the second of two models in a conversation, which only
// advises: it says that this model can save nothing. It is right with the tools of
// ToolsStartReading and without any.
func (h *Head) ForSecond(limit int) (string, error) {
	kept, whole, err := h.kept()
	return recall.IntroduceToSecond(kept, whole && err == nil, limit), err
}

// kept returns the kept memories that engines are told. whole is false when another one
// is kept but withheld.
func (h *Head) kept() (kept []recall.Memory, whole bool, err error) {
	kept, _, whole, err = h.notes(true)
	return kept, whole, err
}

// notes returns the kept memories as recall takes them, and by ID as they are: for an
// engine without the withheld ones, for a window with all of them.
func (h *Head) notes(forEngine bool) (kept []recall.Memory, byID map[string]Memory, whole bool, err error) {
	if h.book == nil {
		return nil, nil, false, errNotConnected
	}
	list, err := h.book.All(true)
	rules, bad := h.book.Excluded()
	if bad != nil && forEngine {
		return nil, nil, false, bad
	}
	whole = true
	byID = map[string]Memory{}
	for _, m := range list {
		one := shown(m)
		one.Withheld = bad != nil || !rules.AllowsMemory(m)
		if one.Withheld && forEngine {
			whole = false
			continue
		}
		kept = append(kept, recall.Memory{ID: m.ID, Title: m.Title, Body: m.Body, Kind: m.Kind, Changed: m.Changed})
		byID[m.ID] = one
	}
	return kept, byID, whole, err
}

func pick(found []recall.Memory, byID map[string]Memory) []Memory {
	var list []Memory
	for _, m := range found {
		list = append(list, byID[m.ID])
	}
	return list
}

func shown(m remember.Memory) Memory {
	return Memory{
		ID: m.ID, Text: Text{m.Title, m.Body, Kind(m.Kind)},
		By: Proposer(m.By), Conversation: m.Conversation,
		Made: m.Made, Changed: m.Changed,
	}
}
