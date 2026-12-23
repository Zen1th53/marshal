package bugreport

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// MaxReportBytes caps a rendered report. It fits OSC 52 clipboard limits and
// GitHub's 65,536-character issue body.
const MaxReportBytes = 48 << 10

const (
	jsonFenceOpen  = "```marshal-report\n"
	jsonFenceClose = "\n```\n"
)

// Render writes the report as one Markdown document: a human section, then
// the same data as a versioned ```marshal-report JSON block. The result is
// at most MaxReportBytes; the stderr lines, then older failures, then stack
// frames are shortened to fit.
func Render(r Report) []byte {
	for {
		out := render(r)
		if len(out) <= MaxReportBytes || !shrink(&r) {
			return out
		}
	}
}

// shrink drops the least useful remaining detail; false when nothing is left
// to drop.
func shrink(r *Report) bool {
	switch {
	case r.TUIChild != nil && len(r.TUIChild.Stderr) > 0:
		n := len(r.TUIChild.Stderr) / 2
		r.TUIChild.Stderr = r.TUIChild.Stderr[len(r.TUIChild.Stderr)-n:]
		if n == 0 {
			r.TUIChild.Stderr = []string{}
		}
	case len(r.Recent) > 0:
		r.Recent = r.Recent[1:]
	case len(r.Problems) > 0:
		r.Problems = r.Problems[:len(r.Problems)-1]
	case r.Failure != nil && len(r.Failure.Stack) > 8:
		r.Failure.Stack = r.Failure.Stack[:8]
	default:
		return false
	}
	return true
}

func render(r Report) []byte {
	var b bytes.Buffer
	w := func(format string, args ...any) { fmt.Fprintf(&b, format, args...) }
	w("# Marshal problem report %s\n\n", r.ID)
	w("Made by `marshal report`. It holds only the fields below. Secrets, paths and user, host and project names were removed before it was written (see Scrubbing). Read all of it before you share it.\n\n")
	if r.Security {
		w("**Security problem:** do not post this in a public issue. Send it through the private channel in SECURITY.md.\n\n")
	}
	w("## What happened?\n\n<!-- Write what you were doing and what you expected. Do not paste secrets, tokens or private code. -->\n\n")

	w("## Summary\n\n| Field | Value |\n|---|---|\n")
	row := func(name, value string) { w("| %s | %s |\n", name, cell(value)) }
	row("Report id", r.ID)
	row("Signature", orNone(r.Sig))
	row("Created", r.CreatedAt)
	row("Marshal version", r.Env.Version)
	row("Commit", orNone(r.Env.Commit))
	row("Build date", orNone(r.Env.BuildDate))
	row("Edition", r.Env.Edition)
	row("State schema", r.Env.SchemaVersion)
	row("Platform", fmt.Sprintf("%s/%s", r.Env.OS, r.Env.Arch))
	row("WSL", yesNo(r.Env.WSL))
	row("Go", r.Env.GoVersion)
	row("Terminal", r.Env.TermProgram)
	row("Telemetry", r.Settings.Telemetry)
	row("Update check", r.Settings.UpdateCheck)
	row("Cloud endpoint", r.Settings.CloudEndpoint)
	project := "no Marshal state in this folder"
	if r.Project.Found {
		project = fmt.Sprintf("found; database %s", r.Project.Database)
		if r.Project.Database == "ok" {
			project += fmt.Sprintf(", schema %d", r.Project.SchemaVersion)
		}
	}
	row("Project state", project)
	w("\n## Providers\n\n")
	if len(r.Env.Providers) == 0 {
		w("No provider CLI found on PATH.\n")
	}
	for _, p := range r.Env.Providers {
		login := "login unknown"
		switch p.Login {
		case "logged_in":
			login = "signed in"
		case "logged_out":
			login = "signed out"
		}
		w("- %s: %s, %s\n", p.Name, orValue(p.Version, "version unknown"), login)
	}

	w("\n## Failure\n\n")
	if r.Failure == nil {
		w("No stored failure. This report describes the setup only.\n")
	} else {
		f := r.Failure
		w("- Id: %s\n- Signature: %s\n- Kind: %s\n- Error class: %s\n- Command: %s\n- Exit code: %d\n- Seen by: %s\n- When: %s\n", f.ID, f.Sig, f.Kind, f.ErrorClass, f.Command, f.ExitCode, f.Source, f.OccurredAt)
		w("\nMarshal stack (function names only):\n\n```text\n")
		if len(f.Stack) == 0 {
			w("(none)\n")
		}
		for _, frame := range f.Stack {
			w("%s\n", frame)
		}
		w("```\n")
	}

	w("\n## Recent failures\n\n")
	for _, id := range r.NotDelivered {
		w("- Automatic crash report %s was not delivered.\n", id)
	}
	if len(r.Recent) == 0 && len(r.NotDelivered) == 0 {
		w("None stored.\n")
	} else if len(r.Recent) > 0 {
		w("| Id | When | Kind | Error class | Command | Exit | Seen by | Signature |\n|---|---|---|---|---|---|---|---|\n")
		for _, f := range r.Recent {
			w("| %s | %s | %s | %s | %s | %d | %s | %s |\n", f.ID, f.OccurredAt, f.Kind, f.ErrorClass, f.Command, f.ExitCode, f.Source, f.Sig)
		}
	}

	if r.TUIChild != nil {
		w("\n## Control centre's last exit\n\nExit status: %s\n\n```text\n", r.TUIChild.Status)
		if len(r.TUIChild.Stderr) == 0 {
			w("(no Go traceback)\n")
		}
		for _, line := range r.TUIChild.Stderr {
			w("%s\n", line)
		}
		w("```\n")
	}

	w("\n## Collector problems\n\n")
	if len(r.Problems) == 0 {
		w("None.\n")
	}
	for _, p := range r.Problems {
		w("- %s\n", p)
	}

	w("\n## Scrubbing\n\n- Known secrets removed: %d\n- Secret patterns redacted: %d\n- Lines removed as possible secrets: %d\n- Paths and names anonymised: %d\n",
		r.Scrub.KnownSecrets, r.Scrub.Redacted, r.Scrub.LinesDropped, r.Scrub.Anonymised)
	w("\nNever included: source code, diffs, prompts, transcripts, pane content, memory, the state database, environment values, command arguments, git remotes, branch names, installation id or keys.\n")

	data, _ := json.MarshalIndent(r, "", "  ")
	w("\n## Machine-readable copy\n\nThe same data, for Marshal's maintainers:\n\n%s%s%s", jsonFenceOpen, data, jsonFenceClose)
	return b.Bytes()
}

