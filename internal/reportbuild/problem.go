package reportbuild

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/bugreport"
	"github.com/Zen1th53/marshal/internal/cloud"
	"github.com/Zen1th53/marshal/internal/redaction"
)

// A problem report is what a person writes about a problem, with an
// optional pasted log and the generated report attached, and submits with
// its own click on Submit (the Web Board form, `marshal report --send`).
// Every text is scrubbed before it is previewed and again before it is sent;
// the preview is the exact bytes that leave the machine. It is separate from
// telemetry and from automatic crash reports, which keep their structured
// payload (bugreport.Payload).

// Problem report limits.
const (
	// ProblemSummaryMax is the summary's limit in characters.
	ProblemSummaryMax = 200
	// ProblemDetailsMax is the details' limit in bytes.
	ProblemDetailsMax = 32 << 10
	// ProblemContactMax is the contact's limit in characters.
	ProblemContactMax = 200
	// ProblemKindManual is the payload's kind for a report a person wrote.
	ProblemKindManual = "manual"
)

// ProblemInput is what the person wrote and chose.
type ProblemInput struct {
	// Root is the folder the report describes.
	Root string
	// FailureID selects the stored failure the attached report describes;
	// empty means the newest.
	FailureID string
	Summary   string
	Details   string
	Contact   string
	// Attach adds the generated, scrubbed report.
	Attach   bool
	Security bool
	// Dir is the state folder; nil means bugreport.Dir.
	Dir func() (string, error)
	// Environ is the process environment for the known-secret pass; nil
	// means os.Environ().
	Environ []string
}

