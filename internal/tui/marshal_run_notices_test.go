package tui

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// runNoticeFixture is a workspace whose notices to the Marshal chat are
// collected instead of typed.
func runNoticeFixture(t *testing.T) (*Workspace, chan string) {
	t.Helper()
	w := NewWorkspace(nil, "project", "session")
	w.workDir = t.TempDir()
	t.Cleanup(func() { w.Close() })
	told := make(chan string, 8)
	w.draftTell = func(s string) { told <- s }
	return w, told
}

func nextRunNotice(t *testing.T, told chan string) string {
	t.Helper()
	select {
	case s := <-told:
		return s
	case <-time.After(5 * time.Second):
		t.Fatal("the Marshal chat was told nothing")
		return ""
	}
}

func noRunNotice(t *testing.T, told chan string, why string) {
	t.Helper()
	select {
	case s := <-told:
		t.Fatalf("%s, yet the Marshal chat was told: %q", why, s)
	case <-time.After(200 * time.Millisecond):
	}
}

func runNoticePanel(runID string, state marshal.RunState, mode marshal.WorkMode, pause *marshal.Pause) *MarshalPanel {
	run := marshal.Run{State: state, Pause: pause, Tasks: []marshal.Task{{PlanTaskID: "top-words"}, {PlanTaskID: "top-words-test"}}}
	run.Settings.WorkMode = mode
	return newMarshalPanel(runID, "claude", run, "")
}

// In Auto the Marshal chat is told when the run pauses and why, once each. That
// the run started is in the inbox and in Activity, and starts no turn. The
// chat's last message used to stay "no worker has
// started ... a plan decision is holding the start" while the Board showed
// workers running, and the pause passed in silence.
func TestAutoRunStartAndPauseReachTheMarshalChat(t *testing.T) {
	w, told := runNoticeFixture(t)
	m := w.marshalSession()
	m.mu.Lock()
	m.runID = "RUN-1"
	m.mu.Unlock()
	publish := func(p *MarshalPanel) { w.marshalPublish(m, "RUN-1", p) }

	publish(runNoticePanel("RUN-1", marshal.Drafting, marshal.WorkModeAuto, nil))
	publish(runNoticePanel("RUN-1", marshal.Approved, marshal.WorkModeAuto, nil))
	noRunNotice(t, told, "the plan is only approved")
	publish(runNoticePanel("RUN-1", marshal.Dispatching, marshal.WorkModeAuto, nil))
	var start string
	chatWaitFor(t, "the inbox note", func() bool {
		b, _ := os.ReadFile(inboxPath(w.workDir, "marshal"))
		start = string(b)
		return strings.Contains(start, "No plan decision")
	})
	if !slices.ContainsFunc(w.noteList(), func(n boardNote) bool { return n.Text == "The run started: 2 tasks are queued for workers." }) {
		t.Fatalf("Activity: %+v", w.noteList())
	}
	noRunNotice(t, told, "the run only started")
	for _, want := range []string{"[Marshal] The run started", "the plan is approved", "2 tasks are queued", "No plan decision is waiting for the person"} {
		if !strings.Contains(start, want) {
			t.Fatalf("start notice lacks %q: %q", want, start)
		}
	}
	publish(runNoticePanel("RUN-1", marshal.Reviewing, marshal.WorkModeAuto, nil))
	publish(runNoticePanel("RUN-1", marshal.Dispatching, marshal.WorkModeAuto, nil))
	noRunNotice(t, told, "the run only went on")

	pause := &marshal.Pause{Reason: "governed task top-words-test reached its rework limit", TaskID: "top-words-test", Code: "governed_rework",
		Resolutions: []string{"Move top-words-test to another worker, then /marshal resume."}, NoticeID: "run:RUN-1:pause:1"}
	publish(runNoticePanel("RUN-1", marshal.AwaitingUser, marshal.WorkModeAuto, pause))
	paused := nextRunNotice(t, told)
	task := "governed task"
	if editionExtreme {
		task = "task"
	}
	for _, want := range []string{"[Marshal] The run paused: " + task + " top-words-test reached its rework limit.", "Task: top-words-test.", "What moves it on: Move top-words-test to another worker, then /marshal resume.", "Tell the person now why the run paused"} {
		if !strings.Contains(paused, want) {
			t.Fatalf("pause notice lacks %q: %q", want, paused)
		}
	}
	publish(runNoticePanel("RUN-1", marshal.AwaitingUser, marshal.WorkModeAuto, pause))
	noRunNotice(t, told, "the same pause was published again")

	// Resumed and paused again for another cause: told again, and the run
	// is not announced as started a second time.
	publish(runNoticePanel("RUN-1", marshal.Dispatching, marshal.WorkModeAuto, nil))
	noRunNotice(t, told, "the run resumed")
	stop := &marshal.Pause{Reason: "operator requested stop", Code: marshal.CodeOperatorIntervention, NoticeID: "run:RUN-1:pause:2"}
	publish(runNoticePanel("RUN-1", marshal.AwaitingUser, marshal.WorkModeAuto, stop))
	if got := nextRunNotice(t, told); !strings.HasPrefix(got, "[Marshal] The person stopped the run.") || strings.Contains(got, "Tell the person now why") {
		t.Fatalf("owner stop notice: %q", got)
	}
}

