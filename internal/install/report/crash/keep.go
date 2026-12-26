package crash

import (
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"
	"syscall"
	"time"
)

const maxTrace = 1 << 20

// Trace is what one crash left behind. Only what may be reported is read from
// it: the kind of crash and the names of Marshal's own functions.
type Trace struct {
	File  string // the file it was kept in
	Time  time.Time
	Class string
	Stack []string
}

// Keep lets the trace of a crash of this program be written to a new file in
// folder. stop ends that and removes the file; call it when Marshal ends well.
func Keep(folder string) (stop func(), err error) {
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return nil, err
	}
	// The name gets its ending only when the file is locked, so that another
	// Marshal never takes it for one that was left behind.
	file, err := os.CreateTemp(folder, "crash-*.new")
	if err != nil {
		return nil, err
	}
	name := file.Name()
	fail := func(err error) (func(), error) {
		file.Close()
		os.Remove(name)
		return nil, err
	}
	if err := lock(file); err != nil {
		return fail(err)
	}
	ready := strings.TrimSuffix(name, ".new") + ".trace"
	if err := os.Rename(name, ready); err != nil {
		return fail(err)
	}
	name = ready
	if err := debug.SetCrashOutput(file, debug.CrashOptions{}); err != nil {
		return fail(err)
	}
	return func() {
		debug.SetCrashOutput(nil, debug.CrashOptions{})
		os.Remove(name)
		file.Close()
	}, nil
}

// Left returns the crashes of programs that have ended, the newest first.
func Left(folder string) []Trace {
	names, _ := filepath.Glob(filepath.Join(globSafe(folder), "crash-*.trace"))
	var traces []Trace
	for _, name := range names {
		if t, ok := read(name); ok {
			traces = append(traces, t)
		}
	}
	sort.SliceStable(traces, func(i, j int) bool { return traces[i].Time.After(traces[j].Time) })
	return traces
}

// read returns false for a file that is still in use, and removes one that was
// left behind without a crash.
func read(name string) (Trace, bool) {
	file, err := os.Open(name)
	if err != nil {
		return Trace{}, false
	}
	defer file.Close()
	if lock(file) != nil {
		return Trace{}, false
	}
	info, err := file.Stat()
	if err != nil {
		return Trace{}, false
	}
	data, err := io.ReadAll(io.LimitReader(file, maxTrace))
	if err != nil {
		return Trace{}, false
	}
	class, stack, ok := parse(string(data))
	if !ok {
		os.Remove(name)
		return Trace{}, false
	}
	return Trace{File: name, Time: info.ModTime(), Class: class, Stack: stack}, true
}

// lock takes the file for this program, or fails when another one that is still
// running has it. It ends with the program.
func lock(file *os.File) error {
	return syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
}

func globSafe(folder string) string {
	return strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`).Replace(folder)
}
