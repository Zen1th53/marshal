package history

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"
	"unicode"
)

// most is how many changes are kept for one setting; the oldest go first.
const most = 20

// Entry is one change, in words for the user.
type Entry struct {
	At  time.Time `json:"at"`
	Was string    `json:"was"`
	Is  string    `json:"is"`
	By  string    `json:"by,omitempty"` // where it was changed; may be empty
}

// Book is what is known about one setting of one level.
type Book struct {
	Entries []Entry `json:"entries"` // the oldest first
	// Mark stands for the value that Marshal wrote last. Without it nothing is
	// known, as with a value from before there was a history.
	Mark string `json:"mark"`
}

// Read returns a saved book. What cannot be read is an empty one.
func Read(data []byte) (Book, bool) {
	if data == nil {
		return Book{}, true
	}
	var b Book
	if json.Unmarshal(data, &b) != nil {
		return Book{}, false
	}
	// A book is private to Marshal. Keep unfamiliar encodings intact.
	saved, _ := json.Marshal(b)
	mark, err := hex.DecodeString(b.Mark)
	if err != nil || len(mark) != sha256.Size || len(b.Entries) > most || !bytes.Equal(data, saved) {
		return Book{}, false
	}
	for _, e := range b.Entries {
		if e.At.IsZero() || strings.ContainsFunc(e.Was+e.Is+e.By, unicode.IsControl) {
			return Book{}, false
		}
	}
	return b, true
}

// Add returns the book, to be saved, after Marshal wrote value. A value that was
// only written again is no change.
func (b Book) Add(e Entry, value []byte, changed bool) []byte {
	if strings.ContainsFunc(e.By, unicode.IsControl) {
		e.By = ""
	}
	if changed {
		b.Entries = append(b.Entries, e)
		b.Entries = b.Entries[max(0, len(b.Entries)-most):]
	}
	b.Mark = mark(value)
	data, _ := json.Marshal(b) // plain fields: cannot fail
	return data
}

// Outside reports whether value, as it is saved now, is not what Marshal wrote.
func (b Book) Outside(value []byte) bool { return b.Mark != "" && b.Mark != mark(value) }

func mark(value []byte) string {
	sum := sha256.Sum256(value)
	return hex.EncodeToString(sum[:])
}
