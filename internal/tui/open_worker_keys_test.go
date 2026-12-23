//go:build linux

package tui

import (
	"net"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/store"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
)

// workerBox is the name on the open worker box, "" when none is open.
func workerBox(w *Workspace) string {
	if w.boardUI.worker == nil || !strings.HasPrefix(w.boardAnswerText(), workerTranscriptTitle) {
		return ""
	}
	return w.boardUI.worker.name
}

// Enter on the row of a worker on the Run page opens that worker, and Esc
// closes the box, not the page.
func TestEnterOnAWorkerRowOpensItsOutput(t *testing.T) {
	w, _ := boardWorkspace(t)
	t.Cleanup(w.Close)
	w.homeBoard = true
	w.permissions.inbox = nil
	w.boardUI.homePage = homePageRun
	frameText(w, 170, 45)
	for _, lane := range w.marshalPanel().Board.Lanes {
		row := "lane:" + lane.Worker
		at := slices.Index(w.boardUI.homePageState.ids, row)
		if at < 0 {
			t.Fatalf("the Run page has no %q: %q", row, w.boardUI.homePageState.ids)
		}
		for step := 0; w.boardUI.homePageState.selIdx != at; step++ {
			if step > len(w.boardUI.homePageState.ids) {
				t.Fatalf("j and k do not reach %q", row)
			}
			key := "j"
			if w.boardUI.homePageState.selIdx > at {
				key = "k"
			}
			statusPress(t, w, key)
			frameText(w, 170, 45)
		}
		statusPress(t, w, "\r")
		text := frameText(w, 170, 45)
		if got := workerBox(w); !strings.Contains(got, lane.Worker) || !strings.Contains(got, lane.TaskID) || !strings.Contains(text, lane.TaskID) {
			t.Fatalf("Enter on %q opened %q:\n%s", row, got, text)
		}
		statusPress(t, w, "\x1b")
		frameText(w, 170, 45)
		if workerBox(w) != "" || w.boardUI.homePage != homePageRun {
			t.Fatalf("after Esc the box is %q on page %q", workerBox(w), w.boardUI.homePage)
		}
	}
}

// Two clicks on Open worker in the action palette open it: the first selects.
func TestClickOpensAWorkerFromThePalette(t *testing.T) {
	w, _ := boardWorkspace(t)
	t.Cleanup(w.Close)
	w.homeBoard = true
	w.permissions.inbox = nil
	lane := w.marshalPanel().Board.Lanes[1]
	statusPress(t, w, "\x0b")
	for _, r := range "Open worker" {
		statusPress(t, w, string(r))
	}
	want := slices.IndexFunc(w.palette.filtered, func(a PaletteAction) bool { return a.ID == "worker.pane/"+lane.Worker })
	if want < 0 {
		t.Fatalf("the palette does not offer %s", lane.Worker)
	}
	if w.palette.Selected() == want {
		statusPress(t, w, "\x1b[B")
	}
	hit, ok := v2Hit(t, w, hitPaletteRow, strconv.Itoa(want))
	if !ok {
		t.Fatalf("the row of %s cannot be clicked:\n%s", lane.Worker, plainFrame(w, 170, 45))
	}
	press := func() {
		w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyMouse, MouseRow: hit.row + 1, MouseColumn: hit.x0 + 1})
		frameText(w, 170, 45)
	}
	press()
	if !w.palette.IsOpen() || w.palette.Selected() != want || workerBox(w) != "" {
		t.Fatalf("the first click did more than select: open %v, box %q", w.palette.IsOpen(), workerBox(w))
	}
	press()
	if got := workerBox(w); w.palette.IsOpen() || !strings.Contains(got, lane.Worker) || !strings.Contains(got, lane.TaskID) {
		t.Fatalf("the second click opened %q", got)
	}
}

