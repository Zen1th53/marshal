package report

import (
	"context"
	"crypto/rand"
	"encoding/base32"
	"math"
	"net/http"
	"path/filepath"
	"strconv"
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
	sent, why := deliver(ctx, address, "/v1/problem-reports", body)
	if sent {
		return Outcome{Sentence: thanks, Sent: true}
	}
	if !filepath.IsAbs(r.Folder) {
		return Outcome{Sentence: why + ", and there is no folder to write the report to."}
	}
	file, err := send.Write(r.Folder, body)
	if err != nil {
		return Outcome{Sentence: why + ", and the report could not be written to a file in " + r.Folder + "."}
	}
	return Outcome{Sentence: inFile(why, file), File: file}
}

const (
	thanks  = "The report was sent. Thank you."
	nothing = "Nothing was sent"
)

// deliver sends a report once, unless address is "". When the server has not taken it,
// why is the beginning of the sentence that tells the user. The sentence is kept in the
// list of earlier reports, so it says what was and not what to do now.
func deliver(ctx context.Context, address, path string, body []byte) (sent bool, why string) {
	if address == "" {
		return false, nothing
	}
	answer, err := send.Post(ctx, address, path, body)
	if err == nil && answer.Taken() {
		return true, ""
	}
	wait := ""
	if minutes := int(math.Ceil(answer.Wait.Minutes())); minutes == 1 {
		wait = " and asked for a wait of 1 minute"
	} else if minutes > 1 {
		wait = " and asked for a wait of " + strconv.Itoa(minutes) + " minutes"
	}
	switch answer.Status {
	case http.StatusBadRequest:
		return false, "The server did not accept the report"
	case http.StatusRequestEntityTooLarge:
		return false, "The server found the report too large"
	case http.StatusTooManyRequests:
		return false, "The server had too many reports" + wait
	case http.StatusServiceUnavailable:
		return false, "The server was not taking reports" + wait
	}
	return false, "The report could not be sent"
}

// inFile ends the sentence about a report that is kept in a file.
func inFile(why, file string) string {
	if why == nothing {
		return why + ", and Marshal kept the report in the file " + file + "."
	}
	return why + ", so Marshal kept the report in the file " + file + "."
}
