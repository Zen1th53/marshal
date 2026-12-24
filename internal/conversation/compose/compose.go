package compose

import (
	"path/filepath"
	"strings"
)

// File is one attached file.
type File struct {
	Path string
	Name string
}

// Message is what the user is about to send.
type Message struct {
	Text  string
	Files []File
}

// Ready tidies a message. It reports false only when there is nothing to send;
// it never asks and never refuses anything else.
func Ready(m Message) (Message, bool) {
	ready := Message{Text: strings.TrimSpace(m.Text)}
	seen := map[string]bool{}
	for _, f := range m.Files {
		if f.Path == "" || seen[f.Path] {
			continue
		}
		seen[f.Path] = true
		if f.Name == "" {
			f.Name = filepath.Base(f.Path)
		}
		ready.Files = append(ready.Files, f)
	}
	return ready, ready.Text != "" || len(ready.Files) > 0
}
