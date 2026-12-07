package bugreport

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const crashChildEnv = "MARSHAL_BUGREPORT_CRASH_CHILD"

// TestCrashCaptureChild is the crashing process; it runs only when the
// parent test starts it.
func TestCrashCaptureChild(t *testing.T) {
	dir := os.Getenv(crashChildEnv)
	if dir == "" {
		t.Skip("crash child only")
	}
	if _, err := EnableCrashOutput(dir, "tui", "/projects/"+fakeProject); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go crashInGoroutine(done)
	<-done
}

func crashInGoroutine(done chan struct{}) {
	var m map[string]int
	m["boom"] = 1
	close(done)
}

func TestCrashOutputIsImportedOnceWithoutText(t *testing.T) {
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestCrashCaptureChild$")
	cmd.Env = append(os.Environ(), crashChildEnv+"="+dir)
	if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), "assignment to entry in nil map") {
		t.Fatalf("child did not crash: %v\n%s", err, out)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "crash.log"))
	if err != nil || !strings.Contains(string(raw), "panic: assignment to entry in nil map") || !strings.Contains(string(raw), crashHeaderPrefix) {
		t.Fatalf("crash file %q %v", raw, err)
	}
	ring := &Ring{Dir: dir, Now: func() time.Time { return time.Now() }}
	records, err := ring.ImportCrashes()
	if err != nil || len(records) != 1 {
		t.Fatalf("%+v %v", records, err)
	}
	rec := records[0]
	if rec.Kind != KindPanic || rec.ErrorClass != "runtime.nil_map_write" || rec.Source != SourceCrashFile || rec.Command != "tui" || rec.ProjectRoot != "/projects/"+fakeProject {
		t.Fatalf("%+v", rec)
	}
	if len(rec.Stack) == 0 || rec.Stack[0] != "github.com/Zen1th53/marshal/internal/bugreport.crashInGoroutine" {
		t.Fatalf("stack %v", rec.Stack)
	}
	if _, err := AutoPayload(rec); err != nil {
		t.Fatal(err)
	}
	// A second import finds nothing new; the notice is shown once.
	if again, _ := ring.ImportCrashes(); len(again) != 0 {
		t.Fatalf("imported twice: %+v", again)
	}
	if notices, _ := ring.TakeNotices(); len(notices) != 1 || notices[0].ID != rec.ID {
		t.Fatalf("notices %+v", notices)
	}
	if notices, _ := ring.TakeNotices(); len(notices) != 0 {
		t.Fatal("notice shown twice")
	}
}

func TestCrashFileRotatesAndTruncationRestarts(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "crash.log")
	if err := os.WriteFile(path, []byte(strings.Repeat("x\n", crashFileCap)), 0o600); err != nil {
		t.Fatal(err)
	}
	stop, err := EnableCrashOutput(dir, "serve", "")
	if err != nil {
		t.Fatal(err)
	}
	stop()
	info, err := os.Stat(path)
	if err != nil || info.Size() > 1024 {
		t.Fatalf("not rotated: %v %v", info, err)
	}
	if _, err := os.Stat(path + ".1"); err != nil {
		t.Fatal("rotated file missing")
	}
	ring := &Ring{Dir: dir}
	os.WriteFile(filepath.Join(dir, "crash.offset"), []byte(`{"size":99999999}`), 0o600)
	os.WriteFile(path, []byte(crashHeaderPrefix+`{"kind":"serve"}`+"\n"+panicTrace), 0o600)
	records, err := ring.ImportCrashes()
	if err != nil || len(records) != 1 || records[0].Command != "serve" {
		t.Fatalf("after truncation %+v %v", records, err)
	}
}
