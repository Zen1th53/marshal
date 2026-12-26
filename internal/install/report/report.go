package report

import (
	"context"
	"crypto/rand"
	"encoding/base32"
	"path/filepath"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/install/report/history"
	"github.com/Zen1th53/marshal/internal/install/report/send"
)

// Reporter makes the two reports: the one that the user writes and the one of a
// crash.
type Reporter struct {
	Version, Commit, Date string
	Folder                string // for traces and written reports; an absolute path
	Address               string // the server; "" when nothing is to be sent
	Pages                 string // the repository on the website, for a public issue
	Lines                 func() []string
	Choice                func() (string, error)
	KeepChoice            func(string) error
	Settled               func() // called when a crash is answered, before its report is sent

	looking  sync.Mutex // protects scans, pending questions and claims
	question *pending

	mu     sync.Mutex
	drafts []draft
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

func (r *Reporter) remember(about string, o *Outcome) {
	if filepath.IsAbs(r.Folder) {
		if err := history.Add(r.Folder, history.Entry{Time: time.Now(), About: about, Sentence: o.Sentence, Sent: o.Sent, File: o.File}); err != nil {
			o.Sentence += " Marshal could not update the report history."
		}
	}
}

func (r *Reporter) sendOrWrite(ctx context.Context, preview string, body []byte) Outcome {
	address := send.Address(r.Address)
	if preview != address {
		address = ""
	}
	if address != "" && send.Post(ctx, address, "/v1/problem-reports", body) == nil {
		return Outcome{Sentence: "The report was sent. Thank you.", Sent: true}
	}
	why := "Marshal kept this report offline"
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
	return Outcome{Sentence: why + ". The report is in the file " + file + ".", File: file}
}
