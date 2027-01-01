package marshal

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/terminal"
	"github.com/Zen1th53/marshal/internal/web"
)

// boardShown is what these tests read of the sections of the page.
type boardShown struct {
	Work struct {
		Runs []struct {
			ID, State                        string
			Paused, Reopens, Talk, Reviewing bool
		}
	}
	Install struct {
		Sent []struct {
			About      string
			Sent, File bool
		}
	}
}

func (p *page) board() boardShown {
	p.t.Helper()
	var d struct{ Places boardShown }
	if err := json.Unmarshal([]byte(p.get("/api/board")), &d); err != nil {
		p.t.Fatal(err)
	}
	return d.Places
}

// A report that is only kept on this computer does not stand among those that were sent.
func TestKeptReportIsNotSent(t *testing.T) {
	r, _ := begin(t, t.TempDir(), t.TempDir())
	defer r.close()
	p, _ := startPage(t, r)
	got := p.ask("/api/do", map[string]any{"section": "install", "action": "prepare", "words": "The list jumps"})
	report, _ := got["report"].(map[string]any)
	if report == nil {
		t.Fatalf("not prepared: %v", got)
	}
	p.do("install", "keep", map[string]any{"id": report["id"]})
	soonTrue(t, "the kept report", func() bool { return len(p.board().Install.Sent) == 1 })
	if one := p.board().Install.Sent[0]; one.Sent || !one.File {
		t.Errorf("the page has %+v", one)
	}
	sent, err := r.needsOfWeb().Install.Sent(t.Context())
	if all := r.install.EarlierReports(); err != nil || len(sent) != 1 || sent[0].Sent != all[0].Sent {
		t.Errorf("%+v %v", sent, err)
	}
}

// The page's "This computer" has what else this computer tells of itself, and no figure that
// was not measured.
func TestOtherDisksAndCards(t *testing.T) {
	if r := toWebReading(project.Computer{LoadKnown: true, Load: [3]float64{4.25}, Threads: 16}); r.Load == nil || *r.Load != 4.25 || r.Threads != 16 {
		t.Errorf("load: %+v", r)
	}
	all := toWebReading(project.Computer{
		Disks: []project.ComputerDisk{{Place: "/", Total: 100, Free: 40, Project: true}, {Place: "/films", Total: 10, Free: 4, System: true, GoCache: true}},
		Cards: []project.GraphicsCard{{Name: "Card", Busy: 30, BusyKnown: true, Celsius: 9}}, Drives: []project.DriveHeat{{Celsius: 41}},
	}).Devices
	if len(all) != 3 {
		t.Fatalf("%+v", all)
	}
	disk, card, drive := all[0], all[1], all[2]
	if disk.Name != "/films" || disk.Space.Used != 6 || disk.Space.Total != 10 || disk.Note != "The system is on it. Go keeps its builds on it" {
		t.Errorf("the disk is %+v", disk)
	}
	if card.Temperature != nil || card.Space != nil || card.Busy == nil || *card.Busy != 30 {
		t.Errorf("the card is %+v", card)
	}
	if drive.Name != "Drive" || *drive.Temperature != 41 {
		t.Errorf("the drive is %+v", drive)
	}
}

// "Documentation" is a page of this Marshal: it is served here and leads nowhere else.
func TestDocumentationIsServedHere(t *testing.T) {
	r, _ := begin(t, t.TempDir(), t.TempDir())
	defer r.close()
	p := visit(t, r)
	menu, guide := p.get("/app.js"), p.get("/console-guide.js")
	if !strings.Contains(menu, `"Documentation", function () { goSection("guide"); }`) || !strings.Contains(p.get("/console-nav.js"), `id: "guide", name: "Documentation"`) {
		t.Fatal("the menu does not open it")
	}
	if !strings.Contains(guide, "What each part of this window is for.") {
		t.Fatalf("not the page: %.200s", guide)
	}
	for name, text := range map[string]string{"the menu": menu, "the page": guide, "the frame": p.get("/")} {
		for _, no := range []string{"https://", "http://", "curl ", "/marshal "} {
			if at := strings.Index(text, no); at >= 0 {
				t.Errorf("%s has %q", name, text[at:min(len(text), at+80)])
			}
		}
	}
}

