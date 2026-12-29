package web_test

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/web"
)

const (
	staysInFiles = "Marshal takes this memory out of any saved copies of this project too, and tells you which it cannot clean. The files that the engines keep on this computer can still hold these words, and are not Marshal's to clean."
	staysWhy     = `slot.querySelector(".me-why").textContent`
)

// askedToForget draws the memory section with two kept memories and opens one.
func askedToForget(t *testing.T) *browser {
	t.Helper()
	b := newBrowser(t)
	b.section("memory", "console-memory.js")
	b.run(`const one = (id, title) => ({id, title, body: "B " + title, kind: "fact", by: "user", made: "2026-01-01T09:00:00Z", changed: "2026-01-01T09:00:00Z"});
	  answers["/api/places/memory"] = {entries: [one("m1", "Tabs"), one("m2", "Port")], trouble: ""};
	  show({memory: {ready: true, waiting: [], trouble: "", version: 1, can: {delete: true, gone: true}}})`)
	b.run(`press(slot, "Open Tabs")`)
	return b
}

// An answer that says nothing, or none at all, leaves the sentence that is true.
func TestForgetQuestionWithoutAnAnswer(t *testing.T) {
	for name, answer := range map[string]string{
		"empty": `board.get = async () => ({ok: true, code: 200, d: {status: "done", stays: ""}})`,
		"blank": `board.get = async () => ({ok: true, code: 200, d: {status: "done", stays: " \n "}})`,
		"no d":  `board.get = async () => ({ok: false, code: 500})`,
		"lost":  `board.get = async () => { throw new Error("gone"); }`,
	} {
		t.Run(name, func(t *testing.T) {
			b := askedToForget(t)
			b.run(answer + `; press(slot, "Forget it")`)
			b.says(staysWhy, staysInFiles, "cannot take back")
			if got := b.run(`gone.join()`).String(); got != "" {
				t.Errorf("the page complains to the user: %s", got)
			}
			b.calm()
		})
	}
}

// A late answer changes only its own question, and what is typed there stays.
func TestLateAnswerToAForgetQuestion(t *testing.T) {
	b := askedToForget(t)
	b.run(`globalThis.late = []; const get = board.get;
	  board.get = path => path.endsWith("what=stays") ? new Promise(done => late.push(stays => done({ok: true, code: 200, d: {status: "done", stays}}))) : get(path);
	  press(slot, "Forget it")`)
	b.says(staysWhy, staysInFiles)
	b.run(`slot.querySelector(".me-why input").value = "old"; late[0]("First answer.")`)
	b.says(staysWhy, "First answer.")
	b.says(`slot.querySelector(".me-why input").value`, "old")
	b.run(`press(slot, "Keep it"); press(slot, "Open Port"); press(slot, "Forget it"); press(slot, "Keep it"); press(slot, "Forget it"); late[2]("The newest.")`)
	b.run(`late[1]("An older one.")`)
	if got := b.says(staysWhy, "The newest."); strings.Contains(got, "An older one.") {
		t.Errorf("an older answer stands there: %s", got)
	}
	b.calm()
}

// The list of what was forgotten does not say that the words are nowhere.
func TestForgottenListSaysWhereWordsCanBe(t *testing.T) {
	b := askedToForget(t)
	b.run(`answers = {"/api/places/memory?what=gone": {status: "done", gone: [{title: "", kind: "decision", by: "agent", kept: true, why: "It moved.", at: "2026-01-01T09:00:00Z"},
	  {title: "", kind: "fact", by: "user", kept: false, at: "2026-01-01T08:00:00Z"}, {title: "Use tabs", kind: "preference", by: "agent", kept: false, at: "2026-01-01T07:00:00Z"}]}}; press(slot, "What was forgotten")`)
	list := `[...slot.querySelectorAll(".pl-drawer li")].map(l => [...l.querySelectorAll("div > *")].map(n => n.textContent).join(" / ")).join("\n")`
	b.says(list, "A decision was forgotten / ", "“It moved.”", "A fact was forgotten / Was only proposed · ", "Use tabs / Was only proposed, dropped · ")
	b.says(`slot.textContent`, "Forgotten memories are listed without their names, only with their kind, the time and your reason.", "A proposal that you dropped keeps its name.", "Saved copies that Marshal has not cleaned can still hold their words. So can the files that the engines keep on this computer, which are not Marshal's to clean.")
	if b.run(`slot.textContent.includes("themselves are gone")`).ToBoolean() {
		t.Error("the page says that the words are gone")
	}
	b.calm()
}

// A root that is slow to count holds up nothing else of the page.
func TestSlowStaysHoldsNothingUp(t *testing.T) {
	asked, let := make(chan struct{}), make(chan struct{})
	needs := newOutside().needs()
	needs.Memory = web.MemoryNeeds{
		Search: func(string) ([]web.Memory, error) { return []web.Memory{{ID: "m1"}}, nil },
		Forget: func(string, string, time.Time) error { return nil },
		Stays:  func() string { close(asked); <-let; return "Late." },
	}
	_, p := openWith(t, needs)
	got := make(chan fields, 1)
	go func() { got <- p.json("GET", "/api/places/memory?what=stays", nil) }()
	<-asked
	if found := p.json("GET", "/api/places/memory?find=", nil); at(found, "entries.0.id") != "m1" {
		t.Errorf("%v", found)
	}
	p.says(p.do("memory", "delete", fields{"id": "m1"}), "done")
	close(let)
	if answer := <-got; at(answer, "stays") != "Late." {
		t.Errorf("%v", answer)
	}
}
