package project

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSessionsHere(t *testing.T) {
	o := newOldPlace(t)
	line := `{"type":"user","sessionId":"%s","cwd":"%s","timestamp":"2026-01-01T00:00:10Z","message":{"content":"%s"}}` + "\n"
	talk := func(name, folder, text string) {
		o.write(filepath.Join(o.claude, name+".jsonl"), fmt.Sprintf(line, name, folder, text))
	}
	talk("read", o.folder, "Said to the engine")
	talk("asked", o.folder, "[MARSHAL noninteractive role turn: x]")
	talk("other", "/another/project", "Said elsewhere")
	o.write(filepath.Join(o.claude, "strange.jsonl"), fmt.Sprintf(`{"type":"user","cwd":"%s","message":{"content":""}}`+"\nno line\n", o.folder))
	o.write(filepath.Join(o.home, "codex", "sessions", "2025", "12", "02", "rollout-1.jsonl"), o.sample("codex.jsonl"))
	p := openIn(t, t.TempDir(), o.folder)
	if err := p.OwnSession("codex", "ours"); err != nil {
		t.Fatal(err)
	}
	check := func(when string, want map[[2]string]bool) {
		t.Helper()
		here, ok := p.SessionsHere()
		if !ok {
			t.Fatalf("%s: not known", when)
		}
		for s, is := range want {
			if here(s[0], s[1]) != is {
				t.Errorf("%s: %v is not %v", when, s, is)
			}
		}
	}
	all := map[[2]string]bool{
		{"claude", "read"}: true, {"claude", "asked"}: true, {"codex", "ours"}: true,
		{"claude", "other"}: false, {"claude", "strange"}: false, {"claude", "gone"}: false, {"codex", "read"}: false, {"agy", "x"}: false,
	}
	check("without an earlier Marshal", all)

	// Also those that an earlier Marshal lists, which LookForConversations leaves out.
	state := o.base(o.state("state.db"), o.sample("state.sql"))
	check("with one", all)
	if _, err := state.Exec("INSERT INTO operator_read_grants VALUES ('any', ?, 0, '')", filepath.Dir(o.claude)); err != nil {
		t.Fatal(err)
	}
	check("with a folder that the user forbade", map[[2]string]bool{{"claude", "gone"}: true, {"codex", "gone"}: false})
	state.Close()
	for _, end := range []string{"-wal", "-shm"} {
		os.Remove(o.state("state.db" + end))
	}
	o.write(o.state("state.db"), "this is no database, but it is long enough to look at")
	if _, ok := p.SessionsHere(); ok {
		t.Error("known, although nobody knows what the user forbade")
	}
}

// What a killed Marshal left among the temporary files goes when the next one enters.
func TestEnterClears(t *testing.T) {
	o := newOldPlace(t)
	in := os.Getenv("TMPDIR")
	old := time.Now().Add(-2 * time.Hour)
	for _, file := range []string{"marshal-earlier-1/copy.db", "marshal-earlier-1/copy.db-wal", "marshal-earlier-2/copy.db", "marshal-earlier-3/copy.db", "marshal-earlier-3/mine", "marshal-earlier-x/copy.db"} {
		o.write(filepath.Join(in, file), "x")
	}
	for _, folder := range []string{"marshal-earlier-1", "marshal-earlier-3", "marshal-earlier-x"} { // the second is being read
		if err := os.Chtimes(filepath.Join(in, folder), old, old); err != nil {
			t.Fatal(err)
		}
	}
	e, err := openIn(t, t.TempDir(), o.folder).Enter()
	if err != nil {
		t.Fatal(err)
	}
	defer e.Leave()
	left, _ := filepath.Glob(filepath.Join(in, "*", "*"))
	for i := range left {
		left[i], _ = filepath.Rel(in, left[i])
	}
	same(t, "left", left, []string{"marshal-earlier-2/copy.db", "marshal-earlier-3/copy.db", "marshal-earlier-3/mine", "marshal-earlier-x/copy.db"})
}
