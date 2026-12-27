package memory

import (
	"time"

	"github.com/Zen1th53/marshal/internal/memory/recall"
)

// Told is what one engine session knows of the memory. The zero Told is that of a
// session of which nothing is known, such as one that goes on after a restart.
type Told struct {
	known bool
	kept  map[string]toldNote
	gone  map[string]bool
}

type toldNote struct {
	title   string
	changed time.Time
}

// Since returns the text for the next message of a session that is already open:
// what the user kept, changed or forgot since told, and which proposals of this
// conversation they dropped; "" when there is nothing new. For a zero told it is all
// that is kept. The text has at most limit characters and names no tool, so it is also
// for the second of two models. now is what the session knows once it has the text. It
// is told itself when the limit has no room at all, and a few notes that find none come
// with the next message. Text and now are good also with an error; what could not be
// read is told once it can be.
func (h *Head) Since(told Told, conversation string, limit int) (text string, now Told, err error) {
	if h.book == nil {
		return "", told, errNotConnected
	}
	// First what went, so that nothing is told as kept and as gone.
	gone, badGone := h.book.Gone()
	kept, whole, err := h.kept()
	now = Told{known: true, kept: map[string]toldNote{}, gone: map[string]bool{}}
	news := recall.News{First: !told.known, All: whole && err == nil}
	for _, m := range kept {
		now.kept[m.ID] = toldNote{m.Title, m.Changed}
		before, knew := told.kept[m.ID]
		if knew && before.changed.Equal(m.Changed) {
			continue
		}
		news.Kept = append(news.Kept, m)
		if knew && before.title != m.Title {
			// The cursor holds only the old title, without its sources.
			if allow, bad := h.ConversationFilter(); bad == nil && allow(conversation, before.title) {
				news.Renamed = append(news.Renamed, recall.Renamed{Old: before.title, New: m.Title})
			}
		}
	}
	for _, g := range gone {
		now.gone[g.ID] = true
		_, knew := told.kept[g.ID]
		news.Emptied = news.Emptied || news.First && news.All && g.Kept && len(kept) == 0
		here := conversation != "" && g.Conversation == conversation
		switch {
		case told.gone[g.ID]:
		case g.Forgotten && (knew || here):
			news.Gone = true
		case !g.Forgotten && here:
			news.Refused = true
		}
	}
	if badGone != nil { // what could not be read this time is not new the next time
		for id := range told.gone {
			now.gone[id] = true
		}
	}
	// Not there and not forgotten: it could not be read, or it was forgotten between the
	// two looks. It stays known, so that the next time tells what became of it.
	for id, note := range told.kept {
		if _, there := now.kept[id]; !there && !now.gone[id] {
			now.kept[id] = note
		}
	}
	text, left := news.Tell(limit)
	if text == "" && (len(news.Kept) > 0 || news.Gone || news.Refused || news.Emptied) {
		return "", told, err
	}
	for _, m := range left {
		if note, knew := told.kept[m.ID]; knew {
			now.kept[m.ID] = note
		} else {
			delete(now.kept, m.ID)
		}
	}
	if err == nil {
		err = badGone
	}
	return text, now, err
}
