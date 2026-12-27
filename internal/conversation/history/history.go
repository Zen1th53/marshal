package history

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/conversation/history/remarks"
)

// The kinds of record this node keeps.
const (
	kindConversation = "conversation"
	kindTurn         = "turn"
)

// The sentences a user can read when something does not work.
var (
	ErrUnknown = errors.New("This conversation is no longer here.")
	ErrNoTitle = errors.New("A conversation needs a name.")
	ErrNoTurn  = errors.New("This message is no longer here.")
	errRead    = errors.New("The saved conversations could not be read.")
	ErrSize    = errors.New("The reply was saved, but its size could not be updated.")
	errWrite   = errors.New("The change could not be saved.")
)

// Record is what the store keeps. Data is for this node only.
type Record struct {
	Kind string
	Key  string
	Time time.Time
	Data []byte
}

// Store keeps records. Save replaces a record with the same kind and key.
type Store struct {
	Save   func(Record) error
	Load   func(kind, key string) (r Record, found bool, err error)
	List   func(kind string) ([]Record, error)
	Delete func(kind, key string) error
}

// Turn is one turn to keep. Body is opaque here.
type Turn struct {
	ID    string
	Sent  time.Time
	Title string // names the conversation when this is its first turn
	Body  []byte
}

// Heading is a conversation without its turns.
type Heading struct {
	ID    string    `json:"id"`
	Title string    `json:"title"`
	Last  time.Time `json:"last"`
	Turns []string  `json:"turns"` // ids, in order

	After   remarks.Lines              `json:"after,omitempty"`
	Pinned  bool                       `json:"pinned,omitempty"`  // it stands before the others
	Cleared bool                       `json:"cleared,omitempty"` // all but its last turn was removed to make room
	Pending map[string]json.RawMessage `json:"pending,omitempty"` // initial bodies until the separate turn is saved
	Sizes   map[string]int             `json:"sizes,omitempty"`   // bytes of each turn

	CopyOf []string `json:"copy_of,omitempty"` // the conversation it was copied from, then the one that was copied from, and so on

	// GoesOn is opaque here: what a copy goes on with until something is said in it, and
	// what was chosen for the next message.
	GoesOn json.RawMessage `json:"goes_on,omitempty"`
}

// Found is one place where the searched text stands. Turn is empty when it
// stands in the title.
type Found struct {
	Conversation string
	Title        string
	Turn         string
	Excerpt      string
	Last         time.Time // when the conversation was last used
	Pinned       bool
}

// Book is the history of all conversations of a project.
type Book struct {
	store Store
	words func(body []byte) string // the text of a turn that Find looks at

	mu sync.Mutex // held while a heading is read, changed and saved
}

// New returns the history kept in store.
func New(store Store, words func(body []byte) string) *Book {
	return &Book{store: store, words: words}
}

// Begin publishes a direct message in one write. A queued message already
// has a durable copy and uses Keep instead.
func (b *Book) Begin(conversation string, t Turn) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	h, err := b.heading(conversation)
	if errors.Is(err, ErrUnknown) {
		h = Heading{ID: conversation, Title: shorten(t.Title)}
	} else if err != nil {
		return err
	}
	if slices.Contains(h.Turns, t.ID) {
		return errWrite
	}
	h.Turns = append(h.Turns, t.ID)
	h.Last, h.GoesOn = t.Sent, nil
	if h.Pending == nil {
		h.Pending = map[string]json.RawMessage{}
	}
	h.Pending[t.ID] = t.Body
	h.measure(t.ID, len(t.Body))
	if err := b.save(h); err != nil {
		return err
	}
	return b.Renew(conversation, t)
}

// readTurn prefers a later checkpoint over the initial copy in the heading.
func (b *Book) readTurn(h Heading, id string) (Record, error) {
	key := turnKey(h.ID, id)
	r, found, err := b.store.Load(kindTurn, key)
	if err != nil {
		return Record{}, errRead
	}
	if !found {
		if data := h.Pending[id]; data != nil {
			return Record{Kind: kindTurn, Key: key, Time: h.Last, Data: data}, nil
		}
		return Record{}, errRead
	}
	if !utf8.Valid(r.Data) {
		return Record{}, errRead
	}
	return r, nil
}

