package doctor

import (
	"context"
	"database/sql"
	"errors"
	"github.com/Zen1th53/marshal/internal/statepath"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/auth"
	"github.com/Zen1th53/marshal/internal/autolayer/adapters"
	"github.com/Zen1th53/marshal/internal/autolayer/detect"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/testutil/testgit"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

// healthyVerdict is the verdict when nothing else is wrong: the governed
// edition does not work on a Mac, whatever the project's state.
var healthyVerdict = func() Verdict {
	if workerlaunch.OSConfinement && runtime.GOOS == "darwin" {
		return Fail
	}
	return Pass
}()

func TestCheckHealthyRuntime(t *testing.T) {
	repo := doctorRepo(t)
	if _, err := app.Bootstrap(context.Background(), repo.Path()); err != nil {
		t.Fatal(err)
	}
	report := Check(context.Background(), repo.Path(), Options{Readiness: healthyReadiness(), Lookup: availableTools, Run: successfulProbe})
	if report.Verdict != healthyVerdict {
		t.Fatalf("report = %#v", report)
	}
	for _, required := range []string{"git", "repository", "pack", "runtime_version", "sqlite", "permissions", "socket", "worktree", "resources", "ollama_models", "codex", "opencode", "ollama", "agy", "claude", "bwrap", "artifacts", "policy"} {
		if report.Check(required) == nil {
			t.Errorf("missing check %s", required)
		}
	}
}

func TestGitProbesReportNativeStderr(t *testing.T) {
	repo := doctorRepo(t)
	if _, err := app.Bootstrap(t.Context(), repo.Path()); err != nil {
		t.Fatal(err)
	}
	git := filepath.Join(t.TempDir(), "git")
	if err := os.WriteFile(git, []byte("#!/bin/sh\nif [ \"$2\" = --version ]; then echo 'version command failed' >&2; else echo 'worktree metadata is unreadable' >&2; fi\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	report := Check(t.Context(), repo.Path(), Options{Readiness: healthyReadiness(), Lookup: func(name string) (string, error) {
		if name == "git" {
			return git, nil
		}
		return "", os.ErrNotExist
	}})
	for name, detail := range map[string]string{"git": "version command failed", "worktree": "worktree metadata is unreadable"} {
		if check := report.Check(name); check == nil || check.Verdict != Fail || !strings.Contains(check.Detail, detail) {
			t.Errorf("%s check = %#v, want %q", name, check, detail)
		}
	}
}

func TestDefaultCheckDoesNotProbeOptionalProviders(t *testing.T) {
	repo := doctorRepo(t)
	if _, err := app.Bootstrap(context.Background(), repo.Path()); err != nil {
		t.Fatal(err)
	}
	report := Check(context.Background(), repo.Path(), Options{Readiness: healthyReadiness(), Lookup: func(name string) (string, error) {
		if name == "git" || name == "bwrap" {
			return availableTools(name)
		}
		if name == "/usr/bin/sandbox-exec" && workerlaunch.OSConfinement {
			return name, nil
		}
		t.Fatalf("unexpected provider lookup for %s", name)
		return "", os.ErrNotExist
	}, Run: successfulProbe})
	if report.Verdict != healthyVerdict {
		t.Fatalf("report = %#v", report)
	}
	for _, name := range []string{"codex", "opencode", "ollama", "agy", "claude"} {
		if check := report.Check(name); check == nil || check.Verdict != NotRun {
			t.Fatalf("%s check = %#v", name, check)
		}
	}
}

func TestMissingCodexAndBwrapAreDegraded(t *testing.T) {
	repo := doctorRepo(t)
	if _, err := app.Bootstrap(context.Background(), repo.Path()); err != nil {
		t.Fatal(err)
	}
	report := Check(context.Background(), repo.Path(), Options{Readiness: healthyReadiness(), ProbeProviders: true, Run: successfulProbe, Lookup: func(name string) (string, error) {
		if name == "codex" || name == "bwrap" {
			return "", os.ErrNotExist
		}
		return availableTools(name)
	}})
	if row := report.Check("codex"); row.Verdict != NotInstalled || !strings.Contains(row.Detail, "npm i -g @openai/codex") {
		t.Fatalf("codex = %#v", row)
	}
	if !workerlaunch.OSConfinement || runtime.GOOS == "darwin" {
		if report.Check("bwrap").Verdict != Optional {
			t.Fatalf("bwrap on darwin should be optional, got %#v", report.Check("bwrap"))
		}
	} else {
		if report.Check("bwrap").Verdict != Degraded || report.Check("bwrap").Capability != "R2/R3 execution blocked" {
			t.Fatalf("bwrap = %#v", report.Check("bwrap"))
		}
	}
}

func TestDefaultDoctorDoesNotProbeBubblewrap(t *testing.T) {
	if workerlaunch.OSConfinement {
		t.Skip("default edition uses provider sandboxes")
	}
	report := Report{Verdict: Pass}
	lookup := func(string) (string, error) {
		t.Fatal("default doctor tried to look up bubblewrap")
		return "", os.ErrNotExist
	}
	run := func(context.Context, string, ...string) (string, error) {
		t.Fatal("default doctor tried to run bubblewrap")
		return "", os.ErrNotExist
	}
	probeBwrapForOS(t.Context(), "linux", lookup, run, reportAdder(&report), &toolFacts{})
	if check := report.Check("bwrap"); check == nil || check.Verdict != Optional || report.Verdict != Pass {
		t.Fatalf("default doctor reported missing bubblewrap as a problem: %+v", report)
	}
}

