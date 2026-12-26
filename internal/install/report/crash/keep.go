package crash

import (
	"crypto/sha256"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

const maxTrace = 1 << 20

// Build is the first line of a trace, written before crash output is armed.
type Build struct{ Version, Commit, Date, GoVersion string }

// Trace is what one crash left behind. Only what may be reported is read from
// it, including the build, failure class and names of Marshal's own functions.
type Trace struct {
	Build
	busy   bool
	digest [32]byte
	older  []Trace
	info   os.FileInfo
	File   string // the file it was kept in
	Time   time.Time
	Class  string
	Stack  []string
}

// Go has one crash output per process. An older stop callback cannot
// disarm the current output.
var watcher struct {
	sync.Mutex
	active *os.File
}

// Keep lets the trace of a crash of this program be written to a new file in
// folder. stop ends that and removes the file; call it when Marshal ends well.
func Keep(folder string, build Build) (stop func(), err error) {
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
	if err := json.NewEncoder(file).Encode(build); err != nil {
		return fail(err)
	}
	ready := strings.TrimSuffix(name, ".new") + ".trace"
	if err := file.Sync(); err != nil {
		return fail(err)
	}
	if _, err := os.Lstat(ready); !os.IsNotExist(err) {
		return fail(os.ErrExist)
	}
	if err := os.Rename(name, ready); err != nil {
		return fail(err)
	}
	name = ready
	watcher.Lock()
	defer watcher.Unlock()
	if err := debug.SetCrashOutput(file, debug.CrashOptions{}); err != nil {
		return fail(err)
	}
	watcher.active = file
	return sync.OnceFunc(func() {
		watcher.Lock()
		defer watcher.Unlock()
		if watcher.active == file {
			debug.SetCrashOutput(nil, debug.CrashOptions{})
			watcher.active = nil
		}
		os.Remove(name)
		file.Close()
	}), nil
}

// Left returns the crashes of programs that have ended, the newest first.
func Left(folder string) ([]Trace, bool) {
	damaged := false
	names, _ := filepath.Glob(filepath.Join(globSafe(folder), "crash-*.trace"))
	var traces []Trace
	for _, name := range names {
		if t, ok := read(name, &damaged); ok {
			traces = append(traces, t)
		}
	}
	sort.SliceStable(traces, func(i, j int) bool { return traces[i].Time.After(traces[j].Time) })
	// Report repeated crashes once per build. Keep the older traces until
	// the newest one has been handled.
	type key struct {
		Build
		signature string
	}
	seen := map[key]int{}
	// A second session must not report an older copy while the newest
	// occurrence is locked for delivery.
	busy := map[key]bool{}
	for _, t := range traces {
		if t.busy {
			busy[key{t.Build, t.Signature()}] = true
		}
	}
	var distinct []Trace
	for _, t := range traces {
		k := key{t.Build, t.Signature()}
		if busy[k] {
			continue
		}
		if i, ok := seen[k]; ok {
			distinct[i].older = append(distinct[i].older, t)
			continue
		}
		seen[k] = len(distinct)
		distinct = append(distinct, t)
	}
	return distinct, damaged
}

// A locked trace can suppress duplicate reports but is never removed here.
func read(name string, damaged *bool) (Trace, bool) {
	before, err := os.Lstat(name)
	if err != nil {
		return Trace{}, false
	}
	if !before.Mode().IsRegular() {
		*damaged = true
		return Trace{}, false
	}
	file, err := os.Open(name)
	if err != nil {
		return Trace{}, false
	}
	defer file.Close()
	busy := lock(file) != nil
	info, err := file.Stat()
	if err != nil {
		return Trace{}, false
	}
	data, err := io.ReadAll(io.LimitReader(file, maxTrace))
	if err != nil {
		return Trace{}, false
	}
	trace := string(data)
	var build Build
	if header, rest, ok := strings.Cut(trace, "\n"); ok && strings.HasPrefix(header, "{") {
		if json.Unmarshal([]byte(header), &build) != nil {
			*damaged = true
			return Trace{}, false
		}
		trace = rest
	}
	class, stack, ok := parse(trace)
	if !ok {
		if busy {
			return Trace{}, false
		}
		if trace != "" && !strings.HasPrefix(trace, "SIGQUIT:") {
			*damaged = true
			return Trace{}, false
		}
		os.Remove(name)
		return Trace{}, false
	}
	return Trace{busy: busy, digest: sha256.Sum256(data), Build: build.clean(), info: info, File: name, Time: info.ModTime(), Class: class, Stack: stack}, true
}

func (t Trace) Same(other Trace) bool {
	return t.File == other.File && os.SameFile(t.info, other.info) && t.Time.Equal(other.Time) && t.digest == other.digest
}

// Claim holds the exact trace seen in the preview until the caller closes it.
func (t Trace) Claim() (*os.File, error) {
	if err := t.check(); err != nil {
		return nil, err
	}
	f, err := os.Open(t.File)
	if err != nil {
		return nil, err
	}
	if err = lock(f); err == nil {
		err = t.check()
		if err == nil {
			data, readErr := io.ReadAll(io.LimitReader(f, maxTrace))
			if readErr != nil || sha256.Sum256(data) != t.digest {
				err = os.ErrInvalid
			}
		}
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func (t Trace) check() error {
	info, err := os.Lstat(t.File)
	if err != nil {
		return err
	}
	if !os.SameFile(t.info, info) || info.Size() != t.info.Size() || !info.ModTime().Equal(t.info.ModTime()) {
		return os.ErrInvalid
	}
	return nil
}

// Retire removes a claimed trace and earlier occurrences still on disk.
func (t Trace) Retire() error {
	for _, old := range t.older {
		if f, err := old.Claim(); err == nil {
			err = os.Remove(old.File)
			f.Close()
			if err != nil {
				return err
			}
		}
	}
	if err := t.check(); err != nil {
		return err
	}
	return os.Remove(t.File)
}

// lock takes the file for this program, or fails when another one that is still
// running has it. It ends with the program.
func lock(file *os.File) error {
	return syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
}

func globSafe(folder string) string {
	return strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`).Replace(folder)
}
