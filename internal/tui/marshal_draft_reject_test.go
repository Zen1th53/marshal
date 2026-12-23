package tui

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// fakeDraftWorkers installs stand-ins for the live Mac demo's workers.
func fakeDraftWorkers(t *testing.T) {
	t.Helper()
	bin := t.TempDir()
	for _, worker := range []string{"codex", "claude", "agy"} {
		if err := os.WriteFile(filepath.Join(bin, worker), []byte("#!/bin/sh\nexit 99\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
}

const draftRejectTestProject = "PROJECT-11111111111111111111111111111111"

// refusedDraftSecret is draft text that must never leave the runtime.
const refusedDraftSecret = "UNTRUSTED-DRAFT-TEXT-7f3a"

// refusedDraft is refused on every platform and edition: its second task
// has a mode outside the schema.
func refusedDraft(t *testing.T) error {
	t.Helper()
	fakeDraftWorkers(t)
	task := `{"id":"%s","title":"T ` + refusedDraftSecret + `","criteria":["C ` + refusedDraftSecret + `"],"paths":["p/` + refusedDraftSecret + `"],"depends_on":[],"worker":"codex","mode":"%s","control":"free","checks":[{"command":"true ` + refusedDraftSecret + `","criteria":["C ` + refusedDraftSecret + `"]}]}`
	data := []byte(`{"tasks":[` + strings.Replace(strings.Replace(task, "%s", "one", 1), "%s", "governed", 1) + `,` + strings.Replace(strings.Replace(task, "%s", "two", 1), "%s", "mode-"+refusedDraftSecret, 1) + `]}`)
	_, err := (&app.MarshalService{ProjectID: draftRejectTestProject}).DraftFromProposal(data, "claude")
	if err == nil {
		t.Fatal("invalid draft imported")
	}
	return err
}

// The live Mac demo: the runtime refused the Marshal's draft, wrote a fixed
// line to Activity and the inbox, never told the Marshal why or woke it, and
// the Board said STARTING with nothing from the owner. A refusal now wakes
// the Marshal with the field and rule, and the Board shows the plan is being
// fixed until a draft is imported, then asks the owner past the bound.
func TestRefusedDraftWakesMarshalAndShowsOnBoard(t *testing.T) {
	err := refusedDraft(t)
	w := emptyBoardWorkspace(t)
	var told []string
	w.draftTell = func(text string) { told = append(told, text) }
	m := w.marshalSession()
	m.mu.Lock()
	m.runID = "RUN-watched"
	m.mu.Unlock()
	w.marshalDraftRejected(m, "RUN-watched", "claude", "draft validation failed", err)

	const reason = "tasks[1].mode: must be native or governed"
	if len(told) != 1 || !strings.HasPrefix(told[0], marshalNotePrefix+"The runtime refused your plan draft. Reason: "+reason+".") {
		t.Fatalf("Marshal not woken with the reason: %q", told)
	}
	// The pack and the draft were both taken: the notice asks for both.
	if !strings.Contains(told[0], app.MarshalPackRelativePath+"/") || !strings.Contains(told[0], marshalDraftRelativePath+".ready") {
		t.Fatalf("notice does not say what to republish: %q", told[0])
	}
	inbox, readErr := os.ReadFile(inboxPath(w.workDir, "marshal"))
	if readErr != nil || !strings.Contains(string(inbox), "Reason: "+reason) {
		t.Fatalf("inbox note has no reason (%v):\n%s", readErr, inbox)
	}
	for _, text := range append([]string{string(inbox), w.marshalPanel().Note}, told...) {
		if strings.Contains(text, refusedDraftSecret) {
			t.Fatalf("draft text reached the Marshal, the inbox or the Board:\n%s", text)
		}
	}

	in := w.flowInputs()
	if state, _ := flowState(in); state != "FIXING PLAN" {
		t.Fatalf("top bar state %q, want FIXING PLAN", state)
	}
	if doing := flowDoing(in); !strings.HasPrefix(doing, "fixing the plan the runtime refused") {
		t.Fatalf("Marshal line %q", doing)
	}
	want := "nothing · next ask: plan approval"
	if editionExtreme {
		want = "nothing" // Auto approves its own plan
	}
	if from, ok := fromYou(in); from != want || !ok {
		t.Fatalf("from you %q %v, want %q", from, ok, want)
	}

	// Past the bound without a fix the owner is asked.
	w.draftReject.mu.Lock()
	w.draftReject.mark.since = time.Now().Add(-draftFixBound - time.Minute)
	w.draftReject.mu.Unlock()
	in = w.flowInputs()
	if state, _ := flowState(in); state != "YOUR TURN" {
		t.Fatalf("overdue state %q, want YOUR TURN", state)
	}
	if from, ok := fromYou(in); ok || !strings.Contains(from, "plan refused") || !strings.Contains(from, "open the Marshal chat") {
		t.Fatalf("overdue refusal not asked of the owner: %q %v", from, ok)
	}

	w.clearDraftRejected()
	if w.flowInputs().draftRejected != nil {
		t.Fatal("an imported draft left the refusal on the Board")
	}
}

// A refusal of a superseding draft on another run never hides a running
// run's state.
func TestRefusedDraftOnAnotherRunLeavesTheRun(t *testing.T) {
	in := flowIn{hasRun: true, now: time.Now(), panel: &MarshalPanel{RunID: "RUN-live"}, v: boardVisual{board: boardWithRun(marshal.Dispatching, false)},
		draftRejected: &draftRejectMark{since: time.Now().Add(-time.Hour), runID: "RUN-old"}}
	if in.fixingPlan() {
		t.Fatal("a refusal on another run took over the Board")
	}
	in.panel.RunID, in.draftRejected.runID = "RUN-live", "RUN-live"
	if in.fixingPlan() {
		t.Fatal("a refused replan hid a dispatching run")
	}
	for _, a := range ownerAsks(in) {
		if strings.Contains(a.line, "plan refused") {
			t.Fatal("a refused replan asked the owner during a running run")
		}
	}
}

// A runtime-side refusal (pack, evidence) is not repeated in the chat: the
// notice points at the inbox note, which carries the redacted reason.
func TestRuntimeSideRefusalPointsAtInbox(t *testing.T) {
	w := emptyBoardWorkspace(t)
	var told []string
	w.draftTell = func(text string) { told = append(told, text) }
	m := w.marshalSession()
	m.mu.Lock()
	m.runID = "RUN-watched"
	m.mu.Unlock()
	w.marshalDraftRejected(m, "RUN-watched", "claude", "plan pack validation failed", os.ErrNotExist)
	if len(told) != 1 || strings.Contains(told[0], "Reason:") || !strings.Contains(told[0], "read the reason in "+marshalInboxFile) {
		t.Fatalf("runtime-side refusal notice: %q", told)
	}
	if w.draftRejectedNow() == nil {
		t.Fatal("refusal not marked on the Board")
	}
}

// A refusal with no open chat writes the inbox note only; the notice path is
// not started without a chat to deliver to.
func TestRefusedDraftWithoutChatWritesInboxOnly(t *testing.T) {
	err := refusedDraft(t)
	w := emptyBoardWorkspace(t)
	m := w.marshalSession()
	m.mu.Lock()
	m.runID = "RUN-watched"
	m.mu.Unlock()
	w.marshalDraftRejected(m, "RUN-watched", "claude", "draft validation failed", err)
	if w.draftRejectedNow() == nil {
		t.Fatal("refusal not marked on the Board")
	}
	w.say.mu.Lock()
	sent := w.say.next
	w.say.mu.Unlock()
	if sent != 0 {
		t.Fatalf("a notice was queued with no chat open: %d", sent)
	}
}

// The briefing offers only workers a draft may name: where agy cannot take a
// task, the Marshal is not told it may assign one to it.
func TestBriefingOffersOnlyAssignableWorkers(t *testing.T) {
	fakeDraftWorkers(t)
	brief, err := marshalRoleBriefing(app.MarshalWorkers("claude"), marshal.DefaultSettings())
	if err != nil {
		t.Fatal(err)
	}
	// v0.9.0 (1b83cce3): the briefing names the installed, enabled worker
	// candidates; the runtime checks the choice when it prepares the tasks.
	offered := "- Installed, enabled worker candidates: codex, claude, agy. "
	if !app.AGYAssignable() {
		offered = "- Installed, enabled worker candidates: codex, claude. "
		if strings.Contains(brief, "AGY supports governed") {
			t.Fatal("briefing says agy supports governed tasks where it does not")
		}
	}
	if !strings.Contains(brief, offered) {
		t.Fatalf("briefing does not offer exactly %q", offered)
	}
}

func TestDraftRefusalActivityWrapsFullReason(t *testing.T) {
	w := emptyBoardWorkspace(t)
	m := w.marshalSession()
	m.runID = "RUN-watched"
	w.draftTell = func(string) {}
	w.marshalDraftRejected(m, m.runID, "claude", "canonical Process 04 evidence unavailable",
		errors.New("invalid input: unavailable: verified harness profile required for opencode; opencode reported no current model"))
	in := w.flowInputs()
	activity := flowActivity(in)
	var rows []string
	for _, event := range activity {
		rows = append(rows, in.v.eventRows(event, 60, false)...)
	}
	plain := strings.Join(strings.Fields(strings.Join(rows, " ")), " ")
	for _, want := range []string{"Marshal can't offer plan approval", "OpenCode has no worker model configured"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("refusal is missing %q from %q", want, plain)
		}
	}
}

func TestPlanningBriefingOffersInstalledWorkers(t *testing.T) {
	t.Setenv("MARSHAL_NO_USAGE_PROBES", "1")
	_, w := settingsWorkspace(t)
	if _, err := w.ExecuteCommand(t.Context(), "/marshal settings work-mode auto"); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	for _, name := range []string{"claude", "opencode"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n echo '"+name+" 2.4.1'\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	t.Setenv("MARSHAL_OPENCODE_MODEL", "")
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(roleCLI("claude 2.4.1")+"exit 91\n"), 0700); err != nil {
		t.Fatal(err)
	}
	checkRoleFixture(t, w, "claude", "claude 2.4.1")
	brief, err := w.currentMarshalRoleBriefing(t.Context(), "claude")
	if err != nil {
		t.Fatal(err)
	}
	// Since v0.9.0 (1b83cce3) the briefing offers every installed, enabled
	// worker as a candidate and no longer verifies them at chat start
	// (v0.9.3: "Providers check themselves when used"); an unconfigured one
	// is refused, with its cause, when the tasks are prepared.
	if !strings.Contains(brief, "- Installed, enabled worker candidates: claude, opencode. ") || !strings.Contains(brief, "The runtime checks that choice when it prepares the tasks") {
		t.Fatalf("briefing did not offer the installed candidates: installed=%v eligible=%v blocked=%v, no workers=%t",
			app.MarshalWorkers("claude"), w.runtime.PlannerWorkers(t.Context(), "claude", marshal.DefaultSettings()),
			w.v2AuthUnavailable()["claude"] != "", strings.Contains(brief, "No worker is ready"))
	}
}

// After the owner's Accept the planner's draft meets the changed context and
// is re-read: the Board says so, never "Plan refused".
func TestContextRereadIsNotAPlanRefusal(t *testing.T) {
	w := emptyBoardWorkspace(t)
	m := w.marshalSession()
	m.runID = "RUN-watched"
	w.draftTell = func(string) {}
	w.marshalDraftRejected(m, m.runID, "claude", "canonical Process 04 evidence unavailable",
		errors.New("REQUIRED_CONTEXT_CHANGED (integrated architecture revision source)"))
	w.mu.RLock()
	p := w.state.Marshal
	w.mu.RUnlock()
	if p == nil {
		t.Fatal("no panel published")
	}
	if strings.Contains(p.Note, "Plan refused") || !strings.Contains(p.Note, "re-reading the project context") {
		t.Fatalf("panel note: %q", p.Note)
	}
}
