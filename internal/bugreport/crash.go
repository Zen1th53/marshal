package bugreport

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"time"
)

// crashFileCap bounds how much of a runtime crash to read.
const crashFileCap = 1 << 20

const crashHeaderPrefix = "--- marshal-crash "
const crashFilePrefix = "crash-"

// crashHeader stores local crash provenance. Older logs shared one file
// across processes.
type crashHeader struct {
	Kind           string `json:"kind"`
	PID            int    `json:"pid"`
	Root           string `json:"root,omitempty"`
	TUIInstance    string `json:"tui_instance,omitempty"`
	Start          string `json:"start"`
	ReportsEnabled bool   `json:"reports_enabled,omitempty"`
}

var crashMu sync.Mutex

// EnableCrashOutput sends this process's fatal panics and runtime errors to
// a process-specific file in dir, in addition to stderr. Only long-lived
// processes call it (the control centre and `marshal serve`): an MCP relay,
// hook or one-shot command does not. kind is "tui" or "serve"; root is the
// project folder, kept locally so a report from ~ finds the project.
//
// The returned func stops the capture (tests and orderly shutdown).
func EnableCrashOutput(dir, kind, root string, reportsEnabled bool) (func(), error) {
	return EnableCrashOutputForInstance(dir, kind, root, "", reportsEnabled)
}

// EnableCrashOutputForInstance binds a supervised TUI crash to its launch.
func EnableCrashOutputForInstance(dir, kind, root, instance string, reportsEnabled bool) (func(), error) {
	crashMu.Lock()
	defer crashMu.Unlock()
	if err := ensureDir(dir); err != nil {
		return func() {}, err
	}
	file, err := os.CreateTemp(dir, "."+crashFilePrefix+"*.log")
	if err != nil {
		return func() {}, err
	}
	capturePath := file.Name()
	discard := func() {
		_ = os.Remove(capturePath)
		_ = file.Close()
	}
	if err := tryLockCrashFile(file); err != nil {
		discard()
		return func() {}, err
	}
	if !filepath.IsAbs(root) {
		root = ""
	}
	header, _ := json.Marshal(crashHeader{Kind: CommandName(kind), PID: os.Getpid(), Root: root, TUIInstance: instance, Start: time.Now().UTC().Format(time.RFC3339), ReportsEnabled: reportsEnabled})
	if _, err := fmt.Fprintf(file, "%s%s\n", crashHeaderPrefix, header); err != nil {
		discard()
		return func() {}, err
	}
	published := filepath.Join(dir, strings.TrimPrefix(filepath.Base(capturePath), "."))
	if err := os.Rename(capturePath, published); err != nil {
		discard()
		return func() {}, err
	}
	capturePath = published
	if err := debug.SetCrashOutput(file, debug.CrashOptions{}); err != nil {
		discard()
		return func() {}, err
	}
	return sync.OnceFunc(func() {
		crashMu.Lock()
		defer crashMu.Unlock()
		_ = debug.SetCrashOutput(nil, debug.CrashOptions{})
		discard()
	}), nil
}

type crashOffset struct {
	Size   int64       `json:"size"`
	Header crashHeader `json:"header"`
}

// ImportCrashes records completed runtime crashes. Each capture has its own
// file, so another process starting cannot change its timestamp or provenance.
func (r *Ring) ImportCrashes() ([]FailureRecord, error) {
	records, err := r.importLegacyCrashes()
	if err != nil {
		return records, err
	}
	entries, err := os.ReadDir(r.Dir)
	if os.IsNotExist(err) {
		return records, nil
	}
	if err != nil {
		return records, err
	}
	var captures []os.FileInfo
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !strings.HasPrefix(entry.Name(), crashFilePrefix) || !strings.HasSuffix(entry.Name(), ".log") {
			continue
		}
		if info, err := entry.Info(); err == nil {
			captures = append(captures, info)
		}
	}
	sort.SliceStable(captures, func(i, j int) bool { return captures[i].ModTime().Before(captures[j].ModTime()) })
	for _, capture := range captures {
		imported, err := r.importCrashCapture(filepath.Join(r.Dir, capture.Name()))
		records = append(records, imported...)
		if err != nil {
			return records, err
		}
	}
	return records, nil
}

func (r *Ring) importCrashCapture(path string) ([]FailureRecord, error) {
	file, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if err := tryLockCrashFile(file); err != nil {
		// The capture is still open in its process or another importer.
		return nil, nil
	}
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(file, crashFileCap))
	if err != nil {
		return nil, err
	}
	var records []FailureRecord
	for _, section := range splitCrashSections(string(data), crashHeader{}) {
		imported, err := r.recordCrashSection(section, info.ModTime(), time.Time{}, !section.header.ReportsEnabled)
		records = append(records, imported...)
		if err != nil {
			return records, err
		}
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return records, err
	}
	return records, nil
}

func (r *Ring) importLegacyCrashes() ([]FailureRecord, error) {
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
	unlock, err := lockFile(filepath.Join(r.Dir, "crash-import.lock"))
	if err != nil {
		return nil, err
	}
	defer unlock()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	var offset crashOffset
	if data, err := os.ReadFile(offsetPath); err == nil {
		_ = json.Unmarshal(data, &offset)
	}
	if offset.Size > info.Size() || offset.Size < 0 {
		offset = crashOffset{} // truncated or replaced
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
	sections := splitCrashSections(string(data), offset.Header)
	for i, section := range sections {
		at := info.ModTime()
		var before time.Time
		start, _ := time.Parse(time.RFC3339, section.header.Start)
		if i+1 < len(sections) && !start.IsZero() {
			next, _ := time.Parse(time.RFC3339, sections[i+1].header.Start)
			if next.After(start) {
				at, before = start, next
			}
		}
		imported, err := r.recordCrashSection(section, at, before, true)
		records = append(records, imported...)
		if err != nil {
			return records, err
		}
		offset.Header = section.header
	}
	offset.Size += int64(len(data))
	next, _ := json.Marshal(offset)
	if err := writeFileAtomic(offsetPath, next); err != nil {
		return records, err
	}
	return records, nil
}

func (r *Ring) recordCrashSection(section crashSection, at, before time.Time, blocked bool) ([]FailureRecord, error) {
	var records []FailureRecord
	for _, crash := range ParseCrashes(section.text) {
		record, err := r.Record(Failure{
			Kind: KindPanic, ErrorClass: crash.ErrorClass, Command: section.header.Kind,
			Source: SourceCrashFile, Stack: crash.Stack, ProjectRoot: section.header.Root,
			At: at, before: before, AutoReportBlocked: blocked, TUIInstance: section.header.TUIInstance,
		})
		if err != nil {
			return records, err
		}
		records = append(records, record)
	}
	return records, nil
}

type crashSection struct {
	header crashHeader
	text   string
}

func splitCrashSections(data string, header crashHeader) []crashSection {
	var sections []crashSection
	current := crashSection{header: header}
	var body strings.Builder
	flush := func() {
		if body.Len() > 0 || current.header.Kind != "" {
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
