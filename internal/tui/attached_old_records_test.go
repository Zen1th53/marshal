//go:build linux

package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// On the Board of an attached terminal the card about old records opens its
// list with l, and the next key answers the card as it is then, in the host.
func TestOldRecordsCardInAnAttachedTerminal(t *testing.T) {
	for _, tc := range []struct {
		key     rune
		receipt string
		kept    bool
	}{
		{'y', "Removed the old records of 1 worker", false},
		{'n', "Kept the old records of 1 worker", true},
	} {
		t.Run("l then "+string(tc.key), func(t *testing.T) {
			pair := attachedWindows(t)
			host := pair.board.workspace
			root := host.runtime.ProjectRoot()
			run := marshal.Run{PlanID: "plan", PlanVersion: 1, Settings: marshal.DefaultSettings(), State: marshal.Closed, Tasks: []marshal.Task{{PlanTaskID: "a"}}}
			if _, err := host.store.SetMarshalRun(t.Context(), host.projectID, "one", run, 0); err != nil {
				t.Fatal(err)
			}
			if err := app.SaveWorkerAttempt(root, app.NativeAgentRecord{AttemptID: "ATTEMPT-one", RunID: "one", TaskID: "a", Role: "task", Outcome: "completed", StartedAt: time.Now().UTC()}); err != nil {
				t.Fatal(err)
			}
			record, err := app.WorkerAttemptPath(root, "ATTEMPT-one")
			if err != nil {
				t.Fatal(err)
			}
			host.readOldWorkers(t.Context(), host.runtime)

			window, client := pair.open(true)
			window.screen, window.homeBoard = NewScreen(nil), true
			frame := func() string {
				window.readHostView(t.Context(), client)
				lines, _, _ := window.frameLines(110, 40)
				return StripANSI(strings.Join(lines, "\n"))
			}
			press := func(key rune) {
				t.Helper()
				if !window.handleHomeKey(KeyEvent{Type: KeyRune, Rune: key}) {
					t.Fatalf("the Board did not take %q:\n%s", key, frame())
				}
			}
			chatWaitFor(t, "the card", func() bool { return strings.Contains(frame(), "l Show the list") })
			press('l')
			chatWaitFor(t, "the list", func() bool {
				s := frame()
				return strings.Contains(s, "l Hide the list") && strings.Contains(s, "run one")
			})
			if !recordExists(record) {
				t.Fatal("looking at the list removed something")
			}
			press(tc.key)
			chatWaitFor(t, "the receipt", func() bool { return strings.Contains(oldWorkersReceipts(host), tc.receipt) })
			if recordExists(record) != tc.kept {
				t.Fatalf("the record is there: %v", !tc.kept)
			}
			chatWaitFor(t, "the card to leave", func() bool { return !strings.Contains(frame(), "old worker records?") })
		})
	}
}