// A worker's request for the network is answered while the output of that worker
// is open. The governed edition counts it above the output and asks the owner on
// a card behind it; the default edition asks nobody, and the output stays.
func TestNetworkRequestIsAnsweredWhileAWorkerIsOpen(t *testing.T) {
	answers := []bool{true, false}
	if editionExtreme {
		answers = answers[:1]
	}
	for _, allow := range answers {
		t.Run(map[bool]string{true: "allow", false: "deny"}[allow], func(t *testing.T) {
			w, runtime := realControlWorkspace(t, "SESSION-open-worker")
			enableManualPlanningForTest(t, w) // in Auto the runtime may answer it
			w.screen = NewScreen(NewTerminal(strings.NewReader(""), &strings.Builder{}))
			w.homeBoard = true
			w.theme = NewTheme(ThemeNoColor, true, false)
			w.endOpening()
			w.startPermissionQueue()
			layout, err := project.Discover(runtime.ProjectRoot())
			if err != nil {
				t.Fatal(err)
			}
			st, err := store.Open(t.Context(), layout.Database)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = st.Close() })
			socket := filepath.Join(t.TempDir(), "proxy.sock")
			listener, err := net.Listen("unix", socket)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = listener.Close() })
			go func() {
				for {
					conn, err := listener.Accept()
					if err != nil {
						return
					}
					_ = conn.Close()
				}
			}()
			for _, e := range []events.Event{
				{ID: "scope", Type: events.EventTypeNetworkEgressRequested, Data: map[string]any{"source": "run scope", "allowed_endpoints": []string{}}},
				{ID: "refusal", Type: events.EventTypeNetworkEgressNotification, Data: map[string]any{"endpoint": "example.com:443", "message": "codex wants to reach example.com:443. Allow?"}},
			} {
				e.Subject, e.TaskID, e.RunID, e.At = "codex", "TASK-net", "RUN-net", time.Now().UTC()
				e.Data["scope_socket"], e.Data["worker"], e.Data["provider"] = socket, "codex", "check"
				if _, err := st.Append(t.Context(), e); err != nil {
					t.Fatal(err)
				}
			}
			p := newMarshalPanel("RUN-net", "codex", fakeRun(), "running")
			p.Board.Lanes = []boardmodel.Lane{{Worker: "codex", Provider: "codex", TaskID: "TASK-net"}}
			w.setMarshalPanel(p)

			w.openWorkerFromPalette("codex")
			frameText(w, 170, 45)
			if workerBox(w) == "" {
				t.Fatal("no worker is open")
			}
			alerts, err := runtime.EgressNotifications(t.Context())
			if err != nil || len(alerts) != 1 {
				t.Fatalf("the worker's request: %+v %v", alerts, err)
			}
			if err := w.deliverEgressAlert(alerts[0]); err != nil {
				t.Fatal(err)
			}
			decided := func() []model.Event {
				all, err := runtime.Store().ListEvents(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				return slices.DeleteFunc(all, func(e model.Event) bool {
					return e.Type != "PERMISSION_DECIDED" || e.Data["kind"] != "network"
				})
			}
			if editionExtreme {
				chatWaitFor(t, "the decision of the runtime", func() bool {
					if len(w.boardInbox()) != 0 {
						t.Fatal("the default edition asks the owner")
					}
					return len(decided()) == 1
				})
				if by := decided()[0].Data["decided_by"]; by != "marshal-runtime" {
					t.Fatalf("decided by %v", by)
				}
				frameText(w, 170, 45)
				if workerBox(w) == "" {
					t.Fatal("the decision closed the worker")
				}
				return
			}
			chatWaitFor(t, "the card", func() bool { return len(w.boardInbox()) == 1 })
			if text := frameText(w, 170, 45); workerBox(w) == "" || !strings.Contains(text, "inbox ") {
				t.Fatalf("the open worker hides that something waits:\n%s", text)
			}
			answer := map[bool]string{true: "y", false: "n"}[allow]
			if text := frameText(w, 170, 45); !strings.Contains(text, "Esc show the card that waits") || strings.Contains(text, "n no") {
				t.Fatalf("the keys of a covered card are offered:\n%s", text)
			}
			// The first press only uncovers the request: it was not on the screen.
			statusPress(t, w, answer)
			if text := frameText(w, 170, 45); workerBox(w) != "" || !strings.Contains(text, "example.com") {
				t.Fatalf("the request is not on the screen:\n%s", text)
			}
			time.Sleep(2 * keySettle)
			if len(w.boardInbox()) != 1 || len(decided()) != 0 {
				t.Fatal("a request that was covered got an answer")
			}
			statusPress(t, w, answer)
			chatWaitFor(t, "the answer", func() bool { return len(w.boardInbox()) == 0 })
			history, err := st.EgressControlEvents(t.Context(), "RUN-net", 0)
			if err != nil {
				t.Fatal(err)
			}
			granted := slices.ContainsFunc(history, func(e events.Event) bool { return e.Type == events.EventTypeNetworkEgressGranted })
			// Without a yes the proxy keeps refusing; there is nothing to tell it.
			if granted != allow || allow && runtime.EgressRequestPending("RUN-net", "example.com:443") {
				t.Fatalf("allow %v: granted %v, history %+v", allow, granted, history)
			}
			if d := decided(); len(d) != 1 || d[0].Data["allow"] != allow {
				t.Fatalf("allow %v: the record of the decision: %+v", allow, d)
			}
		})
	}
}
