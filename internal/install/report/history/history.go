package history

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"time"
)

const (
	name    = "reports-sent.jsonl"
	most    = 20       // how many Last returns
	maxFile = 64 << 10 // above it the old lines are dropped
	maxRead = 1 << 20
)

// Entry is what became of one report.
type Entry struct {
	Time     time.Time `json:"time"`
	About    string    `json:"about"`
	Sentence string    `json:"sentence"`
	Sent     bool      `json:"sent"`
	File     string    `json:"file,omitempty"`
}

// Add remembers an entry in folder. Several programs can do so at once: each
// entry is one short line that is appended in one step.
func Add(folder string, e Entry) error {
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return err
	}
	line, err := json.Marshal(e)
	if err != nil {
		return err
	}
	path := filepath.Join(folder, name)
	if info, err := os.Stat(path); err == nil && info.Size() > maxFile {
		shorten(folder)
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = file.Write(append(line, '\n'))
	if closing := file.Close(); err == nil {
		err = closing
	}
	return err
}

// Last returns the newest entries, the newest first. A damaged line is passed
// over.
func Last(folder string) []Entry {
	file, err := os.Open(filepath.Join(folder, name))
	if err != nil {
		return nil
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxRead))
	if err != nil {
		return nil
	}
	var all []Entry
	lines := bytes.Split(data, []byte("\n"))
	for i := len(lines) - 1; i >= 0 && len(all) < most; i-- {
		var e Entry
		if json.Unmarshal(lines[i], &e) == nil && !e.Time.IsZero() {
			all = append(all, e)
		}
	}
	return all
}

// shorten keeps only what Last returns. When it fails the file just stays long.
func shorten(folder string) {
	var kept bytes.Buffer
	entries := Last(folder)
	for i := len(entries) - 1; i >= 0; i-- {
		line, err := json.Marshal(entries[i])
		if err != nil {
			return
		}
		kept.Write(append(line, '\n'))
	}
	file, err := os.CreateTemp(folder, "reports-sent-*.new")
	if err != nil {
		return
	}
	_, err = file.Write(kept.Bytes())
	if closing := file.Close(); err == nil {
		err = closing
	}
	if err != nil || os.Rename(file.Name(), filepath.Join(folder, name)) != nil {
		os.Remove(file.Name())
	}
}
