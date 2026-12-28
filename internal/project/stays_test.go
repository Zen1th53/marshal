//go:build unix

package project

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// What was forgotten after a copy was made stays forgotten when the copy comes back,
// and also when what was there before comes back after that.
func TestForgottenStaysForgotten(t *testing.T) {
	p := openIn(t, t.TempDir(), t.TempDir())
	put := func(kind, key, text string) {
		t.Helper()
		requireOK(t, p.Put(Record{Kind: kind, Key: key, Bytes: []byte(text)}))
	}
	now := func() string {
		t.Helper()
		var all []string
		for _, kind := range []string{"note", "gone", "last"} {
			found, err := p.List(kind)
			requireOK(t, err)
			for _, r := range found {
				all = append(all, kind+" "+r.Key+"="+string(r.Bytes))
			}
		}
		return strings.Join(all, ", ")
	}
	stays := []Stay{{Kind: "gone", Removes: "note"}, {Kind: "last"}}

	put("note", "a", "forgotten later")
	put("note", "b", "kept")
	put("note", "c", "its removal does not end")
	put("last", "at", "early")
	c, err := p.SaveCopy()
	requireOK(t, err)

	put("gone", "a", "trace")
	requireOK(t, p.Delete("note", "a"))
	put("gone", "c", "trace") // the note is still there, so it was not forgotten
	put("note", "b", "changed")
	put("last", "at", "late")
	const want = "note b=kept, note c=its removal does not end, gone a=trace, last at=late"
	before, err := p.RestoreCopy(c.ID, stays...)
	requireOK(t, err)
	same(t, "brought back", now(), want)
	_, err = p.RestoreCopy(before.ID, stays...)
	requireOK(t, err)
	same(t, "the way back", now(), "note c=its removal does not end, note b=changed, gone a=trace, gone c=trace, last at=late")

	// A trace that cannot be read still keeps its note away.
	traces, err := filepath.Glob(filepath.Join(p.records.Dir, "*", "*.record"))
	requireOK(t, err)
	for _, file := range traces {
		if data, _ := os.ReadFile(file); strings.HasPrefix(string(data), `{"kind":"gone","key":"a"`) {
			requireOK(t, os.WriteFile(file, []byte("{"), 0o600))
		}
	}
	_, err = p.RestoreCopy(c.ID, stays...)
	requireOK(t, err)
	if _, there, err := p.Get("note", "a"); there || err != nil {
		t.Errorf("the note came back: %v", err)
	}
	if _, err := p.List("gone"); err == nil {
		t.Error("the damage was hidden")
	}
}

// A copy heals a trace that was damaged since. A record that only says when something
// was forgotten last stays damaged, because the time in the copy may be too early.
func TestCopyHealsADamagedTrace(t *testing.T) {
	p := openIn(t, t.TempDir(), t.TempDir())
	requireOK(t, p.Put(Record{Kind: "gone", Key: "a", Bytes: []byte("trace")}))
	requireOK(t, p.Put(Record{Kind: "last", Key: "at", Bytes: []byte("early")}))
	c, err := p.SaveCopy()
	requireOK(t, err)
	files, err := filepath.Glob(filepath.Join(p.records.Dir, "*", "*.record"))
	requireOK(t, err)
	for _, file := range files {
		requireOK(t, os.WriteFile(file, []byte("{"), 0o600))
	}
	_, err = p.RestoreCopy(c.ID, Stay{Kind: "gone", Removes: "note"}, Stay{Kind: "last"})
	requireOK(t, err)
	if all, err := p.List("gone"); err != nil || len(all) != 1 || string(all[0].Bytes) != "trace" {
		t.Errorf("the trace: %+v, %v", all, err)
	}
	if _, err := p.List("last"); err == nil {
		t.Error("an earlier time took the place of one that cannot be read")
	}
}