// ProblemPayload is the body posted to <endpoint>/v1/problem-reports. Field
// order and names are the contract.
type ProblemPayload struct {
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

// ProblemRemoved counts what scrubbing removed from the person's text and
// the attached report.
type ProblemRemoved struct {
	Secrets int `json:"secrets"`
	Paths   int `json:"paths"`
	Names   int `json:"names"`
}

// ProblemDraft is a scrubbed, cut problem report ready to preview and send.
type ProblemDraft struct {
	Payload ProblemPayload
	// Body is the exact request body.
	Body    []byte
	Removed ProblemRemoved
	// Notes say what was cut to fit a limit.
	Notes []string
	// ReportScrub says what scrubbing removed when the attached report was
	// built ("" when none is attached).
	ReportScrub string
	// Issue is the prefilled GitHub issue for the same report, the second
	// way to share it ("" for a security problem and in the governed
	// build). Like every issue link it carries no free text.
	Issue string
}

// ErrProblemSummary is a problem report without a summary.
var ErrProblemSummary = errors.New("write a summary of the problem")

// PrepareProblem scrubs the person's text and the attached report, cuts
// each to its limit with a visible note, and encodes the body. It saves and
// sends nothing.
func PrepareProblem(ctx context.Context, in ProblemInput) (ProblemDraft, error) {
	if strings.TrimSpace(in.Summary) == "" {
		return ProblemDraft{}, ErrProblemSummary
	}
	if in.FailureID != "" && !bugreport.ValidReportID(in.FailureID) {
		return ProblemDraft{}, fmt.Errorf("%q is not a report id (MR- and 8 letters or digits)", in.FailureID)
	}
	environ := in.Environ
	if environ == nil {
		environ = os.Environ()
	}
	built, _ := Build(ctx, Options{Root: in.Root, FailureID: in.FailureID, Security: in.Security, Dir: in.Dir, Environ: environ})
	r := built.Report
	// Each submission has its own id: the server keeps one report per id, so
	// reusing the generated report's id (the same for every report about one
	// project and failure) would drop a second submission. The draft keeps
	// this id through preview, send, saving and a retry from the queue; the
	// attached report keeps its own id in its text.
	p := ProblemPayload{
		ID: bugreport.NewReportID(), Signature: r.Sig, Kind: ProblemKindManual,
		Version: r.Env.Version, OS: r.Env.OS, Arch: r.Env.Arch, Edition: r.Env.Edition,
		Summary: in.Summary, Details: in.Details, Contact: in.Contact, Security: in.Security,
	}
	if in.Attach {
		p.Report = string(built.Data)
	}
	d, err := scrubProblem(p, problemRoots(in.Root), environ)
	if err != nil {
		return ProblemDraft{}, err
	}
	if in.Attach {
		d.ReportScrub = ScrubLine(r)
	}
	if link, err := bugreport.IssueURL(r); err == nil {
		d.Issue = link
	}
	return d, nil
}

// problemRoots are the project roots the anonymiser turns into <project>:
// the folder the report describes, unless it is the home folder.
func problemRoots(root string) []string {
	if root == "" || !filepath.IsAbs(root) {
		return nil
	}
	if home, err := os.UserHomeDir(); err == nil && filepath.Clean(home) == filepath.Clean(root) {
		return nil
	}
	return []string{root}
}

// scrubProblem scrubs, cuts and encodes p. The summary, details and attached
// report go through every pass; the contact the person chose to give goes
// through the secret passes and the path pass only, so an e-mail address
// stays readable. In the person's own text a secret loses only its value
// ("OPENAI_API_KEY=[REDACTED]") and a path inside home keeps its file name
// ("~/…/x.go"); the rest of the line stays.
func scrubProblem(p ProblemPayload, roots []string, environ []string) (ProblemDraft, error) {
	known := bugreport.CredentialEnvValues(environ)
	written := bugreport.SystemAnonymiserInput(roots...)
	written.KeepFileNames = true
	s := bugreport.NewScrubber(bugreport.NewAnonymiser(written), known)
	contact := bugreport.NewScrubber(bugreport.NewAnonymiser(bugreport.AnonymiserInput{Home: written.Home, ProjectRoots: roots, KeepFileNames: true, PathsOnly: true}), known)
	// report scrubs the attached report as the report builder does.
	report := bugreport.NewScrubber(bugreport.NewAnonymiser(bugreport.SystemAnonymiserInput(roots...)), known)
	var notes []string

	p.Summary = plainMarker(s.Text(oneLine(p.Summary)))
	if cut, ok := cutRunes(p.Summary, ProblemSummaryMax, " [cut]"); ok {
		p.Summary = cut
		notes = append(notes, fmt.Sprintf("The summary was cut to %d characters.", ProblemSummaryMax))
	}
	p.Details = plainMarker(s.Text(strings.ReplaceAll(p.Details, "\r\n", "\n")))
	if cut, ok := cutBytes(p.Details, ProblemDetailsMax, "\n[cut here: the details were longer than 32 KiB]"); ok {
		p.Details = cut
		notes = append(notes, "The details were cut to 32 KiB.")
	}
	p.Contact = plainMarker(contact.Text(oneLine(p.Contact)))
	if cut, ok := cutRunes(p.Contact, ProblemContactMax, " [cut]"); ok {
		p.Contact = cut
		notes = append(notes, fmt.Sprintf("The contact was cut to %d characters.", ProblemContactMax))
	}
	p.Report = report.Text(p.Report)

	body, err := encodeProblem(p)
	if err != nil {
		return ProblemDraft{}, err
	}
	if len(body) > cloud.MaxProblemReportBytes && p.Report != "" {
		// Each raw byte encodes to at least one byte, so cutting the
		// overflow (plus the note) from the report fits in one or two steps.
		const note = "\n[cut here: the report was too long to send whole]\n"
		full, keep := p.Report, len(p.Report)
		for i := 0; len(body) > cloud.MaxProblemReportBytes && keep > 0 && i < 8; i++ {
			keep = max(0, keep-(len(body)-cloud.MaxProblemReportBytes)-len(note)-64)
			p.Report, _ = cutBytes(full, keep+len(note), note)
			if body, err = encodeProblem(p); err != nil {
				return ProblemDraft{}, err
			}
		}
		notes = append(notes, "The attached report was cut to fit 96 KiB.")
	}
	if len(body) > cloud.MaxProblemReportBytes {
		return ProblemDraft{}, cloud.ErrProblemReportTooLarge
	}
	var removed ProblemRemoved
	for _, sc := range []*bugreport.Scrubber{s, contact, report} {
		secrets, paths, names := sc.Removed()
		removed.Secrets += secrets
		removed.Paths += paths
		removed.Names += names
	}
	return ProblemDraft{Payload: p, Body: body, Notes: notes, Removed: removed}, nil
}

// plainMarker writes each removed secret in the person's text as
// "[REDACTED]", the marker the known-secret pass writes, so a key reads the
// same whichever pass removed it: "OPENAI_API_KEY=[REDACTED]". Scrubbing the
// result again changes nothing.
func plainMarker(text string) string {
	return strings.ReplaceAll(text, redaction.Marker, "[REDACTED]")
}

// encodeProblem writes p as one JSON object without HTML escaping: the
// scrubbed text is full of <path> and <project>, which would triple in size.
func encodeProblem(p ProblemPayload) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(p); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}

