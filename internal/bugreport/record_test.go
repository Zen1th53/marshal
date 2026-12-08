package bugreport

import (
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

const panicTrace = `panic: runtime error: invalid memory address or nil pointer dereference [recovered]
	panic: runtime error: invalid memory address or nil pointer dereference
[signal SIGSEGV: segmentation violation code=0x2 addr=0x0 pc=0x1009f1c2c]

goroutine 1 [running]:
github.com/Zen1th53/marshal/internal/tui.(*Workspace).handleKey(0x14000123400, {0x1, 0x2})
	/Users/alice/src/marshal/internal/tui/keys.go:120 +0x3c
github.com/Zen1th53/marshal/internal/tui.Run[...](...)
	/Users/alice/src/marshal/internal/tui/run.go:44
golang.org/x/term.(*Terminal).ReadLine(0x0)
	/Users/alice/go/pkg/mod/golang.org/x/term@v0.45.0/terminal.go:12 +0x1
main.main()
	/Users/alice/src/marshal/cmd/marshal/main.go:15 +0x88

goroutine 7 [select]:
github.com/Zen1th53/marshal/internal/app.(*Runtime).loop(0x0)
	/Users/alice/src/marshal/internal/app/runtime.go:9 +0x1
created by github.com/Zen1th53/marshal/internal/app.Open in goroutine 1
	/Users/alice/src/marshal/internal/app/runtime.go:3 +0x1
`

func TestParseCrashesKeepsClassAndMarshalFrames(t *testing.T) {
	crashes := ParseCrashes("some earlier log line with /Users/alice/secret\n" + panicTrace + "\nfatal error: concurrent map writes\n\ngoroutine 9 [running]:\ngithub.com/Zen1th53/marshal/internal/store.(*Store).put(...)\n\t/x.go:1\ncreated by github.com/Zen1th53/marshal/internal/store.Open in goroutine 1\n\t/x.go:2\n")
	if len(crashes) != 2 {
		t.Fatalf("crashes %+v", crashes)
	}
	want := []string{"github.com/Zen1th53/marshal/internal/tui.(*Workspace).handleKey", "github.com/Zen1th53/marshal/internal/tui.Run[...]"}
	if crashes[0].ErrorClass != "runtime.nil_deref" || !reflect.DeepEqual(crashes[0].Stack, want) {
		t.Fatalf("first crash %+v", crashes[0])
	}
	if crashes[1].ErrorClass != "fatal.concurrent_map" || !reflect.DeepEqual(crashes[1].Stack, []string{"github.com/Zen1th53/marshal/internal/store.(*Store).put", "github.com/Zen1th53/marshal/internal/store.Open"}) {
		t.Fatalf("second crash %+v", crashes[1])
	}
	for _, c := range crashes {
		for _, frame := range c.Stack {
			if strings.Contains(frame, "/Users") || strings.Contains(frame, ":") || strings.Contains(frame, "0x") {
				t.Fatalf("frame leaks location or arguments: %q", frame)
			}
		}
	}
}

func TestStackFromTraceSkipsRecoverMachinery(t *testing.T) {
	trace := `runtime/debug.Stack()
	/go/src/runtime/debug/stack.go:26 +0x64
github.com/Zen1th53/marshal/internal/cli.Execute.func1()
	/src/internal/cli/cli.go:130 +0x40
panic({0x101, 0x102})
	/go/src/runtime/panic.go:787 +0x124
github.com/Zen1th53/marshal/internal/cli.(*command).status(...)
	/src/internal/cli/cli.go:500 +0x10
github.com/Zen1th53/marshal/internal/cli.Execute(...)
	/src/internal/cli/cli.go:180 +0x10`
	got := StackFromTrace(trace)
	want := []string{"github.com/Zen1th53/marshal/internal/cli.(*command).status", "github.com/Zen1th53/marshal/internal/cli.Execute"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
}

func TestClassifiers(t *testing.T) {
	var nilMap map[string]int
	value := func() (v any) {
		defer func() { v = recover() }()
		nilMap["x"] = 1
		return nil
	}()
	if got := ClassifyRecovered(value); got != "runtime.nil_map_write" {
		t.Fatalf("nil map: %s", got)
	}
	if got := ClassifyRecovered("open /Users/alice/x"); got != "panic.value" {
		t.Fatal(got)
	}
	if got := ClassifyRecovered(errors.New("token=abc")); got != "panic.value" {
		t.Fatal(got)
	}
	if got := ClassifyRecovered(42); got != "panic.value" {
		t.Fatal(got)
	}
	for message, want := range map[string]string{
		"runtime error: index out of range [3] with length 2": "runtime.index_out_of_range",
		"interface conversion: any is nil, not string":        "runtime.type_assertion",
		"something /Users/alice/private happened":             "panic.value",
	} {
		if got := classifyPanicMessage(message); got != want || !ValidErrorClass(got) {
			t.Errorf("%q: %s", message, got)
		}
	}
	if got := classifyFatalMessage("all goroutines are asleep - deadlock!"); got != "fatal.deadlock" {
		t.Fatal(got)
	}
}

func fixedRing(t *testing.T, at time.Time) *Ring {
	t.Helper()
	now := at
	return &Ring{Dir: t.TempDir(), Now: func() time.Time { return now }}
}

func TestRingRecordsKeepsLastNAndNormalises(t *testing.T) {
	ring := fixedRing(t, time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC))
	ring.Max = 3
	for i := 0; i < 5; i++ {
		if _, err := ring.Record(Failure{Kind: KindStartFailed, ErrorClass: fmt.Sprintf("start.c%d", i), Command: "tui"}); err != nil {
			t.Fatal(err)
		}
	}
	records, err := ring.List()
	if err != nil || len(records) != 3 || records[0].ErrorClass != "start.c2" || records[2].ErrorClass != "start.c4" {
		t.Fatalf("%+v %v", records, err)
	}
	rec, err := ring.Record(Failure{Kind: "bogus", ErrorClass: "Open /Users/alice: denied", Command: "--token=abc", ProjectRoot: "relative/path", Stack: []string{"main.main"}})
	if err != nil {
		t.Fatal(err)
	}
	if rec.Kind != KindPanic || rec.ErrorClass != "unknown" || rec.Command != "other" || rec.ProjectRoot != "" || len(rec.Stack) != 0 || rec.Stack == nil {
		t.Fatalf("not normalised: %+v", rec)
	}
	info, err := os.Stat(ring.path())
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("ring file mode %v %v", info.Mode(), err)
	}
	dir, err := os.Stat(ring.Dir)
	if err != nil || dir.Mode().Perm() != 0o700 {
		t.Fatalf("ring dir mode %v", dir.Mode())
	}
	data, _ := os.ReadFile(ring.path())
	if strings.Contains(string(data), "alice") || strings.Contains(string(data), "token") {
		t.Fatalf("ring stored text: %s", data)
	}
}

