package marshal

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/terminal"
)

// said is all that was said beside the replies, a notice in a line.
func (e *earlier) said() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	var all []string
	for _, n := range e.notes {
		all = append(all, n.text)
	}
	return strings.Join(all, "\n")
}

// oldProject is one of the published Marshal 1.0.8, with the user's settings of then.
type oldProject struct {
	t           *testing.T
	git, folder string
	preferences string // the file with the user's settings
}

// newOldProject has a finished branch that waits for a merge. It is told to nobody else, and
// everything outside the test is out of sight from here on.
func newOldProject(t *testing.T) oldProject {
	t.Helper()
	o := oldProject{t: t, git: gitHere(t), folder: t.TempDir()}
	alone(t)
	repository(t, o.git, o.folder)
	home, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	o.preferences = filepath.Join(home, "marshal", "preferences.json")
	o.write(o.preferences, `{"revision":2,"values":{"update-check":"off"},"changes":[]}`)
	o.write(filepath.Join(o.folder, ".git", "info", "exclude"), ".marshal\n")
	o.write(o.state("notify"), "off\n")
	o.write(o.state("marshal-chat-tail.json"), `{"messages":[{"role":"owner","text":"Tidy the shop"},{"role":"marshal","text":"The coffee stands beside the till."}]}`)
	return o
}

func (o oldProject) state(name string) string { return filepath.Join(o.folder, ".marshal", name) }

func (o oldProject) write(path, text string) {
	o.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		o.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		o.t.Fatal(err)
	}
}

// branch is made from main with a file of its own.
func (o oldProject) branch(name, file string) {
	o.t.Helper()
	for _, args := range [][]string{{"checkout", "-q", "-b", name, "main"}, {"add", file}, {"commit", "-q", "-m", "Make " + file}, {"checkout", "-q", "main"}} {
		if args[0] == "add" {
			o.write(filepath.Join(o.folder, file), file+"\n")
		}
		o.run(args...)
	}
}

func (o oldProject) run(args ...string) {
	o.t.Helper()
	cmd := exec.Command(o.git, args...)
	cmd.Dir = o.folder
	if out, err := cmd.CombinedOutput(); err != nil {
		o.t.Fatalf("git %v: %v %s", args, err, out)
	}
}

func openBase(o oldProject) (*sql.DB, error) { return sql.Open("sqlite", o.state("state.db")) }

