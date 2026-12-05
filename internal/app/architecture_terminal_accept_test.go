package app

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
)

// The owner's Accept on the Board's architecture card is the browser's own
// Accept run in process: the same refusal, the same hooks, the same saved
// approval (source browser_operator, so every reader of an approval treats
// it alike). Before, the terminal could not accept at all.
func TestArchitectureSessionAcceptIsTheBrowserAccept(t *testing.T) {
	runtime := architectureServerRuntime(t)
	proposal := architectureServerState(t, runtime)
	response := architectureTestJSON(t, map[string]any{"status": "answered", "reply": "Fixture answer", "questions": []string{}, "architecture": proposal})
	cli, _ := architectureServerFakeCLI(t, runtime, response)
	ctx := architectureServerContext(t, runtime, cli)

	refused := ArchitectureReviewHooks{BeforeAccept: func(context.Context, json.RawMessage) error {
		return errors.New("The Marshal chat is not running. Open it in your terminal, then press Accept again.")
	}, Accepted: func(json.RawMessage) { t.Error("Accepted ran for a refused Accept") }}
	session, err := runtime.startArchitectureReview(ctx, cli, "", refused)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := session.Accept(t.Context()); err == nil || err.Error() != "The Marshal chat is not running. Open it in your terminal, then press Accept again." {
		t.Fatalf("a refused terminal Accept: %v", err)
	}
	if architectureServerGET(t, session)["approved"] != false {
		t.Fatal("a refused terminal Accept approved")
	}
	if err := session.Close(); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var before, after int
	wired := ArchitectureReviewHooks{BeforeAccept: func(context.Context, json.RawMessage) error {
		mu.Lock()
		before++
		mu.Unlock()
		return nil
	}, AcceptBlocked: func() string { return "" }, Accepted: func(json.RawMessage) {
		mu.Lock()
		after++
		mu.Unlock()
	}}
	session, err = runtime.startArchitectureReview(ctx, cli, "", wired)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := session.Accept(t.Context()); err != nil {
		t.Fatalf("terminal Accept: %v", err)
	}
	state := architectureServerGET(t, session)
	approval, _ := state["approval"].(map[string]any)
	if state["approved"] != true || approval["source"] != "browser_operator" || approval["digest"] != state["digest"] {
		t.Fatalf("saved approval differs from the browser's: %v %v", state["approved"], approval)
	}
	if err := session.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := session.Accept(t.Context()); err == nil {
		t.Fatal("a closed review accepted")
	}
	mu.Lock()
	defer mu.Unlock()
	if before != 1 || after != 1 {
		t.Fatalf("hooks ran before=%d after=%d, want 1 and 1", before, after)
	}
}
