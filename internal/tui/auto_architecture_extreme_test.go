//go:build !governed

package tui

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/webboard"
)

func TestAutoArchitectureHasOneOwnerPath(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "auto-architecture-path")
	defer w.Close()
	w.mu.Lock()
	w.state.Goal = model.GoalContract{}
	w.mu.Unlock()
	contract := &gateContract{ID: "architecture", Revision: 2, Digest: "revision-2"}
	w.gateContractSource = func(context.Context) (*gateContract, error) { return contract, nil }
	w.refreshGates(t.Context())
	d := w.architectureDecision(w.ownerGates(nil)[0], time.Now())
	if !strings.Contains(d.card.Title, "Review and Accept revision 2") || !strings.Contains(d.card.Link, "#architecture") {
		t.Fatalf("architecture path: %+v", d.card)
	}
	opened, err := url.Parse(d.card.Link)
	if err != nil {
		t.Fatal(err)
	}
	board, err := w.webBoardServer()
	if err != nil {
		t.Fatal(err)
	}
	spend := httptest.NewRequest(http.MethodPost, "http://"+board.Addr()+"/api/session", nil)
	spend.Header.Set("Authorization", "Bearer "+opened.Query().Get("t"))
	spend.Header.Set("Origin", "http://"+board.Addr())
	response := httptest.NewRecorder()
	board.Handler().ServeHTTP(response, spend)
	if response.Code != http.StatusOK {
		t.Fatalf("Board link refused: %d", response.Code)
	}
	if link := w.architectureDecision(w.ownerGates(nil)[0], time.Now()).card.Link; link == d.card.Link || !strings.HasSuffix(link, "#architecture") {
		t.Fatal("the terminal did not replace its spent Architecture link")
	}

	request := permission.Request{Kind: "marshal-command", Object: "/marshal approve", RunID: "run"}
	w.permissions.mu.Lock()
	w.permissions.inbox = append(w.permissions.inbox, request)
	w.permissions.mu.Unlock()
	if gates := w.ownerGates(nil); len(gates) != 1 || !gates[0].next {
		t.Fatalf("architecture was not queued after plan approval: %+v", gates)
	}
	w.permissions.mu.Lock()
	w.permissions.inbox = nil
	w.permissions.mu.Unlock()
	if gates := w.ownerGates(nil); len(gates) != 1 || gates[0].title != "Review and Accept revision 2" {
		t.Fatalf("architecture did not follow plan approval: %+v", gates)
	}
}

func TestAutoArchitectureWebOpenWithDeliveryStop(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "auto-architecture-open")
	defer w.Close()
	contract := &gateContract{ID: "architecture", Revision: 2, Digest: "revision-2"}
	w.gateContractSource = func(context.Context) (*gateContract, error) { return contract, nil }
	w.gates.contract = contract
	start := architectureContractReviewStart
	t.Cleanup(func() { architectureContractReviewStart = start })
	t.Cleanup(w.Close)
	architectureContractReviewStart = func(_ *Workspace, _ context.Context, _ *app.Runtime, digest string) (*app.ArchitectureReviewSession, error) {
		return &app.ArchitectureReviewSession{URL: "http://127.0.0.1:9090/?token=" + strings.Repeat("a", 64), Done: make(chan struct{}), SourceContractDigest: digest}, nil
	}
	stop := &control.MarshalDeliveryStop{Reason: "Delivery needs an accepted architecture.", Next: "Open Architecture.", RetryClose: true}
	w.state.Marshal = hostMarshalPanel(control.MarshalExecutionState{RunID: "run", Run: marshal.Run{State: marshal.Verifying}, Error: stop.Reason, DeliveryStop: stop}, "codex")
	f := webboard.FromBoard(w.webBoardFrame())
	if f.Decision == nil || f.Paused == nil {
		t.Fatalf("expected a decision and delivery stop, got %+v %+v", f.Decision, f.Paused)
	}
	res, _, _ := w.webActNow(webboard.Action{Kind: "decide", Card: webboard.CardID(f), Revision: f.Decision.Revision, Choice: "architecture.open"})
	if res.Status != "started" {
		t.Fatalf("open review: %+v", res)
	}
}

func TestAutoArchitectureEmbeddedReviewReplacesAcceptedRevision(t *testing.T) {
	w, rt := receiptTestWorkspace(t, "auto-embedded-review")
	ctx := t.Context()
	settings, err := rt.Store().GetMarshalSettings(ctx, rt.ProjectID())
	if err != nil {
		t.Fatal(err)
	}
	settings.Value.WorkMode = marshal.WorkModeAuto
	if _, err := rt.Store().SetMarshalSettings(ctx, rt.ProjectID(), settings.Value, settings.Revision); err != nil {
		t.Fatal(err)
	}
	root := rt.ProjectRoot()
	write := func(name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte("print('hello')\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	openAndAccept := func(want string) {
		t.Helper()
		w.refreshGates(ctx)
		var link string
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			var ok, readOnly bool
			link, readOnly, ok = w.webArchitectureReview()
			if ok && !readOnly {
				break
			}
			link = ""
			time.Sleep(20 * time.Millisecond)
		}
		if link == "" {
			w.gates.mu.Lock()
			prepare := w.gates.prepare
			w.gates.mu.Unlock()
			t.Fatalf("pending revision never reached the embedded review: %+v", prepare)
		}
		review, err := url.Parse(link)
		if err != nil {
			t.Fatal(err)
		}
		board, err := w.webBoardServer()
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.Get(review.String())
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK || !strings.Contains(resp.Header.Get("Content-Security-Policy"), "http://"+board.Addr()) {
			t.Fatalf("review did not allow its Board origin: %d", resp.StatusCode)
		}
		if status, result := submitBrowserArchitectureAccept(t, link); status != http.StatusOK || string(result["approved"]) != "true" {
			t.Fatalf("embedded Accept: %d %v", status, result)
		}
		deadline = time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if _, digest := rt.AcceptedArchitecture(ctx); digest == want {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("embedded Accept did not activate %s: %+v", want, w.noteList())
	}
	write("hello.py")
	first, err := rt.RegisterProjectStructureDraft(ctx)
	if err != nil || !first.Registered {
		t.Fatalf("first draft: %+v %v", first, err)
	}
	openAndAccept(first.Digest)
	write("farewell.py")
	second, err := rt.RegisterProjectGeneratedRevision(ctx, nil)
	if err != nil || !second.Registered {
		t.Fatalf("second draft: %+v %v", second, err)
	}
	openAndAccept(second.Digest)
}