// base writes the old database, with one run.
func (o oldProject) base(settings, run string) {
	o.t.Helper()
	db, err := openBase(o)
	if err != nil {
		o.t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE projects (project_id TEXT PRIMARY KEY, repository TEXT NOT NULL);
		CREATE TABLE marshal_settings (project_id TEXT PRIMARY KEY, revision INTEGER NOT NULL, data_json TEXT NOT NULL);
		CREATE TABLE marshal_runs (run_id TEXT PRIMARY KEY, project_id TEXT NOT NULL, revision INTEGER NOT NULL, data_json TEXT NOT NULL);
		CREATE TABLE execution_plans (plan_id TEXT, version INTEGER, project_id TEXT, state TEXT);
		CREATE TABLE execution_plan_active (project_id TEXT PRIMARY KEY, plan_id TEXT, version INTEGER);
		CREATE TABLE operator_read_grants (project_identity TEXT, folder TEXT, allowed INTEGER);
		CREATE TABLE memory_records_v2 (memory_id TEXT, project_id TEXT, kind TEXT, lifecycle TEXT, authority TEXT, title TEXT, body TEXT, scope TEXT, scope_id TEXT,
			source_json TEXT, superseded_by TEXT, acl_scope TEXT, ext_meta_json TEXT, valid_to TEXT, created_at TEXT);
		INSERT INTO memory_records_v2 VALUES
			('MEM-1', 'P', 'semantic', 'durable', 'operator', 'Tabs', 'Indent with tabs', 'project', 'P', '{"kind":"user"}', '', '', '{"category":"preference"}', NULL, '2026-01-01T00:00:00Z'),
			('MEM-2', 'P', 'semantic', 'durable', 'agent', 'Hours', 'The shop closes at six', 'project', 'P', '{}', '', '', '{}', NULL, '2026-01-02T00:00:00Z');
		INSERT INTO projects VALUES ('P', '/sample');`); err != nil {
		o.t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO marshal_settings VALUES ('P', 1, ?)`, settings); err != nil {
		o.t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO marshal_runs VALUES ('RUN-1', 'P', 1, ?)`, run); err != nil {
		o.t.Fatal(err)
	}
}

// opens holds what a running 1.0.8 holds. end ends it.
func (o oldProject) opens() (end func()) {
	o.t.Helper()
	lock, err := os.OpenFile(o.state("runtime-owner.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err == nil {
		err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX)
	}
	if err != nil {
		o.t.Fatal(err)
	}
	return func() { lock.Close() }
}

// files are all of the old Marshal, with their bytes, rights and times.
func (o oldProject) files() map[string]string {
	o.t.Helper()
	all := map[string]string{}
	for _, top := range []string{o.state(""), o.preferences} {
		if err := filepath.WalkDir(top, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			is, err := d.Info()
			if err == nil {
				all[path] = fmt.Sprintf("%x %v %v", sha256.Sum256(data), is.Mode(), is.ModTime())
			}
			return err
		}); err != nil {
			o.t.Fatal(err)
		}
	}
	return all
}

func (o oldProject) opened(state string) *root {
	o.t.Helper()
	return beginWith(o.t, &playedEngine{Head: engines.New(), got: make(chan engines.Message, 9), opened: make(chan engines.Order, 9), answers: make(chan string)}, o.folder, state)
}

// notice is the text and the lines of one that the page shows, and the button with where it
// leads; "" when it is not there.
func (f frame) notice(part string) (text, button string) {
	for _, n := range f.Told {
		if text = strings.Join(append([]string{n.Text}, n.Lines...), "\n"); strings.Contains(text, part) {
			if n.Look != nil {
				button = n.Look.Button + " " + n.Look.Section + "/" + n.Look.Detail
			}
			return text, button
		}
	}
	return "", ""
}

func (f frame) chosen(setting, part, option string) bool {
	for _, g := range f.Places.Settings.Groups {
		for _, s := range g.Settings {
			for _, p := range s.Parts {
				for _, o := range p.Options {
					if s.ID == setting && (part == "" || p.Title == part) && o.Name == option {
						return o.Chosen
					}
				}
			}
		}
	}
	return false
}

// A project of 1.0.8 comes over: the settings, the finished work and the tasks, the memories
// and the words of its conversations. What does not is named, all of it is told until it is
// put away, and no old file is touched.
func TestProjectOfTheOldMarshalComesOver(t *testing.T) {
	o := newOldProject(t)
	o.branch("marshal/RUN-1/hours", "hours.txt")
	o.base(`{"work_mode":"manual","AcceptanceMode":"user","GlobalCap":5,"disabled_providers":"codex"}`,
		`{"State":"dispatching","Settings":{"work_mode":"manual"},"Tasks":[{"Branch":"marshal/RUN-1/hours","State":"handed_in","Title":"Make the hours","ResultCommit":"c1"},`+
			`{"PlanTaskID":"d","State":"queued","Title":"Wash the car","Instructions":"Use soap"}]}`)
	o.write(o.state("worktrees/TASK-1/hours.txt"), "hours.txt\n")
	before, state := o.files(), t.TempDir()
	r := o.opened(state)
	p, f := startPage(t, r)
	if whole := func(f frame) bool { return len(f.Told) == 4 && len(f.Places.Memory.Waiting) == 1 }; !whole(f) {
		f = p.until("the four notices and the memory", whole)
	}

	text, button := f.notice("your settings of the earlier Marshal")
	for _, part := range []string{"Look for a newer Marshal (No)", "Call me when I look elsewhere (No)", "Engines Marshal may use (Codex: Off)", "in place of 5",
		"no counterpart here, so they were not taken over: who accepts finished work"} {
		if !strings.Contains(text, part) {
			t.Errorf("the settings do not tell %q: %s", part, text)
		}
	}
	if button != "Open Settings settings/" {
		t.Errorf("the button is %q", button)
	}
	if !f.chosen("updates", "", "No") || !f.chosen("notices", "", "No") || !f.chosen("engines", "Codex", "Off") {
		t.Errorf("not taken over: %+v", f.Places.Settings)
	}
	if r.needsOfInstall().LookForUpdates() {
		t.Error("it would look for updates")
	}

	if text, button = f.notice("Finished work of the older Marshal"); !strings.Contains(text, "“Make the hours”") || button != "Look at it tasks/branches" {
		t.Errorf("the finished work: %q %q", text, button)
	}
	if list := p.get("/api/places/work?what=branches"); !strings.Contains(list, "marshal/RUN-1/hours") {
		t.Errorf("the button leads to nothing: %s", list)
	}
	if tasks, err := r.work.Tasks(); err != nil || len(tasks) != 1 || tasks[0].Title != "Wash the car" {
		t.Errorf("not the planned task: %+v %v", tasks, err)
	}
	if text, _ := f.notice("One task that was planned"); text == "" {
		t.Errorf("the task is not told: %+v", f.Told)
	}

	// The terminal has the same, with the way to the one branch, and what the branch changes.
	var card terminal.Said
	window := r.needsOfTerminal(nil)
	says := window.Says(t.Context())
	for range 4 {
		if one := next(t, says); one.Opens == terminal.SaidBranch {
			card = one
		} else if one.Opens == terminal.SaidSettings && !strings.Contains(one.More, "\n") {
			t.Errorf("no list: %+v", one)
		}
	}
	if card.Which != "marshal/RUN-1/hours" {
		t.Errorf("not the card of the branch: %+v", card)
	}
	if d, err := window.Work.BranchChanges(t.Context(), card.Which); err != nil || len(d.Files) != 1 || d.Files[0].Path != "hours.txt" {
		t.Errorf("not what the branch changes: %+v %v", d, err)
	}

	if left, err := window.Work.Leftovers(t.Context()); err != nil || len(left) != 1 || !left[0].Older {
		t.Errorf("not the old work folder: %+v %v", left, err)
	}

	found := p.post("/api/conversation", map[string]any{"conversation": f.Conversation.ID, "action": "sessions", "text": "COFFEE", "request": "find"})
	if len(found.Sessions) != 1 || !found.Sessions[0].ReadOnly || !strings.Contains(found.Sessions[0].Excerpt, "coffee stands beside") {
		t.Errorf("not found: %+v", found.Sessions)
	}
	if rows, err := window.Conversations(t.Context(), "coffee"); err != nil || len(rows) != 1 || rows[0].Note != "earlier version" {
		t.Errorf("not found in the terminal: %+v %v", rows, err)
	}

	if text, button = f.notice("The memories of an older Marshal"); !strings.Contains(text, "1 waiting") || button != "Open Memory memory/" {
		t.Errorf("the memories: %q %q", text, button)
	}
	one := f.Places.Memory.Waiting[0]
	p.do("memory", "choose", map[string]any{"id": one.ID, "choice": one.Choices[0].ID})
	p.until("the memories are not told any more", func(f frame) bool { text, _ := f.notice("The memories"); return text == "" && len(f.Told) == 3 })
	if lines, err := r.opened.LastLines(50); err != nil || slices.ContainsFunc(lines, func(l project.Line) bool {
		return strings.Contains(l.Text, "Codex: Off") || strings.Contains(l.Text, "Make the hours")
	}) {
		t.Errorf("a report would tell it: %+v %v", lines, err)
	}
	r.close()

	r = o.opened(state)
	if again := r.before.said(); strings.Contains(again, "The memories") || strings.Count(again, "\n") != 2 {
		t.Errorf("not the three that nobody has put away: %q", again)
	}
	r.close()
	if after := o.files(); !maps.Equal(after, before) {
		t.Errorf("the old files are not as they were:\n%v\n%v", before, after)
	}
}

// While the old Marshal has the folder open, its Auto run is told as left alone, never as
// closed, and nothing leads to its work. That comes when it ends, and goes while it is open
// again.
func TestOldAutoRunWhileTheOldMarshalRuns(t *testing.T) {
	o := newOldProject(t)
	o.branch("marshal/RUN-1/prices", "prices.txt")
	o.base(`{"work_mode":"auto"}`, `{"State":"reviewing","Settings":{"work_mode":"auto"},"Tasks":[{"Branch":"marshal/RUN-1/prices","State":"merged"}]}`)
	end := o.opens()
	before := o.files()
	r := o.opened(t.TempDir())
	defer r.close()
	p := visit(t, r)
	const open, leads = "An older Marshal has this folder open too.", "Look at it tasks/branches"
	check := func(f frame, held bool) {
		t.Helper()
		all, _ := json.Marshal([]any{f.Told, f.Notices})
		if strings.Contains(string(all), "closed") {
			t.Errorf("something is said to be closed: %s", all)
		}
		if strings.Contains(string(all), "left alone here") != held || strings.Contains(string(all), leads[:len("Look at it")]) == held {
			t.Errorf("the old one runs: %v, and the page says %s", held, all)
		}
	}
	is := func(f frame, held bool) bool {
		text, _ := f.notice(open)
		_, button := f.notice("The work of the unfinished Auto run")
		return (text != "") == held && (button == leads) != held
	}
	f := p.until("the old one is open", func(f frame) bool { return is(f, true) && len(f.Told) == 5 })
	run := func(f frame) string { text, _ := f.notice("An Auto run of the older Marshal"); return text }
	check(f, true)
	if text, _ := f.notice("Auto is locked"); text == "" {
		t.Errorf("the mode is not told: %+v", f.Told)
	}
	end()
	f = p.until("it has ended", func(f frame) bool { return is(f, false) && strings.Contains(run(f), "not continued here") })
	check(f, false)
	if !strings.Contains(run(f), "Its work is kept.") || strings.Contains(run(f), "marshal/RUN-1/") {
		t.Errorf("not the run: %q", run(f))
	}

	end = o.opens() // as one that is started later
	f = p.until("it is open again", func(f frame) bool { return is(f, true) })
	if _, button := f.notice("The work of the unfinished Auto run"); button != "" {
		t.Errorf("it still leads to %q", button)
	}
	end()
	f = p.until("it has ended again", func(f frame) bool { return is(f, false) })
	if run(f) == "" {
		t.Error("the run is not told any more")
	}
	if after := o.files(); !maps.Equal(after, before) {
		t.Errorf("the old files are not as they were:\n%v\n%v", before, after)
	}
}

// What the old Marshal merges and finishes while it is open again is not told any more, and
// what is left still is.
func TestOldMarshalMergesInBetween(t *testing.T) {
	o := newOldProject(t)
	for _, name := range []string{"a", "b", "c"} {
		o.branch("marshal/RUN-1/"+name, name+".txt")
	}
	o.base(`{"work_mode":"auto"}`, `{"State":"reviewing","Settings":{"work_mode":"auto"},"Tasks":[{"Branch":"marshal/RUN-1/a"}]}`)
	r := o.opened(t.TempDir())
	defer r.close()
	between := func(sql string, branches ...string) {
		t.Helper()
		for _, b := range branches {
			o.run("merge", "-q", "--no-edit", b)
		}
		db, err := openBase(o)
		if err == nil {
			_, err = db.Exec(sql)
			db.Close()
		}
		if err != nil {
			t.Fatal(err)
		}
		r.lookAgain(true)
	}
	p := visit(t, r)
	leads := func(f frame) (string, string) { return f.notice("Make ") }
	f := p.until("all three", func(f frame) bool { text, _ := leads(f); return strings.Count(text, "Make ") >= 3 })
	if text, _ := f.notice("An Auto run of the older Marshal"); text == "" {
		t.Fatalf("the run is not told: %+v", f.Told)
	}
	between("SELECT 1", "marshal/RUN-1/a", "marshal/RUN-1/b")
	f = p.until("only one", func(f frame) bool { text, _ := leads(f); return strings.Count(text, "Make ") == 1 })
	if text, button := leads(f); text != workIsLeft+"\nMake c.txt" || button != "Look at it tasks/branches" {
		t.Errorf("not what is left: %q %q", text, button)
	}
	between(`UPDATE marshal_runs SET data_json = '{"State":"closed","Settings":{"work_mode":"auto"},"Tasks":[]}'`, "marshal/RUN-1/c")
	p.until("nothing", func(f frame) bool {
		text, _ := leads(f)
		run, _ := f.notice("An Auto run of the older Marshal")
		return text == "" && run == ""
	})
}

// Nobody looks for updates before it is known whether the user had said no, and closing does
// not wait for that.
func TestLookForUpdatesWaitsForTheOldChoice(t *testing.T) {
	r, _ := begin(t, t.TempDir(), t.TempDir())
	defer r.close()
	starting := &root{heads: r.heads, place: r.place, opened: r.opened, before: earlier{over: make(chan struct{})}}
	starting.life, starting.end = context.WithCancel(t.Context())
	look, answer := starting.needsOfInstall().LookForUpdates, make(chan bool, 1)
	go func() { answer <- look() }()
	select {
	case <-answer:
		t.Fatal("it did not wait")
	case <-time.After(50 * time.Millisecond):
	}
	close(starting.before.over)
	if !next(t, answer) {
		t.Error("nobody chose no")
	}
	starting.before.over = make(chan struct{})
	starting.end()
	if look() {
		t.Error("it looks while it closes")
	}
}
