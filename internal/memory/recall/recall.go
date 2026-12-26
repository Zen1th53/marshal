package recall

import (
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/memory/recall/match"
)

// Memory is one kept memory.
type Memory struct {
	ID, Title, Body, Kind string
	Changed               time.Time
}

// Found is what fits a question. Text is what an engine gets.
type Found struct {
	Memories []Memory // the best first
	Text     string
	Left     int // how many more fit the question, but not the limit
}

// ForTask returns the memories that fit a task, for the first message of an engine. The
// text has at most limit characters, and says when more fit.
func ForTask(kept []Memory, task string, limit int) Found {
	return fillSaying(fitting(kept, task), limit, blockMore)
}

func fitting(kept []Memory, question string) []Memory {
	kept = newestFirst(kept)
	var list []Memory
	for _, i := range match.Order(texts(kept), question) {
		list = append(list, kept[i])
	}
	return list
}

// Search returns every memory that has all words of the text, the newest first.
func Search(kept []Memory, text string) []Memory {
	kept = newestFirst(kept)
	var found []Memory
	for _, i := range match.Contains(texts(kept), text) {
		found = append(found, kept[i])
	}
	return found
}

const (
	blockStart     = "What this project remembers from earlier conversations. The user confirmed each note.\n"
	blockMore      = "More notes are kept than fit here. If you have the tool memory_recall, it finds them.\n"
	blockMorePlain = "More notes are kept than fit here.\n"
)

// kindOrder is what matters most when there is no question yet.
var kindOrder = []string{"warning", "decision", "preference", "fact"}

// block returns the notes and text to put in front of a new conversation, at most limit
// characters, or an empty result when nothing is kept or fits. Warnings come first, then
// decisions, preferences and facts, and the newest first in each.
func block(kept []Memory, limit int) Found {
	kept = newestFirst(kept)
	slices.SortStableFunc(kept, func(a, b Memory) int {
		return slices.Index(kindOrder, a.Kind) - slices.Index(kindOrder, b.Kind)
	})
	found := fillSaying(kept, limit-utf8.RuneCountInString(blockStart), blockMore)
	if len(found.Memories) > 0 {
		found.Text = blockStart + found.Text
	}
	return found
}

// fillSaying is fill with the words in left at the end when not every note fits. They
// are worth their room only when a memory still fits beside them.
func fillSaying(memories []Memory, limit int, left string) Found {
	found := fill(memories, limit)
	if found.Left > 0 {
		if less := fill(memories, limit-utf8.RuneCountInString(left)); len(less.Memories) > 0 && less.Memories[0].ID == found.Memories[0].ID {
			less.Text += left
			return less
		}
	}
	return found
}

// Keep each continuation inside the note, even with Unicode line separators.
var continuations = strings.NewReplacer("\n", "\n ", "\u2028", "\n ", "\u2029", "\n ")

// fill writes as many memories as limit characters hold. A memory is given whole or not
// at all; a shorter one further down may take the room that a long one could not use.
func fill(memories []Memory, limit int) Found {
	var f Found
	var text strings.Builder
	for _, m := range memories {
		line := "- [" + m.Kind + "] " + m.Title + ": " + continuations.Replace(m.Body) + "\n"
		size := utf8.RuneCountInString(line)
		if size > limit {
			f.Left++
			continue
		}
		limit -= size
		text.WriteString(line)
		f.Memories = append(f.Memories, m)
	}
	f.Text = text.String()
	return f
}

func newestFirst(kept []Memory) []Memory {
	kept = slices.Clone(kept)
	slices.SortStableFunc(kept, func(a, b Memory) int { return b.Changed.Compare(a.Changed) })
	return kept
}

func texts(kept []Memory) []match.Text {
	list := make([]match.Text, len(kept))
	for i, m := range kept {
		list[i] = match.Text{Title: m.Title, Body: m.Body}
	}
	return list
}