// A run this TUI did not watch start or pause is not announced: after a
// restart the chat opens empty and waits for the owner.
func TestRecoveredRunTypesNothing(t *testing.T) {
	w, told := runNoticeFixture(t)
	pause := &marshal.Pause{Reason: "Marshal could not review the handed-in work.", Code: marshal.CodeReviewFailed, NoticeID: "run:RUN-1:pause:1"}
	w.noteRunMoved(nil, runNoticePanel("RUN-1", marshal.Dispatching, marshal.WorkModeAuto, nil))
	w.noteRunMoved(nil, runNoticePanel("RUN-1", marshal.AwaitingUser, marshal.WorkModeAuto, pause))
	prev := runNoticePanel("RUN-1", marshal.AwaitingUser, marshal.WorkModeAuto, pause)
	w.noteRunMoved(prev, runNoticePanel("RUN-1", marshal.AwaitingUser, marshal.WorkModeAuto, pause))
	w.noteRunMoved(prev, runNoticePanel("RUN-1", marshal.Dispatching, marshal.WorkModeAuto, nil))
	noRunNotice(t, told, "the run was recovered, not watched")

	// The Board restored at start already shows the pause; its first
	// re-publish is not a pause this TUI watched happen.
	restored, _ := runNoticeFixture(t)
	restored.draftTell = w.draftTell
	restored.noteRunMoved(prev, runNoticePanel("RUN-1", marshal.AwaitingUser, marshal.WorkModeAuto, pause))
	noRunNotice(t, told, "the pause was restored with the Board")
}

// In Manual nothing is typed into the chat: a Manual run's start and pause
// stay on the Board, in the Activity and in the inbox.
func TestManualRunStartAndPauseTypeNothing(t *testing.T) {
	w, told := runNoticeFixture(t)
	pause := &marshal.Pause{Reason: "Marshal could not merge the accepted work.", Code: marshal.CodeMergeFailed, NoticeID: "run:RUN-1:pause:1"}
	w.noteRunMoved(runNoticePanel("RUN-1", marshal.Approved, marshal.WorkModeManual, nil), runNoticePanel("RUN-1", marshal.Dispatching, marshal.WorkModeManual, nil))
	w.noteRunMoved(runNoticePanel("RUN-1", marshal.Dispatching, marshal.WorkModeManual, nil), runNoticePanel("RUN-1", marshal.AwaitingUser, marshal.WorkModeManual, pause))
	noRunNotice(t, told, "the run is a Manual run")
}

// A long reason is cut and kept on one line; the full text is in the inbox.
func TestRunPausedNoticeIsBoundedAndOneLine(t *testing.T) {
	got := runPausedNotice(marshal.Pause{Reason: "first line\nsecond line " + strings.Repeat("x", 2000), Resolutions: []string{strings.Repeat("y", 2000)}}, 1)
	if strings.ContainsAny(got, "\n\r") || !strings.HasSuffix(got, ownerContinueGuidance) || len(strings.TrimSuffix(got, ownerContinueGuidance)) > 2*runNoticeTextLimit+400 {
		t.Fatalf("pause notice is %d bytes or holds a line break", len(got))
	}
	if !strings.HasPrefix(got, "[Marshal] The run paused: first line second line ") || !strings.Contains(got, marshalInboxFile) {
		t.Fatalf("pause notice: %.120q", got)
	}
}

