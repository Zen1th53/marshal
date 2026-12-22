package driver

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
)

const testCommandPrefix = `"/opt/test tools/vmtest" --local`

func TestWorkerTestCommandClaudePermission(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	checkWorkerTestPermission(t, Claude("claude"), `"~/vmtest tool" --local`,
		`Bash("`+home+`/vmtest tool" --local:*)`)
}

func TestWorkerTestCommandAgyPermission(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	checkWorkerTestPermission(t, Agy("agy"), testCommandPrefix, "command("+testCommandPrefix+" *)")
	checkWorkerTestPermission(t, Agy("agy"), `"~/vmtest tool" --local`,
		`command("`+home+`/vmtest tool" --local *)`, `command(~/"vmtest tool" --local *)`,
		`command("$HOME/vmtest tool" --local *)`)
}

func checkWorkerTestPermission(t *testing.T, worker Native, prefix string, rules ...string) {
	t.Helper()
	for _, command := range []string{"", prefix} {
		args := worker.Args(Request{Manual: true, WorkerTestCommand: command, Brief: "build"})
		i := slices.Index(args, "--settings")
		if !marshal.ManualSafeguardsOptional {
			// Only the denial of commands run as root, never an allow rule.
			var settings sessionSettings
			if i < 0 || json.Unmarshal([]byte(args[i+1]), &settings) != nil || len(settings.Permissions.Allow) != 0 || len(settings.Permissions.Deny) != len(marshal.RootCommandPrograms()) {
				t.Fatalf("governed worker got extra permissions: %q", args)
			}
			continue
		}
		if i < 0 || i+1 >= len(args) {
			t.Fatalf("worker missing session settings: %q", args)
		}
		var settings struct {
			Permissions struct{ Allow []string }
		}
		if err := json.Unmarshal([]byte(args[i+1]), &settings); err != nil {
			t.Fatal(err)
		}
		for _, rule := range rules {
			if got := slices.Contains(settings.Permissions.Allow, rule); got != (command != "") {
				t.Fatalf("unexpected rule presence %t in session settings", got)
			}
		}
	}
}

func TestWorkerTestCommandCodexPermission(t *testing.T) {
	home := t.TempDir()
	originalRules := filepath.Join(home, "rules")
	if err := os.Mkdir(originalRules, 0700); err != nil {
		t.Fatal(err)
	}
	existingRule := filepath.Join(originalRules, "default.rules")
	const existing = "prefix_rule(pattern = [\"git\",\"push\"], decision = \"forbidden\")\n"
	if err := os.WriteFile(existingRule, []byte(existing), 0600); err != nil {
		t.Fatal(err)
	}
	userHome := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	env := []string{"CODEX_HOME=" + home, "HOME=" + userHome}
	absolute := filepath.Join(userHome, "vmtest")
	for _, command := range []string{"", testCommandPrefix, "~/vmtest --local", absolute + " --local"} {
		got, cleanup, err := codexWorkerTestEnvironment(Request{WorkerTestCommand: command}, env)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := cleanup(); err != nil {
				t.Error(err)
			}
		})
		if command == "" || !marshal.ManualSafeguardsOptional {
			if !slices.Equal(got, env) {
				t.Fatalf("Codex environment changed: %q", got)
			}
			continue
		}
		session, ok := strings.CutPrefix(got[len(got)-1], "CODEX_HOME=")
		if !ok || session == home {
			t.Fatalf("worker lacks a private rules directory: %q", got)
		}
		rules, err := filepath.Glob(filepath.Join(session, "rules", "marshal-test-*.rules"))
		if err != nil || len(rules) != 1 {
			t.Fatalf("worker test rules = %q, %v", rules, err)
		}
		rule, err := os.ReadFile(rules[0])
		executables := []string{"/opt/test tools/vmtest"}
		if command != testCommandPrefix {
			executables = []string{absolute, "~/vmtest", "$HOME/vmtest"}
		}
		var want strings.Builder
		for _, executable := range executables {
			pattern, _ := json.Marshal([]string{executable, "--local"})
			want.WriteString("prefix_rule(pattern = " + string(pattern) + ", decision = \"allow\")\n")
		}
		root, _ := json.Marshal([][]string{marshal.RootCommandPrograms()})
		want.WriteString("prefix_rule(pattern = " + string(root) + ", decision = \"forbidden\", justification = \"" + marshal.RootCommandRefusal + "\")\n")
		if err != nil || string(rule) != want.String() {
			t.Fatalf("worker rule = %q, %v", rule, err)
		}
		copied, err := os.ReadFile(filepath.Join(session, "rules", "default.rules"))
		if err != nil || string(copied) != existing {
			t.Fatalf("existing rules are unavailable: %q, %v", copied, err)
		}
		if err := cleanup(); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(session); !os.IsNotExist(err) {
			t.Fatalf("session rules survived cleanup: %v", err)
		}
	}
	entries, err := os.ReadDir(originalRules)
	if err != nil || len(entries) != 1 || entries[0].Name() != "default.rules" {
		t.Fatalf("owner rules changed: %v, %v", entries, err)
	}
}

func TestWorkerTestCommandCodexKeepsRefreshedAuth(t *testing.T) {
	home := t.TempDir()
	accountAuth := filepath.Join(home, "auth.json")
	// Empty fixtures model Codex's rename without reading credential contents.
	if err := os.WriteFile(accountAuth, nil, 0600); err != nil {
		t.Fatal(err)
	}
	base := time.Now().Add(-time.Minute)
	if err := os.Chtimes(accountAuth, base, base); err != nil {
		t.Fatal(err)
	}
	env := []string{"CODEX_HOME=" + home}
	var sessions []string
	var finishes []func() error
	var newest os.FileInfo
	for _, delta := range []time.Duration{time.Second, 2 * time.Second} {
		got, finish, err := codexWorkerTestEnvironment(Request{WorkerTestCommand: testCommandPrefix}, env)
		if err != nil {
			t.Fatal(err)
		}
		if !marshal.ManualSafeguardsOptional {
			if !slices.Equal(got, env) {
				t.Fatal("governed changed the selected account")
			}
			return
		}
		session := strings.TrimPrefix(got[len(got)-1], "CODEX_HOME=")
		sessions = append(sessions, session)
		finishes = append(finishes, finish)
		replacement := filepath.Join(session, "auth.tmp")
		if err := os.WriteFile(replacement, nil, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(replacement, base.Add(delta), base.Add(delta)); err != nil {
			t.Fatal(err)
		}
		newest, err = os.Stat(replacement)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(replacement, filepath.Join(session, "auth.json")); err != nil {
			t.Fatal(err)
		}
	}
	for _, finish := range slices.Backward(finishes) {
		if err := finish(); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.Stat(accountAuth)
	if err != nil || !os.SameFile(got, newest) {
		t.Fatal("selected account lost its newest refresh", err)
	}
	for _, session := range sessions {
		if _, err := os.Stat(session); !os.IsNotExist(err) {
			t.Fatal("worker home survived", err)
		}
	}
}
