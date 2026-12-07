package bugreport

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"time"
)

// crashFileCap is the size past which the shared crash file is rotated when
// a process opens it. The Go runtime writes to the file directly, so the cap
// is enforced at open, not at write.
const crashFileCap = 1 << 20

const crashHeaderPrefix = "--- marshal-crash "

// crashHeader opens one process's section of the shared crash file. It is
// local only: the importer reads the kind and root from it, and nothing in
// it is sent or rendered.
type crashHeader struct {
	Kind  string `json:"kind"`
	PID   int    `json:"pid"`
	Root  string `json:"root,omitempty"`
	Start string `json:"start"`
}

var crashMu sync.Mutex

// EnableCrashOutput sends this process's fatal panics and runtime errors to
// the shared crash file in dir, in addition to stderr. Only long-lived
// processes call it (the control centre and `marshal serve`): an MCP relay,
// hook or one-shot command does not. kind is "tui" or "serve"; root is the
// project folder, kept locally so a report from ~ finds the project.
//
// The returned func stops the capture (tests and orderly shutdown).
func EnableCrashOutput(dir, kind, root string) (func(), error) {
	crashMu.Lock()
	defer crashMu.Unlock()
	if err := ensureDir(dir); err != nil {
		return func() {}, err
	}
	path := filepath.Join(dir, "crash.log")
	if info, err := os.Stat(path); err == nil && info.Size() > crashFileCap {
		// Rotate; the importer starts again from the top of the new file.
		_ = os.Rename(path, path+".1")
		_ = os.Remove(filepath.Join(dir, "crash.offset"))
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return func() {}, err
	}
	defer file.Close() // SetCrashOutput keeps its own duplicate.
	if !filepath.IsAbs(root) {
		root = ""
	}
	header, _ := json.Marshal(crashHeader{Kind: CommandName(kind), PID: os.Getpid(), Root: root, Start: time.Now().UTC().Format(time.RFC3339)})
	if _, err := fmt.Fprintf(file, "%s%s\n", crashHeaderPrefix, header); err != nil {
		return func() {}, err
	}
	if err := debug.SetCrashOutput(file, debug.CrashOptions{}); err != nil {
		return func() {}, err
	}
	return func() {
		crashMu.Lock()
		defer crashMu.Unlock()
		_ = debug.SetCrashOutput(nil, debug.CrashOptions{})
	}, nil
}

type crashOffset struct {
	Size int64 `json:"size"`
}

// ImportCrashes reads what the crash file gained since the last import and
// stores each panic or fatal error as a failure record (source crash_file).
// Only the class and Marshal frames are kept; the raw text stays in the
// local file.
func (r *Ring) ImportCrashes() ([]FailureRecord, error) {
	path := filepath.Join(r.Dir, "crash.log")
	offsetPath := filepath.Join(r.Dir, "crash.offset")
	file, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	var offset crashOffset
	if data, err := os.ReadFile(offsetPath); err == nil {
		_ = json.Unmarshal(data, &offset)
	}
	if offset.Size > info.Size() || offset.Size < 0 {
		offset.Size = 0 // truncated or replaced
	}
	if offset.Size == info.Size() {
		return nil, nil
	}
	if _, err := file.Seek(offset.Size, io.SeekStart); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(file, info.Size()-offset.Size))
	if err != nil {
		return nil, err
	}
	var records []FailureRecord
	for _, section := range splitCrashSections(string(data)) {
		for _, crash := range ParseCrashes(section.text) {
			record, err := r.Record(Failure{
				Kind: KindPanic, ErrorClass: crash.ErrorClass, Command: section.header.Kind,
				Source: SourceCrashFile, Stack: crash.Stack, ProjectRoot: section.header.Root,
				At: info.ModTime(),
			})
			if err != nil {
				return records, err
			}
			records = append(records, record)
		}
	}
	next, _ := json.Marshal(crashOffset{Size: offset.Size + int64(len(data))})
	if err := writeFileAtomic(offsetPath, next); err != nil {
		return records, err
	}
	return records, nil
}

type crashSection struct {
	header crashHeader
	text   string
}

func splitCrashSections(data string) []crashSection {
	var sections []crashSection
	current := crashSection{}
	var body strings.Builder
	flush := func() {
		if body.Len() > 0 {
			current.text = body.String()
			sections = append(sections, current)
		}
		body.Reset()
	}
	scanner := bufio.NewScanner(strings.NewReader(data))
	scanner.Buffer(make([]byte, 64<<10), 1<<20)
	for scanner.Scan() {
		line := scanner.Text()
		if rest, ok := strings.CutPrefix(line, crashHeaderPrefix); ok {
			flush()
			current = crashSection{}
			_ = json.Unmarshal([]byte(rest), &current.header)
			continue
		}
		body.WriteString(line)
		body.WriteByte('\n')
	}
	flush()
	return sections
}

// ImportCrashes imports the default ring's crash file.
func ImportCrashes() ([]FailureRecord, error) {
	ring, err := DefaultRing()
	if err != nil {
		return nil, err
	}
	return ring.ImportCrashes()
}
