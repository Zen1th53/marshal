package project

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

// oldPlace is a folder with an old state, and a home of its own, so that no
// real history is ever read.
type oldPlace struct {
	t                    *testing.T
	folder, claude, home string
}

func newOldPlace(t *testing.T) oldPlace {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, "claude"))
	t.Setenv("CODEX_HOME", filepath.Join(home, "codex"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, "data"))
	t.Setenv("MARSHAL_OPENCODE_DB", "")
	t.Setenv("TMPDIR", t.TempDir())
	folder, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	name := regexp.MustCompile(`[^a-zA-Z0-9]`).ReplaceAllString(folder, "-")
	return oldPlace{t, folder, filepath.Join(home, "claude", "projects", name), home}
}

func (o oldPlace) write(path, text string) {
	o.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		o.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.ReplaceAll(text, "{{ROOT}}", o.folder)), 0o600); err != nil {
		o.t.Fatal(err)
	}
}

func (o oldPlace) sample(name string) string {
	o.t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "earlier", name))
	if err != nil {
		o.t.Fatal(err)
	}
	return string(data)
}

// base makes a SQLite file and returns it still open, as a running Marshal has it.
func (o oldPlace) base(path, text string) *sql.DB {
	o.t.Helper()
	o.write(path, "")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		o.t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	o.t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(text); err != nil {
		o.t.Fatal(err)
	}
	return db
}

func (o oldPlace) state(name string) string { return filepath.Join(o.folder, ".marshal", name) }

// files is every file with its content, time and mode.
func (o oldPlace) files() map[string]string {
	o.t.Helper()
	all := map[string]string{}
	for _, root := range []string{o.folder, o.home} {
		err := filepath.WalkDir(root, func(path string, e fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			info, err := e.Info()
			if err != nil {
				return err
			}
			all[path] = fmt.Sprint(info.Mode(), info.ModTime())
			if !e.IsDir() {
				data, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				sum := sha256.Sum256(data)
				all[path] += hex.EncodeToString(sum[:])
			}
			return nil
		})
		if err != nil {
			o.t.Fatal(err)
		}
	}
	return all
}

func said(turns []EarlierTurn) []string {
	var all []string
	for _, t := range turns {
		all = append(all, t.Speaker+": "+t.Text)
	}
	return all
}

func same(t *testing.T, what string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s:\n got %q\nwant %q", what, got, want)
	}
}

// bytesOf writes a protobuf field that holds bytes.
func bytesOf(number int, data string) string {
	key := number<<3 | 2
	if key > 127 {
		return string([]byte{byte(key&127 | 128), byte(key >> 7), byte(len(data))}) + data
	}
	return string([]byte{byte(key), byte(len(data))}) + data
}

