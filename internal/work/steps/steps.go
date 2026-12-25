package steps

import (
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"
)

// Step is one thing a worker did or wrote.
type Step struct {
	Kind  string
	ID    string `json:",omitempty"`
	Text  string `json:",omitempty"`
	State string `json:",omitempty"`

	Took   time.Duration `json:",omitempty"`
	Output string        `json:",omitempty"` // what a command printed
	Cut    bool          `json:",omitempty"` // the beginning of Output, or all of it, is missing
	Change string        `json:",omitempty"` // what it changed in files
	Why    string        `json:",omitempty"`
	Helper bool          `json:",omitempty"`
	Of     string        `json:",omitempty"`

	List []Line `json:",omitempty"` // of a step that is a list
}

// Line is one line of a list.
type Line struct {
	Text  string
	State string `json:",omitempty"`
}

// What is kept at most of one worker, in bytes. The oldest steps go first. What the
// commands printed has a room of its own, so that it drives out no step: there the
// output of the oldest commands goes first, and the command itself stays. So it is with
// what was changed.
const (
	mostBytes   = 256 << 10
	mostText    = 8 << 10
	mostOutput  = 8 << 10
	mostOutputs = 128 << 10
	mostChange  = 8 << 10
	mostChanges = 128 << 10
)

// Cut stands where older steps were left out.
const Cut = "cut"

// Pack joins the pieces of a text, keeps only the last state of each activity,
// and leaves out what is too much. text is the kind whose pieces are joined.
func Pack(all []Step, text string) []byte {
	var short []Step
	at := map[string]int{}
	for _, s := range all {
		last := len(short) - 1
		if s.Kind == text && last >= 0 && short[last].Kind == text {
			if len(short[last].Text) < mostText {
				short[last].Text = beginning(short[last].Text+s.Text, mostText)
			}
			continue
		}
		s.Text = beginning(s.Text, mostText)
		if s.ID != "" {
			if i, known := at[s.ID]; known {
				short[i] = s
				continue
			}
			at[s.ID] = len(short)
		}
		short = append(short, s)
	}
	size, from := 0, len(short)
	for from > 0 && size < mostBytes {
		from--
		size += short[from].size()
	}
	if from > 0 {
		short = append([]Step{{Kind: Cut}}, short[from:]...)
	}
	room, changes := mostOutputs, mostChanges
	for i := len(short) - 1; i >= 0; i-- {
		s := &short[i]
		output, cut := Ending(s.Output, mostOutput)
		if len(output) > room {
			output, cut, room = "", true, 0
		}
		room -= len(output)
		s.Output, s.Cut = output, s.Cut || cut
		if s.Change = Shortened(s.Change, mostChange); s.Change != "" && len(s.Change) > changes {
			s.Change, changes = NoChange, 0
		}
		changes = max(0, changes-len(s.Change))
	}
	data, _ := json.Marshal(short) // only plain values are in it
	return data
}

// size is about what a step takes, without what it printed and changed.
func (s Step) size() int {
	n := len(s.Text) + len(s.ID) + len(s.Why) + len(s.Of) + 60
	for _, l := range s.List {
		n += len(l.Text) + 30
	}
	return n
}

// Ending is the end of a text, at most most bytes, and whether something is missing.
func Ending(text string, most int) (end string, cut bool) {
	if len(text) <= most {
		return text, false
	}
	from := len(text) - most
	for from < len(text) && !utf8.RuneStart(text[from]) {
		from++
	}
	return strings.Clone(text[from:]), true // else all of it would stay in the memory
}

// NoChange stands for a change that was left out altogether.
const NoChange = "(What was changed here is left out, because the worker changed very much.)"

// Shortened is the beginning of a change, whole lines of at most most bytes, and a line that
// says so when something is missing.
func Shortened(change string, most int) string {
	if len(change) <= most {
		return change
	}
	short := change[:most]
	if end := strings.LastIndexByte(short, '\n'); end >= 0 {
		short = short[:end]
	}
	return strings.ToValidUTF8(short, "") + "\n(The rest of this change is left out, because it is long.)"
}

func beginning(text string, most int) string {
	if len(text) <= most {
		return text
	}
	for most > 0 && !utf8.RuneStart(text[most]) {
		most--
	}
	return text[:most]
}

// Read reads what Pack has written.
func Read(data []byte) ([]Step, error) {
	var all []Step
	err := json.Unmarshal(data, &all)
	return all, err
}
