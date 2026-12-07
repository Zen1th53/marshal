// Package reportbuild is the one builder behind every "report a problem"
// surface: `marshal report`, the TUI's /report and the Web Board's Report a
// problem. Each surface is a thin wrapper over Build and the texts here, so
// what is collected, how it is scrubbed and what a person is told before
// anything leaves the computer is the same everywhere.
package reportbuild

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/Zen1th53/marshal/internal/bugreport"
	"github.com/Zen1th53/marshal/internal/cloud"
	"github.com/Zen1th53/marshal/internal/update"
)

// CollectTimeout bounds a whole build; each collector has its own, shorter
// bound inside bugreport.Collect.
const CollectTimeout = 20 * time.Second

// Options say what to build and whether to save it.
type Options struct {
	// Root is the folder the report describes (the project, or wherever
	// the person ran it, ~ included).
	Root string
	// FailureID selects a stored failure; empty means the newest.
	FailureID string
	// Security marks a security problem: no public issue is offered.
	Security bool
	// Save writes the report to Output, or to Dir()/reports when Output
	// is empty. The Web Board does not save: its Download button does.
	Save   bool
	Output string
	// Dir is the state folder; nil means bugreport.Dir.
	Dir func() (string, error)
	// Environ is the process environment for the known-secret pass; nil
	// means os.Environ().
	Environ []string
	// Settings overrides the sharing settings (tests); nil reads them.
	Settings *bugreport.Settings
	// Now is the clock; nil means time.Now.
	Now func() time.Time
}

// Built is a finished report: the data, the exact bytes and, when saved,
// where they are.
type Built struct {
	Report bugreport.Report
	Data   []byte
	// Path is empty when the report was not saved.
	Path string
}

// Settings are Marshal's sharing settings as enums, read without writing
// anything.
func Settings() bugreport.Settings {
	s := bugreport.Settings{Telemetry: "off", UpdateCheck: "on"}
	if cloud.TelemetryActive() {
		s.Telemetry = "on"
	}
	if update.Disabled() {
		s.UpdateCheck = "off"
	}
	cfg := cloud.LoadConfig()
	switch {
	case cfg.DevelopmentBuild:
		s.CloudEndpoint = "development"
	case !cfg.Enabled():
		s.CloudEndpoint = "off"
	case cloud.IsProductionEndpoint(cfg.Endpoint):
		s.CloudEndpoint = "default"
	default:
		s.CloudEndpoint = "custom"
	}
	return s
}

// DefaultPath is where a saved report goes when no path was given.
func DefaultPath(stateDir, reportID string) string {
	return filepath.Join(stateDir, "reports", "marshal-report-"+reportID+".md")
}

// FileName is the name a report is saved or downloaded under.
func FileName(reportID string) string { return "marshal-report-" + reportID + ".md" }

// Build collects, scrubs and renders a report. It needs no tmux, daemon,
// network or project lock. Only saving can fail: a report that cannot be
// saved is still returned, with the error.
func Build(ctx context.Context, o Options) (Built, error) {
	dirFn := o.Dir
	if dirFn == nil {
		dirFn = bugreport.Dir
	}
	environ := o.Environ
	if environ == nil {
		environ = os.Environ()
	}
	settings := Settings()
	if o.Settings != nil {
		settings = *o.Settings
	}
	stateDir, dirErr := dirFn()
	in := bugreport.Inputs{
		Root: o.Root, FailureID: o.FailureID, Settings: settings,
		Security: o.Security, Environ: environ, Now: o.Now,
	}
	if dirErr == nil {
		ring := &bugreport.Ring{Dir: stateDir, Now: o.Now}
		// A crash the runtime wrote since the last start becomes a record.
		_, _ = ring.ImportCrashes()
		in.Ring = ring
	}
	collectCtx, cancel := context.WithTimeout(ctx, CollectTimeout)
	report := bugreport.Collect(collectCtx, in)
	cancel()
	if dirErr != nil {
		report.Problems = append(report.Problems, "failure records: no state folder")
	}
	built := Built{Report: report, Data: bugreport.Render(report)}
	if !o.Save {
		return built, nil
	}
	path := o.Output
	if path == "" {
		if dirErr != nil {
			return built, fmt.Errorf("choose where to save the report: %w; pass --output PATH", dirErr)
		}
		path = DefaultPath(stateDir, report.ID)
	} else if !filepath.IsAbs(path) {
		path = filepath.Join(o.Root, path)
	}
	if err := bugreport.WriteReportFile(path, built.Data); err != nil {
		return built, fmt.Errorf("save the report: %w", err)
	}
	built.Path = path
	return built, nil
}

// Field is one line of a report's short summary.
type Field struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Summary is the short form of a report every surface shows first: what it
// is about, without the full text.
func Summary(r bugreport.Report) []Field {
	or := func(v, fallback string) string {
		if v == "" {
			return fallback
		}
		return v
	}
	out := []Field{
		{"Report id", r.ID},
		{"Marshal", fmt.Sprintf("%s (%s)", or(r.Env.Version, "unknown"), or(r.Env.Edition, "unknown"))},
		{"Platform", fmt.Sprintf("%s/%s", or(r.Env.OS, "unknown"), or(r.Env.Arch, "unknown"))},
		{"tmux", or(r.Env.TmuxVersion, "not found")},
	}
	if r.Failure == nil {
		out = append(out, Field{"Failure", "none stored; the report describes the setup only"})
	} else {
		out = append(out, Field{"Failure", fmt.Sprintf("%s %s (%s, %s)", r.Failure.Kind, r.Failure.ErrorClass, r.Failure.ID, r.Failure.OccurredAt)})
	}
	out = append(out,
		Field{"Signature", or(r.Sig, "none")},
		Field{"Scrubbing", ScrubLine(r)},
	)
	if len(r.Problems) > 0 {
		out = append(out, Field{"Not collected", fmt.Sprintf("%d part(s) could not be read; see the report", len(r.Problems))})
	}
	return out
}

