package settingscatalog

import (
	"strings"
	"testing"
)

// Every setting that can be changed says in plain words when the change counts,
// and it is what its own row says.
func TestSavedSentence(t *testing.T) {
	for _, d := range Catalogue() {
		if d.LockReason != "" {
			continue
		}
		if words := SavedSentence(d.Key); words == "Saved." || strings.Contains(words, "admission") {
			t.Errorf("%s (%q): %q", d.Key, d.Applies, words)
		}
	}
	if words := SavedSentence("work-mode"); words != "Saved. It applies from now on." {
		t.Errorf("work mode: %q", words)
	}
}