func TestDoctorReportsMissingSeatbeltOnlyInGoverned(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Seatbelt is macOS-only")
	}
	repo := doctorRepo(t)
	if _, err := app.Bootstrap(t.Context(), repo.Path()); err != nil {
		t.Fatal(err)
	}
	report := Check(t.Context(), repo.Path(), Options{Readiness: healthyReadiness(), Run: successfulProbe, Lookup: func(name string) (string, error) {
		if name == "/usr/bin/sandbox-exec" {
			if !workerlaunch.OSConfinement {
				t.Fatal("default doctor looked up Seatbelt")
			}
			return "", os.ErrNotExist
		}
		return availableTools(name)
	}})
	check := report.Check("sandbox-exec")
	if workerlaunch.OSConfinement {
		if check == nil || check.Verdict != Degraded {
			t.Fatalf("governed Seatbelt check = %#v", check)
		}
	} else if check != nil || report.Verdict != Pass {
		t.Fatalf("default doctor reported Seatbelt as a problem: %+v", report)
	}
}

func TestBwrapPlatformBehaviour(t *testing.T) {
	if !workerlaunch.OSConfinement {
		t.Skip("requires Marshal OS confinement in the governed edition")
	}
	missingLookup := func(string) (string, error) { return "", os.ErrNotExist }
	t.Run("darwin_missing_bwrap_is_optional_and_does_not_degrade", func(t *testing.T) {
		report := Report{Verdict: Pass}
		probeBwrapForOS(context.Background(), "darwin", missingLookup, successfulProbe, reportAdder(&report), &toolFacts{})
		check := report.Check("bwrap")
		if check == nil || check.Verdict != Optional {
			t.Fatalf("bwrap = %#v", check)
		}
		if !strings.Contains(strings.ToLower(check.Detail), "bubblewrap") {
			t.Fatalf("expected bubblewrap mention in detail, got %q", check.Detail)
		}
		if report.Verdict != Pass {
			t.Fatalf("missing bwrap on darwin degraded verdict to %s", report.Verdict)
		}
	})
	t.Run("linux_missing_bwrap_is_degraded", func(t *testing.T) {
		report := Report{Verdict: Pass}
		probeBwrapForOS(context.Background(), "linux", missingLookup, successfulProbe, reportAdder(&report), &toolFacts{})
		check := report.Check("bwrap")
		if check == nil || check.Verdict != Degraded || check.Capability != "R2/R3 execution blocked" {
			t.Fatalf("bwrap = %#v", check)
		}
		if report.Verdict != Degraded {
			t.Fatalf("missing bwrap on linux verdict = %s, want DEGRADED", report.Verdict)
		}
	})
	t.Run("linux_failing_bwrap_probe_shows_real_error", func(t *testing.T) {
		report := Report{Verdict: Pass}
		failRun := func(context.Context, string, ...string) (string, error) {
			return "", os.ErrPermission
		}
		probeBwrapForOS(context.Background(), "linux", availableTools, failRun, reportAdder(&report), &toolFacts{})
		check := report.Check("bwrap")
		if check == nil || check.Verdict != Degraded || !strings.Contains(check.Detail, os.ErrPermission.Error()) {
			t.Fatalf("bwrap detail missing real error: %#v", check)
		}
	})
}

func TestDoctorHostGitAndWorktreeProbesAndErrorDetails(t *testing.T) {
	t.Run("host_probes_succeed_without_worker_confinement", func(t *testing.T) {
		repo := doctorRepo(t)
		if _, err := app.Bootstrap(context.Background(), repo.Path()); err != nil {
			t.Fatal(err)
		}
		// Leave Options.Run nil so doctor exercises the real host git/worktree
		// probes directly (not wrapped in sandbox-exec/bwrap).
		report := Check(context.Background(), repo.Path(), Options{Readiness: healthyReadiness()})
		if check := report.Check("git"); check == nil || check.Verdict != Pass {
			t.Fatalf("git check = %#v", check)
		}
		if check := report.Check("worktree"); check == nil || check.Verdict != Pass {
			t.Fatalf("worktree check = %#v", check)
		}
		if runtime.GOOS == "darwin" {
			if report.Verdict != healthyVerdict {
				t.Fatalf("healthy darwin doctor verdict = %s:\n%s", report.Verdict, report.FormattedText())
			}
			if res := report.Check("resources"); res == nil || strings.Contains(res.Detail, "0 MiB RAM available") {
				t.Fatalf("darwin resources check still reports 0 MiB RAM: %#v", res)
			}
		}
	})

	t.Run("probe_failures_include_real_error_text", func(t *testing.T) {
		repo := doctorRepo(t)
		if _, err := app.Bootstrap(context.Background(), repo.Path()); err != nil {
			t.Fatal(err)
		}
		report := Check(context.Background(), repo.Path(), Options{
			Readiness: healthyReadiness(),
			Lookup:    availableTools,
			Run: func(_ context.Context, _ string, args ...string) (string, error) {
				if len(args) > 0 && args[0] == "--version" {
					return "", &os.PathError{Op: "exec", Path: "git", Err: os.ErrPermission}
				}
				return "", &os.PathError{Op: "worktree", Path: "git", Err: os.ErrNotExist}
			},
		})
		if check := report.Check("git"); check == nil || check.Verdict != Fail || !strings.Contains(check.Detail, os.ErrPermission.Error()) {
			t.Fatalf("git failure detail omitted real error: %#v", check)
		}
		if check := report.Check("worktree"); check == nil || check.Verdict != Fail || !strings.Contains(check.Detail, os.ErrNotExist.Error()) {
			t.Fatalf("worktree failure detail omitted real error: %#v", check)
		}
	})
}

func TestCorruptSQLiteIsFail(t *testing.T) {
	repo := doctorRepo(t)
	layout, err := app.Bootstrap(context.Background(), repo.Path())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(layout.Database, []byte("not sqlite"), 0o600); err != nil {
		t.Fatal(err)
	}
	report := Check(context.Background(), repo.Path(), Options{Readiness: healthyReadiness(), Lookup: availableTools, Run: successfulProbe})
	if report.Verdict != Fail || report.Check("sqlite").Verdict != Fail {
		t.Fatalf("report = %#v", report)
	}
}

