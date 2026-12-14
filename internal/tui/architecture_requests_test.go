package tui

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
)

func TestArchitectureRequestBoxDeliversOnlyToAWaitingRequest(t *testing.T) {
	var box architectureRequestBox
	if box.deliver("r1", app.ArchitectureAnswer{Status: "answered"}) {
		t.Fatal("an answer to no waiting request must be refused")
	}
	ch := box.open(t.Context(), "r1").answer
	if !box.deliver("r1", app.ArchitectureAnswer{Status: "answered", Reply: "ok"}) {
		t.Fatal("the waiting request did not get its answer")
	}
	select {
	case a := <-ch:
		if a.Reply != "ok" {
			t.Fatalf("answer = %+v", a)
		}
	case <-time.After(time.Second):
		t.Fatal("answer never arrived")
	}
	if box.deliver("r1", app.ArchitectureAnswer{Status: "answered"}) {
		t.Fatal("a request is answered once")
	}
	box.open(t.Context(), "r2")
	box.close("r2")
	if box.deliver("r2", app.ArchitectureAnswer{Status: "answered"}) {
		t.Fatal("a withdrawn or timed-out request takes no answer")
	}
}

func TestArchitectureRequestMessageQuotesTheExactSelection(t *testing.T) {
	msg := architectureRequestMessage(app.ArchitectureRequest{
		ID: "req-7", Type: "change", Text: `Login must "lock" after 5 tries`, Revision: json.Number("3"),
		Source:      json.RawMessage(`{"id":"site","revision":2,"digest":"d2"}`),
		Anchor:      json.RawMessage(`{"kind":"component","id":"login"}`),
		Components:  json.RawMessage(`[{"id":"login","responsibility":"Sign in"}]`),
		Connections: json.RawMessage(`[]`),
	})
	for _, want := range []string{"## architecture request req-7", "Change request", "revision 3", `"Login must \"lock\" after 5 tries"`,
		`"components":[{"id":"login","responsibility":"Sign in"}]`, `"source_contract":{"id":"site","revision":2,"digest":"d2"}`,
		"marshal_architecture_request_answer", "marshal_project_contract_submit"} {
		if !strings.Contains(msg, want) {
			t.Errorf("message lacks %q:\n%s", want, msg)
		}
	}
	if !strings.HasPrefix(msg, "\n\n## ") {
		t.Error("an inbox entry starts a new section")
	}
}

// Issue #559: a request on a page not built from a project contract reaches
// the chat's inbox with its exact selection and the names the page shows; a
// change comes back as the revised selected objects, a comment never changes.
func TestDraftedPageRequestMessageForTheChat(t *testing.T) {
	req := app.ArchitectureRequest{
		ID: "0123456789abcdef01234567", Type: "change", Text: "Rename the catalog", Revision: json.Number("1"),
		Anchor:      json.RawMessage(`{"kind":"area","component_ids":["adapter","catalog"],"connection_ids":["e1","e2"]}`),
		Components:  json.RawMessage(`[{"id":"adapter"},{"id":"catalog"}]`),
		Connections: json.RawMessage(`[{"id":"e1"},{"id":"e2"}]`),
		About:       []string{"Adapter contract and package", "Rule catalog", "reads rules", "serves rules"},
	}
	if !req.Drafted() {
		t.Fatal("a request with no source contract is from a drafted page")
	}
	msg := architectureRequestMessage(req)
	for _, want := range []string{"## architecture request 0123456789abcdef01234567", "Change request", "About: Adapter contract and package, Rule catalog, reads rules, serves rules",
		`"component_ids":["adapter","catalog"]`, `"connections":[{"id":"e1"},{"id":"e2"}]`, "proposed_change with components and connections", "marshal_architecture_request_answer"} {
		if !strings.Contains(msg, want) {
			t.Errorf("message lacks %q:\n%s", want, msg)
		}
	}
	if strings.Contains(msg, "source_contract") || strings.Contains(msg, "marshal_project_contract_submit") {
		t.Errorf("a drafted page has no project contract to submit:\n%s", msg)
	}
	req.Type = "comment"
	if msg = architectureRequestMessage(req); !strings.Contains(msg, "never answer proposed_change") {
		t.Errorf("comment message:\n%s", msg)
	}
	line := architectureRequestLine(req, "")
	if !strings.Contains(line, "Comment about Adapter contract and package, Rule catalog, reads rules, serves rules sent to the Marshal") || !strings.Contains(line, `"Rename the catalog"`) {
		t.Errorf("chat line = %s", line)
	}
	if line = architectureRequestLine(req, "It is the YAML catalog."); !strings.Contains(line, "the Marshal answered the comment") || !strings.Contains(line, "It is the YAML catalog.") {
		t.Errorf("answer line = %s", line)
	}
}

