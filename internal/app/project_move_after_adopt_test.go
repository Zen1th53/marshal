package app

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// A project copied and adopted, then moved to another path, is adopted again
// within seconds and opens. The whole path runs under a time limit, so a wait
// on the old location can never pass as success.
func TestAdoptedCopyThenMovedAdoptsWithinTheLimit(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	repo := runtimeRepo(t)
	original := repo.Path()
	if _, err := Bootstrap(ctx, original); err != nil {
		t.Fatal(err)
	}
	copied := filepath.Join(filepath.Dir(original), "copy-"+filepath.Base(original))
	if out, err := exec.Command("cp", "-R", original, copied).CombinedOutput(); err != nil {
		t.Skipf("cannot copy the project here: %v %s", err, out)
	}
	if err := AdoptProject(ctx, copied); err != nil {
		t.Fatalf("adopt the copy: %v", err)
	}
	moved := filepath.Join(filepath.Dir(original), "moved-"+filepath.Base(original))
	if err := os.Rename(copied, moved); err != nil {
		t.Skipf("cannot move the project here: %v", err)
	}
	start := time.Now()
	done := make(chan error, 1)
	go func() { done <- AdoptProject(ctx, moved) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("adopt the moved copy: %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("adopting the moved project did not finish in 20s")
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Fatalf("adoption took %s", took)
	}
	rt, err := Open(ctx, moved)
	if err != nil {
		t.Fatalf("the moved copy does not open: %v", err)
	}
	rt.Close()
}

// A window still open at the old location holds the lifecycle lock, which
// moves with the folder: adoption answers at once with ErrRuntimeOwned.
func TestMovedProjectWithOpenWindowIsRefusedAtOnce(t *testing.T) {
	ctx := context.Background()
	repo := runtimeRepo(t)
	original := repo.Path()
	if _, err := Bootstrap(ctx, original); err != nil {
		t.Fatal(err)
	}
	rt, err := Open(ctx, original)
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	moved := filepath.Join(filepath.Dir(original), "moved-open-"+filepath.Base(original))
	if err := os.Rename(original, moved); err != nil {
		t.Skipf("cannot move the project here: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- AdoptProject(ctx, moved) }()
	select {
	case err := <-done:
		if !errors.Is(err, ErrRuntimeOwned) {
			t.Fatalf("err = %v, want ErrRuntimeOwned", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("adoption waited for the window at the old location")
	}
}
