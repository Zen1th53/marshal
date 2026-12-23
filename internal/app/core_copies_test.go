package app

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/policy"
)

const widenedCopy = "      - modify_task_scoped_code\n      - deploy_without_approval\n"

// editCoreCopy replaces old with new in the project's copy of a core file and
// returns the bytes it left there.
func editCoreCopy(t *testing.T, root, name, old, new string) []byte {
	t.Helper()
	path := filepath.Join(root, name)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	edited := bytes.Replace(data, []byte(old), []byte(new), 1)
	if bytes.Equal(edited, data) {
		t.Fatalf("%s does not contain %q", name, old)
	}
	if err := os.WriteFile(path, edited, 0o600); err != nil {
		t.Fatal(err)
	}
	return edited
}

func openWithNotice(t *testing.T, root string) (*Runtime, string) {
	t.Helper()
	var notice bytes.Buffer
	r, err := OpenWithOptions(context.Background(), root, Options{StatePermissionNotice: &notice})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return r, notice.String()
}

func TestEditedPolicyCopyIsNotUsed(t *testing.T) {
	const line = "      - modify_task_scoped_code\n"
	for name, replacement := range map[string]string{
		"widened":  widenedCopy,
		"narrowed": "",
	} {
		t.Run(name, func(t *testing.T) {
			repo := runtimeRepo(t)
			if _, err := Bootstrap(t.Context(), repo.Path()); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(repo.Path(), constitution.CoreCapabilities)
			own, err := policy.Load(path)
			if err != nil {
				t.Fatal(err)
			}
			edited := editCoreCopy(t, repo.Path(), constitution.CoreCapabilities, line, replacement)
			fromCopy, err := policy.Load(path)
			if err != nil {
				t.Fatalf("the edited copy must be one the policy reader accepts: %v", err)
			}

			r, notice := openWithNotice(t, repo.Path())
			// Compare the loaded policies themselves: Decide gives the same
			// answers for both, so it could not tell which one is in use.
			if reflect.DeepEqual(r.policy, fromCopy) || !reflect.DeepEqual(r.policy, own) {
				t.Error("the runtime uses the edited copy instead of Marshal's own policy")
			}
			const want = "CAPABILITIES.yaml was changed outside Marshal; Marshal uses its own copy."
			if notice != want+"\n" || r.StatePermissionNote() != want {
				t.Errorf("notice = %q, kept note = %q, want %q", notice, r.StatePermissionNote(), want)
			}
			if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, edited) {
				t.Errorf("opening changed the copy (err %v): %q", err, got)
			}
		})
	}
}