// Team has every engine, also one that is not here, and Limits what is left.
func TestTeamAndLimits(t *testing.T) {
	r, _ := begin(t, t.TempDir(), t.TempDir())
	defer r.close()
	p := visit(t, r)
	var team struct {
		Workers []struct {
			Provider  string
			Installed *bool
			SignedIn  bool
			LeftPct   int
			Facts     struct{ Account string }
		}
	}
	f := p.until("the engines and their limits", func(f frame) bool {
		_ = json.Unmarshal([]byte(f.raw), &team)
		return len(team.Workers) == 2 && team.Workers[1].LeftPct == 58
	})
	codex, claude := team.Workers[0], team.Workers[1]
	if codex.Provider != "codex" || codex.Installed == nil || *codex.Installed || !claude.SignedIn || claude.Facts.Account != "a…@example.org" {
		t.Fatalf("not how they stand: %s", f.raw)
	}
	p.do("team", "check", map[string]any{"engine": "claude"})
	states, err := r.needsOfTerminal(nil).EngineStates(t.Context())
	if err != nil || len(states) != 2 || states[0].Usable || !states[1].Usable || !strings.Contains(states[1].Account, "Max") {
		t.Fatalf("not how they stand in the terminal window: %+v %v", states, err)
	}
	limits, err := r.needsOfTerminal(nil).LimitList(t.Context())
	if err != nil || len(limits) != 1 || limits[0].Used != 42 || limits[0].Engine != "Claude Code" {
		t.Fatalf("not the limits of the terminal window: %+v %v", limits, err)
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
	if err != nil || len(waiting) != 1 || c.Memory.ChooseSeen(waiting[0].ID, waiting[0].Choices[0].ID, waiting[0].Changed, "", time.Time{}) != nil {
		t.Fatalf("not kept in the other window: %+v %v", waiting, err)
	}
	if kept, err := w.Memory.Search("tabs"); err != nil || len(kept) != 1 || kept[0].By != "user" {
		t.Fatalf("not found: %+v %v", kept, err)
	}

	if err := w.Memory.Propose("Spaces", "Use spaces.", web.MemoryPreference); err != nil {
		t.Fatal(err)
	}
	if waiting, err = c.Memory.Waiting(); err != nil || len(waiting) != 1 || c.Memory.ChooseSeen(waiting[0].ID, waiting[0].Choices[1].ID, waiting[0].Changed, "", time.Time{}) != nil {
		t.Fatalf("not dropped: %+v %v", waiting, err)
	}
	var texts []string
	lines, err := w.Logs.LastLines(20)
	for _, l := range lines {
		texts = append(texts, l.Text)
	}
	if want := []string{"Index started.", "Index finished.", "A memory was kept.", "The memory “Spaces” was dropped."}; err != nil || !slices.Equal(texts, want) {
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
	if one, err := c.Install.PrepareReport("It broke", ""); err != nil || one.ID == "" || len(one.Fields) == 0 || one.Button == "" {
		t.Fatalf("no report: %+v %v", one, err)
	}
	if q, o := w.Install.Crashed(ctx); q != nil || o != nil {
		t.Fatalf("a crash from nowhere: %+v %+v", q, o)
	}
}

// What the root writes for the windows in words of its own.
func TestWords(t *testing.T) {
	toolTitle := newHeads().toolTitle
	if got := toolTitle("marshal-memory", "memory_remember", []byte(`{"title":"Schedule"}`)); got != "Remember: Schedule" {
		t.Errorf("not the title of a memory tool: %q", got)
	}
	if got := toolTitle("marshal-lookup", "project_overview", nil); got != "Look over the project" {
		t.Errorf("not the title of a lookup tool: %q", got)
	}
	if got := toolTitle("marshal-work", "work_build", nil); got != "Start a worker" {
		t.Errorf("not the title of a work tool: %q", got)
	}
	if got := toolTitle("other", "memory_remember", nil); got != "" {
		t.Errorf("a title for a tool without one: %q", got)
	}
	if got := limitWords([]engines.Limit{{Title: "Codex", Name: "5h limit", Used: 42}, {Title: "Codex", Name: "weekly limit", Used: 104}}); got != "Codex 5h limit 58% left · Codex weekly limit 0% left" {
		t.Errorf("not the limits: %q", got)
	}
	if e := toWebEngine(offer{engine: engines.Engine{Name: "antigravity"}}); e.ID != "agy" || fromWebWith(web.WorkWith{Engine: e.ID}).Engine != "antigravity" {
		t.Errorf("not the page's name of Antigravity: %+v", e)
	}
}
