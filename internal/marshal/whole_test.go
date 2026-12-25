package marshal

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/terminal"
	"github.com/Zen1th53/marshal/internal/web"
)

func (p *page) say(f frame, text string) {
	p.t.Helper()
	p.act(f, "say", map[string]any{"action": "say", "text": text})
}

// ended is a conversation with so many turns, the last of which is complete.
func ended(turns int) func(frame) bool {
	return func(f frame) bool {
		return len(f.Thread.Turns) == turns && f.Thread.Turns[turns-1].State == "complete"
	}
}

// next does not wait for ever.
func next[A any](t *testing.T, from <-chan A) A {
	t.Helper()
	select {
	case a := <-from:
		return a
	case <-time.After(10 * time.Second):
		t.Fatal("it never came")
		panic("not reached")
	}
}

// option is the ID of an option on the Settings page.
func (f frame) option(t *testing.T, setting, name string) string {
	t.Helper()
	id := f.find(setting, name)
	if id == "" {
		t.Fatalf("Settings has no %q under %q", name, setting)
	}
	return id
}

func (f frame) has(setting, name string) bool { return f.find(setting, name) != "" }

func (f frame) find(setting, name string) string {
	for _, g := range f.Places.Settings.Groups {
		for _, s := range g.Settings {
			for _, part := range s.Parts {
				for _, o := range part.Options {
					if s.ID == setting && o.Name == name {
						return o.ID
					}
				}
			}
		}
	}
	return ""
}

func startPage(t *testing.T, r *root) (*page, frame) {
	t.Helper()
	p := visit(t, r)
	return p, p.until("the engines and the settings", func(f frame) bool {
		return f.Conversation.Facts.Model.Current == "opus" && len(f.Places.Settings.Groups) > 0
	})
}

// Settings has its controls. The permission mode chosen there is for new conversations,
// and the functions and the map begin in it too.
func TestStartModeIsForAll(t *testing.T) {
	folder := t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, "main.go"), []byte("package main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r, engine := begin(t, folder, t.TempDir())
	defer r.close()
	p, f := startPage(t, r)
	var controls []string
	for _, g := range f.Places.Settings.Groups {
		for _, s := range g.Settings {
			controls = append(controls, s.ID)
		}
	}
	if len(controls) != 21 || !slices.Contains(controls, "permissions") {
		t.Fatalf("not the controls: %q", controls)
	}
	p.do("settings", "set", map[string]any{"id": "permissions", "option": f.option(t, "permissions", "Edits")})
	p.say(f, "Begin")
	f = p.until("the reply", ended(1))
	if o := next(t, engine.opened); o.Mode != "edits" || o.Engine != "claude" {
		t.Fatalf("not the mode of the settings: %+v", o)
	}
	planned := r.needsOfTerminal(nil).Work.Plan(t.Context(), "Make a button", nil, terminal.Choice{})
	for last := range planned {
		if last.Kind == 0 || last.Job == "" {
			t.Fatalf("not an event of a job: %+v", last)
		}
	}
	if o := next(t, engine.opened); o.Mode != "edits" || o.Engine != "claude" {
		t.Fatalf("not a plan's engine in the mode of the settings: %+v", o)
	}
	// The one chosen with an order counts before it, from either window.
	for range r.needsOfTerminal(nil).Work.Plan(t.Context(), "Make a button", nil, terminal.Choice{EngineID: "claude", Permission: "asks"}) {
	}
	if o := next(t, engine.opened); o.Mode != "asks" {
		t.Fatalf("not the mode of the order in the terminal: %+v", o)
	}
	p.do("work", "plan", map[string]any{"text": "Make a button", "engine": "claude", "mode": "asks"})
	if o := next(t, engine.opened); o.Mode != "asks" {
		t.Fatalf("not the mode of the order on the page: %+v", o)
	}
	p.do("map", "create", map[string]any{"words": "Three parts"})
	if o := next(t, engine.opened); o.Mode != "edits" || o.Folder != r.opened.Folder {
		t.Fatalf("not the map's engine in the mode of the settings: %+v", o)
	} else if o.Engine != "claude" || o.Model != "opus" { // Settings names no model
		t.Fatalf("not the engine and the model of the last message: %+v", o)
	}
	p.do("map", "stop", map[string]any{})

	var names []string
	for _, one := range f.Places.Work.Functions {
		names = append(names, one.Name)
	}
	if !slices.Equal(names, []string{"Plan", "Build", "Review", "Deliver"}) {
		t.Fatalf("not the functions: %q", names)
	}
}

