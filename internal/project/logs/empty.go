package logs

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"strings"
	"time"
)

// Empty takes the names out of the lines that which chooses: their Here is empty then. It
// reports whether it did anything, and with an error whether there still are names. The names are written over with spaces in their
// own place, and the file is not made anew. So whoever appends meanwhile loses nothing and
// waits for nothing, and no line is moved. It can be cut off anywhere: each line can be read
// at any moment, and the next call does the rest. A line that cannot be read stays.
func (j Journal) Empty(which func(Line) bool) (did, holds bool, err error) {
	for {
		data, err := os.ReadFile(j.File)
		if errors.Is(err, fs.ErrNotExist) {
			return did, false, nil
		}
		if err != nil {
			return did, false, errors.New("The journal of this project cannot be read.")
		}
		if todo := over(data, which); len(todo) > 0 {
			if err := j.write(todo); err != nil {
				return did, true, errors.New("Marshal could not write to the journal of this project.")
			}
			did = true
		}
		if bytes.HasSuffix(data, []byte("\n")) || len(data) == 0 {
			return did, false, nil
		}
		// The last line has no end. Either a crash cut it short, or somebody writes it now.
		time.Sleep(10 * time.Millisecond)
		if info, err := os.Stat(j.File); err != nil || info.Size() <= int64(len(data)) {
			return did, false, nil
		}
	}
}

// Emptied is Empty for a journal that is written anew. It returns nil when there is nothing
// to do.
func Emptied(data []byte, which func(Line) bool) []byte {
	var out []byte
	done := 0
	for _, s := range names(data, which) {
		out = append(out, data[done:s.from]...)
		done = s.to
	}
	if done == 0 {
		return nil
	}
	return append(out, data[done:]...)
}

// patch is some bytes and their place in the file.
type patch struct {
	at   int
	with []byte
}

// over gives what has to be written so that the names are spaces, in steps. Each step has to
// be on the disk before the next begins. Whatever part of a step gets there, each line can be
// read: so no backslash may ever stand before a space, or be gone before a quote. The first
// thing that changes is that the text begins with a space or a line break, which Append never
// writes. This says that the rest has to go as well when it is found again.
func over(data []byte, which func(Line) bool) (steps [][]patch) {
	todo := make([][]patch, 5)
	put := func(step, at int, text string) { todo[step] = append(todo[step], patch{at, []byte(text)}) }
	for _, s := range names(data, which) {
		for at := s.from; at < s.to; at++ {
			first := at == s.from
			if data[at] == '\\' {
				quote := data[at+1] == '"' || data[at+1] == '\\'
				if quote && first {
					put(0, at+1, "n")
				} else if quote {
					put(2, at+1, "n")
				}
				if !first {
					put(3, at, " ")
				}
				at++
			}
			if first {
				put(1, s.from, " ")
			}
		}
		put(4, s.from, strings.Repeat(" ", s.to-s.from))
	}
	for _, step := range todo {
		if len(step) > 0 {
			steps = append(steps, step)
		}
	}
	return steps
}

func (j Journal) write(steps [][]patch) error {
	f, err := os.OpenFile(j.File, os.O_WRONLY, 0) // without O_APPEND, or Linux would write at the end
	if err != nil {
		return err
	}
	for _, step := range steps {
		for _, p := range step {
			if _, err := f.WriteAt(p.with, int64(p.at)); err != nil {
				return errors.Join(err, f.Close())
			}
		}
		if err := f.Sync(); err != nil {
			return errors.Join(err, f.Close())
		}
	}
	return f.Close()
}

// span is the place of a text between its quotes.
type span struct{ from, to int }

// names finds what Here says in the lines that which chooses, and in those where writing
// over it was cut off.
func names(data []byte, which func(Line) bool) (found []span) {
	at := 0
	for raw := range bytes.SplitSeq(data, []byte("\n")) {
		var l Line
		if json.Unmarshal(raw, &l) == nil {
			l.Text, l.Here, l.Kind = clean(l.Text), clean(l.Here), clean(l.Kind)
			if l.Here != "" {
				chosen := which(l)
				for _, s := range here(raw) {
					if s.to > s.from && (chosen || raw[s.from] == ' ' || bytes.HasPrefix(raw[s.from:], []byte(`\n`))) {
						found = append(found, span{at + s.from, at + s.to})
					}
				}
			}
		}
		at += len(raw) + 1
	}
	return found
}

// here finds the values of "here" in a line that is one whole object. Others can lie deeper
// in it, or stand in a text.
func here(line []byte) (found []span) {
	depth, key := 0, ""
	for at := 0; at < len(line); at++ {
		switch line[at] {
		case '{', '[':
			depth++
		case '}', ']':
			depth--
		case '"':
			from := at + 1
			for at = from; at < len(line) && line[at] != '"'; at++ {
				if line[at] == '\\' {
					at++
				}
			}
			if depth != 1 || at >= len(line) {
				continue
			}
			if bytes.HasPrefix(bytes.TrimLeft(line[at+1:], " \t\r"), []byte(":")) {
				key = ""
				_ = json.Unmarshal(line[from-1:at+1], &key)
			} else if strings.EqualFold(key, "here") {
				found = append(found, span{from, at})
			}
		}
	}
	return found
}
