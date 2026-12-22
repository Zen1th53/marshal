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

func TestManualAgyBriefContinuesAfterDeniedCommand(t *testing.T) {
	for _, manual := range []bool{true, false} {
		prompt := Agy("agy").Args(Request{Manual: manual, Brief: "Do the task"})[1]
		want := manual && marshal.ManualSafeguardsOptional
		for _, sentence := range []string{
			"Allowed shell command families are the exact task checks, the worker test command, ordinary build, test, and formatting tools, read-only Git commands, and directory navigation and file inspection commands (cd, diff, grep, ls, cat, head, tail, wc, and pwd).",
			"Use your own file and search tools (view_file, list_dir, find_by_name, and grep_search) instead of rg, find, sed, or awk.",
			"If a shell command is denied, continue with your file tools and finish the task.",
		} {
			if strings.Contains(prompt, sentence) != want {
				t.Errorf("Manual=%t: expected brief to include %q: %t", manual, sentence, want)
			}
		}
	}
}

func TestManualAgyAllowsOrdinaryWorkerCommands(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	worktree := filepath.Join(home, "task")
	vmtest := home + "/runtests --local"
	req := Request{Manual: true, Worktree: worktree, WorkerTestCommand: vmtest, Brief: "Do the task", Task: marshal.Task{
		Checks: []marshal.Check{{Command: "test -f marker.txt"}, {Command: "git log -1 --oneline"}},
	}}
	args := Agy("agy").Args(req)
	i := slices.Index(args, "--settings")
	if !marshal.ManualSafeguardsOptional {
		var settings sessionSettings
		if i < 0 || json.Unmarshal([]byte(args[i+1]), &settings) != nil || len(settings.Permissions.Allow) != 0 || !slices.Equal(settings.Permissions.Deny, marshal.AgyRootDenyRules()) {
			t.Fatalf("governed launch settings: %q", args)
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
	for _, command := range []string{"grep", "ls", "cat", "head", "tail", "wc", "pwd"} {
		for _, rule := range []string{"command(" + command + ")", "command(" + command + " *)"} {
			if !slices.Contains(settings.Permissions.Allow, rule) {
				t.Errorf("Manual settings lack %s", rule)
			}
		}
	}
	for _, rule := range []string{
		"command(git branch)", "command(git branch --list)", "command(git grep *)", "command(git -C . status)",
		"command(git -C . status *)", "command(git status *)", "command(git diff *)",
		"command(go build *)", "command(go vet *)", "command(gofmt *)", "command(test -f marker.txt)",
		"command(" + vmtest + " *)", "command(~/runtests --local *)", "command($HOME/runtests --local *)",
		"read_file(" + worktree + "/)", "write_file(" + worktree + "/)",
	} {
		if !slices.Contains(settings.Permissions.Allow, rule) {
			t.Errorf("Manual settings lack %s", rule)
		}
	}
	for _, rule := range []string{
		"command(*)", "command(git *)", "command(git branch *)", "write_file(" + home + "/)",
		"command(test -f marker.txt *)", "command(git log -1 --oneline *)",
		"command(~/runtests *)", "command($HOME/runtests *)",
	} {
		if slices.Contains(settings.Permissions.Allow, rule) {
			t.Errorf("Manual settings allow %s", rule)
		}
	}
	for _, command := range []string{"git branch -a", "git branch -r", "git -C . diff", "git -C . log", "git log", "git log -1 --oneline", "git show"} {
		if !slices.Contains(settings.Permissions.Allow, "command("+command+")") {
			t.Errorf("Manual settings lack exact rule for %q", command)
		}
	}
	for _, command := range []string{
		"git branch feature", "git branch -d feature", "git branch -a -d feature", "git branch -r -d origin/feature",
		"git -C . commit", "git -C other diff", "git -C other log",
		"git -C . diff --output=notes.txt", "git -C . log --output=notes.txt",
		"git log --output=notes.txt", "git log -1 --oneline --output=notes.txt", "git show --output=notes.txt",
		"rg", "rg needle .", "rg --pre helper needle .",
		"find", "find . -name marker.txt", "sed", "sed -n 1p marker.txt", "awk", "awk '{print}' marker.txt",
		"xargs", "xargs wc", "tee", "tee marker.txt",
	} {
		for _, rule := range settings.Permissions.Allow {
			if rule == "command(*)" || rule == "command("+command+")" {
				t.Errorf("Manual rule %q allows %q", rule, command)
			}
			if prefix, ok := strings.CutSuffix(rule, " *)"); ok && strings.HasPrefix("command("+command, prefix+" ") {
				t.Errorf("Manual rule %q allows %q", rule, command)
			}
		}
	}
	req.Manual = false
	auto := strings.Join(Agy("agy").Args(req), " ")
	for _, check := range req.Task.Checks {
		if strings.Contains(auto, "command("+check.Command+" *)") {
			t.Errorf("Auto widened exact check %q", check.Command)
		}
	}
	for _, rule := range []string{
		"command(pwd)", "command(pwd *)",
		"command(~/runtests --local *)", "command($HOME/runtests --local *)",
		"command(git branch)", "command(git branch --list)", "command(git grep *)", "command(git -C . status)",
		"command(git branch -a)", "command(git branch -r)", "command(git -C . diff)", "command(git -C . log)",
	} {
		if strings.Contains(auto, rule) {
			t.Fatalf("Auto launch received Manual rule %q", rule)
		}
	}
	for _, rule := range []string{
		"command(git log *)", "command(git show *)", "command(test -f marker.txt)", "command(git log -1 --oneline)",
	} {
		if !strings.Contains(auto, rule) {
			t.Errorf("Auto settings lack %s", rule)
		}
	}
}

// A Manual agy worker is launched in the CLI's default mode: accept-edits
// denies a command that must run outside the CLI's sandbox even when an
// allow rule names it, which denied the project's own test command.
func TestManualAgyLaunchesWithoutAcceptEdits(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	manual := Agy("agy").Args(Request{Manual: true, Worktree: filepath.Join(home, "task"), Brief: "Do the task"})
	auto := Agy("agy").Args(Request{Worktree: filepath.Join(home, "task"), Brief: "Do the task"})
	if !slices.Contains(auto, "accept-edits") {
		t.Fatalf("Auto launch lost accept-edits: %q", auto)
	}
	if marshal.ManualSafeguardsOptional == slices.Contains(manual, "accept-edits") {
		t.Fatalf("Manual launch mode is wrong for this edition: %q", manual)
	}
}
