package queue

import (
	"slices"
	"strconv"
)

// Item is what waits: somebody's message in a conversation, "" for one that has
// no name yet.
type Item[M any] struct {
	ID, Conversation string
	Message          M
}

// Line is everything that waits. The zero value is empty.
type Line[M any] struct {
	items []Item[M]
	last  int
}

// Add puts a message at the end.
func (l *Line[M]) Add(conversation string, m M) {
	l.last++
	l.items = append(l.items, Item[M]{ID: "here-" + strconv.Itoa(l.last), Conversation: conversation, Message: m})
}

// Of returns what waits in a conversation, in order.
func (l *Line[M]) Of(conversation string) []Item[M] {
	return slices.DeleteFunc(slices.Clone(l.items), func(i Item[M]) bool { return i.Conversation != conversation })
}

// Len is how many wait in all conversations.
func (l *Line[M]) Len() int { return len(l.items) }

// Name gives those that wait in a conversation without a name its name.
func (l *Line[M]) Name(conversation string) {
	for i := range l.items {
		if l.items[i].Conversation == "" {
			l.items[i].Conversation = conversation
		}
	}
}

// Take takes one out; false when it does not wait any more.
func (l *Line[M]) Take(id string) (Item[M], bool) {
	at := l.at(id)
	if at < 0 {
		return Item[M]{}, false
	}
	item := l.items[at]
	l.items = slices.Delete(l.items, at, at+1)
	return item, true
}

// Set gives one another message.
func (l *Line[M]) Set(id string, m M) bool {
	at := l.at(id)
	if at >= 0 {
		l.items[at].Message = m
	}
	return at >= 0
}

// Earlier puts one in front of the one that waits before it in its conversation.
func (l *Line[M]) Earlier(id string) {
	at := l.at(id)
	for i := at - 1; i >= 0; i-- {
		if l.items[i].Conversation == l.items[at].Conversation {
			l.items[i], l.items[at] = l.items[at], l.items[i]
			return
		}
	}
}

func (l *Line[M]) at(id string) int {
	return slices.IndexFunc(l.items, func(i Item[M]) bool { return i.ID == id })
}