func cell(v string) string { return strings.ReplaceAll(v, "|", `\|`) }

func orNone(v string) string { return orValue(v, "none") }

func orValue(v, fallback string) string {
	if v == "" {
		return fallback
	}
	return v
}

func yesNo(v bool) string {
	if v {
		return "yes"
	}
	return "no"
}

// ErrNoReportBlock means the text has no intact ```marshal-report block.
var ErrNoReportBlock = errors.New("the file has no intact marshal-report block")

// ParseReport reads the JSON block of a rendered (and possibly edited)
// report. Unknown fields are rejected, so an edit cannot smuggle data into
// what an outbound action reads. The tmux version that reports of earlier
// versions name is accepted and dropped.
func ParseReport(data []byte) (Report, error) {
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	start := strings.LastIndex(text, jsonFenceOpen)
	if start < 0 {
		return Report{}, ErrNoReportBlock
	}
	body := text[start+len(jsonFenceOpen):]
	end := strings.Index(body, "\n```")
	if end < 0 {
		return Report{}, ErrNoReportBlock
	}
	decoder := json.NewDecoder(strings.NewReader(body[:end]))
	decoder.DisallowUnknownFields()
	var stored struct {
		Report
		Env struct {
			Environment
			TmuxVersion json.RawMessage `json:"tmux_version"`
		} `json:"environment"`
	}
	if err := decoder.Decode(&stored); err != nil {
		return Report{}, fmt.Errorf("%w: %v", ErrNoReportBlock, err)
	}
	r := stored.Report
	r.Env = stored.Env.Environment
	if r.Schema != ReportSchema || !ValidReportID(r.ID) {
		return Report{}, fmt.Errorf("%w: unexpected schema or id", ErrNoReportBlock)
	}
	return r, nil
}

