package marshal

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/work"
)

// What the engine that connected the branch left open is read in the terminal too, and a result that
// does not build is not announced as a plain connection.
func TestTheTerminalShowsWhatAConnectionBroke(t *testing.T) {
	k := work.Run{ID: "r1", State: work.RunFinished, Why: "The project does not build with this connection: web/web.go:38:33.",
		Connected: &work.Connected{Built: work.CheckFailed, Said: "The Total signature change breaks the build."}}
	if why := toTerminalRun(k).Why; !strings.HasPrefix(why, k.Why) || !strings.Contains(why, "signature change breaks the build") {
		t.Errorf("%q", why)
	}
	if said := connectedNews(k); !strings.Contains(said, "does not build") || strings.Contains(said, "then accept") {
		t.Errorf("%q", said)
	}
	k.Connected.Built = work.CheckPassed
	if said := connectedNews(k); !strings.Contains(said, "is connected. Look at the changes, then accept the work.") {
		t.Errorf("%q", said)
	}
	if k.Connected = nil; toTerminalRun(k).Why != k.Why {
		t.Error("words of an engine that connected nothing")
	}
}
