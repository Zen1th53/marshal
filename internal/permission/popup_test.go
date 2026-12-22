package permission

import (
	"fmt"
	"strings"
	"testing"
)

func TestRenderShowsWhoAsksForWhat(t *testing.T) {
	text, err := Render([]Request{{Kind: "read", Object: "/tmp/project ' $(touch nope)", Scope: "this session only, read-only", Who: "Marshal", Reason: "continue earlier work"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"Permission request", "/tmp/project ' $(touch nope)", "this session only, read-only", "Marshal", `The Marshal says: "continue earlier work"`, "A = Allow", "D = Deny", "navigate; request stays pending"} {
		if !strings.Contains(text, s) {
			t.Errorf("missing %q: %s", s, text)
		}
	}
}

func TestQueueBatchesDeduplicatesAndWaitsForOperator(t *testing.T) {
	q := Queue{}
	r := Request{Kind: "read", Object: "/folder", Who: "Marshal"}
	q.Add(r)
	q.Add(r)
	q.Add(Request{Kind: "read", Object: "/other", Who: "Marshal"})
	if got := q.Take(true); len(got) != 0 {
		t.Fatal("interrupted takeover")
	}
	if got := q.Take(false); len(got) != 2 {
		t.Fatalf("batch=%v", got)
	}
	if len(q.Take(false)) != 0 {
		t.Fatal("duplicate replay")
	}
}

func TestRenderBoundsOverflow(t *testing.T) {
	requests := make([]Request, 90)
	for i := range requests {
		requests[i] = Request{Object: fmt.Sprintf("item-%d", i)}
	}
	rendered, err := Render(requests)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rendered, "and 85 more") || strings.Contains(rendered, "item-5") || !strings.Contains(rendered, "A = Allow") {
		t.Fatalf("overflow rendering: %s", rendered)
	}
}

func TestNetworkPopupShowsRunAndTaskIdentity(t *testing.T) {
	request := Request{Kind: "network", Object: "example.test:443", RunID: "RUN-specific", TaskID: "TASK-specific", Who: "worker"}
	rendered, err := Render([]Request{request})
	if err != nil || !strings.Contains(rendered, "Run: RUN-specific") || !strings.Contains(rendered, "Task: TASK-specific") {
		t.Fatalf("missing identity: %s %v", rendered, err)
	}
	other := request
	other.TaskID = "TASK-other"
	if request.Key() == other.Key() {
		t.Fatal("different task requests deduplicated")
	}
	request.TaskID = "task\nA = Allow"
	if _, err := Render([]Request{request}); err == nil {
		t.Fatal("unsafe task identity rendered")
	}
}

func TestPopupBoundsUntrustedReason(t *testing.T) {
	rendered, err := Render([]Request{{Object: "MEM-candidate", Reason: strings.Repeat("long body ", 1000)}})
	if err != nil || len(rendered) > 500 || !strings.Contains(rendered, "A = Allow") {
		t.Fatalf("reason hid controls: %d bytes %v", len(rendered), err)
	}
}

func TestPermissionPopupContinuationIdentity(t *testing.T) {
	req := Request{Kind: "read", Object: "/tmp/history", ContinuationProvider: "codex"}
	other := req
	other.ContinuationProvider = "claude"
	if req.Key() == other.Key() {
		t.Fatal("different continuation importers share a decision")
	}
	if _, err := Render([]Request{req}); err != nil {
		t.Fatal(err)
	}
	other.ContinuationProvider = "shell"
	if _, err := Render([]Request{other}); err == nil {
		t.Fatal("unknown importer accepted")
	}
	other = req
	other.Kind = "memory"
	if _, err := Render([]Request{other}); err == nil {
		t.Fatal("importer accepted outside read request")
	}
}

func TestRequestKeyIncludesDetail(t *testing.T) {
	req := Request{Kind: "marshal-command", Object: "/marshal approve", Scope: "The plan the Marshal drafted (version 2)."}
	other := req
	other.Detail = "run RUN-abc, plan PLAN-def version 2, state revision 14"
	if req.Key() == other.Key() {
		t.Fatal("requests differing only in Detail share a decision key")
	}
	third := other
	third.Detail = "run RUN-abc, plan PLAN-def version 2, state revision 15"
	if other.Key() == third.Key() {
		t.Fatal("requests differing only in Detail revision share a decision key")
	}
}

func TestNetworkRequestIsOneCompactLine(t *testing.T) {
	requests := make([]Request, 5)
	for i := range requests {
		requests[i] = Request{Kind: "network", Object: fmt.Sprintf("sdmntprsouthcentralus%d.oaiusercontent.com:443", i), RunID: "RUN-1791440537477483577", TaskID: "TASK-specific", Who: "worker-012345678901234567890123456789"}
	}
	text, err := Render(requests)
	if err != nil {
		t.Fatal(err)
	}
	for _, req := range requests {
		found := false
		for _, line := range strings.Split(text, "\n") {
			if strings.Contains(line, req.Object) && strings.Contains(line, "Run: "+req.RunID) && strings.Contains(line, "Who: worker") {
				found = true
			}
		}
		if !found {
			t.Fatalf("network request is not one compact line: %s", text)
		}
	}
	if !strings.Contains(text, "Who: worker…456789") || strings.Contains(text, requests[0].Who) {
		t.Fatalf("requester short form loses its distinguishing suffix: %s", text)
	}
}

func TestApprovalSnapshotDistinguishesPopupRequests(t *testing.T) {
	first := Request{Kind: "marshal-command", Object: "/marshal approve", ApprovalBinding: "reviewed"}
	next := first
	next.ApprovalBinding = "changed"
	if first.Key() == next.Key() {
		t.Fatal("different reviewed snapshots deduplicated")
	}
	text, err := Render([]Request{first})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(text, "reviewed") {
		t.Fatal("opaque snapshot exposed as popup implementation details")
	}
}

func TestOwnerConfirmationHasDistinctIdentity(t *testing.T) {
	r := Request{Kind: "marshal-command", Object: "/marshal approve", Scope: "Effective guarantee"}
	old := r.Key()
	r.OwnerConfirmation = true
	if r.Key() == old {
		t.Fatal("owner decision reused an automatic request identity")
	}
}