// Keep saves a turn, new or changed. A title given by Rename stays.
func (b *Book) Keep(conversation string, t Turn) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	h, err := b.heading(conversation)
	if err != nil {
		return err
	}
	if err = b.Renew(conversation, t); err != nil {
		return err
	}
	existing := slices.Contains(h.Turns, t.ID)
	if !existing {
		h.Turns = append(h.Turns, t.ID)
		h.Last, h.GoesOn = t.Sent, nil
	} else if h.Pending[t.ID] == nil && h.Sizes[t.ID] == len(t.Body) {
		return nil
	}
	delete(h.Pending, t.ID)
	h.measure(t.ID, len(t.Body))
	if err := b.save(h); err != nil {
		if !existing {
			return err
		}
		return ErrSize
	}
	return nil
}

// Renew saves a turn once more that Keep has saved and that is not over yet. Nothing else of
// the conversation is touched; Keep does that at the end of the turn.
func (b *Book) Renew(conversation string, t Turn) error {
	if b.store.Save(Record{Kind: kindTurn, Key: turnKey(conversation, t.ID), Time: t.Sent, Data: t.Body}) != nil {
		return errWrite
	}
	return nil
}

// Remark saves a line and tells watchers in the same order as the writes.
// tell must not call back into the book.
func (b *Book) Remark(conversation, text string, tell func(string, string, string)) error {
	text = strings.TrimSpace(text)
	if text == "" || strings.ContainsAny(text, "\r\n") || !utf8.ValidString(text) {
		return errors.New("A remark needs one line of text.")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	h, body, err := b.Last(conversation)
	if err != nil {
		return err
	}
	if len(h.Turns) == 0 {
		return ErrNoTurn
	}
	id := h.Turns[len(h.Turns)-1]
	var turn struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(body, &turn) != nil || turn.ID != id {
		return errRead
	}
	h.After.Add(id, text)
	if err := b.save(h); err != nil {
		return err
	}
	tell(conversation, id, text)
	return nil
}

// ChangeGoesOn changes Heading.GoesOn of a conversation. An error of change is passed on,
// and nothing is changed then.
func (b *Book) ChangeGoesOn(conversation string, change func(json.RawMessage) (json.RawMessage, error)) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	h, err := b.heading(conversation)
	if err != nil {
		return err
	}
	if h.GoesOn, err = change(h.GoesOn); err != nil {
		return err
	}
	return b.save(h)
}

// Has returns nil when the conversation exists.
func (b *Book) Has(conversation string) error {
	_, err := b.heading(conversation)
	return err
}

// Empty reports whether an existing conversation has no turn yet.
func (b *Book) Empty(conversation string) (bool, error) {
	h, err := b.heading(conversation)
	return len(h.Turns) == 0, err
}

// List returns all conversations: the pinned ones, then the others, each the last
// used first.
func (b *Book) List() ([]Heading, error) {
	return b.list(context.Background())
}

func (b *Book) list(ctx context.Context) ([]Heading, error) {
	records, err := b.store.List(kindConversation)
	if err != nil {
		return nil, errRead
	}
	var all []Heading
	var damage error
	for _, r := range records {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var h Heading
		if !decodeHeading(r.Data, r.Key, &h) {
			damage = errRead
			continue
		}
		all = append(all, h)
	}
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].Pinned != all[j].Pinned {
			return all[i].Pinned
		}
		return all[i].Last.After(all[j].Last)
	})
	return all, damage
}

// Open returns a conversation and the bodies of its turns, in order.
func (b *Book) Open(conversation string) (Heading, [][]byte, error) {
	h, err := b.heading(conversation)
	if err != nil {
		return Heading{}, nil, err
	}
	var bodies [][]byte
	for _, id := range h.Turns {
		r, err := b.readTurn(h, id)
		if err != nil {
			return Heading{}, nil, errRead
		}
		bodies = append(bodies, r.Data)
	}
	return h, bodies, nil
}

