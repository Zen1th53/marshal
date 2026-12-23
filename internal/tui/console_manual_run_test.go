//go:build linux && !governed

package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// manualStandIn builds the file it was asked for and accepts what it reviews.
const manualStandIn = `
case "$*" in
  *ArchitectureVerdict*)
    commit=$(git rev-parse HEAD)
    printf '{"type":"result","subtype":"success","session_id":"review-%s","structured_output":{"ArchitectureVerdict":"","ArchitectureMismatches":[],"Verdict":"accept","Reviewer":"claude","Blockers":[],"Notes":[],"Reasons":["The file is there"],"EvidenceRefs":["result:%s"],"BrokenCheck":"","CheckEvidenceOnly":false,"MissingTask":"","MissingPath":""}}\n' "$$" "$commit"
    exit;;
esac
set -eu
echo done >> result.txt
git add result.txt
git -c commit.gpgsign=false commit -qm 'Worker result'
printf '%s\n' '{"type":"result","subtype":"success","result":"Wrote result.txt"}'
`

// The owner types the four Manual steps in the Console's message box. Each one
// does its work, its answer is on the screen and its attempt is on record; none
// of them reaches the chat's provider.
func TestManualStepsFromTheConsole(t *testing.T) {
	fake := newFakeChatTransport()
	w := mountThreadChat(t, fake)
	w.setMarshalPanel(nil)
	setWorkModeQuietly(t, w, marshal.WorkModeManual)
	w.refreshBoardSettings(t.Context())
	dir := t.TempDir()
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	checkRoleFixture(t, w, "claude", "claude 1.0.0")
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(roleCLI("claude 1.0.0")+manualStandIn), 0o700); err != nil {
		t.Fatal(err)
	}
	m := w.marshalSession()
	m.mu.Lock()
	m.provider = "claude"
	m.mu.Unlock()
	if _, err := w.manualPlanningCommand(t.Context(), "goal", "Ship a working example", nil); err != nil {
		t.Fatal(err)
	}
	const request = "Write the example result file"
	manualTestModelWithTasks(t, w, `{"tasks":[{"id":"result","title":"Write result.txt","criteria":["result exists"],"paths":["result.txt"],"worker":"claude","mode":"native","checks":[{"command":"test -f result.txt","criteria":["result exists"]}],"instructions":"Write result.txt.","control":"free","expected_output":"result.txt"}]}`, request)
	if _, err := w.ExecuteCommand(t.Context(), "/marshal tasks "+request); err != nil {
		t.Fatal(err)
	}
	if !w.nativeChatShown() {
		fake = newFakeChatTransport()
		consoleThreadAttach(t, w, w.providerRoot(), fake)
	}
	if w.uiEvents == nil {
		w.uiEvents = make(chan func(), 64)
	}
	runID := w.marshalPanel().RunID
	if _, err := w.ExecuteCommand(t.Context(), "/marshal settings review-provider claude"); err != nil {
		t.Fatal(err)
	}

	attempts := 0
	for _, step := range []struct {
		command, stage, says, shown string
		state                       marshal.TaskState
	}{
		{"build result", "build", "result", "result is built", marshal.HandedIn},
		{"review result", "review", "Review passed: result is accepted.", "result is accepted", marshal.Accepted},
		{"return result too short", "", "result", "returned", marshal.Returned},
		{"build result", "build", "result", "result is built", marshal.HandedIn},
		{"merge result", "merge", "Your check passed again at merge.", "elivered", marshal.Merged},
	} {
		w.clearCommandFailure()
		w.closeBoardAnswer()
		w.focusNativeChat(true)
		before := w.outputSeq.Load()
		w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyPaste, Paste: "/marshal " + step.command})
		statusPress(t, w, "\r")
		finished := func() bool {
			run, err := w.store.GetMarshalRun(t.Context(), w.runtime.ProjectID(), runID)
			if err != nil || len(run.Value.Tasks) != 1 || run.Value.Tasks[0].State != step.state || w.outputSeq.Load() == before ||
				!strings.Contains(strings.ToLower(w.GetUIState().LastOutput), strings.ToLower(step.says)) {
				return false
			}
			if step.stage == "" {
				return true
			}
			all := w.manualAttempts(t.Context(), runID)
			for _, a := range all {
				if a.Outcome == "" {
					return false
				}
			}
			return len(all) > attempts
		}
		for end := time.Now().Add(30 * time.Second); !finished(); time.Sleep(10 * time.Millisecond) {
			select {
			case f := <-w.uiEvents:
				f()
			default:
			}
			if time.Now().After(end) {
				t.Fatalf("%s did not finish: %q, attempts %+v", step.command, w.GetUIState().LastOutput, w.manualAttempts(t.Context(), runID))
			}
		}
		all := w.manualAttempts(t.Context(), runID)
		if step.stage != "" {
			found := false
			for _, a := range all {
				found = found || a.Stage == step.stage && a.TaskID == "result" && (a.Outcome == "completed" || a.Outcome == "review accepted")
			}
			if !found {
				t.Errorf("%s has no completed attempt on record: %+v", step.command, all)
			}
		}
		attempts = len(all)
		var screen string
		for end := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			select {
			case f := <-w.uiEvents:
				f()
			default:
			}
			lines, _, _ := w.frameLines(120, 40)
			screen = strings.Join(strings.Fields(StripANSI(strings.Join(lines, "\n"))), " ")
			if strings.Contains(screen, step.shown) {
				break
			}
			if time.Now().After(end) {
				t.Errorf("after %s the Console does not show %q:\n%s", step.command, step.shown, StripANSI(strings.Join(lines, "\n")))
				break
			}
		}
		t.Logf("%s: %s\non screen: %s", step.command, w.GetUIState().LastOutput, screen)
	}
	if n := len(fake.sentTurns()) + len(consoleThreadTurns(w)); n != 0 {
		t.Fatalf("the steps became %d chat turns", n)
	}
	if data, err := os.ReadFile(filepath.Join(w.providerRoot(), "result.txt")); err != nil || !strings.HasPrefix(string(data), "done") {
		t.Fatalf("the merged file: %q, %v", data, err)
	}
}
