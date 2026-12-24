package report

import (
	"context"
	"crypto/rand"
	"encoding/base32"
	"path/filepath"
	"sync"

	"github.com/Zen1th53/marshal/internal/install/report/send"
)

// Reporter makes the two reports: the one that the user writes and the one of a
// crash.
type Reporter struct {
	Version, Commit, Date string
	Folder                string // for traces and written reports; an absolute path
	Address               string // the server; "" when nothing is to be sent
	Lines                 func() []string
	Choice                func() (string, error)
	KeepChoice            func(string) error

	mu      sync.Mutex
	drafts  []draft
	crashes []pending
}

// Field is one line of a report as the user sees it.
type Field struct{ Name, Value string }

// Outcome is what became of a report.
type Outcome struct {
	Sentence string
	Sent     bool
	File     string // where the report was written, or ""
}

// newID returns a report number in the form that the server knows.
func newID() string {
	var b [5]byte
	rand.Read(b[:])
	return "MR-" + base32.StdEncoding.EncodeToString(b[:])
}

// deliver sends a report, or writes it to a file when sending is switched off
// or does not work.
func (r *Reporter) deliver(ctx context.Context, path string, body []byte) Outcome {
	address := send.Address(r.Address)
	if address != "" && send.Post(ctx, address, path, body) == nil {
		return Outcome{Sentence: "The report was sent. Thank you.", Sent: true}
	}
	why := "Sending is switched off"
	if address != "" {
		why = "The report could not be sent"
	}
	if !filepath.IsAbs(r.Folder) {
		return Outcome{Sentence: why + ", and there is no folder to write it to."}
	}
	file, err := send.Write(r.Folder, body)
	if err != nil {
		return Outcome{Sentence: why + ", and it could not be written to a file in " + r.Folder + "."}
	}
	return Outcome{Sentence: why + "; the report is only in the file " + file + ".", File: file}
}
