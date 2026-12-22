package app

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/testutil/testgit"
)

func TestOpenRefusesTrackedRuntimeState(t *testing.T) {
	repo := runtimeRepo(t)
	if _, err := Bootstrap(t.Context(), repo.Path()); err != nil {
		t.Fatal(err)
	}
	marshalGit(t, repo.Path(), "add", "-f", "--", "CAPABILITIES.yaml", "PACK-VERSION.yaml", "RUNTIME-VERSION.yaml", statepath.DirName+"/state.db")
	marshalGit(t, repo.Path(), "commit", "-m", "Record project fixture")
	base := testgit.New(t).Path()
	clone := filepath.Join(base, "clone")
	marshalGit(t, base, "clone", "--local", "--", repo.Path(), clone)
	t.Run("validation", func(t *testing.T) {
		if _, err := ValidateProject(t.Context(), clone); err == nil || !strings.Contains(err.Error(), "Remove the tracked runtime files from Git") {
			t.Fatalf("ValidateProject error = %v", err)
		}
	})
	t.Run("open", func(t *testing.T) {
		if rt, err := Open(t.Context(), clone); err == nil {
			rt.Close()
			t.Fatal("Open accepted a clone with a tracked state database")
		} else if !strings.Contains(err.Error(), "Remove the tracked runtime files from Git") {
			t.Fatalf("Open error = %v", err)
		}
	})
	if _, err := os.Stat(statepath.Path(clone, "runtime-owner.lock")); !os.IsNotExist(err) {
		t.Fatalf("refused Open acquired the runtime owner lock: %v", err)
	}
	marshalGit(t, clone, "rm", "--cached", "--", statepath.DirName+"/state.db")
	if _, err := Bootstrap(t.Context(), clone); err == nil || !strings.Contains(err.Error(), "Remove the tracked runtime files from Git") {
		t.Fatalf("Bootstrap with runtime state still in HEAD = %v", err)
	}
}

func TestOpenAcceptsUntrackedRuntimeState(t *testing.T) {
	repo := runtimeRepo(t)
	if _, err := Bootstrap(t.Context(), repo.Path()); err != nil {
		t.Fatal(err)
	}
	rt, err := Open(t.Context(), repo.Path())
	if err != nil {
		t.Fatal(err)
	}
	rt.Close()

	legacy := strings.ToUpper(statepath.OtherDirName)
	if err := os.Mkdir(filepath.Join(repo.Path(), legacy), 0700); err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(legacy, "fixture.txt")
	if err := os.WriteFile(filepath.Join(repo.Path(), name), []byte("test\n"), 0600); err != nil {
		t.Fatal(err)
	}
	marshalGit(t, repo.Path(), "add", "-f", "--", name)
	if _, err := ValidateProject(t.Context(), repo.Path()); err == nil || !strings.Contains(err.Error(), "Remove the tracked runtime files from Git") {
		t.Fatalf("ValidateProject with staged legacy runtime file = %v", err)
	}
}

// TestValidateProjectMessages: the three validation failures each read as a
// plain sentence, and the two project-file failures stay invalid-input errors.
func TestValidateProjectMessages(t *testing.T) {
	// No Git repository at all.
	if _, err := ValidateProject(t.Context(), t.TempDir()); err == nil || !strings.Contains(err.Error(), "This folder isn't a Git project with a first commit yet.") {
		t.Fatalf("no-git message = %v", err)
	}

	// A Git repository with a commit but no `marshal init`.
	repo := testgit.New(t)
	_, err := ValidateProject(t.Context(), repo.Path())
	if err == nil || !strings.Contains(err.Error(), "Marshal isn't set up in this project yet.") {
		t.Fatalf("not-set-up message = %v", err)
	}
	if !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("not-set-up error is not ErrInvalid: %v", err)
	}

	// An initialized project with a corrupted state database.
	init := runtimeRepo(t)
	if _, err := Bootstrap(t.Context(), init.Path()); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(statepath.Path(init.Path(), "runtime-owner.lock"))
	if err := os.WriteFile(statepath.Path(init.Path(), "state.db"), []byte("invalid"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = ValidateProject(t.Context(), init.Path())
	if err == nil || (!strings.Contains(err.Error(), "Cannot open this project") || !strings.Contains(err.Error(), "state.db")) {
		t.Fatalf("damaged message = %v", err)
	}
	if !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("damaged error is not ErrInvalid: %v", err)
	}
}

func TestOpenUninitializedProjectDoesNotBootstrap(t *testing.T) {
	repo := testgit.New(t)
	if err := os.MkdirAll(statepath.Path(repo.Path(), "claude_session"), 0700); err != nil {
		t.Fatal(err)
	}
	if rt, err := Open(t.Context(), repo.Path()); err == nil {
		rt.Close()
		t.Fatal("opened an uninitialized project")
	} else if !strings.Contains(err.Error(), "Marshal isn't set up in this project yet") {
		t.Fatal(err)
	}
	for _, path := range []string{statepath.Path(repo.Path(), "state.db"), statepath.Path(repo.Path(), "runtime-owner.lock"), filepath.Join(repo.Path(), "PACK-VERSION.yaml")} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("Open created %s: %v", path, err)
		}
	}
}

func TestInvalidProjectRefusedBeforeRuntimeWrites(t *testing.T) {
	cases := map[string]func(root string) error{
		"invalid state.db": func(root string) error {
			return os.WriteFile(statepath.Path(root, "state.db"), []byte("invalid"), 0600)
		},
	}
	for _, name := range defaultProjectFiles {
		// What a copy says never refuses a project; a copy that is not a
		// file does.
		cases["folder as "+name] = func(root string) error {
			path := filepath.Join(root, name)
			if err := os.Remove(path); err != nil {
				return err
			}
			return os.Mkdir(path, 0700)
		}
	}
	for name, damage := range cases {
		t.Run(name, func(t *testing.T) {
			repo := runtimeRepo(t)
			if _, err := Bootstrap(t.Context(), repo.Path()); err != nil {
				t.Fatal(err)
			}
			// Extreme initialization may open and close its knowledge runtime.
			_ = os.Remove(statepath.Path(repo.Path(), "runtime-owner.lock"))
			if err := damage(repo.Path()); err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadFile(statepath.Path(repo.Path(), "state.db"))
			if err != nil {
				t.Fatal(err)
			}
			if rt, err := Open(t.Context(), repo.Path()); err == nil {
				rt.Close()
				t.Fatal("opened an invalid project")
			} else if !strings.Contains(err.Error(), "Cannot open this project") {
				t.Fatal(err)
			}
			after, err := os.ReadFile(statepath.Path(repo.Path(), "state.db"))
			if err != nil || string(before) != string(after) {
				t.Fatal("rejected Open changed canonical state")
			}
			if _, err := os.Stat(statepath.Path(repo.Path(), "runtime-owner.lock")); !os.IsNotExist(err) {
				t.Fatalf("Open created runtime owner lock: %v", err)
			}
		})
	}
}

// A newer database is incompatible, not damaged. Keep the actual cause visible.
func TestValidateProjectReportsNewerSchema(t *testing.T) {
	repo := runtimeRepo(t)
	layout, err := Bootstrap(t.Context(), repo.Path())
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", layout.Database)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO schema_migrations(version, applied_at) VALUES(99999, 'test')"); err != nil {
		db.Close()
		t.Fatal(err)
	}
	db.Close()
	_, err = ValidateProject(t.Context(), repo.Path())
	if err == nil || !strings.Contains(err.Error(), "unsupported state schema 99999") || strings.Contains(err.Error(), "damaged") {
		t.Fatalf("got %v", err)
	}
}