// Last returns a conversation and the body of its last turn, or nil when there is none.
func (b *Book) Last(conversation string) (Heading, []byte, error) {
	h, err := b.heading(conversation)
	if err != nil || len(h.Turns) == 0 {
		return h, nil, err
	}
	r, err := b.readTurn(h, h.Turns[len(h.Turns)-1])
	if err != nil {
		return Heading{}, nil, errRead
	}
	return h, r.Data, nil
}

// Find returns every title and turn that holds the text, in any letter case.
func (b *Book) Find(ctx context.Context, text string) ([]Found, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, nil
	}
	all, err := b.list(ctx)
	if err != nil {
		return nil, err
	}
	var found []Found
	for _, h := range all {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if excerpt, ok := search(h.Title, text); ok {
			found = append(found, Found{Conversation: h.ID, Title: h.Title, Excerpt: excerpt, Last: h.Last, Pinned: h.Pinned})
		}
		for _, id := range h.Turns {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			r, err := b.readTurn(h, id)
			if err != nil {
				return nil, errRead
			}
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if excerpt, ok := search(h.After.With(id, b.words(r.Data)), text); ok {
				found = append(found, Found{Conversation: h.ID, Title: h.Title, Turn: id, Excerpt: excerpt, Last: h.Last, Pinned: h.Pinned})
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return found, nil
}

// Rename gives a conversation another title.
func (b *Book) Rename(conversation, title string) error {
	title = shorten(title)
	if title == "" {
		return ErrNoTitle
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	h, err := b.heading(conversation)
	if err != nil {
		return err
	}
	h.Title = title
	return b.save(h)
}

// Pin puts a conversation before the others in the list, or back among them.
func (b *Book) Pin(conversation string, pinned bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	h, err := b.heading(conversation)
	if err != nil || h.Pinned == pinned {
		return err
	}
	h.Pinned = pinned
	return b.save(h)
}

// Delete removes a conversation and its turns.
func (b *Book) Delete(conversation string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	h, err := b.heading(conversation)
	if err != nil {
		return err
	}
	// A failed removal must never leave a visible heading pointing at missing turns.
	if b.store.Delete(kindConversation, conversation) != nil {
		return errWrite
	}
	var cleanup error
	for _, id := range h.Turns {
		if b.store.Delete(kindTurn, turnKey(conversation, id)) != nil {
			cleanup = errors.New("The conversation was removed from the list, but some saved messages could not be deleted.")
		}
	}
	return cleanup
}

func (b *Book) heading(conversation string) (Heading, error) {
	r, found, err := b.store.Load(kindConversation, conversation)
	if err != nil {
		return Heading{}, errRead
	}
	if !found {
		return Heading{}, ErrUnknown
	}
	var h Heading
	if !decodeHeading(r.Data, conversation, &h) {
		return Heading{}, errRead
	}
	return h, nil
}

func decodeHeading(data []byte, key string, h *Heading) bool {
	if !utf8.Valid(data) || json.Unmarshal(data, h) != nil || h.ID == "" || h.ID != key {
		return false
	}
	seen := map[string]bool{}
	for _, id := range h.Turns {
		if id == "" || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

func (b *Book) save(h Heading) error {
	data, err := json.Marshal(h)
	if err != nil {
		return errWrite
	}
	if b.store.Save(Record{Kind: kindConversation, Key: h.ID, Time: h.Last, Data: data}) != nil {
		return errWrite
	}
	return nil
}

func turnKey(conversation, turn string) string { return conversation + "." + turn }

// HasTurn reports whether a turn is saved.
func (b *Book) HasTurn(conversation, turn string) bool {
	h, err := b.heading(conversation)
	return err == nil && slices.Contains(h.Turns, turn)
}

// Body reads a saved turn for reconciliation with a waiting message.
func (b *Book) Body(conversation, turn string) ([]byte, error) {
	h, err := b.heading(conversation)
	if errors.Is(err, ErrUnknown) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !slices.Contains(h.Turns, turn) {
		return nil, nil
	}
	r, err := b.readTurn(h, turn)
	if err != nil || len(r.Data) == 0 {
		return nil, errRead
	}
	return r.Data, nil
}