func TestEditedPackVersionIsNotUsed(t *testing.T) {
	repo := runtimeRepo(t)
	edited := editCoreCopy(t, repo.Path(), constitution.CorePackVersion, `pack_version: "6.0.0"`, `pack_version: "9.9.9"`)
	if _, err := Bootstrap(t.Context(), repo.Path()); err != nil {
		t.Fatal(err)
	}
	r, notice := openWithNotice(t, repo.Path())
	stored, err := r.store.Project(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if stored.PackVersion != "6.0.0" {
		t.Errorf("stored pack version = %q, want Marshal's own 6.0.0", stored.PackVersion)
	}
	if !strings.HasPrefix(notice, "PACK-VERSION.yaml was changed outside Marshal") {
		t.Errorf("notice = %q", notice)
	}
	if got, err := os.ReadFile(filepath.Join(repo.Path(), constitution.CorePackVersion)); err != nil || !bytes.Equal(got, edited) {
		t.Errorf("setup or opening changed the copy (err %v): %q", err, got)
	}
}

func TestEveryChangedCopyIsNamedOnce(t *testing.T) {
	repo := runtimeRepo(t)
	if _, err := Bootstrap(t.Context(), repo.Path()); err != nil {
		t.Fatal(err)
	}
	for _, name := range defaultProjectFiles {
		data, err := os.ReadFile(filepath.Join(repo.Path(), name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(repo.Path(), name), append(data, "# a note\n"...), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r, notice := openWithNotice(t, repo.Path())
	for _, name := range defaultProjectFiles {
		if strings.Count(notice, name) != 1 {
			t.Errorf("notice names %s %d times: %q", name, strings.Count(notice, name), notice)
		}
	}
	// Activity shows the kept note as one entry.
	if strings.Contains(r.StatePermissionNote(), "\n") {
		t.Errorf("kept note has several lines: %q", r.StatePermissionNote())
	}
}

func TestUserSkillFilesAreLeftAlone(t *testing.T) {
	repo := runtimeRepo(t)
	if _, err := Bootstrap(t.Context(), repo.Path()); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		".agents/skills/review/SKILL.md":           "# My review skill\n",
		".agents/skills/review/CAPABILITIES.yaml":  "mine: true\n",
		".claude/skills/release/PACK-VERSION.yaml": "mine: true\n",
	}
	for name, content := range files {
		path := filepath.Join(repo.Path(), name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, notice := openWithNotice(t, repo.Path()); notice != "" {
		t.Errorf("notice = %q, want none for user files", notice)
	}
	for name, content := range files {
		if got, err := os.ReadFile(filepath.Join(repo.Path(), name)); err != nil || string(got) != content {
			t.Errorf("%s changed (err %v): %q", name, err, got)
		}
	}
}

// A project set up by an earlier release has its copies and its saved values
// already. The copies 0.9.2 wrote have the digests in the manifest, so they
// give no notice; an edited one does, and either way the values stay.
func TestExistingProjectKeepsItsSavedValues(t *testing.T) {
	for _, edited := range []bool{false, true} {
		t.Run(map[bool]string{false: "untouched copies", true: "edited copy"}[edited], func(t *testing.T) {
			repo := runtimeRepo(t)
			layout, err := Bootstrap(t.Context(), repo.Path())
			if err != nil {
				t.Fatal(err)
			}
			first, _ := openWithNotice(t, repo.Path())
			saved := marshal.DefaultSettings()
			saved.ManualBuildMinutes = 45
			if _, err := first.store.SetMarshalSettings(t.Context(), localProjectID, saved, 0); err != nil {
				t.Fatal(err)
			}
			before, err := first.store.GetMarshalSettings(t.Context(), localProjectID)
			if err != nil {
				t.Fatal(err)
			}
			if err := first.Close(); err != nil {
				t.Fatal(err)
			}
			if edited {
				editCoreCopy(t, repo.Path(), constitution.CoreCapabilities, "      - modify_task_scoped_code\n", widenedCopy)
			}

			// Starting Marshal again sets up what is missing, then opens.
			if again, err := Bootstrap(t.Context(), repo.Path()); err != nil || again.Database != layout.Database {
				t.Fatalf("second start: layout %+v, err %v", again, err)
			}
			r, notice := openWithNotice(t, repo.Path())
			after, err := r.store.GetMarshalSettings(t.Context(), localProjectID)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(after, before) || after.Value.ManualBuildMinutes != 45 {
				t.Errorf("saved settings changed: before %+v, after %+v", before, after)
			}
			if (notice != "") != edited {
				t.Errorf("notice = %q, edited = %v", notice, edited)
			}
		})
	}
}

func TestChangedCoreCopiesSkipsMissingFiles(t *testing.T) {
	root := t.TempDir()
	if got := ChangedCoreCopies(root); len(got) != 0 {
		t.Fatalf("empty folder: %v", got)
	}
	if err := ensureProjectDefaults(root); err != nil {
		t.Fatal(err)
	}
	if got := ChangedCoreCopies(root); len(got) != 0 {
		t.Fatalf("fresh copies: %v", got)
	}
	editCoreCopy(t, root, constitution.CoreRuntimeVersion, "schema_version: 1\n", "schema_version: 1\r\n")
	if got := ChangedCoreCopies(root); !slices.Equal(got, []string{constitution.CoreRuntimeVersion}) {
		t.Fatalf("changed line ending: %v", got)
	}
}

// The policy comes from memory: it loads with no usable temporary folder and is
// the one this release ships.
func TestEmbeddedPolicyNeedsNoFile(t *testing.T) {
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "missing"))
	got, err := embeddedPolicy()
	if err != nil {
		t.Fatal(err)
	}
	want, err := policy.Load(filepath.Join("defaults", constitution.CoreCapabilities))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Error("the policy in memory is not the one this release ships")
	}
}

// Copies Marshal could not work with if it read them: they open like any other
// edited copy, with the warning, and stay as the owner left them.
func TestUnsupportedCopyDoesNotStopOpening(t *testing.T) {
	for name, test := range map[string]struct{ file, old, new string }{
		"unsupported policy value": {constitution.CoreCapabilities, "  deploy: approval_required\n", "  deploy: allow\n"},
		"unknown policy key":       {constitution.CoreCapabilities, "  filesystem_read: allow\n", "  filesystem_read: allow\n  invented: allow\n"},
		"other policy version":     {constitution.CoreCapabilities, "version: 1\n", "version: 2\n"},
		"broken policy":            {constitution.CoreCapabilities, "", "invalid: ["},
		"other pack schema":        {constitution.CorePackVersion, "schema_version: 1\n", "schema_version: 2\n"},
		"broken pack version":      {constitution.CorePackVersion, "", "invalid: ["},
		"other runtime schema":     {constitution.CoreRuntimeVersion, "schema_version: 1\n", "schema_version: 2\n"},
		"broken runtime version":   {constitution.CoreRuntimeVersion, "", "invalid: ["},
	} {
		t.Run(name, func(t *testing.T) {
			repo := runtimeRepo(t)
			if _, err := Bootstrap(t.Context(), repo.Path()); err != nil {
				t.Fatal(err)
			}
			var edited []byte
			if test.old == "" {
				edited = []byte(test.new)
				if err := os.WriteFile(filepath.Join(repo.Path(), test.file), edited, 0o600); err != nil {
					t.Fatal(err)
				}
			} else {
				edited = editCoreCopy(t, repo.Path(), test.file, test.old, test.new)
			}

			if _, err := ValidateProject(t.Context(), repo.Path()); err != nil {
				t.Errorf("ValidateProject = %v", err)
			}
			// Starting Marshal sets the project up again before it opens it.
			if _, err := Bootstrap(t.Context(), repo.Path()); err != nil {
				t.Fatal(err)
			}
			r, notice := openWithNotice(t, repo.Path())
			own, err := embeddedPolicy()
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(r.policy, own) {
				t.Error("the runtime does not use Marshal's own policy")
			}
			if want := test.file + " was changed outside Marshal; Marshal uses its own copy.\n"; notice != want {
				t.Errorf("notice = %q, want %q", notice, want)
			}
			if got, err := os.ReadFile(filepath.Join(repo.Path(), test.file)); err != nil || !bytes.Equal(got, edited) {
				t.Errorf("opening changed the copy (err %v): %q", err, got)
			}
		})
	}
}

// A copy that cannot be read cannot be compared either, so no warning could
// name it: the project is refused, as for a missing copy.
func TestUnreadableCopyIsRefused(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every file")
	}
	repo := runtimeRepo(t)
	if _, err := Bootstrap(t.Context(), repo.Path()); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(repo.Path(), constitution.CoreCapabilities), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := ValidateProject(t.Context(), repo.Path()); err == nil || !strings.Contains(err.Error(), "unreadable or invalid CAPABILITIES.yaml") {
		t.Fatalf("ValidateProject = %v", err)
	}
}

// Both releases use the same state schema number as this one; their databases
// only lack the decision log. The settings are the rows their own code wrote.
func TestProjectFromEarlierReleaseKeepsItsSavedValues(t *testing.T) {
	const settings = `{"WorkerStallMinutes":15,"manual_build_minutes":45,"AcceptanceMode":"marshal","ReworkLimit":2,` +
		`"Budget":{"Tokens":{"Task":0,"Plan":0},"WallTime":{"Task":0,"Plan":0},"Money":{"Task":0,"Plan":0}},"Control":"free",` +
		`"ReviewPolicy":{"finalProvider":"any","finalModel":"required","crossReview":"required","design":"on-demand","conformance":"enforce"},`
	for release, row := range map[string]string{
		"0.9.2": settings + `"ProviderLimits":{}}`,
		"1.0.7": settings + `"review_provider":"any","ProviderLimits":{}}`,
	} {
		for copies, deploy := range map[string]string{"untouched copies": "", "unsupported value": "  deploy: allow\n"} {
			t.Run(release+" "+copies, func(t *testing.T) {
				repo := runtimeRepo(t)
				layout, err := Bootstrap(t.Context(), repo.Path())
				if err != nil {
					t.Fatal(err)
				}
				makeEarlierState(t, layout.Database, row)
				if deploy != "" {
					editCoreCopy(t, repo.Path(), constitution.CoreCapabilities, "  deploy: approval_required\n", deploy)
				}

				r, notice := openWithNotice(t, repo.Path())
				got, err := r.store.GetMarshalSettings(t.Context(), localProjectID)
				if err != nil {
					t.Fatal(err)
				}
				if got.Revision != 3 || got.Value.ManualBuildMinutes != 45 || got.Value.WorkerStallMinutes != 15 || got.Value.ReworkLimit != 2 {
					t.Errorf("saved settings changed: %+v", got)
				}
				if (notice != "") != (deploy != "") {
					t.Errorf("notice = %q", notice)
				}
			})
		}
	}
}

func makeEarlierState(t *testing.T, path, settings string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`DROP TABLE setting_decisions; DROP TABLE setting_decision_latest; DROP TABLE setting_decision_heads; DELETE FROM marshal_settings`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO marshal_settings(project_id, revision, data_json) VALUES(?, 3, ?)`, localProjectID, settings); err != nil {
		t.Fatal(err)
	}
}

// RUNTIME-VERSION.yaml has changed between releases. A copy an earlier one
// wrote is not an edit; the same copy with a note added is.
func TestCopyOfAnEarlierReleaseIsNotCalledChanged(t *testing.T) {
	root := t.TempDir()
	old, err := os.ReadFile(filepath.Join("testdata", "runtime-version-0.4.0.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, constitution.CoreRuntimeVersion)
	for _, c := range []struct {
		data []byte
		want []string
	}{{old, nil}, {append(bytes.Clone(old), "# a note\n"...), []string{constitution.CoreRuntimeVersion}}} {
		if err := os.WriteFile(path, c.data, 0o600); err != nil {
			t.Fatal(err)
		}
		if got := ChangedCoreCopies(root); !slices.Equal(got, c.want) {
			t.Errorf("changed copies = %v, want %v", got, c.want)
		}
	}
}
