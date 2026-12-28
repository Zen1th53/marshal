package marshal

import (
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/web"
	"github.com/Zen1th53/marshal/internal/work"
)

// What the page asks for with one click reaches the conversation, and what the conversation
// and the work know of each model and worker reaches the page.
func TestThePageHasWhatBelongsToEachModel(t *testing.T) {
	if !fromWebMessage(web.Message{Discuss: true}).Discuss || fromWebMessage(web.Message{}).Discuss {
		t.Error("the click for a discussion is lost, or made up")
	}
	if q := toWebQueued(conversation.Waiting{ID: "w", Discuss: true}); !q.Discuss || toWebQueued(conversation.Waiting{}).Discuss {
		t.Error("a waiting message does not say that it is to be discussed")
	}
	if e := toWebEvent(conversation.Event{Kind: conversation.Failed, Held: true, Facts: conversation.Facts{Worked: time.Second}}); !e.Held || e.Facts.Worked != time.Second {
		t.Errorf("the event is %+v", e)
	}
	turn := toWebTurn(conversation.Turn{Held: true, Facts: conversation.Facts{Worked: time.Second}, Second: &conversation.Voice{Engine: "codex"},
		SecondReply: &conversation.SecondReply{Held: true, Facts: conversation.Facts{Worked: time.Minute}}})
	if !turn.Held || turn.Facts.Worked != time.Second || turn.Second == nil || !turn.Second.Held || turn.Second.Facts.Worked != time.Minute {
		t.Errorf("the kept turn is %+v", turn)
	}
	still := time.Now()
	if !toWebRun(work.Run{Still: still}).Still.Equal(still) {
		t.Error("a worker that stands still is not told")
	}
	r, _ := beginDuo(t, t.TempDir(), t.TempDir())
	defer r.close()
	if send := r.workOfWeb().SendAgain; send == nil || send("nobody") == nil {
		t.Error("the work of nobody is sent again")
	}
}