func TestRingDedupesSameFailureWithinWindow(t *testing.T) {
	now := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
	ring := &Ring{Dir: t.TempDir(), Now: func() time.Time { return now }}
	var hooked []string
	remove := OnRecord(func(r FailureRecord) { hooked = append(hooked, r.ID) })
	defer remove()
	first, _ := ring.Record(Failure{Kind: KindPanic, ErrorClass: "runtime.nil_deref", Source: SourceTUIChild})
	now = now.Add(2 * time.Minute)
	second, _ := ring.Record(Failure{Kind: KindPanic, ErrorClass: "runtime.nil_deref", Source: SourceCrashFile})
	if second.ID != first.ID {
		t.Fatal("duplicate stored twice")
	}
	now = now.Add(10 * time.Minute)
	third, _ := ring.Record(Failure{Kind: KindPanic, ErrorClass: "runtime.nil_deref"})
	if third.ID == first.ID {
		t.Fatal("a later repeat was merged")
	}
	if !reflect.DeepEqual(hooked, []string{first.ID, third.ID}) {
		t.Fatalf("hooks ran for %v", hooked)
	}
}

func TestRecordHookPanicIsContained(t *testing.T) {
	ring := fixedRing(t, time.Now())
	remove := OnRecord(func(FailureRecord) { panic("hook") })
	defer remove()
	if _, err := ring.Record(Failure{Kind: KindPanic, ErrorClass: "x"}); err != nil {
		t.Fatal(err)
	}
}

func TestRingConcurrentWritersKeepEveryRecord(t *testing.T) {
	ring := &Ring{Dir: t.TempDir(), Max: 100}
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := ring.Record(Failure{Kind: KindStartFailed, ErrorClass: fmt.Sprintf("c%d", i)}); err != nil {
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()
	records, _ := ring.List()
	if len(records) != 20 {
		t.Fatalf("kept %d of 20", len(records))
	}
}

func TestTakeNoticesOncePerCrash(t *testing.T) {
	ring := fixedRing(t, time.Now())
	crash, _ := ring.Record(Failure{Kind: KindPanic, ErrorClass: "runtime.nil_deref", Source: SourceCrashFile})
	_, _ = ring.Record(Failure{Kind: KindStartFailed, ErrorClass: "start.x", Source: SourceError})
	notices, err := ring.TakeNotices()
	if err != nil || len(notices) != 1 || notices[0].ID != crash.ID {
		t.Fatalf("%+v %v", notices, err)
	}
	notices, _ = ring.TakeNotices()
	if len(notices) != 0 {
		t.Fatal("noticed twice")
	}
}

func TestCommandName(t *testing.T) {
	if CommandName("") != "tui" || CommandName("report") != "report" || CommandName("/etc/passwd") != "other" {
		t.Fatal("command names")
	}
}

func TestReportableError(t *testing.T) {
	base := errors.New("boom")
	if Reportable(KindStartFailed, "x", nil) != nil {
		t.Fatal("nil wrapped")
	}
	err := fmt.Errorf("outer: %w", Reportable(KindUpdateFailed, "update.install", base))
	got, ok := AsReportable(err)
	if !ok || got.Kind != KindUpdateFailed || !errors.Is(err, base) || err.Error() != "outer: boom" {
		t.Fatalf("%v %+v", err, got)
	}
}

func TestCrashRecordsAreBoundToProjectAndInstance(t *testing.T) {
	ring := fixedRing(t, time.Now())
	failure := Failure{Kind: KindTUIExit, ErrorClass: "exit_137", Source: SourceTUIChild,
		ProjectRoot: t.TempDir(), TUIInstance: "d52ac7fb-8678-4d57-8e9c-7a6251651d8d"}
	record := func(f Failure) string {
		t.Helper()
		r, err := ring.Record(f)
		if err != nil {
			t.Fatal(err)
		}
		return r.ID
	}
	first := record(failure)
	if duplicate := record(failure); duplicate != first {
		t.Fatal("the same crash was recorded twice")
	}
	failure.ProjectRoot = t.TempDir()
	second := record(failure)
	failure.TUIInstance = "3755be10-afcc-4863-b911-d8dcdb3a6072"
	third := record(failure)
	if first == second || first == third || second == third {
		t.Fatal("distinct projects or instances were deduplicated")
	}
}
