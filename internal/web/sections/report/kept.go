package report

import (
	"encoding/json"
	"errors"
	"os"
	"slices"
	"time"
)

const keptMost = 1 << 20 // bytes of a written report that are read

// kept shows a report that was written on this computer, by the time it has in the
// list. Only a file of the list is read, never one that a page names.
func (p *Page) kept(at string) any {
	when, err := time.Parse(time.RFC3339Nano, at)
	p.mu.Lock()
	i := slices.IndexFunc(p.sent, func(s Sent) bool { return err == nil && s.File != "" && s.At.Equal(when) })
	file := ""
	if i >= 0 {
		file = p.sent[i].File
	}
	p.mu.Unlock()
	if file == "" {
		return refused(errors.New("This report is not here any more."))
	}
	info, err := os.Stat(file)
	if err != nil || !info.Mode().IsRegular() || info.Size() > keptMost {
		return refused(errors.New("The file of this report could not be read."))
	}
	content, err := os.ReadFile(file)
	if err != nil {
		return refused(errors.New("The file of this report could not be read."))
	}
	var r struct{ Summary, Details, Report, Contact, Version, OS, Arch string }
	if json.Unmarshal(content, &r) != nil {
		return refused(errors.New("The file of this report could not be read."))
	}
	system := r.OS
	if r.Arch != "" {
		system += ", " + r.Arch
	}
	return map[string]any{"status": "done", "file": file, "fields": []Field{{"What went wrong", r.Summary}, {"Details", r.Details},
		{"What happened before", r.Report}, {"How to reach you", r.Contact}, {"Version", r.Version}, {"System", system}}}
}
