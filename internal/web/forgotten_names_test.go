package web_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/web"
)

// Records of earlier versions can still have the name of a forgotten memory. It does not
// reach the page. Only a proposal is dropped, and never with a reason: that one keeps its name.
func TestOldRecordsOfForgottenMemoriesTellNoName(t *testing.T) {
	needs := newOutside().needs()
	at1 := time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)
	stored := []web.MemoryGone{{Title: "Port", Kind: web.MemoryFact, Kept: true, At: at1}, {Title: "Hose", Kind: web.MemoryWarning, Why: "Wrong", At: at1}, {Title: "Use tabs", Kind: web.MemoryPreference, At: at1}}
	needs.Memory = web.MemoryNeeds{
		Search: func(string) ([]web.Memory, error) { return nil, nil },
		Gone:   func() ([]web.MemoryGone, error) { return stored, nil },
	}
	_, p := openWith(t, needs)
	answer, _ := json.Marshal(p.json("GET", "/api/places/memory?what=gone", nil))
	if got := string(answer); strings.Contains(got, "Port") || strings.Contains(got, "Hose") || !strings.Contains(got, "Use tabs") {
		t.Errorf("the page is told %s", got)
	}
	if stored[0].Title != "Port" {
		t.Error("the list of the project was changed")
	}
	b := askedToForget(t)
	b.run(`answers = {"/api/places/memory?what=gone": ` + string(answer) + `}; press(slot, "What was forgotten")`)
	b.says(`slot.querySelector(".pl-drawer").textContent`, "A fact was forgotten", "A warning was forgotten", "“Wrong”", "Use tabs")
	b.calm()
}

// The page speaks of its list, not of what is in the files: Marshal can say below that names are still there.
func TestForgottenListBesideNamesThatAreLeft(t *testing.T) {
	b := askedToForget(t)
	const left = "the names of some forgotten memories are still in Marshal's files"
	b.run(`answers = {"/api/places/memory?what=gone": {status: "done", trouble: "` + left + `", gone: [{title: "", kind: "fact", kept: true, at: "2026-01-01T09:00:00Z"}]}}; press(slot, "What was forgotten")`)
	got := b.says(`slot.querySelector(".pl-drawer").textContent`, left, "A fact was forgotten",
		"Forgotten memories are listed without their names, only with their kind, the time and your reason. Saved copies that Marshal has not cleaned can still hold their words.",
		"which are not Marshal's to clean. A proposal that you dropped keeps its name.")
	if strings.Contains(got, "stay") {
		t.Errorf("the page says that nothing else stays: %s", got)
	}
	b.calm()
}

// A kind that the page does not know is not called a fact.
func TestForgottenMemoryOfAnUnknownKind(t *testing.T) {
	b := askedToForget(t)
	b.run(`answers = {"/api/places/memory?what=gone": {status: "done", gone: [{title: "", kind: "rule", kept: true, at: "2026-01-01T09:00:00Z"}, {title: "", kind: "", kept: true, at: "2026-01-01T09:00:00Z"}]}}; press(slot, "What was forgotten")`)
	if got := b.says(`slot.querySelector(".pl-drawer").textContent`, "A memory was forgotten"); strings.Contains(got, "A fact") {
		t.Errorf("the page says %s", got)
	}
	b.calm()
}

// After Forget the name goes at once, also when the list cannot be read again, and so do
// the unsent words of a change to that memory.
func TestForgottenNameLeavesThePageAtOnce(t *testing.T) {
	b := askedToForget(t)
	b.run(`globalThis.tab = {}; sessionStorage.setItem = (k, v) => { tab[k] = v; }; sessionStorage.removeItem = k => { delete tab[k]; }; sessionStorage.getItem = k => k in tab ? tab[k] : null;
	  show({memory: {ready: true, trouble: "", version: 1, can: {delete: true, gone: true, edit: true}, waiting: [{id: "w1", title: "Wait", body: "", kind: "fact", by: "agent", made: "2026-01-02T09:00:00Z", choices: []}]}});
	  press(slot, "Edit"); { const area = slot.querySelector("textarea"); area.value = "Unsent"; area.oninput(); }
	  press(slot, "Close"); press(slot, "Open Tabs")`)
	b.says(`JSON.stringify(tab)`, "Unsent", "Tabs")
	b.run(`answers = {}; press(slot, "Forget it"); press(slot, "Yes, forget it")`)
	b.last(`"delete"`, `"m1"`)
	b.says(`slot.textContent`, "Forgotten. Earlier messages")
	if got := b.says(`[...slot.querySelectorAll(".me-card").filter(n => !n.dataset.leaving), slot.querySelector(".pl-drawer")].map(n => n.textContent).join()`, "Wait", "Port"); strings.Contains(got, "Tabs") {
		t.Errorf("the name still stands there: %s", got)
	}
	if got := b.run(`JSON.stringify(tab)`).String(); strings.Contains(got, "Tabs") || strings.Contains(got, "Unsent") {
		t.Errorf("the tab still keeps %s", got)
	}
	b.calm()
}
