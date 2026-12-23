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
	if _, err := EnableCrashOutput(dir, "tui", "/projects/"+fakeProject, true); err != nil {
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
	captures, err := filepath.Glob(filepath.Join(dir, "crash-*.log"))
	if err != nil || len(captures) != 1 {
		t.Fatalf("captures = %v, %v", captures, err)
	}
	raw, err := os.ReadFile(captures[0])
	if err != nil || !strings.Contains(string(raw), "panic: assignment to entry in nil map") || !strings.Contains(string(raw), crashHeaderPrefix) {
		t.Fatalf("crash file %q %v", raw, err)
	}
	crashAt := time.Date(2026, 12, 7, 11, 58, 0, 0, time.UTC)
	if err := os.Chtimes(captures[0], crashAt, crashAt); err != nil {
		t.Fatal(err)
	}
	stop, err := EnableCrashOutput(dir, "serve", "", false)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	ring := &Ring{Dir: dir, Now: func() time.Time { return time.Now() }}
	records, err := ring.ImportCrashes()
	if err != nil || len(records) != 1 {
		t.Fatalf("%+v %v", records, err)
	}
	rec := records[0]
	if !rec.OccurredAt.Equal(crashAt) || rec.AutoReportBlocked {
		t.Fatalf("capture time or endpoint changed after the next process started: %+v", rec)
	}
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

func TestLegacyCrashFileTruncationRestarts(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "crash.log")
	ring := &Ring{Dir: dir}
	os.WriteFile(filepath.Join(dir, "crash.offset"), []byte(`{"size":99999999}`), 0o600)
	os.WriteFile(path, []byte(crashHeaderPrefix+`{"kind":"serve"}`+"\n"+panicTrace), 0o600)
	records, err := ring.ImportCrashes()
	if err != nil || len(records) != 1 || records[0].Command != "serve" {
		t.Fatalf("after truncation %+v %v", records, err)
	}
}

func TestLaterCrashHeaderDoesNotRetimeOrDuplicateEarlierCrash(t *testing.T) {
	for _, alreadyRecorded := range []bool{false, true} {
		t.Run(map[bool]string{false: "first_import", true: "duplicate"}[alreadyRecorded], func(t *testing.T) {
			dir := t.TempDir()
			root := "/projects/fake-birch"
			start := time.Date(2026, 12, 7, 11, 55, 0, 0, time.UTC)
			exited := start.Add(10 * time.Minute)
			restart := start.Add(30 * time.Minute)
			ring := &Ring{Dir: dir, Now: func() time.Time { return restart }}
			var prior FailureRecord
			if alreadyRecorded {
				crash := ParseCrashes(panicTrace)[0]
				var err error
				prior, err = ring.Record(Failure{Kind: KindPanic, ErrorClass: crash.ErrorClass, Stack: crash.Stack,
					Source: SourceTUIChild, ProjectRoot: root, At: exited})
				if err != nil {
					t.Fatal(err)
				}
			}
			log := crashHeaderPrefix + `{"kind":"tui","pid":42,"root":"` + root + `","start":"` + start.Format(time.RFC3339) + `"}` + "\n" +
				panicTrace + "\n" + crashHeaderPrefix + `{"kind":"serve","pid":55,"start":"` + restart.Format(time.RFC3339) + `"}` + "\n"
			path := filepath.Join(dir, "crash.log")
			if err := os.WriteFile(path, []byte(log), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(path, restart, restart); err != nil {
				t.Fatal(err)
			}
			records, err := ring.ImportCrashes()
			if err != nil || len(records) != 1 {
				t.Fatalf("imported %+v, %v", records, err)
			}
			if alreadyRecorded {
				if records[0].ID != prior.ID || !records[0].OccurredAt.Equal(exited) {
					t.Fatalf("duplicate or retimed crash: %+v, original %+v", records[0], prior)
				}
			} else if !records[0].OccurredAt.Equal(start) {
				t.Fatalf("legacy timestamp = %v, want section's lower bound %v", records[0].OccurredAt, start)
			}
		})
	}
}

// Go leaves "fatal error: ..." out of the crash file. The texts are shortened
// from real files.
func TestFatalErrorWithoutItsHeader(t *testing.T) {
	const synthetic_memory = `
runtime stack:
runtime.throw({0x211c820?, 0x235e6e69df0?})
	/go/src/runtime/panic.go:1229 +0x48 fp=0x1 sp=0x2 pc=0x3

goroutine 7 gp=0x1 m=5 mp=0x2 [running]:
runtime.systemstack_switch()
	/go/src/runtime/asm_amd64.s:479 +0x8
github.com/Zen1th53/marshal/internal/store.Open(...)
	/src/internal/store/store.go:10

goroutine 1 gp=0x3 m=nil [select]:
github.com/Zen1th53/marshal/internal/cli.Run(...)
	/src/internal/cli/cli.go:1
`
	const synthetic_maps = `
goroutine 20 [running]:
internal/runtime/maps.fatal({0x1026fc2b8?, 0x0?})
	/go/src/runtime/panic.go:1181 +0x20
github.com/Zen1th53/marshal/internal/tui.Write(...)
	/src/internal/tui/a.go:3
`
	for _, c := range []struct{ name, text, class, frame string }{
		{"memory", synthetic_memory, "fatal.other", "github.com/Zen1th53/marshal/internal/store.Open"},
		{"maps", synthetic_maps, "fatal.concurrent_map", "github.com/Zen1th53/marshal/internal/tui.Write"},
		{"killed", "\n", "", ""},
		{"asked for with a signal", "SIGQUIT: quit\nPC=0x1 m=0\n\ngoroutine 1 [running]:\nmain.main()\n", "", ""},
	} {
		got := ParseCrashes(c.text)
		if c.class == "" {
			if len(got) != 0 {
				t.Errorf("%s: %+v", c.name, got)
			}
			continue
		}
		if len(got) != 1 || got[0].ErrorClass != c.class || len(got[0].Stack) != 1 || got[0].Stack[0] != c.frame {
			t.Errorf("%s: %+v", c.name, got)
		}
	}
}
