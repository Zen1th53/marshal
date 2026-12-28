package memory

import (
	"fmt"
	"slices"
	"time"

	"github.com/Zen1th53/marshal/internal/memory/carry"
	"github.com/Zen1th53/marshal/internal/memory/remember"
)

// FileName is a good name for the file of WriteFile.
const FileName = "marshal-memories.json"

// InFile is a memory in a file.
type InFile struct {
	Text
	ID    string // for TakeFromFile, not for the screen
	Made  time.Time
	Known bool // the project has it already
}

// WriteFile returns a file with all kept memories, for another project or person.
// It is plain text. Without those that cannot be read it is returned also with an error.
func (h *Head) WriteFile() ([]byte, error) {
	if h.book == nil {
		return nil, errNotConnected
	}
	kept, unread := h.book.All(true)
	var all []carry.Memory
	for _, m := range kept {
		all = append(all, carry.Memory{Title: m.Title, Body: m.Body, Kind: m.Kind, Made: m.Made})
	}
	data, err := carry.Write(all)
	if err != nil {
		return nil, err
	}
	return data, unread
}

// LookInFile returns what is in such a file and changes nothing. A file that was
// changed or damaged is refused.
func (h *Head) LookInFile(file []byte) ([]InFile, error) {
	kept, _, _, err := h.notes(false)
	if err != nil && len(kept) == 0 {
		return nil, err
	}
	found, err := carry.Read(file)
	if err != nil {
		return nil, err
	}
	var all []InFile
	for _, m := range found {
		id := m.ID()
		title, body, err := remember.Clean(m.Title, m.Body, m.Kind) // the user sees what would be saved
		if err != nil {
			return nil, fmt.Errorf("a memory in this file cannot be used: %w", err)
		}
		one := InFile{Text: Text{title, body, Kind(m.Kind)}, ID: id, Made: m.Made}
		for _, k := range kept {
			one.Known = one.Known || k.Title == title && k.Body == body && k.Kind == m.Kind
		}
		all = append(all, one)
	}
	return all, nil
}

// TakeFromFile keeps the memories with these IDs of LookInFile and returns how
// many are new. Only a click of the user, who saw them, may lead here.
func (h *Head) TakeFromFile(file []byte, ids []string) (int, error) {
	release, lockErr := h.beginChange()
	if lockErr != nil {
		return 0, lockErr
	}
	defer release()

	found, err := h.LookInFile(file)
	if err != nil {
		return 0, err
	}
	var list []remember.Memory
	for _, m := range found {
		if slices.Contains(ids, m.ID) {
			list = append(list, remember.Memory{Title: m.Title, Body: m.Body, Kind: string(m.Kind), By: string(User), Kept: true, Made: m.Made})
		}
	}
	added, err := h.book.TakeIn(list, remember.FromFile)
	return len(added), err
}
