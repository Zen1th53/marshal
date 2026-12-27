package report

import (
	"bytes"
	"context"
	"encoding/json"
	"runtime"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/install/report/clean"
	"github.com/Zen1th53/marshal/internal/install/report/crash"
	"github.com/Zen1th53/marshal/internal/install/report/issue"
	"github.com/Zen1th53/marshal/internal/install/report/send"
)

const (
	maxWords   = 32 << 10 // bytes of the user's own text
	maxLines   = 24 << 10 // bytes of the last journal lines
	maxSummary = 200      // characters
	maxContact = 200      // characters
	maxDrafts  = 16       // the oldest one is forgotten after that
)

// Draft is a bug report as it will be sent.
type Draft struct {
	ID     string
	Fields []Field
	Button string // the text of the button that sends it
	Issue  string // a page on which the user can tell it in public, or ""
}

const (
	writeFirst = "Write what happened first."
	noLonger   = "This report is no longer open; please start it again."
)

type draft struct {
	address string
	id      string
	empty   bool
	body    []byte
	summary string
	file    string // where Keep has written it, or ""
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

// Prepare makes a report from the user's words. contact is how to reach the user,
// if the user wants that, or "". It sends nothing. What the fields show is what
// SendDraft sends.
func (r *Reporter) Prepare(words, contact string) (Draft, error) {
	// Cleaning can leave blank lines where signs that nobody can see stood, so the
	// blank edges go after it. What is left begins with the summary.
	words = strings.TrimSpace(strings.ToValidUTF8(clean.Text(words), ""))
	if len(words) > maxWords {
		const note = "\n[cut here]"
		words = strings.ToValidUTF8(words[:maxWords-len(note)], "") + note
	}
	var last string
	if r.Lines != nil {
		last = lastLines(r.Lines())
	}
	first, _, _ := strings.Cut(words, "\n")
	first = strings.TrimSpace(cut(first, maxSummary))
	contact = strings.TrimSpace(cut(strings.ToValidUTF8(clean.Line(contact), ""), maxContact))
	version := crash.Build{Version: r.Version}.Clean().Version
	system, processor := crash.Platform(runtime.GOOS, runtime.GOARCH)
	p := problem{
		ID: newID(), Kind: "manual", Version: version, OS: system, Arch: processor,
		Edition: "default", Summary: first, Details: words, Report: last, Contact: contact,
	}
	var body bytes.Buffer
	out := json.NewEncoder(&body)
	out.SetEscapeHTML(false)
	if err := out.Encode(p); err != nil {
		return Draft{}, err
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	address := send.Address(r.Address)
	r.drafts = append(r.drafts, draft{address: address, id: p.ID, empty: first == "", body: bytes.TrimSpace(body.Bytes()), summary: first})
	if len(r.drafts) > maxDrafts {
		r.drafts = r.drafts[1:]
	}
	system += "/" + processor
	d := Draft{ID: p.ID, Button: "Send", Issue: issue.Address(r.Pages, version, system, p.ID), Fields: []Field{
		{"What happened", words},
		{"Marshal", version},
		{"System", system},
		{"Last lines of the journal", last},
	}}
	if contact != "" {
		d.Fields = append(d.Fields, Field{"How to reach you", contact})
	}
	if address == "" {
		d.Button = "Write to a file"
	}
	return d, nil
}

func cut(text string, most int) string {
	if runes := []rune(text); len(runes) > most {
		return string(runes[:most])
	}
	return text
}

// lastLines cleans the lines and keeps the newest ones that fit.
func lastLines(lines []string) string {
	// Clean adjacent lines together so that wrapping a link or a private key
	// cannot leave the continuation exposed.
	size, from := 0, len(lines)
	for from > 0 && len(lines[from-1])+1 <= maxLines-size {
		size += len(lines[from-1]) + 1
		from--
	}
	text := clean.Text(strings.Join(lines[from:], "\n"))
	cleaned := strings.Split(text, "\n")
	for i, line := range cleaned {
		cleaned[i] = strings.Join(strings.Fields(line), " ")
	}
	last := strings.TrimSpace(strings.Join(cleaned, "\n"))
	if len(last) > maxLines {
		return ""
	}
	return last
}

// SendDraft sends a prepared report. It is called only for the user's click.
func (r *Reporter) SendDraft(ctx context.Context, id string) Outcome {
	found, err := r.take(id)
	if err != nil {
		return Outcome{Sentence: err.Error()}
	}
	o := r.sendOrWrite(ctx, found.address, found.body)
	if !o.Sent && o.File == "" {
		r.mu.Lock()
		if len(r.drafts) < maxDrafts {
			r.drafts = append(r.drafts, found)
		}
		r.mu.Unlock()
	} else {
		r.remember(found.summary, &o)
	}
	return o
}

// take returns a report that can be sent, and closes it.
func (r *Reporter) take(id string) (draft, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	d, err := r.open(id)
	if err != nil {
		return draft{}, err
	}
	found := *d
	r.drafts = slices.DeleteFunc(r.drafts, func(d draft) bool { return d.id == id })
	return found, nil
}