// A resume that fails the same way pauses the run again. The second notice
// for the same reason tells the Marshal to stop resuming and go to the
// person: told only "the run paused", the Marshal resumed it again each
// time, and the chat filled with the same notice and the same retry.
func TestRunPausedAgainForTheSameReasonStopsTheRetries(t *testing.T) {
	w, told := runNoticeFixture(t)
	pauseNo := func(n string) *marshal.Pause {
		return &marshal.Pause{Reason: "the verifier produced no result: command permission denied", Code: marshal.CodeVerificationFailed,
			Resolutions: []string{"inspect the verification error, then /marshal resume to rerun verification"}, NoticeID: "run:RUN-1:pause:" + n}
	}
	running := func() *MarshalPanel { return runNoticePanel("RUN-1", marshal.Verifying, marshal.WorkModeAuto, nil) }
	w.noteRunMoved(nil, running())

	w.noteRunMoved(running(), runNoticePanel("RUN-1", marshal.AwaitingUser, marshal.WorkModeAuto, pauseNo("1")))
	if got := nextRunNotice(t, told); !strings.Contains(got, "The run paused: the verifier produced no result") || strings.Contains(got, "Do not resume") {
		t.Fatalf("first pause notice: %q", got)
	}
	w.noteRunMoved(running(), runNoticePanel("RUN-1", marshal.AwaitingUser, marshal.WorkModeAuto, pauseNo("2")))
	got := nextRunNotice(t, told)
	for _, want := range []string{"paused again for the same reason (2 times in a row)", "Do not resume it again on your own", "Tell the person now what failed and what they can do"} {
		if !strings.Contains(got, want) {
			t.Fatalf("repeated pause notice lacks %q: %q", want, got)
		}
	}
	// Another cause starts the count again.
	other := &marshal.Pause{Reason: "Marshal could not merge the accepted work.", Code: marshal.CodeMergeFailed, NoticeID: "run:RUN-1:pause:3"}
	w.noteRunMoved(running(), runNoticePanel("RUN-1", marshal.AwaitingUser, marshal.WorkModeAuto, other))
	if got := nextRunNotice(t, told); strings.Contains(got, "again") || strings.Contains(got, "Do not resume") {
		t.Fatalf("a pause for another reason was counted as a repeat: %q", got)
	}
}

// A pause is known by its notice ID. One published without an ID is known by
// what it says: the same pause published again with its ID is not told
// twice, and the same failure met again after the run went on is told again.
func TestPauseWithoutNoticeIDIsToldOncePerPause(t *testing.T) {
	w, told := runNoticeFixture(t)
	pause := func(id string) *marshal.Pause {
		return &marshal.Pause{Reason: "Marshal could not review the handed-in work.", Code: marshal.CodeReviewFailed, TaskID: "top-words", NoticeID: id}
	}
	running := func() *MarshalPanel { return runNoticePanel("RUN-1", marshal.Reviewing, marshal.WorkModeAuto, nil) }
	paused := func(id string) *MarshalPanel {
		return runNoticePanel("RUN-1", marshal.AwaitingUser, marshal.WorkModeAuto, pause(id))
	}
	w.noteRunMoved(nil, running())

	w.noteRunMoved(running(), paused(""))
	if got := nextRunNotice(t, told); !strings.Contains(got, "The run paused: Marshal could not review the handed-in work.") {
		t.Fatalf("pause notice: %q", got)
	}
	w.noteRunMoved(paused(""), paused(""))
	w.noteRunMoved(paused(""), paused("run:RUN-1:pause:1"))
	w.noteRunMoved(&MarshalPanel{RunID: "RUN-1", State: marshal.AwaitingUser, Note: "resume failed"}, paused("run:RUN-1:pause:1"))
	noRunNotice(t, told, "the same pause was published again, then with its notice ID")

	w.noteRunMoved(paused("run:RUN-1:pause:1"), running())
	w.noteRunMoved(running(), paused(""))
	if got := nextRunNotice(t, told); !strings.Contains(got, "paused again for the same reason (2 times in a row)") {
		t.Fatalf("the run went on and paused again without a notice ID: %q", got)
	}
}

// A wait for the Marshal's own go-ahead is a pause like any other: the chat
// is told, so the Marshal decides instead of leaving the run waiting.
func TestApprovalWaitPauseReachesTheMarshalChat(t *testing.T) {
	w, told := runNoticeFixture(t)
	wait := &marshal.Pause{Reason: "A task is waiting for the Marshal's go-ahead.", Code: marshal.CodeApprovalWait, NoticeID: "run:RUN-1:pause:2",
		Resolutions: []string{"The Marshal decides the approval; the run continues by itself."}}
	w.noteRunMoved(runNoticePanel("RUN-1", marshal.Dispatching, marshal.WorkModeAuto, nil), runNoticePanel("RUN-1", marshal.AwaitingUser, marshal.WorkModeAuto, wait))
	if got := nextRunNotice(t, told); !strings.Contains(got, "The run paused: A task is waiting for the Marshal's go-ahead.") {
		t.Fatalf("approval wait notice: %q", got)
	}
}

