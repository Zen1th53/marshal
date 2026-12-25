package marshal

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/terminal"
)

// What a user of 1.0.8 chose about a hot computer comes over and is told, counts for the
// warnings, and a click on the page changes it. Back to default it does not come again.
func TestHeatIsASetting(t *testing.T) {
	o := newOldProject(t)
	o.write(o.preferences, `{"revision":2,"values":{"thermal-trigger":"80","thermal-release":"70","thermal-window":"10"},"changes":[]}`)
	o.base(`{"work_mode":"manual"}`, `{}`)
	h := newHeads()
	h.engines = &playedEngine{Head: engines.New(), got: make(chan engines.Message, 9), opened: make(chan engines.Order, 9), answers: make(chan string)}
	r, err := open(h, o.folder, t.TempDir(), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer r.close()
	// The first reading comes after the start; until then nobody knows whether there are degrees.
	r.computer.mu.Lock()
	r.computer.last = project.Computer{CelsiusKnown: true, Celsius: 50}
	r.computer.mu.Unlock()
	close(r.computer.there)
	<-r.before.over
	p, f := startPage(t, r)
	told := func(f frame) bool { text, _ := f.notice("Warn me when the computer is hot"); return text != "" }
	if !told(f) {
		f = p.until("the notice", told)
	}
	if text, _ := f.notice("Warn me when the computer is hot"); !strings.Contains(text, "(Yes, from 80 °C until it is below 70 °C, measured over 10 seconds)") {
		t.Errorf("told: %s", text)
	}
	if g := r.heatGuard(); g != (project.HeatGuard{From: 80, Until: 70, Over: 10 * time.Second}) {
		t.Errorf("not what was chosen: %+v", g)
	}

	p.do("settings", "reload", map[string]any{})
	f = p.until("the temperatures", func(f frame) bool { return f.chosen("heat", "From", "80 °C") })
	p.do("settings", "set", map[string]any{"id": "heat", "option": f.partOption(t, "heat", "From", "95 °C")})
	p.until("the click", func(f frame) bool { return f.chosen("heat", "From", "95 °C") })
	if g := r.heatGuard(); g != (project.HeatGuard{From: 95, Over: 10 * time.Second}) {
		t.Errorf("the click does not count: %+v", g)
	}
	p.do("settings", "reset", map[string]any{"id": "heat"})
	p.until("the default", func(f frame) bool { return f.chosen("heat", "From", "90 °C") })
	if g := r.heatGuard(); g != (project.HeatGuard{}) {
		t.Errorf("the old choice came again: %+v", g)
	}
	found := false
	groups, err := r.needsOfTerminal(nil).Settings.List(t.Context())
	for _, g := range groups {
		for _, s := range g.Settings {
			found = found || s.ID == "heat" && len(s.Parts) == 3 && s.Kind == terminal.SettingChoice
		}
	}
	if err != nil || !found {
		t.Errorf("not in the terminal: %v", err)
	}
}
