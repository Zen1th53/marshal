package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
	"github.com/Zen1th53/marshal/internal/webboard"
)

func TestWebWordsTerminalPrompt(t *testing.T) {
	// Since v0.9.8 ("The first launch cannot be answered by typing") a
	// folder-trust prompt is named as that (chatTrustWords); any other
	// question keeps the generic words.
	const trust = " asks whether you trust this folder"
	const question = " is asking a question in the terminal chat"
	for _, tc := range []struct{ provider, name, prompt, words string }{
		{"claude", "Claude", "Quick safety check: Is this a project you created or one you trust?\n❯ 1. Yes, I trust this folder\n  2. No, exit", trust},
		{"codex", "Codex", "Do you trust the contents of this directory?\n› 1. Yes, continue\nPress enter to continue", trust},
		{"agy", "Antigravity", "Do you trust the contents of this project?\n❯ Yes, I trust this folder\n  No, exit", trust},
		{"opencode", "OpenCode", "Which option should I use?\n1. Keep it\n2. Change it\n↑↓ select    enter submit    esc dismiss", question},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			w := emptyBoardWorkspace(t)
			defer w.Close()
			const pane = "%7829"
			w.tmuxActiveWins["marshal-chat"] = &activeTmuxAgent{paneID: pane, provider: tc.provider}
			w.chatRun = func(_ context.Context, args ...string) ([]byte, error) {
				if args[0] == "capture-pane" {
					return []byte(tc.prompt), nil
				}
				return []byte(pane + " 0 0\n"), nil
			}
			setPrompt := func(wait chatWait) {
				w.tmuxMu.Lock()
				w.tmuxActiveWins["marshal-chat"].chatPrompt = wait
				w.tmuxMu.Unlock()
			}
			setPrompt(chatWaitingFor(tc.prompt))
			board := w.webBoardFrame()
			want := tc.name + tc.words
			if line, needs := homeFromYou(board, homePrimary{}); !needs || !strings.Contains(line, want) {
				t.Fatalf("terminal prompt missing: %q", line)
			}
			got := webboard.FromBoard(board).NowLine
			if !strings.Contains(got.ChatPrompt, want) || got.FromYouOK || got.ChatAsked {
				t.Fatalf("web prompt missing: %+v", got)
			}
			if res := w.webDeliverChat("hello"); res.Status != "queued" || !strings.Contains(res.Text, "Your message will wait until you answer.") {
				t.Fatalf("queue does not explain the block: %+v", res)
			}
			setPrompt(chatWaitNone)
			if got := webboard.FromBoard(w.webBoardFrame()).NowLine; got.ChatPrompt != "" {
				t.Fatalf("stale prompt: %+v", got)
			}
		})
	}
}

func TestWebWordsAnswersTypedPlannerQuestion(t *testing.T) {
	w := emptyBoardWorkspace(t)
	defer w.Close()
	const question = "Which branch should the run use?"
	w.openAsk(marshalProposal{action: "ask", question: question,
		choices: `[{"key":"enter","label":"use this branch"},{"key":"l","label":"leave it"}]`})
	var sent string
	ledger := w.askLedger()
	ledger.mu.Lock()
	ledger.deliverHook = func(_ context.Context, _ askRecord, label string) error {
		sent = label
		return nil
	}
	ledger.mu.Unlock()
	f := webboard.FromBoard(w.webBoardFrame())
	if f.Decision == nil || f.Decision.Kind != decisionAsk || !strings.Contains(f.Decision.Title, question) {
		t.Fatalf("question missing: %+v", f.Decision)
	}
	res := w.webBoardAct(t.Context(), webboard.Action{Kind: "decide", Card: webboard.CardID(f),
		Choice: "card.choose", Value: "ask:1", Revision: f.Decision.Revision})
	if res.Status != "done" || sent != "leave it" || w.currentAsk() != nil {
		t.Fatalf("answer = %+v, sent %q, pending %+v", res, sent, w.currentAsk())
	}
}

func TestWebWordsManualReviewStage(t *testing.T) {
	task := marshal.Task{PlanTaskID: "task", State: marshal.Merged}
	in := flowIn{hasRun: true, manual: true, now: time.Now(), run: marshal.Run{State: marshal.Closed, Tasks: []marshal.Task{task}}}
	counts := taskCounts{merged: 1, total: 1}
	in.v.board.Events = []events.Event{{Type: events.EventTypeMarshalTaskAccepted, TaskID: "task", Data: map[string]any{"review_omitted": true}}}
	if got := flowStages(in, counts)[stageRev]; got.State != "skipped" {
		t.Fatalf("review shown as done without evidence: %+v", got)
	}
	in.v.board.Events[0].Data["review_omitted"] = false
	if got := flowStages(in, counts)[stageRev]; got.State != "done" {
		t.Fatalf("recorded review missing: %+v", got)
	}
	in.v.board.Events = append(in.v.board.Events, events.Event{
		Type: events.EventTypeMarshalTaskMerged, TaskID: "task", At: in.now,
		Data: map[string]any{"candidate": "existing", "expected_head": "existing"},
	})
	in.v.board.Tasks = []boardmodel.TaskRow{{ID: "task", State: boardmodel.TaskMerged}}
	if rows := flowTasks(in); rows[0].Note != "Already integrated" {
		t.Fatalf("task does not explain the integration result: %+v", rows)
	}
	if _, total := throughput(in.v.board.Events, "", in.now); total != 0 {
		t.Fatalf("chart counted an integration that did not create a commit: %d", total)
	}
}

func TestWebWordsArchitectureAcceptDuringFeedback(t *testing.T) {
	w := emptyBoardWorkspace(t)
	defer w.Close()
	// Since 1.0.2 the Accept is offered only when the review can be opened:
	// the pending revision's review is up.
	w.gates.contract = &gateContract{ID: "architecture", Revision: 1, Digest: "contract-1"}
	openReviewForTest(t, w, "contract-1")
	w.arch.snap = archSnapshot{Loaded: true, Status: app.ArchitectureStatus{Exists: true, Revision: 1, Answering: true}}
	f := webboard.FromBoard(w.webBoardFrame())
	if !f.NowLine.ArchitecturePending || f.Decision != nil && f.Decision.Kind == decisionArchitecture {
		t.Fatalf("pending acceptance disappeared while answering: %+v, %+v", f.NowLine, f.Decision)
	}
	w.arch.snap.Status.Answering = false
	w.setMarshalPanel(newMarshalPanel("prior-run", "claude", marshal.Run{State: marshal.Closed, DeliveryKind: "manual_unverified"}, ""))
	line, needs := homeFromYou(w.webBoardFrame(), homePrimary{})
	if !needs || !strings.Contains(strings.ToLower(line), "accept") {
		t.Fatalf("terminal From you = %q, %t", line, needs)
	}
	w.arch.snap.Status.OwnerAccepted = true
	if f := webboard.FromBoard(w.webBoardFrame()); f.NowLine.ArchitecturePending {
		t.Fatal("acceptance still pending after the owner accepted")
	}
}

func TestWebChatRefusalNamesNoMessage(t *testing.T) {
	for why, want := range map[string]string{
		"another chat turn is still running: message 4f1c-77 is still active":                                                                                  "still replying",
		"message 4f1c-77 has uncertain or pending delivery; /view chat pending shows its saved text; check provider history before /view chat resolve 4f1c-77": "not known whether your last message",
		"the chat closed": "the chat closed.",
	} {
		if got := webChatRefusal(why); !strings.Contains(got, want) || strings.Contains(got, "4f1c") {
			t.Errorf("%q became %q", why, got)
		}
	}
}
