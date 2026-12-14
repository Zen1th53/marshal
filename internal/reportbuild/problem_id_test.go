package reportbuild

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/Zen1th53/marshal/internal/bugreport"
)

// Two submissions from one project and its one generated report get two
// ids; neither is the generated report's id, which stays in the attached
// text. A queued submission keeps its id when it is retried.
func TestProblemSubmissionsHaveTheirOwnID(t *testing.T) {
	stateDir, o := isolate(t)
	// One stored failure: every generated report about it has the same id.
	ring := &bugreport.Ring{Dir: stateDir, Now: o.Now}
	if _, err := ring.Record(bugreport.Failure{Kind: "panic", ErrorClass: "runtime.nil_deref", Command: "tui", Source: "recover",
		Stack: []string{"github.com/Zen1th53/marshal/internal/cli.Execute"}}); err != nil {
		t.Fatal(err)
	}
	in := ProblemInput{Root: o.Root, Dir: o.Dir, Environ: []string{}, Summary: "The Board froze", Attach: true}
	generated, err := Build(context.Background(), Options{Root: o.Root, Dir: o.Dir, Environ: []string{}})
	if err != nil {
		t.Fatal(err)
	}
	genID := generated.Report.ID

	first, err := PrepareProblem(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	second, err := PrepareProblem(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []ProblemDraft{first, second} {
		id := d.Payload.ID
		if !bugreport.ValidReportID(id) || id == genID {
			t.Fatalf("manual id %q (generated report %q)", id, genID)
		}
		if !strings.Contains(d.Payload.Report, genID) {
			t.Fatalf("the attached report lost its own id %q", genID)
		}
		if !strings.Contains(string(d.Body), `"id":"`+id+`"`) || !strings.HasPrefix(d.PreviewText(), "Report id: "+id+"\n") {
			t.Fatalf("preview or body does not carry %q", id)
		}
	}
	if first.Payload.ID == second.Payload.ID {
		t.Fatalf("two submissions share %q", first.Payload.ID)
	}
	if !bugreport.PublicSharing {
		return
	}

	// Offline: saved and queued under the previewed id.
	down := httptest.NewServer(http.NotFoundHandler())
	down.Close()
	t.Setenv("MARSHAL_CLOUD_ENDPOINT", down.URL)
	out, err := SendProblem(context.Background(), first, SendOptions{Root: o.Root, Dir: o.Dir})
	if err != nil {
		t.Fatal(err)
	}
	if out.ID != first.Payload.ID || !out.Queued || !strings.Contains(out.Path, first.Payload.ID) {
		t.Fatalf("saved %+v, want id %q queued", out, first.Payload.ID)
	}
	pending := PendingProblems(o.Dir)
	if len(pending) != 1 || pending[0].Draft.Payload.ID != first.Payload.ID {
		t.Fatalf("pending %+v", pending)
	}

	// The retry sends the same id; the server got it once.
	var mu sync.Mutex
	var ids []string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		var p ProblemPayload
		_ = json.Unmarshal(data, &p)
		mu.Lock()
		ids = append(ids, p.ID)
		mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
	}))
	defer up.Close()
	t.Setenv("MARSHAL_CLOUD_ENDPOINT", up.URL)
	out, err = SendProblem(context.Background(), pending[0].Draft, SendOptions{Dir: o.Dir, Queued: pending[0].Path})
	if err != nil {
		t.Fatal(err)
	}
	if out.State != ProblemStateSent || out.ID != first.Payload.ID {
		t.Fatalf("retry %+v", out)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(ids) != 1 || ids[0] != first.Payload.ID {
		t.Fatalf("endpoint got ids %v, want [%s]", ids, first.Payload.ID)
	}
	if len(PendingProblems(o.Dir)) != 0 {
		t.Fatal("the sent report is still queued")
	}
}
