package app

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/model"
)

// The output of a call is found by the record of the call and only there: not
// in another conversation, not for a call that never ended or printed nothing,
// and not for a record that is no call. It is also there after a new process
// has opened the conversation.
func TestOutputOfACallBelongsToItsConversation(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	chat := openHostChat(t, h, "chat", newHostChatDriver(chattransport.Capabilities{Resume: true}))
	// Each stand-in provider numbers its conversations from one, so the second
	// conversation is with another provider.
	beside := newHostChatDriver(chattransport.Capabilities{})
	session, err := h.Sessions().Open(t.Context(), HostSessionStart{ID: "other", Provider: "beside", Driver: beside.factory()})
	if err != nil {
		t.Fatal(err)
	}
	(&hostChat{HostSession: session, t: t, host: h, driver: beside}).turn("elsewhere", "nothing to see")
	chat.say("one")
	chat.received("one")
	event := func(e chattransport.Event) {
		e.TurnID = "one"
		chat.see(chattransport.Observation{Generation: 1, Turn: "one", Event: &e})
	}
	call := func(id string) {
		event(chattransport.Event{Kind: chattransport.EventToolUse, ToolID: id, ToolName: "Bash", Text: id})
	}
	ended := func(id, output string) {
		event(chattransport.Event{Kind: chattransport.EventToolResult, ToolID: id, EventRecord: chattransport.EventRecord{Output: output, OutputCut: id == "cut"}})
	}
	call("printed")
	call("cut")
	ended("cut", "the end of it")
	ended("printed", "forty-two")
	call("quiet")
	ended("quiet", "")
	call("open")
	chat.driver.Finish()
	chat.idle()

	records := map[string]uint64{}
	page, err := h.operation("chat", control.ReadJournal{})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range page.Journal.Records {
		switch {
		case r.Kind == string(chattransport.EventToolUse):
			records[string(r.Call)] = r.Seq
		case r.State != "" && records["message"] == 0:
			records["message"] = r.Seq
		}
	}
	if len(records) != 5 {
		t.Fatalf("the calls are at %v", records)
	}
	check := func(when string) {
		t.Helper()
		for id, want := range map[string]string{"printed": "forty-two", "cut": "the end of it"} {
			reply, err := h.operation("chat", control.ReadOutput{Record: records[id]})
			if err != nil {
				t.Fatalf("%s, %s: %v", when, id, err)
			}
			if out := reply.Output; string(out.Text) != want || out.Shortened != (id == "cut") || out.Turn != "one" {
				t.Errorf("%s, %s: %+v", when, id, out)
			}
		}
		for _, id := range []string{"quiet", "open", "message"} {
			chat.refuses(control.ReadOutput{Record: records[id]}, model.ErrNotFound, "no output of this call is kept")
		}
		if _, err := h.operation("other", control.ReadOutput{Record: records["printed"]}); err == nil || !strings.Contains(err.Error(), "no output of this call is kept") {
			t.Errorf("%s: another conversation: %v", when, err)
		}
	}
	check("at once")
	if err := h.Sessions().CloseSession("chat"); err != nil {
		t.Fatal(err)
	}
	chat = chat.reopen(h)
	check("after a new process")
}