// A stop after returns by the architecture check counts the returns in its
// reason ("2 times", then "3 times"). The count is not another cause: the
// same task stopped for the same use again, so the Marshal is told to stop
// resuming and go to the person.
func TestRunPausedAgainWithAHigherCountIsTheSameReason(t *testing.T) {
	w, told := runNoticeFixture(t)
	pauseNo := func(n, returns string) *marshal.Pause {
		return &marshal.Pause{Code: marshal.CodeReworkLimit, TaskID: "top-words-test", NoticeID: "run:RUN-1:pause:" + n,
			Reason: "the architecture check returned task top-words-test " + returns + " times, not a failed test or review: test/top-words.test.js uses count-words with no link"}
	}
	running := func() *MarshalPanel { return runNoticePanel("RUN-1", marshal.Reviewing, marshal.WorkModeAuto, nil) }
	w.noteRunMoved(nil, running())

	w.noteRunMoved(running(), runNoticePanel("RUN-1", marshal.AwaitingUser, marshal.WorkModeAuto, pauseNo("1", "2")))
	if got := nextRunNotice(t, told); !strings.Contains(got, "The run paused: the architecture check returned task top-words-test 2 times") || strings.Contains(got, "Do not resume") {
		t.Fatalf("first pause notice: %q", got)
	}
	w.noteRunMoved(running(), runNoticePanel("RUN-1", marshal.AwaitingUser, marshal.WorkModeAuto, pauseNo("2", "3")))
	got := nextRunNotice(t, told)
	for _, want := range []string{"paused again for the same reason (2 times in a row)", "returned task top-words-test 3 times", "Do not resume it again on your own"} {
		if !strings.Contains(got, want) {
			t.Fatalf("repeated pause notice lacks %q: %q", want, got)
		}
	}
	// Another task stopped the same way is another cause.
	other := pauseNo("3", "2")
	other.TaskID = "top-words"
	w.noteRunMoved(running(), runNoticePanel("RUN-1", marshal.AwaitingUser, marshal.WorkModeAuto, other))
	if got := nextRunNotice(t, told); strings.Contains(got, "again for the same reason") || strings.Contains(got, "Do not resume") {
		t.Fatalf("a stop of another task was counted as a repeat: %q", got)
	}
}

// Two waits for two different approvals (run the task, then let its worker
// reach its provider) are two questions, not one resume that did not help.
// Counted as a repeat, the second told the Marshal not to resume after it
// had approved, and the owner had to press Enter in Auto.
func TestApprovalWaitsForDifferentApprovalsAreNotARepeat(t *testing.T) {
	w, told := runNoticeFixture(t)
	wait := func(n, approval string) *marshal.Pause {
		return &marshal.Pause{Reason: "A task is waiting for the Marshal's go-ahead.", Code: marshal.CodeApprovalWait, NoticeID: "run:RUN-1:pause:" + n,
			Resolutions: []string{"The Marshal decides the approval; the run continues by itself."},
			Detail:      "process 05: approval " + approval + " required; use /marshal approve-task " + approval + ", then /marshal resume"}
	}
	running := func() *MarshalPanel { return runNoticePanel("RUN-1", marshal.Dispatching, marshal.WorkModeAuto, nil) }
	w.noteRunMoved(nil, running())
	w.noteRunMoved(running(), runNoticePanel("RUN-1", marshal.AwaitingUser, marshal.WorkModeAuto, wait("1", "app-run-task")))
	nextRunNotice(t, told)
	w.noteRunMoved(running(), runNoticePanel("RUN-1", marshal.AwaitingUser, marshal.WorkModeAuto, wait("2", "app-reach-provider")))
	if got := nextRunNotice(t, told); strings.Contains(got, "again for the same reason") || strings.Contains(got, "Do not resume") {
		t.Fatalf("a wait for another approval was counted as a repeat: %q", got)
	}
	w.noteRunMoved(running(), runNoticePanel("RUN-1", marshal.AwaitingUser, marshal.WorkModeAuto, wait("3", "app-reach-provider")))
	if got := nextRunNotice(t, told); !strings.Contains(got, "again for the same reason") {
		t.Fatalf("the same approval waiting again is a repeat: %q", got)
	}
}
