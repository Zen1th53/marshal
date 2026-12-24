package tui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/permission"
)

// ownNotices are the messages that Marshal writes to its chat by itself.
// The default edition adds one, see window_own_notices_draft_test.go.
var ownNotices = map[string]func(*Workspace){
	"files changed while planning": func(w *Workspace) { w.tellMarshalGuard(context.Background(), []string{"main.go"}, "", false) },
	"the run closed": func(w *Workspace) {
		w.tellMarshalRunClosed(newMarshalPanel("RUN-closed", "claude", marshal.Run{State: marshal.Closed, TargetRef: "refs/heads/main",
			Tasks: []marshal.Task{{PlanTaskID: "T01", State: marshal.Merged}}}, ""))
	},
	"the owner closed it": func(w *Workspace) {
		w.tellMarshalClosedUndelivered(newMarshalPanel("RUN-undelivered", "claude", marshal.Run{State: marshal.Closed, TargetRef: "refs/heads/main", DeliveryKind: "not-delivered",
			Tasks: []marshal.Task{{PlanTaskID: "T01", State: marshal.Merged}}}, ""))
	},
}

// The host of an attached window sends each of these notices. The window sends
// none of them, and the window that owns the work sends each.
func TestEachNoticeIsSentByTheHostOnly(t *testing.T) {
	pair := attachedWindows(t)
	for name, tell := range ownNotices {
		t.Run(name, func(t *testing.T) {
			window, _ := pair.open(true)
			window.attached.mu.Lock()
			window.attached.view = hostView{Host: "h"}
			window.attached.mu.Unlock()
			own, _ := receiptTestWorkspace(t, "own-window")
			t.Cleanup(own.Close)
			for _, w := range []*Workspace{window, own} {
				setWorkModeQuietly(t, w, marshal.WorkModeAuto)
				tr := &typedChatTransport{}
				w.chat.mu.Lock()
				w.chat.tr, w.chat.provider, w.chat.status = tr, "claude", "live"
				w.chat.mu.Unlock()
				tell(w)
				if w == own {
					waitUntil(t, "the notice at the Marshal chat", func() bool { return tr.count() == 1 })
				}
				w.commandWG.Wait()
				w.chat.mu.Lock()
				w.chat.tr = nil
				w.chat.mu.Unlock()
				if w == window && (tr.count() != 0 || len(w.sayEchoList()) != 0) {
					t.Errorf("the window sent %q, %+v", tr.texts(), w.sayEchoList())
				}
			}
		})
	}
}

// After typed text Enter alone answers no card of any kind. The card's own key,
// then Enter, does.
func TestEnterAfterTypedTextAnswersNoRequest(t *testing.T) {
	for name, req := range map[string]permission.Request{
		"permission": {Kind: "network", Object: "one.example", Reason: "go mod download", RunID: "R-1", TaskID: "T03"},
		"sign-in":    {Kind: "credential", Object: "claude", Reason: "The check of Claude Code needs its sign-in."},
	} {
		t.Run(name, func(t *testing.T) {
			w := emptyBoardWorkspace(t)
			t.Cleanup(w.Close)
			t.Cleanup(func() { v2Cards.Delete(w) })
			w.permissions.mu.Lock()
			w.permissions.inbox = []permission.Request{req}
			w.permissions.mu.Unlock()
			paint := func() { w.paintHome(boardVisual{theme: NewTheme(ThemeNoColor, true, true), now: boardNow()}, 120, 40) }
			paint()
			c := newTypingClock(t)
			typeOnBoard(w, c, "please wait with this one", 90*time.Millisecond)
			for range 2 {
				typeOnBoard(w, c, "\n", 90*time.Millisecond)
				if got := dvOutput(w); got != boardTypedEnterNote || len(w.boardInbox()) != 1 {
					t.Fatalf("Enter after typed text: %q, %d wait", got, len(w.boardInbox()))
				}
			}
			paint()
			typeOnBoard(w, c, "y", 90*time.Millisecond)
			if len(w.boardInbox()) != 1 || w.typing.ask == nil {
				t.Fatalf("y did not ask first: %q", dvOutput(w))
			}
			typeOnBoard(w, c, "\n", 90*time.Millisecond)
			waitUntil(t, "the answer to y, then Enter", func() bool { return dvOutput(w) != boardTypedEnterNote })
			if got := dvOutput(w); strings.Contains(got, "answers nothing") {
				t.Errorf("y, then Enter: %q", got)
			}
		})
	}
}

// A failed check of any engine names it, the cause and what to do.
func TestFailedCheckOfEveryEngineSaysWhatToDo(t *testing.T) {
	names := map[string]string{"claude": "Claude", "codex": "Codex", "agy": "Antigravity", "opencode": "OpenCode"}
	if len(names) != len(v2ProviderOrder) || slices.ContainsFunc(v2ProviderOrder, func(p string) bool { return names[p] == "" }) {
		t.Fatalf("this test has %v, Marshal has %v", names, v2ProviderOrder)
	}
	for provider, name := range names {
		for _, tc := range []struct {
			err  error
			want []string
		}{
			{fmt.Errorf("%w: probe: %w", model.ErrUnavailable, context.DeadlineExceeded), []string{"did not answer Marshal's check in time", "own terminal"}},
			{fmt.Errorf("%w: failed to probe claude session: Claude Code did not start: the ACP adapter needs Node.js 22 or newer, and this machine has none.", model.ErrUnavailable), []string{"needs Node.js 22 or newer, and this machine has none. Marshal's card about the adapter has the next step. Then run"}},
			{fmt.Errorf("%w: exit status 3\nstderr: a long trace", model.ErrUnavailable), []string{"did not pass Marshal's check: exit status 3.", "update or reinstall it"}},
		} {
			command := "/harness verify " + provider
			got := plainCommandError(command, failedCheckError(provider, tc.err))
			for _, want := range append(tc.want, name, "Then run "+command+" again.") {
				if !strings.Contains(got, want) {
					t.Errorf("%s, %v: %q does not say %q", provider, tc.err, got, want)
				}
			}
			if strings.Contains(got, "long trace") || strings.Contains(got, model.ErrUnavailable.Error()+":") {
				t.Errorf("%s: %q", provider, got)
			}
		}
	}
}
