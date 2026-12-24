package report

import (
	"bytes"
	"context"
	"encoding/json"
	"runtime"
	"strings"

	"github.com/Zen1th53/marshal/internal/install/report/clean"
	"github.com/Zen1th53/marshal/internal/install/report/send"
)

const (
	maxWords   = 32 << 10 // bytes of the user's own text
	maxLines   = 24 << 10 // bytes of the last journal lines
	maxSummary = 200      // characters
	maxDrafts  = 16       // the oldest one is forgotten after that
)

// Draft is a bug report as it will be sent.
type Draft struct {
	ID     string
	Fields []Field
	Button string // the text of the button that sends it
}

type draft struct {
	id    string
	empty bool
	body  []byte
}

// problem is a bug report as the server takes it: every field is always there.
type problem struct {
	ID        string `json:"id"`
	Signature string `json:"signature"`
	Kind      string `json:"kind"`
	Version   string `json:"version"`
	OS        string `json:"os"`
	Arch      string `json:"arch"`
	Edition   string `json:"edition"`
	Summary   string `json:"summary"`
	Details   string `json:"details"`
	Report    string `json:"report"`
	Contact   string `json:"contact"`
	Security  bool   `json:"security"`
}

// Prepare makes a report from the user's words. It sends nothing. What the
// fields show is what SendDraft sends.
func (r *Reporter) Prepare(words string) (Draft, error) {
	words = strings.ToValidUTF8(clean.Text(strings.TrimSpace(words)), "")
	if len(words) > maxWords {
		const note = "\n[cut here]"
		words = strings.ToValidUTF8(words[:maxWords-len(note)], "") + note
	}
	var last string
	if r.Lines != nil {
		last = lastLines(r.Lines())
	}
	first, _, _ := strings.Cut(words, "\n")
	if runes := []rune(first); len(runes) > maxSummary {
		first = string(runes[:maxSummary])
	}
	p := problem{
		ID: newID(), Kind: "manual", Version: r.Version, OS: runtime.GOOS, Arch: runtime.GOARCH,
		Edition: "default", Summary: strings.TrimSpace(first), Details: words, Report: last,
	}
	var body bytes.Buffer
	out := json.NewEncoder(&body)
	out.SetEscapeHTML(false)
	if err := out.Encode(p); err != nil {
		return Draft{}, err
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.drafts = append(r.drafts, draft{id: p.ID, empty: words == "", body: bytes.TrimSpace(body.Bytes())})
	if len(r.drafts) > maxDrafts {
		r.drafts = r.drafts[1:]
	}
	d := Draft{ID: p.ID, Button: "Send", Fields: []Field{
		{"What happened", words},
		{"Marshal", r.Version},
		{"System", runtime.GOOS + "/" + runtime.GOARCH},
		{"Last lines of the journal", last},
	}}
	if send.Address(r.Address) == "" {
		d.Button = "Write to a file"
	}
	return d, nil
}

// lastLines cleans the lines and keeps the newest ones that fit.
func lastLines(lines []string) string {
	size, from := 0, len(lines)
	cleaned := make([]string, len(lines))
	for from > 0 {
		cleaned[from-1] = strings.ToValidUTF8(clean.Line(lines[from-1]), "")
		size += len(cleaned[from-1]) + 1
		if size > maxLines {
			break
		}
		from--
	}
	return strings.Join(cleaned[from:], "\n")
}

// SendDraft sends a prepared report. It is called only for the user's click.
func (r *Reporter) SendDraft(ctx context.Context, id string) Outcome {
	r.mu.Lock()
	var found *draft
	for i, d := range r.drafts {
		if d.id != id {
			continue
		}
		if d.empty {
			r.mu.Unlock()
			return Outcome{Sentence: "Write what happened first."}
		}
		found = &d
		r.drafts = append(r.drafts[:i:i], r.drafts[i+1:]...)
		break
	}
	r.mu.Unlock()
	if found == nil {
		return Outcome{Sentence: "This report is no longer open; please start it again."}
	}
	return r.deliver(ctx, "/v1/problem-reports", found.body)
}
