package driver

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

func TestAgyHeadlessWorkerUsesFileToolsInsteadOfDeniedShell(t *testing.T) {
	args := Agy("agy").Args(Request{Brief: "Write the marker in the assigned worktree."})
	var prompt string
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "-p" {
			prompt = args[i+1]
		}
	}
	if !strings.Contains(prompt, "file tools") || !strings.Contains(prompt, agyWorkerNote) || !strings.Contains(prompt, "Do not commit") {
		t.Fatalf("headless worker can choose unavailable shell permission: %q", prompt)
	}
	for _, a := range args {
		if a == "--dangerously-skip-permissions" {
			t.Fatal("native controls bypassed")
		}
	}
}

func TestManualAgyAllowsOrdinaryWorkerCommands(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	worktree := filepath.Join(home, "task")
	req := Request{Manual: true, Worktree: worktree, Brief: "Do the task", Task: marshal.Task{
		Checks: []marshal.Check{{Command: "test -f marker.txt"}},
	}}
	args := Agy("agy").Args(req)
	i := slices.Index(args, "--settings")
	if !marshal.ManualSafeguardsOptional {
		if i >= 0 {
			t.Fatalf("governed launch received settings: %q", args)
		}
		return
	}
	if i < 0 || i+1 >= len(args) {
		t.Fatalf("missing session settings: %q", args)
	}
	var settings struct{ Permissions struct{ Allow []string } }
	if err := json.Unmarshal([]byte(args[i+1]), &settings); err != nil {
		t.Fatal(err)
	}
	vmtest := filepath.Join(home, "Projects", ".marshal-work", "bin", "vmtest")
	for _, rule := range []string{
		"command(git branch)", "command(git branch --list)", "command(git grep *)", "command(git -C . status)",
		"command(git -C . status *)", "command(git status *)", "command(git diff *)",
		"command(go build *)", "command(go vet *)", "command(gofmt *)", "command(test -f marker.txt)",
		"command(" + vmtest + " *)", "read_file(" + worktree + "/)", "write_file(" + worktree + "/)",
	} {
		if !slices.Contains(settings.Permissions.Allow, rule) {
			t.Errorf("Manual settings lack %s", rule)
		}
	}
	for _, rule := range []string{"command(*)", "command(git *)", "command(git branch *)", "write_file(" + home + "/)"} {
		if slices.Contains(settings.Permissions.Allow, rule) {
			t.Errorf("Manual settings allow %s", rule)
		}
	}
	req.Manual = false
	auto := strings.Join(Agy("agy").Args(req), " ")
	for _, rule := range []string{"command(git branch)", "command(git branch --list)", "command(git grep *)", "command(git -C . status)"} {
		if strings.Contains(auto, rule) {
			t.Fatalf("Auto launch received Manual rule %q", rule)
		}
	}
}
