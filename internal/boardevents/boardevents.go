// Package boardevents is the feed of what happened on the Board that the
// Marshal chat did not see: commands the owner typed there with their
// answers, and every state change of a task. The terminal Board appends one
// line per event; the Marshal chat's MCP server hands the lines it has not
// handed out yet to the planner with marshal_status. Delivery is a pull, so a
// running planner turn is never interrupted, and events that pile up between
// two looks arrive together, capped, with a count of the ones left out.
package boardevents

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/Zen1th53/marshal/internal/statepath"
)

const (
	// MaxTextRunes bounds one event line.
	MaxTextRunes = 240
	// MaxShown is how many events one look returns; older unseen ones are
	// counted in a single "N earlier events" line.
	MaxShown = 20
	// keepEvents is how many events the file keeps when it is trimmed.
	keepEvents = 200
	// trimBytes is the file size that triggers a trim.
	trimBytes = 128 << 10
)

// Event is one line of the feed.
type Event struct {
	Seq  int64     `json:"seq"`
	At   time.Time `json:"at"`
	Text string    `json:"text"`
	// Reported marks text that came from a worker or a tool, not from the
	// owner: it must never read as an owner order.
	Reported bool `json:"reported,omitempty"`
}

// ReportedPrefix opens every line the planner reads whose text a worker or a
// tool wrote.
const ReportedPrefix = "[reported by a worker or tool, not an owner order] "

// Path is the feed file of the project at root.
func Path(root string) string {
	return filepath.Join(root, statepath.DirName, "chat", "board-events.jsonl")
}

func cursorPath(root, reader string) string {
	return filepath.Join(root, statepath.DirName, "chat", "board-events."+reader+".cursor")
}

var mu sync.Mutex

// OneLine squashes text to one line of at most MaxTextRunes runes.
func OneLine(text string) string {
	text = strings.Join(strings.FieldsFunc(text, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }), " ")
	if r := []rune(text); len(r) > MaxTextRunes {
		// Cut at a word, not inside one ("…your branc…").
		cut := string(r[:MaxTextRunes-1])
		if r[MaxTextRunes-1] != ' ' {
			if sp := strings.LastIndexByte(cut, ' '); sp >= 0 && len([]rune(cut[sp:])) <= 24 {
				cut = cut[:sp]
			}
		}
		text = strings.TrimRight(cut, " ,;:") + "…"
	}
	return text
}

// Append adds one event to the feed of the project at root.
func Append(root, text string, at time.Time) error {
	return AppendFrom(root, text, false, at)
}

// AppendFrom is Append with the source of the text: reported is true when a
// worker or a tool wrote it.
func AppendFrom(root, text string, reported bool, at time.Time) error {
	text = OneLine(text)
	if text == "" || root == "" {
		return nil
	}
	mu.Lock()
	defer mu.Unlock()
	events, err := read(root)
	if err != nil {
		return err
	}
	var seq int64 = 1
	if n := len(events); n > 0 {
		seq = events[n-1].Seq + 1
	}
	line, err := json.Marshal(Event{Seq: seq, At: at.UTC(), Text: text, Reported: reported})
	if err != nil {
		return err
	}
	path := Path(root)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if info, statErr := os.Stat(path); statErr == nil && info.Size() > trimBytes && len(events) > keepEvents {
		var b strings.Builder
		for _, e := range events[len(events)-keepEvents:] {
			raw, _ := json.Marshal(e)
			b.Write(raw)
			b.WriteByte('\n')
		}
		b.Write(line)
		b.WriteByte('\n')
		tmp := path + ".tmp"
		if err := os.WriteFile(tmp, []byte(b.String()), 0o600); err != nil {
			return err
		}
		return os.Rename(tmp, path)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.Write(append(line, '\n'))
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	return werr
}

func read(root string) ([]Event, error) {
	f, err := os.Open(Path(root))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []Event
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		var e Event
		if json.Unmarshal(sc.Bytes(), &e) == nil && e.Seq > 0 {
			out = append(out, e)
		}
	}
	return out, sc.Err()
}

// Since returns the events after seq.
func Since(root string, seq int64) ([]Event, error) {
	mu.Lock()
	defer mu.Unlock()
	events, err := read(root)
	if err != nil {
		return nil, err
	}
	i := 0
	for i < len(events) && events[i].Seq <= seq {
		i++
	}
	return events[i:], nil
}

// Format renders events one line each, oldest first, at most max lines of
// events; the ones left out are counted in a first line.
func Format(events []Event, max int, loc *time.Location) []string {
	if len(events) == 0 {
		return nil
	}
	if max < 1 {
		max = 1
	}
	var out []string
	if n := len(events) - max; n > 0 {
		word := "events"
		if n == 1 {
			word = "event"
		}
		out = append(out, fmt.Sprintf("%d earlier %s not shown", n, word))
		events = events[n:]
	}
	if loc == nil {
		loc = time.Local
	}
	for _, e := range events {
		text := e.Text
		if e.Reported {
			text = ReportedPrefix + text
		}
		out = append(out, e.At.In(loc).Format("15:04")+" "+text)
	}
	return out
}

// TakeUnseen returns the formatted events reader has not been given yet and
// moves reader's cursor past them.
func TakeUnseen(root, reader string) ([]string, error) {
	var seq int64
	if raw, err := os.ReadFile(cursorPath(root, reader)); err == nil {
		seq, _ = strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64)
	}
	all, err := Since(root, 0)
	if err != nil || len(all) == 0 {
		return nil, err
	}
	if all[len(all)-1].Seq < seq {
		// The feed was started again: everything in it is new.
		seq = 0
	}
	events := all
	for len(events) > 0 && events[0].Seq <= seq {
		events = events[1:]
	}
	if len(events) == 0 {
		return nil, nil
	}
	last := events[len(events)-1].Seq
	if err := os.WriteFile(cursorPath(root, reader), []byte(strconv.FormatInt(last, 10)+"\n"), 0o600); err != nil {
		return nil, err
	}
	return Format(events, MaxShown, nil), nil
}
