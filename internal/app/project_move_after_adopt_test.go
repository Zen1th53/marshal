package app

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/statepath"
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

// A copy has none of the original's waiting messages, so it does not keep their
// pictures either. A moved project keeps both.
func TestCopiedProjectLeavesWaitingPicturesBehind(t *testing.T) {
	ctx := t.Context()
	original := runtimeRepo(t).Path()
	if _, err := Bootstrap(ctx, original); err != nil {
		t.Fatal(err)
	}
	picture := filepath.Join(pictureFolder, "synthetic-picture")
	if err := os.MkdirAll(statepath.Path(original, pictureFolder), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statepath.Path(original, picture), []byte("synthetic"), 0o600); err != nil {
		t.Fatal(err)
	}
	copied, moved := original+"-copy", original+"-moved"
	if out, err := exec.Command("cp", "-R", original, copied).CombinedOutput(); err != nil {
		t.Skipf("cannot copy the project here: %v %s", err, out)
	}
	if err := AdoptProject(ctx, copied); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(statepath.Path(copied, picture)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the copy kept a picture: %v", err)
	}
	if err := os.Rename(original, moved); err != nil {
		t.Skipf("cannot move the project here: %v", err)
	}
	if err := AdoptProject(ctx, moved); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(statepath.Path(moved, picture)); err != nil {
		t.Fatalf("the moved project lost a picture: %v", err)
	}
}

// A moved project goes on with the conversation that was open: only its name is
// kept, because the provider's session belongs to the old path. A copy starts
// without one.
func TestMovedProjectKeepsItsOpenConversation(t *testing.T) {
	ctx := t.Context()
	original := runtimeRepo(t).Path()
	if _, err := Bootstrap(ctx, original); err != nil {
		t.Fatal(err)
	}
	saved := `{"conversation":"synthetic-talk","project":"synthetic-old-path","provider":"claude","args":["--old"],"session_id":"synthetic-session","state_namespace":"` + statepath.DirName + `"}`
	if err := os.WriteFile(statepath.Path(original, chatBindingFile), []byte(saved), 0o600); err != nil {
		t.Fatal(err)
	}
	copied, moved := original+"-copy", original+"-moved"
	if out, err := exec.Command("cp", "-R", original, copied).CombinedOutput(); err != nil {
		t.Skipf("cannot copy the project here: %v %s", err, out)
	}
	if err := AdoptProject(ctx, copied); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(statepath.Path(copied, chatBindingFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the copy kept the original's conversation: %v", err)
	}
	if err := os.Rename(original, moved); err != nil {
		t.Skipf("cannot move the project here: %v", err)
	}
	if err := AdoptProject(ctx, moved); err != nil {
		t.Fatal(err)
	}
	want := `{"conversation":"synthetic-talk","provider":"claude","state_namespace":"` + statepath.DirName + `"}`
	if got, err := os.ReadFile(statepath.Path(moved, chatBindingFile)); err != nil || string(got) != want {
		t.Fatalf("the moved project kept %s (%v), want %s", got, err, want)
	}
}

// Marshal ended after it had kept the moved project's conversation and before it
// recorded the new path. The next adoption goes on, and the conversation is
// still there.
func TestInterruptedMoveKeepsTheConversation(t *testing.T) {
	ctx := t.Context()
	original := runtimeRepo(t).Path()
	if _, err := Bootstrap(ctx, original); err != nil {
		t.Fatal(err)
	}
	saved := `{"conversation":"synthetic-talk","provider":"claude","session_id":"synthetic-session","state_namespace":"` + statepath.DirName + `"}`
	if err := os.WriteFile(statepath.Path(original, chatBindingFile), []byte(saved), 0o600); err != nil {
		t.Fatal(err)
	}
	moved := original + "-moved"
	if err := os.Rename(original, moved); err != nil {
		t.Skipf("cannot move the project here: %v", err)
	}
	if err := keepOpenConversation(moved); err != nil {
		t.Fatal(err)
	}
	if rt, err := Open(ctx, moved); err == nil {
		rt.Close()
		t.Fatal("the project opens although its new path is not recorded")
	}
	for range 2 { // the second one finds nothing left to do
		if err := AdoptProject(ctx, moved); err != nil {
			t.Fatal(err)
		}
		want := `{"conversation":"synthetic-talk","provider":"claude","state_namespace":"` + statepath.DirName + `"}`
		if got, err := os.ReadFile(statepath.Path(moved, chatBindingFile)); err != nil || string(got) != want {
			t.Fatalf("the conversation is %s (%v), want %s", got, err, want)
		}
	}
	rt, err := Open(ctx, moved)
	if err != nil {
		t.Fatal(err)
	}
	rt.Close()
}
