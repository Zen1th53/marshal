//go:build darwin

package project

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// A project is the same one after its folder got another name.
func TestRenamedFolderKeepsItsConversations(t *testing.T) {
	dir, place := t.TempDir(), t.TempDir()
	was, is := filepath.Join(place, "app"), filepath.Join(place, "app2")
	requireOK(t, os.Mkdir(was, 0o700))
	p := openIn(t, dir, was)
	requireOK(t, p.Put(Record{Kind: "turn", Key: "one", Bytes: []byte("said")}))

	// An entry saved before folders were told apart gets what it lacks when it is opened.
	entry := filepath.Join(p.home, "project.json")
	data, err := os.ReadFile(entry)
	requireOK(t, err)
	older := regexp.MustCompile(`,"sign":"[^"]*"`).ReplaceAll(data, nil)
	if len(older) == len(data) {
		t.Fatal("nothing was taken out of the entry")
	}
	requireOK(t, os.WriteFile(entry, older, 0o600))
	openIn(t, dir, was)

	requireOK(t, os.Rename(was, is))
	p = openIn(t, dir, is)
	if r, ok, err := p.Get("turn", "one"); err != nil || !ok || string(r.Bytes) != "said" || p.Name != "app2" {
		t.Errorf("after renaming: %q %v %v in %s", r.Bytes, ok, err, p.Name)
	}
}