// ScrubLine says what scrubbing changed.
func ScrubLine(r bugreport.Report) string {
	return fmt.Sprintf("removed %d known secrets and %d secret patterns, dropped %d lines, anonymised %d paths and names",
		r.Scrub.KnownSecrets, r.Scrub.Redacted, r.Scrub.LinesDropped, r.Scrub.Anonymised)
}

// IssueDisclosure is said before a prefilled issue form is opened: exactly
// what the link carries to github.com.
func IssueDisclosure(reportID string) string {
	return fmt.Sprintf("Opening this sends these fields to github.com now: Marshal version and edition, OS and architecture, WSL, the error kind and class, the report id %s and its signature. The report text is not sent; you attach the file yourself after reading it.", reportID)
}

// CopyWarning is said before the whole report goes on the clipboard.
const CopyWarning = "Copying puts the whole report on your clipboard. Clipboard history and sync may keep it, also on other devices."

// SecurityNotice is said instead of offering a public issue.
func SecurityNotice() string {
	return "This is a security problem: do not open a public issue. Report it privately at\n  " + bugreport.SecurityAdvisoryURL() + "\nand attach this file there."
}

// GovernedNotice is what a build without public sharing says once the file
// is saved.
func GovernedNotice(reportID, path string) string {
	return fmt.Sprintf("Saved the problem report %s to:\n  %s\nGive this file to your administrator. Marshal sent nothing.", reportID, path)
}

// Preview writes the exact bytes of the file, then what a person should
// check by eye and what scrubbing changed. editHint says how this surface
// takes an edit back.
func Preview(out io.Writer, path string, data []byte, r bugreport.Report, editHint string) {
	fmt.Fprintf(out, "Saved the problem report %s to %s. These are its exact bytes:\n\n", r.ID, path)
	fmt.Fprintf(out, "----- begin %s -----\n", filepath.Base(path))
	_, _ = out.Write(data)
	if len(data) > 0 && data[len(data)-1] != '\n' {
		fmt.Fprintln(out)
	}
	fmt.Fprintf(out, "----- end %s -----\n", filepath.Base(path))
	if leftovers := bugreport.Leftovers(data, r); len(leftovers) > 0 {
		fmt.Fprintln(out, "\nCheck these before you share it:")
		for _, l := range leftovers {
			fmt.Fprintf(out, "  %s\n", l)
		}
	}
	fmt.Fprintf(out, "\nScrubbing removed %d known secrets and %d secret patterns, dropped %d lines and anonymised %d paths and names. %s\n",
		r.Scrub.KnownSecrets, r.Scrub.Redacted, r.Scrub.LinesDropped, r.Scrub.Anonymised, editHint)
}

// IssueLink reads the saved file again (so an edit is what is shared) and
// builds the prefilled issue link from its marshal-report block.
func IssueLink(path string) (string, bugreport.Report, error) {
	current, err := os.ReadFile(path)
	if err != nil {
		return "", bugreport.Report{}, fmt.Errorf("read the report again: %w", err)
	}
	return IssueLinkFromBytes(current)
}

// IssueLinkFromBytes uses the same bytes the caller previewed.
func IssueLinkFromBytes(current []byte) (string, bugreport.Report, error) {
	parsed, err := bugreport.ParseReport(current)
	if err != nil {
		return "", bugreport.Report{}, fmt.Errorf("%w: the file's marshal-report block is damaged (%v), so no link can be built from it; run the report again, or attach the file yourself", ErrDamaged, err)
	}
	link, err := bugreport.IssueURL(parsed)
	if err != nil {
		return "", parsed, err
	}
	return link, parsed, nil
}

// ErrDamaged is a saved report whose marshal-report block no longer parses.
var ErrDamaged = errors.New("report block damaged")

// Recheck scrubs an edited file again and saves it when that changed
// anything. It returns the checked bytes, the report its block describes
// (fallback when the block no longer parses, with parsed false) and a line
// saying what changed.
func Recheck(path, root string, fallback bugreport.Report) (data []byte, r bugreport.Report, parsed bool, said string, err error) {
	current, err := os.ReadFile(path)
	if err != nil {
		return nil, fallback, false, "", fmt.Errorf("read the report again: %w", err)
	}
	clean, counts := bugreport.Rescrub(current, bugreport.SystemAnonymiserInput(root), bugreport.CredentialEnvValues(os.Environ()))
	said = "Checked your edit again; nothing needed removing."
	if string(clean) != string(current) {
		if err := bugreport.WriteReportFile(path, clean); err != nil {
			return nil, fallback, false, "", fmt.Errorf("save the checked report: %w", err)
		}
		said = fmt.Sprintf("Checked your edit again and changed the file: %d known secrets, %d secret patterns, %d lines removed, %d paths and names anonymised.",
			counts.KnownSecrets, counts.Redacted, counts.LinesDropped, counts.Anonymised)
	}
	p, perr := bugreport.ParseReport(clean)
	if perr != nil {
		return clean, fallback, false, said, nil
	}
	return clean, p, true, said, nil
}