// A No is an answer: more of the reply follows, it ends well, and it is kept so.
func TestNoGoesOnAndIsKept(t *testing.T) {
	folder, state := t.TempDir(), t.TempDir()
	r, _ := begin(t, folder, state)
	p, f := startPage(t, r)
	p.say(f, "Please ask")
	f = p.until("the question", func(f frame) bool { return f.Decision != nil })
	no := f.Decision.Choices[1]
	p.act(f, "choice:"+no.ID+"/"+no.Value, map[string]any{"action": "decide", "choice": no.ID, "value": no.Value})
	f = p.until("the end of the reply and its lines in the journal", func(f frame) bool { return ended(1)(f) && len(f.Activity) == 2 })
	if said(f) != "You chose n.All done." {
		t.Fatalf("nothing followed the No: %+v", f.Thread)
	}
	if f.Activity[1].Text != "A turn with Claude Code started." || !strings.HasPrefix(f.Activity[0].Text, "The turn finished after ") {
		t.Fatalf("not the lines of this turn: %+v", f.Activity)
	}
	r.close()

	r, _ = begin(t, folder, state)
	defer r.close()
	all, err := r.conversations()
	if err != nil || len(all) != 1 {
		t.Fatalf("not kept: %+v %v", all, err)
	}
	turns, err := r.turns(all[0].ID)
	if err != nil || len(turns) != 1 || turns[0].State != "finished" || turns[0].Failure != "" || turns[0].Facts.ContextUsed != 250 {
		t.Fatalf("not kept as finished: %+v %v", turns, err)
	}
}

// What the engine proposes waits on the page, is kept with one press, and is what
// the engine of the next new conversation is told.
func TestMemoryIsKeptAndTold(t *testing.T) {
	folder, state := t.TempDir(), t.TempDir()
	t.Setenv(stateVariable, state) // the played engine starts the tool server in this process
	r, engine := begin(t, folder, state)
	defer r.close()
	p, f := startPage(t, r)
	p.say(f, "Please remember")
	f = p.until("the proposal", func(f frame) bool { return complete(f) && len(f.Places.Memory.Waiting) == 1 })
	if m := next(t, engine.got); strings.Contains(m.Text, "Deploy on Mondays") {
		t.Fatalf("told too early: %s", m.Text)
	}
	one := f.Places.Memory.Waiting[0]
	if one.Title != "Deploy on Mondays" || one.Conversation == "" || len(one.Choices) != 2 {
		t.Fatalf("not the proposal: %+v", one)
	}
	p.do("memory", "choose", map[string]any{"id": one.ID, "choice": one.Choices[0].ID})
	p.conversation(f, "new", "")
	f = p.until("an empty conversation", func(f frame) bool { return len(f.Thread.Turns) == 0 && len(f.Places.Memory.Waiting) == 0 })
	p.say(f, "When do we deploy?")
	p.until("the reply", ended(1))
	if m := next(t, engine.got); !strings.Contains(m.Text, "Deploy on Mondays") || !strings.HasSuffix(m.Text, "When do we deploy?") {
		t.Fatalf("the new conversation does not know it: %s", m.Text)
	}
}

