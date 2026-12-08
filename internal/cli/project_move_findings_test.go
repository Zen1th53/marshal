package cli

import (
	"bytes"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/projectid"
	"github.com/Zen1th53/marshal/internal/statepath"
)

func TestTerminalFindingCopiedProject(t *testing.T) {
	ctx := t.Context()
	root := cliRepo(t).Path()
	if _, err := app.Bootstrap(ctx, root); err != nil {
		t.Fatal(err)
	}
	rt, err := app.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rt.ImportTasks(ctx, []model.Task{{ID: "TASK-001", Title: "Document the API", Status: model.TaskReady, Risk: model.R1}}); err != nil {
		t.Fatal(err)
	}
	rt.Close()
	copyRoot := filepath.Join(t.TempDir(), "copy")
	if out, err := exec.Command("cp", "-R", root, copyRoot).CombinedOutput(); err != nil {
		t.Fatalf("copy project: %v: %s", err, out)
	}
	var stdout, stderr bytes.Buffer
	Execute(ctx, copyRoot, []string{"doctor"}, strings.NewReader(""), &stdout, &stderr)
	if got := stdout.String(); !strings.Contains(got, "copied") || !strings.Contains(got, "original") {
		t.Errorf("doctor missed copy: %q", got)
	}
	Execute(ctx, copyRoot, []string{"tui"}, strings.NewReader(""), &stdout, &stderr)
	if got := stderr.String(); !strings.Contains(got, "copied") || strings.Contains(got, "To report it") {
		t.Errorf("startup did not explain copy as a refusal: %q", got)
	}
	original, _ := projectid.LoadBinding(statepath.Path(root))
	stdout.Reset()
	stderr.Reset()
	if code := Execute(ctx, copyRoot, []string{"state", "adopt"}, strings.NewReader(""), &stdout, &stderr); code != 0 {
		t.Fatalf("adoption exited %d: %s", code, stderr.String())
	}
	unchanged, _ := projectid.LoadBinding(statepath.Path(root))
	newBinding, _ := projectid.LoadBinding(statepath.Path(copyRoot))
	if unchanged != original || newBinding.CopyID == "" || newBinding.CopyID == original.CopyID {
		t.Fatalf("original or adopted binding incorrect: %+v, %+v", unchanged, newBinding)
	}
	adopted, err := app.Open(ctx, copyRoot)
	if err != nil {
		t.Fatalf("open adopted project: %v", err)
	}
	defer adopted.Close()
	if tasks, err := adopted.Tasks(ctx); err != nil || len(tasks) != 1 || tasks[0].ID != "TASK-001" {
		t.Fatalf("adopted tasks = %+v (%v)", tasks, err)
	}
	if p, err := adopted.Store().Project(ctx); err != nil || p.Repository != adopted.ProjectRoot() {
		t.Fatalf("adopted project root = %q, want %q (%v)", p.Repository, adopted.ProjectRoot(), err)
	}
}