// Rescrub runs the scrub passes over an edited report and returns the text
// to keep and what changed. It is a fixed point on scrubbed text.
func Rescrub(data []byte, anon AnonymiserInput, knownSecrets []string) ([]byte, ScrubCounts) {
	s := NewScrubber(NewAnonymiser(anon), knownSecrets)
	return []byte(s.Text(string(data))), s.Counts
}

var (
	domainPattern = regexp.MustCompile(`(?i)\b(?:[a-z0-9-]+\.)+(?:com|net|org|io|dev|app|ai|cloud|co|uk|de|ru|uz|cn|jp|fr|nl|internal|local|lan|corp|home)\b`)
	longHex       = regexp.MustCompile(`\b[0-9a-fA-F]{20,}\b`)
)

// knownDomains are hosts a report may name without a warning.
var knownDomains = map[string]bool{"github.com": true}

// Leftovers lists what the scrubber could not judge and a person should
// look at before sharing: unknown domains and long hex strings. The build's
// own commit is not a leftover.
func Leftovers(data []byte, r Report) []string {
	seen := map[string]bool{}
	var out []string
	add := func(kind, value string) {
		key := kind + value
		if seen[key] || len(out) >= 20 {
			return
		}
		seen[key] = true
		out = append(out, kind+": "+value)
	}
	text := string(data)
	for _, d := range domainPattern.FindAllString(text, -1) {
		if !knownDomains[strings.ToLower(d)] {
			add("domain", d)
		}
	}
	for _, h := range longHex.FindAllString(text, -1) {
		if h != r.Env.Commit {
			add("long hex string", h)
		}
	}
	return out
}

// issueVersion is what a release or source build's version looks like; an
// edited value that does not is replaced, so a link never carries free text.
var issueVersion = regexp.MustCompile(`^(v?[0-9]+\.[0-9]+\.[0-9]+[0-9A-Za-z.+-]{0,16}|dev(\+[0-9a-f]{1,8}(-dirty)?)?)$`)

// IssueURL is a prefilled GitHub issue for r in the public repository. It
// carries only enum fields, the version, the platform, the report id and the
// signature, each re-validated here; never free text. It is empty for a
// security report and in the governed build.
func IssueURL(r Report) (string, error) {
	if !PublicSharing || issueRepository == "" {
		return "", errors.New("this build does not open public issues; give the report file to your administrator")
	}
	if r.Security {
		return "", errors.New("a security problem is never opened as a public issue")
	}
	if !ValidReportID(r.ID) {
		return "", errors.New("the report id is not valid")
	}
	sig := ""
	if sigPattern.MatchString(r.Sig) {
		sig = r.Sig
	}
	kind, class := "problem", ""
	if r.Failure != nil && ValidKind(r.Failure.Kind) {
		kind = r.Failure.Kind
		if ValidErrorClass(r.Failure.ErrorClass) {
			class = r.Failure.ErrorClass
		}
	}
	version := token(r.Env.Version, 32)
	if !issueVersion.MatchString(version) {
		version = "unknown"
	}
	edition := r.Env.Edition
	if !oneOf(edition, "default", "governed") {
		edition = "unknown"
	}
	platform := normaliseOS(r.Env.OS) + "/" + normaliseArch(r.Env.Arch)
	if r.Env.WSL {
		platform += ", WSL"
	}
	title := "[Bug]: " + kind
	if class != "" {
		title += " " + class
	}
	title += " (" + r.ID + ")"
	ref := "Marshal report " + r.ID
	if sig != "" {
		ref += ", signature " + sig
	}
	ref += ", kind " + kind
	if class != "" {
		ref += ", error class " + class
	}
	ref += ".\nAttach the report file `marshal report` saved (marshal-report-" + r.ID + ".md) after reading it."
	q := url.Values{}
	q.Set("template", "bug_report.yml")
	q.Set("labels", "bug")
	q.Set("title", title)
	q.Set("version", fmt.Sprintf("{\"version\": %q, \"edition\": %q}", version, edition))
	q.Set("environment", platform)
	q.Set("report", ref)
	return issueRepository + "/issues/new?" + q.Encode(), nil
}

// SecurityAdvisoryURL is where a security problem is reported privately; it
// is empty in the governed build.
func SecurityAdvisoryURL() string {
	if issueRepository == "" {
		return ""
	}
	return issueRepository + "/security/advisories/new"
}