// oneLine puts a one-line field on one line: each line break or tab becomes
// one space and the ends are trimmed. Spaces inside stay as entered.
func oneLine(s string) string {
	return strings.TrimSpace(strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ", "\t", " ").Replace(s))
}

// cutRunes cuts s to at most limit characters, the note included.
func cutRunes(s string, limit int, note string) (string, bool) {
	if utf8.RuneCountInString(s) <= limit {
		return s, false
	}
	r := []rune(s)
	keep := max(0, limit-utf8.RuneCountInString(note))
	return strings.TrimSpace(string(r[:keep])) + note, true
}

// cutBytes cuts s to at most limit bytes, the note included, on a
// character boundary.
func cutBytes(s string, limit int, note string) (string, bool) {
	if len(s) <= limit {
		return s, false
	}
	keep := max(0, limit-len(note))
	for keep > 0 && !utf8.RuneStart(s[keep]) {
		keep--
	}
	return s[:keep] + note, true
}

// Line says what was removed, for the preview: "1 secret removed, 1 path
// removed, 0 names removed".
func (r ProblemRemoved) Line() string {
	removed := func(n int, one string) string {
		if n == 1 {
			return "1 " + one + " removed"
		}
		return fmt.Sprintf("%d %ss removed", n, one)
	}
	return removed(r.Secrets, "secret") + ", " + removed(r.Paths, "path") + ", " + removed(r.Names, "name")
}

// PreviewText is the exact text that will leave the machine, field by
// field, then what was removed and cut.
func (d ProblemDraft) PreviewText() string {
	var b strings.Builder
	p := d.Payload
	or := func(v, fallback string) string {
		if v == "" {
			return fallback
		}
		return v
	}
	fmt.Fprintf(&b, "Report id: %s\n", p.ID)
	fmt.Fprintf(&b, "Signature: %s\n", or(p.Signature, "(none)"))
	fmt.Fprintf(&b, "Kind: %s · Marshal %s (%s) · %s/%s\n", p.Kind, or(p.Version, "unknown"), or(p.Edition, "unknown"), or(p.OS, "unknown"), or(p.Arch, "unknown"))
	fmt.Fprintf(&b, "Security problem: %s\n", map[bool]string{true: "yes", false: "no"}[p.Security])
	fmt.Fprintf(&b, "Summary: %s\n", p.Summary)
	fmt.Fprintf(&b, "Contact: %s\n", or(p.Contact, "(none)"))
	b.WriteString("\n----- details -----\n")
	b.WriteString(or(p.Details, "(none)"))
	b.WriteString("\n----- end of details -----\n")
	if p.Report == "" {
		b.WriteString("\nNo generated report attached.\n")
	} else {
		b.WriteString("\n----- attached report -----\n")
		b.WriteString(p.Report)
		if !strings.HasSuffix(p.Report, "\n") {
			b.WriteString("\n")
		}
		b.WriteString("----- end of attached report -----\n")
	}
	b.WriteString("\n" + d.Summary() + "\n")
	return b.String()
}

// Summary is the counts and notes line under a preview.
func (d ProblemDraft) Summary() string {
	parts := []string{"Scrubbing: " + d.Removed.Line() + "."}
	if d.ReportScrub != "" {
		parts = append(parts, "The attached report, when it was built: "+d.ReportScrub+".")
	}
	parts = append(parts, d.Notes...)
	parts = append(parts, fmt.Sprintf("The request body is %d bytes (at most 96 KiB).", len(d.Body)))
	return strings.Join(parts, " ")
}

// ProblemState is how a problem report submission ended.
type ProblemState string

const (
	ProblemStateSent    ProblemState = "sent"
	ProblemStateSaved   ProblemState = "saved"
	ProblemStateRefused ProblemState = "refused"
)

// ProblemOutcome is the result shown in the form and kept in Settings.
type ProblemOutcome struct {
	ID    string       `json:"id"`
	State ProblemState `json:"state"`
	// Why says why a saved report was not sent: offline, off, governed or
	// development.
	Why string `json:"why,omitempty"`
	// Queued is true when the report waits to be offered at the next start.
	Queued bool   `json:"queued"`
	Path   string `json:"path,omitempty"`
	Reason string `json:"reason,omitempty"`
	// RetryAfterSeconds is the server's Retry-After on a 429.
	RetryAfterSeconds int    `json:"retryAfterSeconds,omitempty"`
	Line              string `json:"line"`
	At                string `json:"at"`
}

// Saved-report reasons.
const (
	ProblemWhyOffline     = "offline"
	ProblemWhyOff         = "reports are switched off (MARSHAL_CLOUD_ENDPOINT=off)"
	ProblemWhyGoverned    = "governed edition"
	ProblemWhyDevelopment = "development build: it never contacts the Marshal Community Cloud; set MARSHAL_CLOUD_ENDPOINT to send"
	ProblemWhyEndpoint    = "MARSHAL_CLOUD_ENDPOINT is not an https address"
)

// SendOptions say where a problem report goes.
type SendOptions struct {
	Root string
	// Dir is the state folder; nil means bugreport.Dir.
	Dir     func() (string, error)
	Environ []string
	// Now is the clock; nil means time.Now.
	Now func() time.Time
	// Queued is the saved file a report from the queue came from: it is
	// removed once the report is sent or refused.
	Queued string
}

// ErrProblemChanged means scrubbing again at send time changed the text the
// person previewed; nothing was sent.
var ErrProblemChanged = errors.New("the report changed when it was checked again; preview it again before you send it")

// SendProblem scrubs the previewed payload again and, when that changes
// nothing, sends exactly the previewed body. A network failure, a 404 or a
// 5xx saves the report and queues it; with reports switched off, in the
// governed edition and in a development build it is saved and never queued.
func SendProblem(ctx context.Context, d ProblemDraft, o SendOptions) (ProblemOutcome, error) {
	environ := o.Environ
	if environ == nil {
		environ = os.Environ()
	}
	now := time.Now
	if o.Now != nil {
		now = o.Now
	}
	again, err := scrubProblem(d.Payload, problemRoots(o.Root), environ)
	if err != nil {
		return ProblemOutcome{}, err
	}
	if !bytes.Equal(again.Body, d.Body) {
		return ProblemOutcome{}, ErrProblemChanged
	}
	out := ProblemOutcome{ID: d.Payload.ID, At: now().UTC().Format(time.RFC3339)}
	save := func(why string, queue bool) (ProblemOutcome, error) {
		path, err := saveProblem(o.Dir, d, queue, now())
		if err != nil {
			return out, fmt.Errorf("save the problem report: %w", err)
		}
		if o.Queued != "" && o.Queued != path {
			_ = os.Remove(o.Queued)
		}
		out.State, out.Why, out.Queued, out.Path = ProblemStateSaved, why, queue, path
		out.Line = fmt.Sprintf("Saved on this computer, not sent (%s) — %s — %s", why, out.ID, path)
		return out, nil
	}
	finish := func(out ProblemOutcome, err error) (ProblemOutcome, error) { return record(o.Dir, out, err) }
	if !bugreport.PublicSharing {
		return finish(save(ProblemWhyGoverned, false))
	}
	cfg := cloud.LoadConfig()
	switch {
	case cfg.DevelopmentBuild:
		return finish(save(ProblemWhyDevelopment, false))
	case !cfg.Enabled():
		return finish(save(ProblemWhyOff, false))
	}
	client, err := cloud.NewClient(cfg.Endpoint, "problem-report")
	if err != nil {
		return finish(save(ProblemWhyEndpoint, false))
	}
	result, _ := client.SendProblemReport(ctx, d.Body)
	switch result.Outcome {
	case cloud.ProblemSent:
		if o.Queued != "" {
			_ = os.Remove(o.Queued)
		}
		out.State = ProblemStateSent
		out.Line = "Sent — " + out.ID
		return record(o.Dir, out, nil)
	case cloud.ProblemRefused:
		if o.Queued != "" {
			_ = os.Remove(o.Queued)
		}
		out.State, out.Reason = ProblemStateRefused, result.Reason
		out.Line = "The server refused: " + result.Reason
		if result.RetryAfter > 0 {
			out.RetryAfterSeconds = int(result.RetryAfter / time.Second)
			out.Line += fmt.Sprintf(" (try again in %s)", result.RetryAfter.Round(time.Second))
		}
		out.Line += " — " + out.ID
		return record(o.Dir, out, nil)
	}
	return finish(save(ProblemWhyOffline, true))
}

// The saved reports live in the problem-report folder (bugreport.Dir):
//
//	problem-reports/pending/  queued: offered once at the next start
//	problem-reports/saved/    kept, never sent by itself
//	problem-reports/results.json  the last results, for Settings
//	problem-reports/offered.json  pending reports already offered once
func problemDir(dirFn func() (string, error)) (string, error) {
	if dirFn == nil {
		dirFn = bugreport.Dir
	}
	dir, err := dirFn()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "problem-reports"), nil
}

