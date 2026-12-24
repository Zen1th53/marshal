package builders

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
)

// Builder is who builds a part. An empty field is left to the Marshal.
type Builder struct {
	Engine string `json:"engine,omitempty"`
	Model  string `json:"model,omitempty"`
	Effort string `json:"effort,omitempty"`
}

// Book keeps the choices in one file.
type Book struct {
	file string
	mu   sync.Mutex
}

// In returns the book in a folder. It does not touch the disk.
func In(folder string) *Book { return &Book{file: filepath.Join(folder, "builders.json")} }

// All returns the choices by the part's id.
func (b *Book) All() (map[string]Builder, error) {
	out := map[string]Builder{}
	data, err := os.ReadFile(b.file)
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	if json.Unmarshal(data, &out) != nil || out == nil {
		return nil, errors.New("the file with the builders of the parts is damaged")
	}
	return out, nil
}

// Choose keeps a choice; an empty one takes it away.
func (b *Book) Choose(part string, who Builder) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	all, err := b.All()
	if err != nil {
		return err
	}
	if all[part] = who; who == (Builder{}) {
		delete(all, part)
	}
	data, err := json.MarshalIndent(all, "", " ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(b.file), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(b.file), "new-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), b.file)
}
