package logs

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
)

// Line is one thing that happened, as a short plain sentence.
type Line struct {
	Time time.Time `json:"time"`
	Text string    `json:"text"`
	Kind string    `json:"kind,omitempty"`
	Here string    `json:"here,omitempty"` // names and more, only for this computer
}

// Journal is one file that only grows, a line of JSON per Line.
type Journal struct{ File string }

// Append adds a line at the end.
func (j Journal) Append(l Line) error {
	l.Text = clean(l.Text)
	l.Here = clean(l.Here)
	if l.Text == "" {
		return errors.New("A journal line needs text.")
	}
	if err := j.append(l); err != nil {
		return errors.New("Marshal could not write to the journal.")
	}
	return nil
}

func (j Journal) append(l Line) error {
	data, err := json.Marshal(l)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(j.File), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(j.File, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	// One write at the end of the file does not mix with another program's. The
	// line break in front parts it from a line that a crash cut short.
	_, err = f.Write(slices.Concat([]byte("\n"), data, []byte("\n")))
	return errors.Join(err, f.Close())
}

// Last returns the last n lines, oldest of them first.
func (j Journal) Last(n int) ([]Line, error) {
	if n <= 0 {
		return nil, nil
	}
	lines, err := j.last(n)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, errors.New("Marshal could not read the journal.")
	}
	return lines, nil
}

// last reads the end of the file, and more of it until there are n lines.
func (j Journal) last(n int) ([]Line, error) {
	f, err := os.Open(j.File)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	size := info.Size()
	for want := int64(64 << 10); ; want *= 4 {
		part := make([]byte, min(want, size))
		if _, err := f.ReadAt(part, size-int64(len(part))); err != nil {
			return nil, err
		}
		if lines := parse(part); len(lines) >= n || want >= size {
			return lines[max(0, len(lines)-n):], nil
		}
	}
}

// parse leaves out what is not a whole line.
func parse(data []byte) []Line {
	var lines []Line
	for raw := range bytes.SplitSeq(data, []byte("\n")) {
		var l Line
		if json.Unmarshal(raw, &l) == nil {
			l.Text, l.Here, l.Kind = clean(l.Text), clean(l.Here), clean(l.Kind)
			lines = append(lines, l)
		}
	}
	return lines
}

func clean(text string) string {
	return strings.Join(strings.FieldsFunc(text, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }), " ")
}
