package app

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

func TestDeniedBuildReason(t *testing.T) {
	t.Setenv("HOME", "/fixture")
	h := marshal.HandIn{Provider: "agy", BaseCommit: "base", ResultCommit: "base", PermissionDenials: []string{"read_file: /fixture/work/acme-specs/rules.txt"}}
	failure := &ManualBuildFailure{TaskID: "order-12", Reason: deniedBuildReason("order-12", h, marshal.Settings{}), Recorded: true}
	want := "order-12 build failed: agy was not allowed to read ~/work/acme-specs/rules.txt (read_file), so it stopped without changes. "
	if marshal.ManualSafeguardsOptional {
		want += "To allow it: /marshal settings worker-read-dirs ~/work/acme-specs, then /marshal build order-12."
	} else {
		want += "This edition does not let workers run commands; Marshal runs the checks at hand-in."
	}
	if failure.Error() != want {
		t.Fatalf("got %q", failure)
	}
	t.Log(failure.Error())
	h.Provider = "claude"
	h.PermissionDenials = []string{"Bash: php -v", "Read: ~/work/acme specs/rules.txt", "WebFetch: https://example.org/spec", "Edit: b", "MCP docs/find"}
	h.Claims = []string{"I need the spec."}
	got := deniedBuildReason("order-12", h, marshal.Settings{})
	t.Log(got)
	if strings.Count(got, " was not allowed to ") != 3 || !strings.Contains(got, "and 2 more; see the task's details. The worker said: I need the spec.") {
		t.Fatal(got)
	}
	if marshal.ManualSafeguardsOptional && (!strings.Contains(got, "worker-read-dirs ~/work/acme specs, then") || !strings.Contains(got, "worker-allow-commands php, then") || !strings.Contains(got, "Marshal cannot allow this for workers")) {
		t.Fatal(got)
	}
	// A long report keeps the worker's blocking sentence.
	h.Claims = []string{strings.Repeat("I inspected the project files. ", 150) + "\nBash permission was denied while generating result.txt."}
	if got := deniedBuildReason("order-12", h, marshal.Settings{}); !strings.Contains(got, "The worker said: Bash permission was denied while generating result.txt.") {
		t.Fatal(got)
	}
	h.ResultCommit = "changed"
	h.FilesTouched = []string{"a"}
	if got := deniedBuildReason("order-12", h, marshal.Settings{}); got != "" {
		t.Fatal(got)
	}
}

func TestDeniedSettings(t *testing.T) {
	if marshal.ManualSafeguardsOptional {
		settings := marshal.Settings{WorkerAllowCommands: "node", WorkerReadDirs: "~/work/shared"}
		for entry, want := range map[string]string{
			"Bash: php bin/check":               "worker-allow-commands node, php, then",
			"Read: ~/work/acme specs/rules.txt": "worker-read-dirs ~/work/shared, ~/work/acme specs, then",
			"Read: ~/.ssh/config":               "Marshal will not grant this folder",
		} {
			if got := deniedToolLine("Claude", "order-12", entry, settings); !strings.Contains(got, want) {
				t.Error(got)
			}
		}
	}
	for _, entry := range []string{"Bash: sudo tool", "Bash: cd x && /usr/bin/sudo -n tool", "Bash: doas tool"} {
		got := deniedToolLine("Claude", "order-12", entry, marshal.Settings{})
		if !strings.HasSuffix(got, ". "+marshal.RootCommandRefusal) || strings.Contains(got, "allow it") {
			t.Error(got)
		}
	}
	if deniedSetting("node,go", "php") != "node, go, php" {
		t.Fatal("missing existing settings")
	}
	for _, dir := range []string{"/", "~", "~/.ssh", "~/.config", "~/.codex/data", "~/work/.marshal/tasks"} {
		if !refusedReadFolder(dir) {
			t.Error(dir)
		}
	}
	for command, want := range map[string]string{"npx jest -t": "npx jest", "php vendor/bin/check -v": "php vendor/bin/check", "php bin/check": "php", "composer install -q": "composer install"} {
		if got := deniedPrefix(command); got != want {
			t.Error(got)
		}
	}
}