// ProblemFolder is where saved problem reports are kept.
func ProblemFolder(dirFn func() (string, error)) (string, error) { return problemDir(dirFn) }

func saveProblem(dirFn func() (string, error), d ProblemDraft, queue bool, at time.Time) (string, error) {
	dir, err := problemDir(dirFn)
	if err != nil {
		return "", err
	}
	sub := "saved"
	if queue {
		sub = "pending"
	}
	path := filepath.Join(dir, sub, "problem-report-"+d.Payload.ID+"-"+at.UTC().Format("20060102T150405Z")+".json")
	return path, bugreport.WriteReportFile(path, d.Body)
}

// maxProblemResults bounds results.json.
const maxProblemResults = 20

func record(dirFn func() (string, error), out ProblemOutcome, err error) (ProblemOutcome, error) {
	if err != nil {
		return out, err
	}
	dir, derr := problemDir(dirFn)
	if derr != nil {
		return out, nil
	}
	results := ProblemResults(dirFn)
	results = append(results, out)
	if len(results) > maxProblemResults {
		results = results[len(results)-maxProblemResults:]
	}
	if data, merr := json.MarshalIndent(results, "", "  "); merr == nil {
		_ = bugreport.WriteReportFile(filepath.Join(dir, "results.json"), data)
	}
	return out, nil
}

