package tui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/bugreport"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// Always send, answered in an attached window: the host sends the report, once.
func TestAlwaysSendFromAnAttachedWindowSendsTheReport(t *testing.T) {
	hits, sender, rec := crashTUIFixture(t)
	pair := attachedWindows(t)
	host := pair.board.workspace
	window, client := pair.open(true)
	host.crashAskNow()
	rec.ProjectRoot = host.providerRoot()
	data, err := json.Marshal([]bugreport.FailureRecord{rec})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sender.Dir, "failures.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	host.readCrashQuestion(crashAskParts.sender())
	host.publishHostBoardSoon()
	var d v2Decision
	waitForCrashReport(t, "the question in the window", func() bool {
		var ok bool
		d, ok = attachedCard(t, window, client, decisionCrash)
		return ok
	})
	if hits.Load() != 0 {
		t.Fatal("a report was sent before the answer")
	}
	if _, err := window.decideFromYou(t.Context(), d, true, ""); err != nil {
		t.Fatal(err)
	}
	waitForCrashReport(t, "the report", func() bool { return hits.Load() == 1 && sender.Consent() == settingscatalog.CrashReportsAlways })
	if left, _ := sender.Pending(); len(left) != 0 {
		t.Errorf("asked again: %+v", left)
	}
}

// The same answer on the card of the Web page.
func TestAlwaysSendFromTheWebPageSendsTheReport(t *testing.T) {
	hits, sender, rec := crashTUIFixture(t)
	w := emptyBoardWorkspace(t)
	w.workDir = rec.ProjectRoot
	defer w.Close()
	waitForCrashReport(t, "the question", func() bool { return w.crashAskNow() == rec.ID })
	page := webboard.FromBoard(vm.Board{Decision: w.boardDecisionCard(crashDecision(rec.ID), nil)})
	if page.Decision == nil || page.Decision.Kind != decisionCrash || hits.Load() != 0 {
		t.Fatalf("the page shows %+v; %d reports were sent", page.Decision, hits.Load())
	}
	yes := webboard.Action{Choice: fromYouChoice, Value: "allow", Revision: page.Decision.Revision}
	if res := w.webDecide(page, yes); res.Status != "done" {
		t.Fatalf("answer = %+v", res)
	}
	waitForCrashReport(t, "the report", func() bool { return hits.Load() == 1 && sender.Consent() == settingscatalog.CrashReportsAlways })
	if res := w.webDecide(page, yes); res.Status == "done" {
		t.Errorf("a closed question was answered again: %+v", res)
	}
	if hits.Load() != 1 {
		t.Errorf("%d reports were sent", hits.Load())
	}
}
