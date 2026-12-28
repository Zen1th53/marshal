package marshal

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// An edit of a memory was cut off just before its file got its name, so the new words lie beside the
// record. After a Forget on the page they are nowhere on the disk any more, and neither are the old ones.
func TestForgetTakesAnUnfinishedEditToo(t *testing.T) {
	const kept, edited = "The vault opens at seven", "The vault opens at eleven"
	state := t.TempDir()
	r, _ := begin(t, t.TempDir(), state)
	defer r.close()
	p, _ := startPage(t, r)
	holding := func(words string) (files []string) {
		t.Helper()
		if err := filepath.WalkDir(state, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			data, err := os.ReadFile(path)
			if bytes.Contains(data, []byte(words)) {
				files = append(files, path)
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return files
	}
	for _, title := range []string{"Vault", "Garden"} {
		body := map[string]string{"Vault": kept, "Garden": "Water it on Fridays"}[title]
		p.do("memory", "propose", map[string]any{"title": title, "body": body, "kind": "decision"})
		one := p.until("the proposal", func(f frame) bool { return len(f.Places.Memory.Waiting) == 1 }).Places.Memory.Waiting[0]
		p.do("memory", "choose", map[string]any{"id": one.ID, "choice": one.Choices[0].ID})
		p.until("the decision", func(f frame) bool { return len(f.Places.Memory.Waiting) == 0 })
	}
	unfinished := func(words, instead string) string { // what a save leaves that ends before its last step
		t.Helper()
		files := holding(words)
		if len(files) != 1 {
			t.Fatalf("%q is in %q", words, files)
		}
		data, err := os.ReadFile(files[0])
		if err != nil {
			t.Fatal(err)
		}
		name := filepath.Join(filepath.Dir(files[0]), ".new-"+filepath.Base(files[0])[:9])
		if err := os.WriteFile(name, bytes.ReplaceAll(data, []byte(words), []byte(instead)), 0o600); err != nil {
			t.Fatal(err)
		}
		return name
	}
	unfinished(kept, edited)
	other := unfinished("Water it on Fridays", "Water it on Sundays")

	all, err := r.needsOfWeb().Memory.Search("Vault")
	if err != nil || len(all) != 1 {
		t.Fatalf("%+v %v", all, err)
	}
	p.do("memory", "delete", map[string]any{"id": all[0].ID, "seen": all[0].Changed})
	for _, words := range []string{kept, edited} {
		if files := holding(words); len(files) > 0 {
			t.Errorf("%q is still in %q", words, files)
		}
	}
	if _, err := os.Stat(other); err != nil { // another Marshal can be just saving it
		t.Errorf("the unfinished save of another memory is gone: %v", err)
	}
}