func TestEarlier(t *testing.T) {
	for _, running := range []bool{false, true} {
		t.Run(fmt.Sprintf("running=%v", running), func(t *testing.T) {
			o := newOldPlace(t)
			state := o.base(o.state("state.db"), o.sample("state.sql"))
			journal := o.base(o.state("host-journal.db"), o.sample("journal.sql"))

			o.write(filepath.Join(o.claude, "s-1.jsonl"), o.sample("claude.jsonl"))
			line := `{"type":"user","sessionId":"%s","cwd":"%s","timestamp":"2026-01-01T00:00:10Z","message":{"content":"%s"}}` + "\n"
			o.write(filepath.Join(o.claude, "in-both.jsonl"), fmt.Sprintf(line, "in-both", o.folder, "What is in the box?"))
			o.write(filepath.Join(o.claude, "asked.jsonl"), fmt.Sprintf(line, "asked", o.folder, "[MARSHAL noninteractive role turn: x]"))
			o.write(filepath.Join(o.claude, "other.jsonl"), fmt.Sprintf(line, "other", "/another/project", "Not here"))
			o.write(filepath.Join(o.claude, "new.jsonl"), strings.Replace(fmt.Sprintf(line, "new", o.folder, "Said to the new one"), "2026-01-01", "2099-01-01", 1))
			o.write(filepath.Join(o.home, "codex", "sessions", "2025", "12", "02", "rollout-1.jsonl"), o.sample("codex.jsonl"))

			agy := filepath.Join(o.home, ".gemini", "antigravity-cli")
			list := o.base(filepath.Join(agy, "conversation_summaries.db"), `CREATE TABLE conversation_summaries (conversation_id TEXT PRIMARY KEY, workspace_uris TEXT)`)
			steps := o.base(filepath.Join(agy, "conversations", "a-1.db"), `CREATE TABLE steps (idx INTEGER NOT NULL, step_type INTEGER NOT NULL, metadata BLOB, step_payload BLOB)`)
			if _, err := list.Exec("INSERT INTO conversation_summaries VALUES ('a-1', ?)", `["file://`+o.folder+`"]`); err != nil {
				t.Fatal(err)
			}
			at := bytesOf(1, "\x08\x80\x92\xb8\xc3\x06")
			if _, err := steps.Exec("INSERT INTO steps VALUES (1, 15, ?, ?), (0, 14, ?, ?), (2, 9, ?, ?)",
				[]byte(at), []byte(bytesOf(20, bytesOf(1, "It rains.")+bytesOf(3, "private"))),
				[]byte(at), []byte(bytesOf(19, bytesOf(2, "How is the weather?"))), nil, nil); err != nil {
				t.Fatal(err)
			}
			open := o.base(filepath.Join(o.home, "data", "opencode", "opencode.db"), `
				CREATE TABLE session (id TEXT, parent_id TEXT, directory TEXT, time_updated INTEGER);
				CREATE TABLE message (id TEXT, session_id TEXT, time_created INTEGER, data TEXT);
				CREATE TABLE part (id TEXT, message_id TEXT, time_created INTEGER, data TEXT);
				INSERT INTO message VALUES ('m1', 'o-1', 1764700000000, '{"role":"user"}'), ('m2', 'o-1', 1764700001000, '{"role":"assistant"}'), ('m3', 'o-2', 1764700002000, '{"role":"user"}');
				INSERT INTO part VALUES ('p1', 'm1', 1, '{"type":"text","text":"Sort the shelf"}'), ('p2', 'm2', 2, '{"type":"reasoning","text":"private"}'),
					('p3', 'm2', 3, '{"type":"text","text":"Sorted."}'), ('p4', 'm3', 4, '{"type":"text","text":"For a helper"}')`)
			if _, err := open.Exec("INSERT INTO session VALUES ('o-1', NULL, ?1, 1764700003000), ('o-2', 'o-1', ?1, 1764700003000), ('o-3', NULL, '/another', 1)", o.folder); err != nil {
				t.Fatal(err)
			}
			if !running {
				for _, db := range []*sql.DB{state, journal, list, steps, open} {
					db.Close()
				}
			} else if info, err := os.Stat(o.state("state.db-wal")); err != nil || info.Size() == 0 {
				t.Fatal("the sample has nothing in its log", err)
			}

			before := o.files()
			p := openIn(t, t.TempDir(), o.folder)
			e := p.Earlier()
			if !e.Found || e.Mode != "auto" {
				t.Errorf("found %v, mode %q", e.Found, e.Mode)
			}
			same(t, "unfinished", e.Unfinished, []EarlierRun{
				{"run-old", []string{"marshal-extreme/run-old/a", "marshal-extreme/run-old/integration"}, "", "", false},
				{"run-draft", []string{"marshal/run-draft/integration"}, "", "", false},
				{"run-open", []string{"marshal/run-open/r2/a", "marshal/run-open/r2/b", "marshal/run-open/r2/integration"}, "Make a shop", "marshal/run-open/r2/integration", false},
			})
			same(t, "waiting", e.Waiting, []EarlierTask{{"Sweep the floor", "marshal/run-manual/a", "c1"}, {"c", "marshal/run-manual/c", "c3"}})
			same(t, "planned", e.Planned, []EarlierPlanned{
				{"run-manual/d", "Wash the car", "Use soap", "It shines\nIt is dry", []string{"run-manual/c"}, []string{"car.txt"}},
				{"run-later/l", "Mend the gate", "", "", nil, nil},
				{"run-draft/x", "Buy milk", "", "milk", nil, nil},
			})
			texts := map[string][]string{}
			for _, c := range e.Conversations {
				turns, err := p.EarlierTurns(c.ID)
				if err != nil || c.Time.IsZero() || turns[0].Time.IsZero() {
					t.Errorf("%+v: %v, %v", c, turns, err)
				}
				texts[c.Title] = said(turns)
			}
			same(t, "conversations", texts, map[string][]string{
				"My name for it":        {"user: What is in the box?", "assistant: A red ball.", "assistant: And a kite."},
				"Paint the fence green": {"user: Paint the\nfence green", "assistant: The fence is green."},
				"Count the stars":       {"user: Count the stars", "assistant: There are seven."},
				"How is the weather?":   {"user: How is the weather?", "assistant: It rains."},
				"Sort the shelf":        {"user: Sort the shelf", "assistant: Sorted."},
			})
			for range 2 { // the second time from what was kept
				hits := map[string]string{}
				for _, f := range p.FindEarlier(t.Context(), "  the FENCE is ") {
					hits[f.Title] = f.Excerpt
				}
				same(t, "found in words", hits, map[string]string{"Paint the fence green": "The fence is green."})
				for _, word := range []string{"kite", "SEVEN", "rains", "sorted", "my name"} { // one of each engine, and a title
					if f := p.FindEarlier(t.Context(), word); len(f) != 1 || (f[0].Excerpt == "") != (word == "my name") {
						t.Errorf("%q: %+v", word, f)
					}
				}
			}
			if f := append(p.FindEarlier(t.Context(), "private"), p.FindEarlier(t.Context(), " ")...); len(f) != 0 {
				t.Errorf("found %+v", f)
			}
			p.Earlier() // tells nothing twice
			lines, err := p.LastLines(10)
			if err != nil || len(lines) != 3 { // the broken run, the broken entry, the broken line
				t.Errorf("journal: %+v, %v", lines, err)
			}
			same(t, "files", o.files(), before)
			if left, _ := os.ReadDir(os.Getenv("TMPDIR")); len(left) != 0 {
				t.Errorf("copies left behind: %v", left)
			}
			for _, id := range []string{"claude/other", "claude/new", "opencode/o-3", "opencode/", "no", ""} {
				if turns, err := p.EarlierTurns(id); err == nil {
					t.Errorf("%q was read: %v", id, turns)
				}
			}

			if !running {
				return
			}
			if _, err := state.Exec("INSERT INTO operator_read_grants VALUES ('any', ?, 0, '')", filepath.Dir(o.claude)); err != nil {
				t.Fatal(err)
			}
			if _, err := p.EarlierTurns("claude/s-1"); err == nil {
				t.Error("a forbidden history was read")
			}
		})
	}
}

func TestEarlierDamagedOrNothing(t *testing.T) {
	o := newOldPlace(t)
	o.write(filepath.Join(o.claude, "s-1.jsonl"), o.sample("claude.jsonl"))
	p := openIn(t, t.TempDir(), o.folder)
	if e := p.Earlier(); !reflect.DeepEqual(e, Earlier{}) {
		t.Errorf("never used, and yet %+v", e)
	}

	o.write(o.state("state.db"), "this is no database, but it is long enough to look at")
	o.write(o.state("marshal-chat-tail.json"), `{"messages":[{"role":"owner","text":"One more thing"},{"role":"marshal","text":"Yes?"}]}`)
	p = openIn(t, t.TempDir(), o.folder)
	e := p.Earlier()
	if !e.Found || e.Mode != "" || len(e.Conversations) != 1 {
		t.Fatalf("%+v", e)
	}
	turns, err := p.EarlierTurns(e.Conversations[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	same(t, "last messages", said(turns), []string{"user: One more thing", "assistant: Yes?"})
	if lines, err := p.LastLines(10); err != nil || len(lines) != 2 {
		t.Errorf("journal: %+v, %v", lines, err)
	}
}
