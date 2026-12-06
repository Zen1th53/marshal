//go:build !governed

package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/projectknowledge"
)

// Fault injection: a docs folder too large for one context packet (one
// oversized architecture document, or more architecture documents than one
// packet lists) makes project knowledge fail with its budget error. A
// Marshal turn catches it and runs without the knowledge, instead of
// failing the Auto turn.
func TestOversizedDocsNeverFailTheMarshalTurn(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("host subprocess test requires python3")
	}
	for name, docs := range map[string]map[string]string{
		"one large document": {"docs/architecture.md": "# Architecture\n" + strings.Repeat("The runtime owns every durable record.\n", 2000)},
		"too many documents": manyArchitectureDocs(101),
	} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			repo := runtimeRepo(t)
			for path, text := range docs {
				writeRepoFile(t, repo.Path(), path, text)
			}
			gitTest(t, repo.Path(), "add", "docs")
			gitTest(t, repo.Path(), "commit", "-q", "-m", "docs")
			if _, err := Bootstrap(ctx, repo.Path()); err != nil {
				t.Fatal(err)
			}
			r, err := OpenWithOptions(ctx, repo.Path(), Options{})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { r.Close() })
			if _, err := r.MarshalProjectContext(ctx, r.ProjectRoot(), "plan"); !errors.Is(err, projectknowledge.ErrContextBudget) {
				t.Fatalf("project knowledge for oversized docs = %v, want the budget error", err)
			}
			outside := t.TempDir()
			capture := filepath.Join(outside, "prompt")
			binary := filepath.Join(outside, "host-owned-cli")
			script := fmt.Sprintf("#!%s\nimport json,sys\nprompt=sys.stdin.read() if sys.argv[-1]=='-' else sys.argv[-1]\nwith open(%q,'w') as f: f.write(prompt)\nprint(json.dumps({'type':'thread.started','thread_id':'host-test-session'}))\nprint(json.dumps({'type':'item.completed','item':{'type':'agent_message','text':'{\"ok\":true}'}}))\n", python, capture)
			if err := os.WriteFile(binary, []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
			m := &MarshalCLI{Provider: "codex", Binary: binary, ProjectContext: func(ctx context.Context, _ string, query string) (string, error) {
				return r.MarshalProjectContext(ctx, r.ProjectRoot(), query)
			}}
			var output struct {
				OK bool `json:"ok"`
			}
			if err := m.turn(requiredMarshalTestContext(t, m), "Return the plan.", `{"type":"object","properties":{"ok":{"type":"boolean"}}}`, &output); err != nil || !output.OK {
				t.Fatalf("oversized docs failed the turn: %v", err)
			}
			prompt, err := os.ReadFile(capture)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(prompt), marshalKnowledgeOversizedNote) {
				t.Fatal("the turn does not say why project knowledge is missing")
			}
		})
	}
	// Any other knowledge failure still fails the turn.
	m := &MarshalCLI{Provider: "codex", Binary: "/nonexistent", ProjectContext: func(context.Context, string, string) (string, error) { return "", errors.New("index broken") }}
	if err := m.turn(t.Context(), "Return the plan.", `{}`, &struct{}{}); err == nil || !strings.Contains(err.Error(), "index broken") {
		t.Fatalf("other knowledge failure = %v", err)
	}
}

func manyArchitectureDocs(n int) map[string]string {
	docs := map[string]string{}
	for i := 0; i < n; i++ {
		docs[fmt.Sprintf("docs/architecture/part-%03d.md", i)] = fmt.Sprintf("# Part %d\nOwns one thing.\n", i)
	}
	return docs
}

// A worker dispatch whose project knowledge is larger than one packet goes
// without it, told where to read it, instead of failing.
func TestOversizedDocsNeverFailADispatch(t *testing.T) {
	ctx := context.Background()
	r, dir := conformanceRuntime(t, true)
	s := conformanceMarshalService(t, r, dir, marshal.ReviewPolicy{Conformance: marshal.ConformanceOff}, false)
	s.ProjectContext = func(context.Context, string, string) (string, error) {
		return "", fmt.Errorf("docs: %w", projectknowledge.ErrContextBudget)
	}
	worker := s.Drivers["worker"].(driver.Governed)
	run := worker.Run
	briefs := make(chan string, 1)
	worker.Run = func(ctx context.Context, req driver.Request) ([]marshal.CommandRecord, error) {
		briefs <- req.Brief
		return run(ctx, req)
	}
	s.Drivers["worker"] = worker
	if _, err := s.StartPlanning(ctx, "run-docs", "store change", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, "run-docs"); err != nil {
		t.Fatal(err)
	}
	d, err := s.Dispatch(ctx, "run-docs", "s1", "update store")
	if err != nil {
		t.Fatalf("oversized docs failed the dispatch: %v", err)
	}
	if _, err := s.CollectHandIn(ctx, "run-docs", d); err != nil {
		t.Fatal(err)
	}
	select {
	case brief := <-briefs:
		if !strings.Contains(brief, "not included because the project's documentation is larger than one context packet") {
			t.Fatalf("brief does not say where the knowledge went: %q", brief)
		}
	default:
		t.Fatal("the worker never ran")
	}
}