// ProblemResults are the last problem report results, oldest first.
func ProblemResults(dirFn func() (string, error)) []ProblemOutcome {
	dir, err := problemDir(dirFn)
	if err != nil {
		return nil
	}
	data, err := os.ReadFile(filepath.Join(dir, "results.json"))
	if err != nil {
		return nil
	}
	var out []ProblemOutcome
	if json.Unmarshal(data, &out) != nil {
		return nil
	}
	return out
}

// QueuedProblem is a saved report waiting to be sent.
type QueuedProblem struct {
	Path  string
	Draft ProblemDraft
}

// PendingProblems are the queued reports, oldest first. A file that does not
// read as a problem report is skipped.
func PendingProblems(dirFn func() (string, error)) []QueuedProblem {
	dir, err := problemDir(dirFn)
	if err != nil {
		return nil
	}
	entries, err := os.ReadDir(filepath.Join(dir, "pending"))
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasPrefix(e.Name(), "problem-report-") && strings.HasSuffix(e.Name(), ".json") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	var out []QueuedProblem
	for _, name := range names {
		path := filepath.Join(dir, "pending", name)
		data, err := os.ReadFile(path)
		if err != nil || len(data) > cloud.MaxProblemReportBytes {
			continue
		}
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.DisallowUnknownFields()
		var p ProblemPayload
		if dec.Decode(&p) != nil || !bugreport.ValidReportID(p.ID) {
			continue
		}
		out = append(out, QueuedProblem{Path: path, Draft: ProblemDraft{Payload: p, Body: data}})
	}
	return out
}

// OfferPending returns the queued reports not offered before and marks them
// offered: each queued report is offered once, at the next start.
func OfferPending(dirFn func() (string, error)) []QueuedProblem {
	dir, err := problemDir(dirFn)
	if err != nil {
		return nil
	}
	marker := filepath.Join(dir, "offered.json")
	offered := map[string]bool{}
	if data, err := os.ReadFile(marker); err == nil {
		var names []string
		if json.Unmarshal(data, &names) == nil {
			for _, n := range names {
				offered[n] = true
			}
		}
	}
	var fresh []QueuedProblem
	var keep []string
	for _, q := range PendingProblems(dirFn) {
		name := filepath.Base(q.Path)
		keep = append(keep, name)
		if !offered[name] {
			fresh = append(fresh, q)
		}
	}
	if len(fresh) > 0 {
		if data, err := json.Marshal(keep); err == nil {
			_ = bugreport.WriteReportFile(marker, data)
		}
	}
	return fresh
}

// KeepProblem moves a queued report out of the queue: it stays saved and is
// never sent by itself.
func KeepProblem(q QueuedProblem) (string, error) {
	dest := filepath.Join(filepath.Dir(filepath.Dir(q.Path)), "saved", filepath.Base(q.Path))
	if err := bugreport.WriteReportFile(dest, q.Draft.Body); err != nil {
		return "", err
	}
	return dest, os.Remove(q.Path)
}

// DeleteProblem removes a saved report.
func DeleteProblem(q QueuedProblem) error { return os.Remove(q.Path) }

// OfferQuestion is the start-up question about queued reports.
func OfferQuestion(n int) string {
	if n == 1 {
		return "1 problem report was not sent — send now / keep / delete"
	}
	return fmt.Sprintf("%d problem reports were not sent — send now / keep / delete", n)
}