// leftInAuto is a project that an earlier Marshal left in Auto, with a run that did not end.
func leftInAuto(t *testing.T) (folder string) {
	t.Helper()
	folder = t.TempDir()
	old := filepath.Join(folder, ".marshal")
	if err := os.Mkdir(old, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(old, "marshal-chat-tail.json"),
		[]byte(`{"messages":[{"role":"owner","text":"One more thing"},{"role":"marshal","text":"Yes?"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(old, "state.db")) // the project branch brings the driver
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE projects (project_id TEXT PRIMARY KEY, repository TEXT NOT NULL);
		CREATE TABLE marshal_settings (project_id TEXT PRIMARY KEY, revision INTEGER NOT NULL, data_json TEXT NOT NULL);
		CREATE TABLE marshal_runs (run_id TEXT PRIMARY KEY, project_id TEXT NOT NULL, revision INTEGER NOT NULL, data_json TEXT NOT NULL);
		CREATE TABLE execution_plans (plan_id TEXT, version INTEGER, project_id TEXT, state TEXT);
		CREATE TABLE execution_plan_active (project_id TEXT PRIMARY KEY, plan_id TEXT, version INTEGER);
		CREATE TABLE operator_read_grants (project_identity TEXT, folder TEXT, allowed INTEGER);
		INSERT INTO projects VALUES ('P', '/sample');
		INSERT INTO marshal_settings VALUES ('P', 1, '{"work_mode":"auto"}');
		INSERT INTO marshal_runs VALUES ('run-1', 'P', 1, '{"State":"reviewing","Settings":{"work_mode":"auto"},"Tasks":[{"Branch":"marshal/run-1/a"}]}');`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	return folder
}

// An earlier Marshal's conversation is in both lists, can be read, and goes on as
// a new one whose engine knows it, also after a restart. What became of its Auto run
// is told in both windows.
func TestEarlierConversationGoesOn(t *testing.T) {
	folder := leftInAuto(t)
	state := t.TempDir()
	r, engine := begin(t, folder, state)
	defer func() { r.close() }()
	p := visit(t, r)
	f := p.until("the notices and the engines", func(f frame) bool {
		return len(f.Told) == 2 && f.Conversation.Facts.Model.Current == "opus"
	})
	notes := strings.Join(f.told(), "\n")
	if !strings.Contains(notes, "Manual") || !strings.Contains(notes, "Its work is kept.") {
		t.Fatalf("not told: %q", notes)
	}
	says := r.needsOfTerminal(nil).Says(t.Context())
	for range 2 {
		if other := next(t, says); !strings.Contains(notes, other.Text) || other.Text == "" {
			t.Fatalf("not told in the terminal window: %+v", other)
		}
	}
	list := p.conversation(f, "sessions", "")
	if len(list.Sessions) != 1 || list.Sessions[0].Note != "earlier version" || !list.Sessions[0].ReadOnly {
		t.Fatalf("not in the list: %+v", list)
	}
	p.conversation(f, "resume", list.Sessions[0].ID)
	f = p.until("the old turn", complete)
	if f.Thread.Turns[0].Prompt != "One more thing" || said(f) != "Yes?" {
		t.Fatalf("not the old turn: %+v", f.Thread)
	}
	p.say(f, "Rename the file")
	f = p.until("the reply", ended(2))
	m := next(t, engine.got)
	for _, part := range []string{"One more thing", "Yes?", "Rename the file"} {
		at := strings.Index(m.Text, part)
		if at < 0 {
			t.Fatalf("the engine does not know %q: %s", part, m.Text)
		}
		m.Text = m.Text[at:]
	}

	rows, err := r.needsOfTerminal(nil).Conversations(t.Context(), "")
	if err != nil || len(rows) != 2 || rows[0].Title != "Rename the file" || rows[0].Note != "" || rows[1].Note != "earlier version" {
		t.Fatalf("not the list of the terminal: %+v %v", rows, err)
	}
	var last terminal.Event
	for e := range r.needsOfTerminal(nil).Send(t.Context(), terminal.Message{Text: "And now?", Conversation: rows[1].ID}) {
		last = e
	}
	if last.Kind != terminal.Finished || last.Conversation == rows[1].ID {
		t.Fatalf("not a new conversation: %+v", last)
	}
	if r.rename(rows[1].ID, "x") == nil || r.delete(rows[1].ID) == nil {
		t.Fatal("an earlier conversation was changed")
	}

	r.close()
	r, _ = begin(t, folder, state)
	<-r.before.over
	if again := strings.Split(r.before.said(), "\n"); len(again) != 2 || !strings.Contains(notes, again[0]) || !strings.Contains(notes, again[1]) {
		t.Fatalf("not told again, though nobody has put it away: %q", again)
	}
	past, err := r.needsOfTerminal(nil).OpenConversation(t.Context(), last.Conversation)
	if err != nil || len(past) != 4 || past[0].Text != "One more thing" || past[1].Pieces[0].Text != "Yes?" || past[2].Text != "And now?" {
		t.Fatalf("the old turns are not in the new conversation: %+v %v", past, err)
	}
}

// The sections that need no engine answer in both windows.
func TestSectionsAnswer(t *testing.T) {
	folder := t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, "main.go"), []byte("package main\n\nfunc Deploy() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r, _ := begin(t, folder, t.TempDir())
	defer r.close()
	ctx := t.Context()
	w, c := r.needsOfWeb(), r.needsOfTerminal(nil)

	if _, err := w.Map.Show(web.MapLook{}); !errors.Is(err, web.ErrNoMap) || w.Map.Indexed() {
		t.Fatalf("there is no map and no index: %v", err)
	}
	var line web.IndexLine
	for line = range w.Map.Index(ctx) {
	}
	found, err := w.Map.Find(ctx, "Deploy", 0)
	if !line.Finished || !w.Map.Indexed() || err != nil || len(found.Places) != 1 || found.Places[0].File != "main.go" || found.Places[0].From != 3 {
		t.Fatalf("not found: %+v %+v %v", line, found, err)
	}

	tasks, err := c.Work.Tasks()
	if err != nil || len(tasks) != 0 {
		t.Fatalf("tasks from nowhere: %+v %v", tasks, err)
	}
	if functions := c.Work.Functions(ctx); len(functions) != 4 || !functions[0].Ready || functions[1].Ready || functions[1].Why == "" {
		t.Fatalf("not the functions: %+v", functions)
	}
	if runs, err := w.Work.Runs(); err != nil || len(runs) != 0 {
		t.Fatalf("runs from nowhere: %+v %v", runs, err)
	}

	groups, err := c.Settings.List(ctx)
	kinds := map[terminal.SettingKind]int{}
	for _, g := range groups {
		for _, s := range g.Settings {
			kinds[s.Kind]++
		}
	}
	if err != nil || kinds[terminal.SettingChoice]+kinds[terminal.SettingOnOff]+kinds[terminal.SettingItems] != 21 {
		t.Fatalf("not the controls: %v %v", kinds, err)
	}
	webLooks, looks := w.Settings.Look(ctx), c.Settings.Look(ctx)
	if one := <-looks; one.Appearance != "system" || len(one.StatusLine) == 0 {
		t.Fatalf("not the present look: %+v", one)
	}
	<-webLooks
	if err := c.Settings.Set(ctx, "appearance", "dark"); err != nil {
		t.Fatal(err)
	}
	if a, b := <-webLooks, <-looks; a.Appearance != "dark" || b.Appearance != "dark" {
		t.Fatalf("a change does not reach both windows: %+v %+v", a, b)
	}
	if err := w.Settings.Reset(""); err != nil {
		t.Fatal(err)
	}
	if one := <-looks; one.Appearance != "system" {
		t.Fatalf("not back to the default: %+v", one)
	}

	if err := w.Memory.Propose("Tabs", "Use tabs.", web.MemoryPreference); err != nil {
		t.Fatal(err)
	}
	waiting, err := c.Memory.Waiting()
	if err != nil || len(waiting) != 1 || c.Memory.ChooseSeen(waiting[0].ID, waiting[0].Choices[0].ID, waiting[0].Changed) != nil {
		t.Fatalf("not kept in the other window: %+v %v", waiting, err)
	}
	if kept, err := w.Memory.Search("tabs"); err != nil || len(kept) != 1 || kept[0].By != "user" {
		t.Fatalf("not found: %+v %v", kept, err)
	}

	if err := w.Memory.Propose("Spaces", "Use spaces.", web.MemoryPreference); err != nil {
		t.Fatal(err)
	}
	if waiting, err = c.Memory.Waiting(); err != nil || len(waiting) != 1 || c.Memory.ChooseSeen(waiting[0].ID, waiting[0].Choices[1].ID, waiting[0].Changed) != nil {
		t.Fatalf("not dropped: %+v %v", waiting, err)
	}
	var texts []string
	lines, err := w.Logs.LastLines(20)
	for _, l := range lines {
		texts = append(texts, l.Text)
	}
	if want := []string{"Index started.", "Index finished.", "The memory “Tabs” was kept.", "The memory “Spaces” was dropped."}; err != nil || !slices.Equal(texts, want) {
		t.Fatalf("not in the journal: %q %v", texts, err)
	}
	if r.needsOfInstall().ReportAddress != "" {
		t.Fatal("a trial build would send reports")
	}

	missing := map[string]bool{}
	for _, one := range w.Install.FirstUse(ctx) {
		missing[one.Name] = !one.Ready && one.Button.Label != ""
	}
	if len(missing) != 3 || len(c.Install.FirstUse(ctx)) != 3 {
		t.Fatalf("not the three checks: %v", missing)
	}
	if one, err := c.Install.PrepareReport("It broke"); err != nil || one.ID == "" || len(one.Fields) == 0 || one.Button == "" {
		t.Fatalf("no report: %+v %v", one, err)
	}
	if q, o := w.Install.Crashed(ctx); q != nil || o != nil {
		t.Fatalf("a crash from nowhere: %+v %+v", q, o)
	}
}