// Issue #559: the Manual chat in a terminal pane shows only what is typed
// into it, so its turn carries the owner's words and the selected names for
// both request types; other chats get the request line with the selection.
func TestArchitectureRequestNoticeNamesTheSelectionInEveryChat(t *testing.T) {
	about := []string{"Adapter contract and package", "Rule catalog (authored YAML revisions v1-v4)", "adapter reads the rule catalog", "catalog feeds the gate"}
	for _, kind := range []struct{ typ, label string }{{"comment", "Comment"}, {"change", "Change request"}} {
		req := app.ArchitectureRequest{ID: "0123456789abcdef01234567", Type: kind.typ, Text: "Why do both read the YAML?", Revision: json.Number("1"), About: about}
		for _, manual := range []bool{true, false} {
			notice := architectureRequestNotice(req, manual)
			for _, want := range append([]string{"Why do both read the YAML?", kind.label, "0123456789abcdef01234567 with marshal_architecture_request_answer", marshalInboxFile}, about...) {
				if !strings.Contains(notice, want) {
					t.Errorf("%s manual=%v: notice lacks %q:\n%s", kind.typ, manual, want, notice)
				}
			}
			if manual && !strings.HasPrefix(notice, "Why do both read the YAML? ("+kind.label+" from the architecture page about: Adapter contract and package, ") {
				t.Errorf("%s: a Manual chat turn leads with the owner's words and names the selection:\n%s", kind.typ, notice)
			}
		}
	}
	// A request on a contract page, outside the Manual terminal, stays a nudge.
	req := app.ArchitectureRequest{ID: "req-1", Type: "comment", Text: "Why?", Source: json.RawMessage(`{"id":"c","revision":1}`)}
	if notice := architectureRequestNotice(req, false); strings.Contains(notice, "Why?") {
		t.Errorf("contract page notice = %s", notice)
	}
	if notice := architectureRequestNotice(req, true); !strings.HasPrefix(notice, "Why? (Comment from the architecture page about: the selected part) ") {
		t.Errorf("Manual notice without names = %s", notice)
	}
	// A contract page request carries About from contractFeedback, so the
	// Manual chat names the selection for both request types.
	for _, kind := range []struct{ typ, label string }{{"comment", "Comment"}, {"change", "Change request"}} {
		req := app.ArchitectureRequest{ID: "req-2", Type: kind.typ, Text: "Why?", Source: json.RawMessage(`{"id":"c","revision":1}`), About: []string{"Public API", "Order service", "places orders"}}
		want := "Why? (" + kind.label + " from the architecture page about: Public API, Order service, places orders) "
		if notice := architectureRequestNotice(req, true); !strings.HasPrefix(notice, want) {
			t.Errorf("contract page Manual notice = %s", notice)
		}
	}
}

func TestForwardedRequestTimesOutWithAPlainReason(t *testing.T) {
	var box architectureRequestBox
	ch := box.open(t.Context(), "r").answer
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	select {
	case <-ch:
		t.Fatal("no answer was sent")
	case <-ctx.Done():
	}
	if !strings.Contains(errArchitectureRequestUnanswered.Error(), "did not answer") {
		t.Fatal("timeout reason must be plain")
	}
}

func TestArchitectureExchangeReachesChatAndInboxWithSelection(t *testing.T) {
	x := app.ArchitectureExchange{RequestID: "req-9", Type: "comment", Text: "Why do both read the YAML?",
		About:     []string{"Adapter contract and package", "Rule catalog", "rules read"},
		Selection: json.RawMessage(`{"anchor":{"kind":"area","component_ids":["adapter","catalog"]}}`), Status: "sent"}
	line, inbox := architectureExchangeText(x)
	for _, want := range []string{"Comment about Adapter contract and package, Rule catalog, rules read sent to the Marshal", `"Why do both read the YAML?"`} {
		if !strings.Contains(line, want) {
			t.Errorf("chat line lacks %q: %s", want, line)
		}
	}
	for _, want := range []string{"## architecture request req-9 (sent)", `"component_ids":["adapter","catalog"]`, "no reply here is needed"} {
		if !strings.Contains(inbox, want) {
			t.Errorf("inbox entry lacks %q:\n%s", want, inbox)
		}
	}
	x.Status, x.Error = "failed", "The request to the Marshal was too large to send."
	if line, _ = architectureExchangeText(x); !strings.Contains(line, "Retry request") {
		t.Errorf("failure line = %s", line)
	}
	x.Status, x.Type, x.Reply = "proposed_change", "change", "Renamed the rule catalog."
	if line, _ = architectureExchangeText(x); !strings.Contains(line, "the Marshal answered the change request") {
		t.Errorf("answer line = %s", line)
	}
}

func TestArchitectureRequestMessageForDerivedCodeForbidsAChange(t *testing.T) {
	msg := architectureRequestMessage(app.ArchitectureRequest{
		ID: "req-8", Type: "change", Text: "Split this file", Revision: json.Number("3"),
		Source:      json.RawMessage(`{"id":"site","revision":2,"digest":"d2"}`),
		Anchor:      json.RawMessage(`{"kind":"component","id":"login"}`),
		Components:  json.RawMessage(`[{"id":"login"}]`),
		Connections: json.RawMessage(`[]`),
		Derived:     json.RawMessage(`{"part":"login","elements":[{"kind":"file","path":"login/form.go"}],"note":"derived from code, not reviewed"}`),
	})
	for _, want := range []string{"Question about code", "derived from code, not reviewed", `"path":"login/form.go"`, "Never answer proposed_change", "submit no project contract revision"} {
		if !strings.Contains(msg, want) {
			t.Errorf("message lacks %q:\n%s", want, msg)
		}
	}
	if strings.Contains(msg, "For proposed_change first submit") {
		t.Error("a derived request must not invite a contract revision")
	}
}
