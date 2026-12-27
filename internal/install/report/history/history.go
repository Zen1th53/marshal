package history

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"
	"unicode/utf8"
)

const (
	name    = "reports-sent.jsonl"
	most    = 20 // how many Last returns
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

// Add locks the directory across replacement, since the history file itself
// changes identity. Readers see either the previous list or a complete new one.
func Add(folder string, e Entry) error {
	if err := os.MkdirAll(folder, 0700); err != nil {
		return err
	}
	dir, err := os.Open(folder)
	if err != nil {
		return err
	}
	defer dir.Close()
	if err = syscall.Flock(int(dir.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	all, err := read(folder)
	if err != nil {
		return err
	}
	var data bytes.Buffer
	enc := json.NewEncoder(&data)
	for i := min(len(all), most-1) - 1; i >= 0; i-- {
		if err = enc.Encode(all[i]); err != nil {
			return err
		}
	}
	if err = enc.Encode(e); err != nil {
		return err
	}
	if data.Len() > maxRead {
		return os.ErrInvalid
	}
	file, err := os.CreateTemp(folder, "reports-sent-*.new")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(data.Bytes())
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(file.Name(), filepath.Join(folder, name))
}

// Last still shows readable entries when part of the history is damaged.
func Last(folder string) []Entry {
	all, _ := read(folder)
	return all
}

func read(folder string) ([]Entry, error) {
	path := filepath.Join(folder, name)
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxRead {
		return nil, os.ErrInvalid
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxRead+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxRead {
		return nil, os.ErrInvalid
	}
	var all []Entry
	lines := bytes.Split(bytes.TrimSuffix(data, []byte("\n")), []byte("\n"))
	for i := len(lines) - 1; i >= 0; i-- {
		var e Entry
		if !utf8.Valid(lines[i]) || json.Unmarshal(lines[i], &e) != nil || e.Time.IsZero() || e.Sentence == "" {
			err = os.ErrInvalid
		} else if len(all) < most {
			all = append(all, e)
		}
	}
	return all, err
}