func TestMissingPolicyIsFail(t *testing.T) {
	repo := doctorRepo(t)
	if _, err := app.Bootstrap(context.Background(), repo.Path()); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(repo.Path(), "CAPABILITIES.yaml")); err != nil {
		t.Fatal(err)
	}
	report := Check(context.Background(), repo.Path(), Options{Readiness: healthyReadiness(), Lookup: availableTools, Run: successfulProbe})
	if report.Verdict != Fail || report.Check("policy").Verdict != Fail {
		t.Fatalf("report = %#v", report)
	}
	if got, want := report.Check("policy").Detail, "CAPABILITIES.yaml is missing. Run marshal init"; got != want {
		t.Errorf("detail = %q, want %q", got, want)
	}
}

func TestChangedCoreCopyIsAWarning(t *testing.T) {
	for row, name := range map[string]string{
		"pack": "PACK-VERSION.yaml", "runtime_version": "RUNTIME-VERSION.yaml", "policy": "CAPABILITIES.yaml",
	} {
		for kind, broken := range map[string]bool{"note added": false, "does not parse": true} {
			t.Run(name+" "+kind, func(t *testing.T) {
				repo := doctorRepo(t)
				if _, err := app.Bootstrap(context.Background(), repo.Path()); err != nil {
					t.Fatal(err)
				}
				path := filepath.Join(repo.Path(), name)
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				edited := string(data) + "# a note\n"
				if broken {
					edited = "invalid: ["
				}
				if err := os.WriteFile(path, []byte(edited), 0o600); err != nil {
					t.Fatal(err)
				}
				report := Check(context.Background(), repo.Path(), Options{Readiness: healthyReadiness(), Lookup: availableTools, Run: successfulProbe})
				if report.Verdict != healthyVerdict {
					t.Errorf("verdict = %s: Marshal works with its own copy, so nothing is broken", report.Verdict)
				}
				want := name + " was changed outside Marshal; Marshal uses its own copy"
				if broken {
					want += "; line 1 does not parse"
				}
				want += ". Nothing has to be done; to get Marshal's copy back, move the file away and run marshal init"
				for _, other := range []string{"pack", "runtime_version", "policy"} {
					got := report.Check(other)
					if other == row && (got.Verdict != Warn || got.Detail != want) {
						t.Errorf("%s = %#v, want the warning %q", other, got, want)
					}
					if other != row && got.Verdict != Pass {
						t.Errorf("%s = %#v, want PASS", other, got)
					}
				}
				if text := report.FormattedText(); strings.Count(text, want) != 1 {
					t.Errorf("the report does not say it once:\n%s", text)
				}
				if got, err := os.ReadFile(path); err != nil || string(got) != edited {
					t.Errorf("doctor changed the copy (err %v)", err)
				}
			})
		}
	}
}

func availableTools(name string) (string, error) {
	return "/usr/bin/" + name, nil
}

func successfulProbe(_ context.Context, path string, args ...string) (string, error) {
	if filepath.Base(path) == "codex" && len(args) > 0 && args[0] == "exec" {
		return "--json --sandbox --ephemeral --ignore-user-config --cd", nil
	}
	return filepath.Base(path) + " 1.0", nil
}

// Doctor checks the whole state folder, not only its top: after
// `chmod -R go+rwX .marshal` and a start that restored only the folder and
// state.db, it said PASS while the knowledge index and the MCP tools failed.
func TestDoctorPermissionsCheckWholeStateTree(t *testing.T) {
	repo := doctorRepo(t)
	layout, err := app.Bootstrap(context.Background(), repo.Path())
	if err != nil {
		t.Fatal(err)
	}
	knowledge := filepath.Join(layout.RuntimeDir, "knowledge")
	if err := os.Chmod(knowledge, 0o755); err != nil {
		t.Fatal(err)
	}
	check := func() *Result {
		t.Helper()
		report := Check(context.Background(), repo.Path(), Options{Readiness: healthyReadiness(), Lookup: availableTools, Run: successfulProbe})
		result := report.Check("permissions")
		if result == nil {
			t.Fatal("no permissions check")
		}
		return result
	}
	// Inside a private folder a loose entry is out of everyone else's
	// reach: the row passes, and still names it.
	if got := check(); got.Verdict != Pass || !strings.Contains(got.Detail, "/knowledge") || !strings.Contains(got.Detail, "no other user can reach") {
		t.Fatalf("loose knowledge folder in a private state folder: %#v, want PASS naming it", got)
	}
	// A folder others can write is reported even inside a private state
	// folder: a recursive chmod leaves it so.
	if err := os.Chmod(knowledge, 0o777); err != nil {
		t.Fatal(err)
	}
	if got := check(); got.Verdict != Fail || !strings.Contains(got.Detail, "/knowledge") {
		t.Fatalf("knowledge folder writable by others: %#v, want FAIL naming it", got)
	}
	// After a recursive chmod the folder itself lets others in: FAIL, naming
	// the folder and what is open inside it.
	if err := os.Chmod(layout.RuntimeDir, 0o777); err != nil {
		t.Fatal(err)
	}
	if got := check(); got.Verdict != Fail || !strings.Contains(got.Detail, "/knowledge") || !strings.Contains(got.Detail, "open to other users") {
		t.Fatalf("state folder open to others: %#v, want FAIL naming it", got)
	}
	info, err := os.Lstat(knowledge)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o777 {
		t.Fatal("doctor changed a mode; it only reports")
	}
	if _, err := auth.RepairStatePermissions(layout.RuntimeDir); err != nil {
		t.Fatal(err)
	}
	if got := check(); got.Verdict != Pass {
		t.Fatalf("after repair: %#v, want PASS", got)
	}
}

