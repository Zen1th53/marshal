package earlier

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Memory is one that an older Marshal kept.
type Memory struct {
	ID          string // the same each time
	Title, Body string // one of them may be empty
	Category    string
	Confirmed   bool
	Time        time.Time
}

// Piece is what becomes one memory here.
type Piece struct {
	ID, Title, Body, Kind string
	Kept                  bool
	Made                  time.Time
}

// What fits into one memory here, in characters. The older Marshal allowed more.
const (
	longestTitle = 120
	longestBody  = 2000
)

// Marks are the memories that were taken over before, as they are saved.
type Marks []byte

// Fresh returns the memories that were not taken over before.
func (m Marks) Fresh(all []Memory) ([]Memory, error) {
	ids, err := m.ids()
	var fresh []Memory
	for _, one := range all {
		if !slices.Contains(ids, one.ID) {
			fresh = append(fresh, one)
		}
	}
	return fresh, err
}

// With returns the marks with these memories added.
func (m Marks) With(taken []Memory) (Marks, error) {
	ids, err := m.ids()
	if err != nil {
		return nil, err
	}
	for _, one := range taken {
		ids = append(ids, one.ID)
	}
	return json.Marshal(ids)
}

func (m Marks) ids() ([]string, error) {
	var ids []string
	if len(m) > 0 && json.Unmarshal(m, &ids) != nil {
		return nil, errors.New("it cannot be read which memories of an older Marshal are here already")
	}
	return ids, nil
}

// Pieces makes memories of an old one. Nothing is cut away: a text that is too
// long for one becomes several with numbers, and a title that is too long stands
// whole in the text. The IDs are the same each time.
func Pieces(m Memory) []Piece {
	title := strings.Join(strings.Fields(strings.ToValidUTF8(m.Title, "")), " ")
	body := strings.TrimSpace(strings.ReplaceAll(strings.ToValidUTF8(m.Body, ""), "\r\n", "\n"))
	if body == "" {
		body = title
	}
	if title == "" {
		title, _, _ = strings.Cut(body, "\n")
		title = shorten(title, longestTitle)
	} else if utf8.RuneCountInString(title) > longestTitle {
		if body != title {
			body = title + "\n\n" + body
		}
		title = shorten(title, longestTitle)
	}
	if body == "" {
		return nil
	}
	parts := split(body)
	var all []Piece
	for i, part := range parts {
		p := Piece{Title: title, Body: part, Kind: kind(m.Category), Kept: m.Confirmed, Made: m.Time}
		if len(parts) > 1 {
			number := fmt.Sprintf(" (%d of %d)", i+1, len(parts))
			p.Title = shorten(title, longestTitle-len(number)) + number
		}
		sum := sha256.Sum256(fmt.Appendf(nil, "%s\n%d", m.ID, i))
		p.ID = hex.EncodeToString(sum[:12])
		all = append(all, p)
	}
	return all
}

// kind says what an old category is here. What had to be followed stays before
// what is only good to know.
func kind(category string) string {
	switch category {
	case "decision", "requirement":
		return "decision"
	case "preference":
		return "preference"
	}
	return "fact" // "architecture", "done" and "note"
}

func shorten(text string, most int) string {
	if utf8.RuneCountInString(text) <= most {
		return text
	}
	return strings.TrimSpace(string([]rune(text)[:most-1])) + "…"
}

// split cuts a text where it hurts least: between paragraphs, lines, sentences or
// words, and only else in the middle of a word.
func split(text string) []string {
	var parts []string
	for utf8.RuneCountInString(text) > longestBody {
		front := string([]rune(text)[:longestBody])
		cut := len(front)
		for _, between := range []string{"\n\n", "\n", ". ", " "} {
			if at := strings.LastIndex(front, between); at >= len(front)/2 {
				cut = at + len(between)
				break
			}
		}
		parts = append(parts, strings.TrimSpace(text[:cut]))
		text = strings.TrimSpace(text[cut:])
	}
	return append(parts, text)
}