func doctorRepo(t *testing.T) *testgit.Repository {
	t.Helper()
	repo := testgit.New(t)
	for _, name := range []string{"CAPABILITIES.yaml", "PACK-VERSION.yaml", "RUNTIME-VERSION.yaml"} {
		data, err := os.ReadFile(filepath.Join("..", "..", name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(repo.Path(), name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return repo
}

func TestProbeMCPProviders(t *testing.T) {
	repo := doctorRepo(t)
	if _, err := app.Bootstrap(context.Background(), repo.Path()); err != nil {
		t.Fatal(err)
	}
	report := Check(context.Background(), repo.Path(), Options{Readiness: healthyReadiness(), Lookup: availableTools, Run: successfulProbe})
	check := report.Check("mcp_providers")
	if check == nil {
		t.Fatal("missing mcp_providers check")
	}
	if !strings.Contains(check.Detail, "claude:") || !strings.Contains(check.Detail, "antigravity:") {
		t.Fatalf("mcp_providers detail expected provider names, got %q", check.Detail)
	}
}

// Before Marshal is set up in a Git project, the human report says so in one
// plain row with the next step, instead of a row per missing file; the JSON
// report keeps every row. Doctor stays read-only: it sets nothing up.
func TestDoctorBeforeInitIsPlain(t *testing.T) {
	repo := doctorRepo(t)
	report := Check(context.Background(), repo.Path(), Options{Readiness: healthyReadiness(), Lookup: availableTools, Run: successfulProbe})
	if healthyVerdict == Fail {
		// Setting the project up would not help here, and the report must not
		// say that it would.
		if row := report.Check("isolation"); report.Verdict != Fail || report.NotSetUp || row == nil || row.Verdict != Fail {
			t.Fatalf("not set up = %v:\n%s", report.NotSetUp, report.FormattedText())
		}
		return
	}
	if report.Verdict != Fail || !report.NotSetUp {
		t.Fatalf("verdict = %s, not set up = %v", report.Verdict, report.NotSetUp)
	}
	text := report.FormattedText()
	if !strings.HasPrefix(text, "MARSHAL Doctor Verdict: NOT SET UP\n") {
		t.Fatalf("a project not set up yet is not a FAIL verdict:\n%s", text)
	}
	if strings.Contains(text, "egm_") {
		t.Fatalf("optional EGM rows are noise for a new user:\n%s", text)
	}
	if verbose := (Report{Verdict: report.Verdict, Results: report.Results, NotSetUp: true, Verbose: true}).FormattedText(); !strings.Contains(verbose, "egm_codex") {
		t.Fatalf("--verbose hides the EGM rows:\n%s", verbose)
	}
	if !strings.Contains(text, notSetUpText) || strings.Count(text, "[NOT SET UP]") != 1 || strings.Contains(text, "[FAIL]") {
		t.Fatalf("not one plain row:\n%s", text)
	}
	for _, gone := range []string{"canonical state cannot be opened", "pack version is invalid", "runtime version is invalid", "runtime directory must have mode 0700", "artifact directory", "policy is unavailable", "is missing. Run marshal init"} {
		if strings.Contains(text, gone) {
			t.Fatalf("human report still shows %q:\n%s", gone, text)
		}
	}
	if row := report.Check("sqlite"); row == nil || row.Detail != "canonical state cannot be opened" {
		t.Fatalf("JSON detail changed: %+v", row)
	}
	for _, name := range []string{"permissions", "artifacts"} {
		if row := report.Check(name); row == nil || row.Verdict != Fail {
			t.Fatalf("%s row missing from the report: %+v", name, row)
		}
	}
	if _, err := os.Stat(statepath.Path(repo.Path())); !os.IsNotExist(err) {
		t.Fatalf("doctor created Marshal's state: %v", err)
	}
}

func injectHotJournal(t *testing.T, dbPath, updateSQL string) {
	t.Helper()
	ctx := t.Context()
	raw, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.ExecContext(ctx, "PRAGMA journal_mode = DELETE"); err != nil {
		raw.Close()
		t.Fatal(err)
	}
	if _, err := raw.ExecContext(ctx, "PRAGMA cache_size = 1"); err != nil {
		raw.Close()
		t.Fatal(err)
	}
	tx, err := raw.BeginTx(ctx, nil)
	if err != nil {
		raw.Close()
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, updateSQL); err != nil {
		tx.Rollback()
		raw.Close()
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, "CREATE TABLE hot_spill (id INTEGER PRIMARY KEY, body TEXT)"); err != nil {
		tx.Rollback()
		raw.Close()
		t.Fatal(err)
	}
	blob := strings.Repeat("x", 4096)
	for i := 0; i < 16; i++ {
		if _, err := tx.ExecContext(ctx, "INSERT INTO hot_spill(body) VALUES (?)", blob); err != nil {
			tx.Rollback()
			raw.Close()
			t.Fatal(err)
		}
	}
	dbBytes, err := os.ReadFile(dbPath)
	if err != nil {
		tx.Rollback()
		raw.Close()
		t.Fatal(err)
	}
	journalBytes, err := os.ReadFile(dbPath + "-journal")
	if err != nil {
		tx.Rollback()
		raw.Close()
		t.Fatalf("expected hot journal during open tx: %v", err)
	}
	_ = tx.Rollback()
	_ = raw.Close()

	// Remove any WAL sidecars so the database is strictly in rollback-journal mode.
	_ = os.Remove(dbPath + "-wal")
	_ = os.Remove(dbPath + "-shm")
	if err := os.WriteFile(dbPath, dbBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dbPath+"-journal", journalBytes, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestDoctorNamesHotJournalConditionAndFix(t *testing.T) {
	t.Run("state_db", func(t *testing.T) {
		repo := doctorRepo(t)
		layout, err := app.Bootstrap(context.Background(), repo.Path())
		if err != nil {
			t.Fatal(err)
		}
		injectHotJournal(t, layout.Database, "UPDATE projects SET default_branch = 'uncommitted'")

		report := Check(context.Background(), repo.Path(), Options{Readiness: healthyReadiness(), Lookup: availableTools, Run: successfulProbe})
		if report.Verdict != Fail {
			t.Fatalf("verdict = %s, want FAIL", report.Verdict)
		}
		check := report.Check("sqlite")
		if check == nil || check.Verdict != Fail {
			t.Fatalf("sqlite check = %+v", check)
		}
		for _, want := range []string{"SQLITE_READONLY_ROLLBACK", "hot journal", "chmod"} {
			if !strings.Contains(check.Detail, want) {
				t.Fatalf("sqlite detail %q missing %q", check.Detail, want)
			}
		}
		if _, err := os.Stat(layout.Database + "-journal"); err != nil {
			t.Fatalf("doctor silently mutated hot journal instead of staying read-only: %v", err)
		}
	})

	t.Run("knowledge_index", func(t *testing.T) {
		repo := doctorRepo(t)
		layout, err := app.Bootstrap(context.Background(), repo.Path())
		if err != nil {
			t.Fatal(err)
		}
		knowledgeDB := filepath.Join(layout.RuntimeDir, "knowledge", "index-v1.db")
		injectHotJournal(t, knowledgeDB, "UPDATE metadata SET root = 'interrupted' WHERE id = 1")

		report := Check(context.Background(), repo.Path(), Options{Readiness: healthyReadiness(), Lookup: availableTools, Run: successfulProbe})
		if report.Verdict != Fail {
			t.Fatalf("verdict = %s, want FAIL", report.Verdict)
		}
		check := report.Check("knowledge_index")
		if check == nil || check.Verdict != Fail {
			t.Fatalf("knowledge_index check = %+v", check)
		}
		for _, want := range []string{"SQLITE_READONLY_ROLLBACK", "hot journal", "remove"} {
			if !strings.Contains(check.Detail, want) {
				t.Fatalf("knowledge_index detail %q missing %q", check.Detail, want)
			}
		}
	})
}

func TestDoctorOnProgressReportsCompletedChecks(t *testing.T) {
	repo := doctorRepo(t)
	var seen []string
	Check(context.Background(), repo.Path(), Options{Readiness: healthyReadiness(),
		Lookup: availableTools,
		Run:    successfulProbe,
		OnProgress: func(name string) {
			seen = append(seen, name)
		},
	})
	has := func(name string) bool {
		for _, s := range seen {
			if s == name {
				return true
			}
		}
		return false
	}
	for _, want := range []string{"git", "repository", "sqlite", "worktree", "resources", "bwrap", "mcp_providers"} {
		if !has(want) {
			t.Errorf("OnProgress missed %q (seen %v)", want, seen)
		}
	}
	// Optional providers are NOT_RUN when ProbeProviders is false and must not
	// be reported as completed checks.
	for _, skipped := range []string{"codex", "opencode", "ollama", "agy", "claude"} {
		if has(skipped) {
			t.Errorf("OnProgress reported NOT_RUN check %q (seen %v)", skipped, seen)
		}
	}
}

func healthyReadiness() *marshal.Readiness {
	r := marshal.ComputeReadiness("claude", map[string]marshal.ProviderReadiness{"claude": {Installed: true, SignedIn: true}}, marshal.ReviewPolicy{})
	return &r
}

func TestDoctorUsesReadinessVerdict(t *testing.T) {
	repo := doctorRepo(t)
	if _, err := app.Bootstrap(t.Context(), repo.Path()); err != nil {
		t.Fatal(err)
	}
	r := marshal.ComputeReadiness("codex", map[string]marshal.ProviderReadiness{"codex": {Installed: true}}, marshal.ReviewPolicy{})
	report := Check(t.Context(), repo.Path(), Options{Lookup: availableTools, Run: successfulProbe, Readiness: &r})
	row := report.Check("execution.readiness")
	if row == nil || row.Detail != r.Blocker || report.Verdict != Fail {
		t.Fatalf("%+v", report)
	}
}

// A fresh install with no planner chosen is a setup step not taken yet: the
// report is DEGRADED and names the next step, never FAIL.
func TestDoctorPlannerNotChosenIsDegraded(t *testing.T) {
	repo := doctorRepo(t)
	if _, err := app.Bootstrap(t.Context(), repo.Path()); err != nil {
		t.Fatal(err)
	}
	r := marshal.ComputeReadiness("", map[string]marshal.ProviderReadiness{"claude": {Installed: true, SignedIn: true}}, marshal.ReviewPolicy{})
	want := Degraded
	if healthyVerdict == Fail {
		want = Fail
	}
	report := Check(t.Context(), repo.Path(), Options{Lookup: availableTools, Run: successfulProbe, Readiness: &r})
	row := report.Check("execution.readiness")
	if row == nil || row.Verdict != Degraded || !strings.Contains(row.Detail, "Choose an engine in the Console") || report.Verdict != want {
		t.Fatalf("%+v", report)
	}
}

// The permissions row blocks a launch (FAIL) only for what makes the folder
// unsafe or unusable. An entry Marshal never changes inside a private folder
// (another account's, hard-linked) or a part of the folder it could not
// inspect is DEGRADED and named, and the row never says every entry is
// private when it did not see them all.
func TestDoctorPermissionsVerdicts(t *testing.T) {
	for _, tc := range []struct {
		name    string
		setup   func(t *testing.T, dir string)
		verdict Verdict
		want    string
	}{
		{"private", func(*testing.T, string) {}, Pass, "every entry in it is private to you"},
		{"loose inside a private folder", func(t *testing.T, dir string) {
			mustDo(t, os.Mkdir(filepath.Join(dir, "k"), 0o755), os.Chmod(filepath.Join(dir, "k"), 0o755))
		}, Pass, "no other user can reach"},
		{"folder without owner bits", func(t *testing.T, dir string) {
			mustDo(t, os.Chmod(dir, 0o500))
			t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
		}, Fail, "0500"},
		{"read-only entry Marshal does not change", func(t *testing.T, dir string) {
			outside := filepath.Join(t.TempDir(), "f")
			mustDo(t, os.WriteFile(outside, nil, 0o644), os.Chmod(outside, 0o644), os.Link(outside, filepath.Join(dir, "hard")))
		}, Degraded, "your account as its owner"},
		{"writable entry Marshal does not change", func(t *testing.T, dir string) {
			outside := filepath.Join(t.TempDir(), "f")
			mustDo(t, os.WriteFile(outside, nil, 0o666), os.Chmod(outside, 0o666), os.Link(outside, filepath.Join(dir, "hard")))
		}, Fail, "your account as its owner"},
		{"writable checkpoint Marshal keeps", func(t *testing.T, dir string) {
			cp := filepath.Join(dir, "checkpoints", "cp-1")
			mustDo(t, os.MkdirAll(cp, 0o700), os.Chmod(filepath.Join(dir, "checkpoints"), 0o700),
				os.WriteFile(filepath.Join(cp, "f"), nil, 0o600), os.Chmod(filepath.Join(cp, "f"), 0o666))
		}, Degraded, "Still writable by group or others"},
		{"writable worktree file", func(t *testing.T, dir string) {
			wt := filepath.Join(dir, "worktrees", "task-1")
			mustDo(t, os.MkdirAll(wt, 0o700), os.Chmod(filepath.Join(dir, "worktrees"), 0o700),
				os.WriteFile(filepath.Join(wt, "main.go"), nil, 0o600), os.Chmod(filepath.Join(wt, "main.go"), 0o666))
		}, Fail, ".marshal/worktrees/task-1/main.go"},
		{"folder it cannot open", func(t *testing.T, dir string) {
			closed := filepath.Join(dir, "closed")
			mustDo(t, os.Mkdir(closed, 0o700), os.Chmod(closed, 0o000))
			t.Cleanup(func() { _ = os.Chmod(closed, 0o700) })
		}, Degraded, "Could not inspect"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), ".marshal")
			mustDo(t, os.Mkdir(dir, 0o700), os.Chmod(dir, 0o700))
			tc.setup(t, dir)
			got := statePermissions(dir)
			if got.Verdict != tc.verdict || !strings.Contains(got.Detail, tc.want) {
				t.Fatalf("%s: %#v, want %s with %q", tc.name, got, tc.verdict, tc.want)
			}
			if tc.verdict != Pass && strings.Contains(got.Detail, "every entry in it is private") {
				t.Fatalf("claims every entry is private: %q", got.Detail)
			}
		})
	}
}

func mustDo(t *testing.T, errs ...error) {
	t.Helper()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
}

// Without any provider CLI, a missing optional one is NOT_INSTALLED (neutral,
// never PASS), the expected ones say how to install, and tmux is not asked for.
func TestDoctorMissingProvidersAndTmux(t *testing.T) {
	repo := doctorRepo(t)
	if _, err := app.Bootstrap(context.Background(), repo.Path()); err != nil {
		t.Fatal(err)
	}
	r := marshal.Readiness{PlannerRunnable: false, SetupPending: true, Blocker: marshal.NoProviderBlocker}
	report := Check(context.Background(), repo.Path(), Options{ProbeProviders: true, Readiness: &r, Run: successfulProbe, Lookup: func(name string) (string, error) {
		switch name {
		case "claude", "codex", "opencode", "agy", "ollama":
			return "", os.ErrNotExist
		}
		return availableTools(name)
	}})
	for _, name := range []string{"claude", "agy", "ollama"} {
		if row := report.Check(name); row == nil || row.Verdict != NotInstalled || strings.Contains(row.Detail, "missing") {
			t.Fatalf("%s = %#v", name, row)
		}
	}
	if row := report.Check("codex"); row == nil || row.Verdict != NotInstalled || !strings.Contains(row.Detail, "npm i -g @openai/codex") {
		t.Fatalf("codex = %#v", row)
	}
	if row := report.Check("opencode"); row == nil || row.Verdict != NotInstalled || !strings.Contains(row.Detail, "install") {
		t.Fatalf("opencode = %#v", row)
	}
	if row := report.Check("execution.readiness"); row == nil || row.Verdict != Degraded || strings.Contains(row.Detail, "/provider use") {
		t.Fatalf("readiness = %#v", row)
	}
	if row := report.Check("tmux"); row != nil {
		t.Fatalf("doctor still asks for tmux: %#v", row)
	}
	// 0.9.2 "marshal doctor shows only what fails": the quiet report folds
	// the optional claude row away; --verbose still lists it.
	if text := report.FormattedText(); strings.Contains(text, "] claude") || !strings.Contains(text, "run with --verbose to list them") {
		t.Fatalf("quiet report:\n%s", text)
	}
	report.Verbose = true
	text := report.FormattedText()
	if !strings.Contains(text, "[NOT_INSTALLED] claude") || strings.Contains(text, "[PASS]     claude") {
		t.Fatalf("claude row:\n%s", text)
	}
	for _, row := range report.Results {
		// The governed edition always fails its isolation row on a Mac.
		if row.Verdict == Fail && (row.Name != "isolation" || healthyVerdict != Fail) {
			t.Fatalf("missing optional providers failed the report at %s:\n%s", row.Name, text)
		}
	}
}

// Every missing coding CLI reads NOT_INSTALLED with its install hint, whether
// or not another one is installed, and the Ollama rows agree on what was found.
func TestDoctorMissingCLIsAreAllNotInstalled(t *testing.T) {
	repo := doctorRepo(t)
	if _, err := app.Bootstrap(context.Background(), repo.Path()); err != nil {
		t.Fatal(err)
	}
	report := Check(context.Background(), repo.Path(), Options{ProbeProviders: true, Readiness: healthyReadiness(), Run: successfulProbe, Lookup: func(name string) (string, error) {
		switch name {
		case "codex", "opencode", "agy", "ollama":
			return "", os.ErrNotExist
		}
		return availableTools(name)
	}})
	for _, name := range []string{"codex", "opencode", "agy", "ollama"} {
		row := report.Check(name)
		if row == nil || row.Verdict != NotInstalled || !strings.Contains(row.Detail, "not installed") && !strings.Contains(row.Detail, "not on PATH") {
			t.Fatalf("%s = %#v", name, row)
		}
	}
	if row := report.Check("claude"); row == nil || row.Verdict == NotInstalled {
		t.Fatalf("claude = %#v", row)
	}
	if got, want := ollamaMissingDetail(true), "Ollama CLI is not on PATH (optional); the Ollama server still answers"; got != want {
		t.Fatalf("detail = %q", got)
	}
	if row := report.Check("ollama_models"); row == nil || strings.Contains(row.Detail, "detected") {
		t.Fatalf("ollama_models = %#v", row)
	}
}

func TestGitIdentityRowNamesTheCommands(t *testing.T) {
	missing := gitIdentityResult(context.Background(), func(context.Context, string, ...string) (string, error) { return "", errors.New("exit status 1") }, "git", t.TempDir())
	if missing.Verdict != Warn || !strings.Contains(missing.Detail, "user.name and user.email") || !strings.Contains(missing.Detail, `git config --global user.email "you@example.com"`) {
		t.Fatalf("missing identity row = %+v", missing)
	}
	set := gitIdentityResult(context.Background(), func(context.Context, string, ...string) (string, error) { return "Owner\n", nil }, "git", t.TempDir())
	if set.Verdict != Pass {
		t.Fatalf("identity row = %+v", set)
	}
}

// syntheticMachine is a hand-made machine that has only the named programs.
// The given commands answer; every other one fails the test.
func syntheticMachine(t *testing.T, goos, programs string, answers map[string]string) *detect.Host {
	return &detect.Host{
		OS: goos, Arch: "arm64", UID: 1000, Now: time.Now,
		Root: fstest.MapFS{"etc/os-release": {Data: []byte("ID=debian\nVERSION_ID=12\n")}},
		Look: adapters.Look(func(name string) (string, error) {
			if slices.Contains(strings.Fields(programs), name) {
				return "/usr/bin/" + name, nil
			}
			return "", errors.New(name + " binary missing")
		}),
		Run: func(_ context.Context, path string, args ...string) (string, error) {
			command := strings.Join(append([]string{path}, args...), " ")
			answer, ok := answers[command]
			if !ok {
				t.Errorf("unexpected command %q", command)
			}
			if answer == "" {
				return "", exec.Command("false").Run()
			}
			return answer, nil
		},
	}
}

func TestMissingToolRowsSayHowToInstall(t *testing.T) {
	repo := doctorRepo(t)
	git := map[string]string{"/usr/bin/git --version": "git version 2.39.5"}
	page := "; its own page explains how to install it, see "
	for _, tt := range []struct {
		name    string
		machine *detect.Host
		want    map[string]string
	}{
		{"npm is there", syntheticMachine(t, "linux", "git apt sudo npm node", git), map[string]string{
			"codex":    "Codex CLI is not installed; install it with npm i -g @openai/codex",
			"claude":   "Claude CLI is not installed" + page + "https://code.claude.com/docs/en/setup",
			"agy":      "Antigravity CLI is not installed" + page + "https://antigravity.google",
			"opencode": "OpenCode CLI is not installed" + page + "https://opencode.ai",
			"machine":  "Linux debian, version 12; arm64; package manager apt; git 2.39.5",
		}},
		{"no npm", syntheticMachine(t, "linux", "git apt sudo", git), map[string]string{
			"codex": "Codex CLI is not installed; npm with Node.js was not found, see https://github.com/openai/codex",
		}},
		{"Mac without Homebrew", syntheticMachine(t, "darwin", "git", map[string]string{
			"/usr/bin/sw_vers -productVersion": "26.1", "/usr/bin/xcode-select -p": "/Library/Developer", "/usr/bin/git --version": "git version 2.50.1 (Apple Git-155)"}), map[string]string{
			"machine": "macOS 26.1; arm64; package manager unknown (Homebrew was not found, or cannot be used by this user); git 2.50.1",
		}},
	} {
		report := Check(t.Context(), repo.Path(), Options{ProbeProviders: true, Readiness: healthyReadiness(), Run: successfulProbe, machine: tt.machine, Lookup: func(name string) (string, error) {
			if name == "git" || name == "bwrap" {
				return availableTools(name)
			}
			return "", os.ErrNotExist
		}})
		for name, want := range tt.want {
			row := report.Check(name)
			verdict := NotInstalled
			if name == "machine" {
				verdict = Pass
			}
			if row == nil || row.Verdict != verdict || row.Detail != want {
				t.Errorf("%s: %s = %+v, want %q", tt.name, name, row, want)
			}
		}
	}
}

func TestMissingGitAndBubblewrapNameTheCommand(t *testing.T) {
	notGit := t.TempDir()
	missing := func(string) (string, error) { return "", errors.New("git binary missing") }
	report := Check(t.Context(), notGit, Options{Lookup: missing, Run: successfulProbe, machine: syntheticMachine(t, "linux", "apt sudo", nil)})
	if row := report.Check("git"); row.Verdict != Fail || row.Detail != "Git is unavailable: git binary missing; install it with sudo apt install git" {
		t.Errorf("git = %+v", row)
	}

	// Every Mac has a git; without Apple's developer tools it only fails.
	fails := func(context.Context, string, ...string) (string, error) { return "", errors.New("no developer tools") }
	mac := syntheticMachine(t, "darwin", "git", map[string]string{"/usr/bin/sw_vers -productVersion": "26.1", "/usr/bin/xcode-select -p": ""})
	report = Check(t.Context(), notGit, Options{Lookup: availableTools, Run: fails, machine: mac})
	if row := report.Check("git"); row.Verdict != Fail || row.Detail != "Git probe failed: no developer tools; install it with xcode-select --install" {
		t.Errorf("git on a Mac = %+v", row)
	}

	if !workerlaunch.OSConfinement {
		return
	}
	bwrap := Report{Verdict: Pass}
	probeBwrapForOS(t.Context(), "linux", missing, successfulProbe, reportAdder(&bwrap), &toolFacts{ctx: t.Context(), host: *syntheticMachine(t, "linux", "apt sudo", nil)})
	if row := bwrap.Check("bwrap"); row.Verdict != Degraded || row.Detail != "bubblewrap is missing; isolation is process_only; install it with sudo apt install bubblewrap" {
		t.Errorf("bwrap = %+v", row)
	}
}

// A program that is there but may not be used is not reported as missing.
func TestRefusedLookupIsNotCalledMissing(t *testing.T) {
	refused := func(string) (string, error) { return "", os.ErrPermission }
	machine := syntheticMachine(t, "linux", "", nil)
	machine.Look = adapters.Look(refused)
	report := Check(t.Context(), doctorRepo(t).Path(), Options{ProbeProviders: true, Readiness: healthyReadiness(), Run: successfulProbe, machine: machine, Lookup: refused})
	for _, name := range []string{"codex", "claude", "agy", "opencode"} {
		if row := report.Check(name); row == nil || row.Verdict != NotRun || !strings.Contains(row.Detail, "not known") || strings.Contains(row.Detail, "install it with") {
			t.Errorf("%s = %+v", name, row)
		}
	}
	if row := report.Check("git"); strings.Contains(row.Detail, "install it") {
		t.Errorf("git = %+v", row)
	}
}

// The lookup doctor really uses: a program found only through the current
// folder could be the project's own, so it is neither used nor called missing.
func TestProgramInTheCurrentFolderIsNotCalledMissing(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "codex"), []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	t.Setenv("PATH", ".")
	t.Setenv("MARSHAL_PROVIDER_PATH_ONLY", "1")
	tools := newToolFacts(t.Context(), Options{}, successfulProbe, successfulProbe)
	if row := tools.providerNotFound("codex", "Codex", ""); row.Verdict != NotRun || !strings.Contains(row.Detail, "only relative to the current folder") {
		t.Errorf("codex = %+v", row)
	}
	if row := tools.providerNotFound("claude", "Claude", ""); row.Verdict != NotInstalled || !strings.Contains(row.Detail, "https://") {
		t.Errorf("claude = %+v", row)
	}
}

// Opening Marshal runs these checks each time, so a machine that has
// everything is not looked at, and no provider is asked for its version twice.
func TestMachineIsLookedAtOnlyWhenNeeded(t *testing.T) {
	repo := doctorRepo(t)
	untouched := syntheticMachine(t, "linux", "", nil)
	untouched.Look = func(name string) (string, error) {
		t.Errorf("looked up %s", name)
		return "", exec.ErrNotFound
	}
	report := Check(t.Context(), repo.Path(), Options{Readiness: healthyReadiness(), Lookup: availableTools, Run: successfulProbe, machine: untouched})
	if report.Check("machine") != nil {
		t.Error("the machine row is shown without --probe-providers")
	}

	asked := map[string]int{}
	report = Check(t.Context(), repo.Path(), Options{ProbeProviders: true, Readiness: healthyReadiness(), Lookup: availableTools, Run: func(ctx context.Context, path string, args ...string) (string, error) {
		asked[strings.Join(append([]string{filepath.Base(path)}, args...), " ")]++
		return successfulProbe(ctx, path, args...)
	}})
	for _, provider := range []string{"codex", "claude", "agy", "opencode"} {
		if n := asked[provider+" --version"]; n != 1 {
			t.Errorf("%s asked for its version %d times", provider, n)
		}
	}
	if report.Check("machine") == nil {
		t.Error("no machine row with --probe-providers")
	}
}

// A project saved by an earlier release keeps its values and its files when
// doctor finds tools missing.
func TestDoctorLeavesSavedValuesAndFilesAlone(t *testing.T) {
	for _, release := range []string{"0.9.2", "1.0.7"} {
		t.Run(release, func(t *testing.T) {
			repo := doctorRepo(t)
			layout, err := app.Bootstrap(t.Context(), repo.Path())
			if err != nil {
				t.Fatal(err)
			}
			saved := `{"WorkerStallMinutes":15,"manual_build_minutes":45,"ReworkLimit":2,"ProviderLimits":{}}`
			if release == "1.0.7" {
				saved = `{"WorkerStallMinutes":15,"manual_build_minutes":45,"ReworkLimit":2,"review_provider":"any","ProviderLimits":{}}`
			}
			db, err := sql.Open("sqlite", layout.Database)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if _, err := db.Exec(`DELETE FROM marshal_settings; INSERT INTO marshal_settings(project_id, revision, data_json) VALUES('PROJECT-local', 3, ?)`, saved); err != nil {
				t.Fatal(err)
			}
			files := func() map[string]string {
				out := map[string]string{}
				for _, name := range []string{"CAPABILITIES.yaml", "PACK-VERSION.yaml", "RUNTIME-VERSION.yaml"} {
					data, err := os.ReadFile(filepath.Join(repo.Path(), name))
					if err != nil {
						t.Fatal(err)
					}
					out[name] = string(data)
				}
				return out
			}
			before := files()
			report := Check(t.Context(), repo.Path(), Options{ProbeProviders: true, Readiness: healthyReadiness(), Run: successfulProbe,
				machine: syntheticMachine(t, "linux", "apt sudo", nil), Lookup: func(name string) (string, error) {
					if name == "git" || name == "bwrap" || name == "/usr/bin/sandbox-exec" {
						return availableTools(name)
					}
					return "", os.ErrNotExist
				}})
			if report.Verdict != healthyVerdict {
				t.Errorf("missing optional tools changed the verdict: %+v", report)
			}
			var revision int
			var got string
			if err := db.QueryRow(`SELECT revision, data_json FROM marshal_settings WHERE project_id = 'PROJECT-local'`).Scan(&revision, &got); err != nil {
				t.Fatal(err)
			}
			if revision != 3 || got != saved {
				t.Errorf("saved settings changed: revision %d, %s", revision, got)
			}
			if !maps.Equal(files(), before) {
				t.Error("project files changed")
			}
		})
	}
}
