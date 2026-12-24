package install

import (
	"context"
	"os"
	"time"

	"github.com/Zen1th53/marshal/internal/install/report"
	"github.com/Zen1th53/marshal/internal/install/setup"
	"github.com/Zen1th53/marshal/internal/install/update"
)

// Version is the version of this build. Number is "dev" when it is no release.
type Version struct{ Number, Commit, Date string }

// Button is the one click that helps. Exactly one of Web and Step is set. This
// branch opens nothing itself.
type Button struct {
	Label string
	Web   string // an address to open in the browser
	Step  Step   // something that Marshal does itself
}

// Step is something that Marshal can do for the user.
type Step string

// StepChooseFolder lets the user choose another project folder.
const StepChooseFolder Step = setup.ChooseFolder

// StepGitName asks the user for a name and an email, and gives them to Git. This
// branch does not keep them; whoever carries out the step calls FirstUse again.
const StepGitName Step = setup.GitName

// Check is one thing that is looked at on the first start.
type Check struct {
	Name     string
	Ready    bool
	Sentence string  // what is missing; empty when Ready
	Button   *Button // nil when Ready, or when no click helps
	// Ways is set when the check can be made ready in more than one way, and one
	// of them is enough: one check for each engine, every one with its own Button.
	// Show these in place of the check itself. Button is then that of the first.
	Ways []Check
	// CanWait says that Marshal works without it, so nothing has to stop for it.
	CanWait bool
}

// Update is the answer to "is there a newer Marshal".
type Update struct {
	Newer    bool   // true: offer one click that calls InstallUpdate with Version
	Version  string // the newest release
	Page     string // the page of the release
	Sentence string
	Failed   bool // it could not be found out
}

// Progress is one line of an update that is being put in place.
type Progress struct {
	Line   string
	Done   bool // the last one: the new version runs after a restart
	Failed bool // the last one: nothing was changed, and Line says why
}

// Field is one line of a report as the user sees it.
type Field struct{ Name, Value string }

// BugReport is a report that the user has started, exactly as it will be sent.
type BugReport struct {
	ID     string // for SendBugReport; not for the screen
	Fields []Field
	Button string // the text of the button that sends it
	// Issue is a page of the repository on which the user can tell the problem in
	// public, with the version and the system filled in and none of the user's
	// words; "" when there is none.
	Issue string
}

// CrashQuestion asks whether the report of a crash may be sent. The Fields are
// all that the report holds.
type CrashQuestion struct {
	ID       string // for AnswerCrash; not for the screen
	Sentence string
	Fields   []Field
	Choices  []Choice
}

// Choice is one button of a question.
type Choice struct{ ID, Label string }

// Outcome is what became of a report.
type Outcome struct {
	Sentence string
	Sent     bool
	File     string // where the report was written, or ""
}

// EarlierReport is what became of a report that was sent, or kept in a file.
type EarlierReport struct {
	Time     time.Time
	About    string // the first line of what the user wrote, or what happened
	Sentence string // what became of it
	Sent     bool
	File     string // where it is, or "" when there is no file of it any more
}

// Connect gives the branch its needs. Call it once, before anything else but
// Version.
func (h *Head) Connect(n Needs) {
	if n.Releases.API == "" {
		n.Releases.API = "https://api.github.com/repos/Zen1th53/marshal"
	}
	if n.Releases.Pages == "" {
		n.Releases.Pages = "https://github.com/Zen1th53/marshal"
	}
	if n.Program == nil {
		n.Program = os.Executable
	}
	v := h.Version()
	h.engines, h.engine, h.identity = n.Engines, n.LookAtEngine, n.GitIdentity
	h.updater = &update.Updater{Current: v.Number, API: n.Releases.API, Pages: n.Releases.Pages, Program: n.Program, Wanted: n.LookForUpdates}
	h.reporter = &report.Reporter{
		Version: v.Number, Commit: v.Commit, Date: v.Date,
		Folder: n.Folder, Address: n.ReportAddress, Pages: n.Releases.Pages, Lines: n.LastLines,
		Choice: n.CrashChoice, KeepChoice: n.KeepCrashChoice,
	}
}

// Version returns the version of this build.
func (h *Head) Version() Version {
	number, commit, date := setup.Version()
	return Version{Number: number, Commit: commit, Date: date}
}

// VersionLine returns the version of this build in one line for the user, with
// the commit and the build date when the build set them.
func (h *Head) VersionLine() string { return setup.Line(setup.Version()) }

// FirstUse looks at what Marshal needs on this computer and in this folder. It
// leaves nothing behind and can be called again after a click.
func (h *Head) FirstUse(ctx context.Context, folder string) []Check {
	checks := []setup.Check{setup.Git(), setup.Folder(folder)}
	if h.engines != nil {
		var all []setup.Engine
		for _, e := range h.engines(ctx) {
			all = append(all, setup.Engine{Name: e.Name, Found: e.Found, Usable: e.Usable})
		}
		checks = append(checks, setup.Engines(all))
	}
	if h.identity != nil && checks[0].Ready { // without Git its own check comes first
		checks = append(checks, setup.Identity(h.identity(ctx)))
	}
	return toChecks(checks)
}

func toChecks(checks []setup.Check) []Check {
	var out []Check
	for i, c := range checks {
		out = append(out, Check{Name: c.Name, Ready: c.Ready, Sentence: c.Sentence, Ways: toChecks(c.Ways), CanWait: c.CanWait})
		if c.Label != "" {
			out[i].Button = &Button{Label: c.Label, Web: c.Web, Step: Step(c.Step)}
		}
	}
	return out
}

// LookForUpdate asks for the newest release. It changes nothing.
func (h *Head) LookForUpdate(ctx context.Context) Update {
	return Update(h.updater.Look(ctx))
}

// NewVersion is LookForUpdate for the start of Marshal, when nobody has asked. It
// returns the zero value unless there is a newer version: also when it could not
// be found out, or when the user does not want Marshal to look by itself. Any
// number of windows can call it as often as they like; an answer from the network
// is good for twelve hours.
func (h *Head) NewVersion(ctx context.Context) Update { return Update(h.updater.Quiet(ctx)) }

// InstallUpdate puts the version that LookForUpdate found in place of the
// running program. The channel is closed after exactly one Done or Failed;
// nobody has to read it. Cancelling ctx stops the update.
func (h *Head) InstallUpdate(ctx context.Context, version string) <-chan Progress {
	events := h.updater.Install(ctx, version)
	out := make(chan Progress, cap(events))
	go func() {
		defer close(out)
		for e := range events {
			if e.Done {
				h.bell.Ring()
			}
			out <- Progress(e)
		}
	}()
	return out
}

// PrepareBugReport makes a report from the user's words, which may still be
// empty, and shows what would be sent. It sends nothing.
func (h *Head) PrepareBugReport(words string) (BugReport, error) {
	return h.PrepareReportWithContact(words, "")
}

// PrepareReportWithContact is PrepareBugReport for a user who also tells how to
// be reached, for example by an email address. contact may be empty.
func (h *Head) PrepareReportWithContact(words, contact string) (BugReport, error) {
	d, err := h.reporter.Prepare(words, contact)
	return BugReport{ID: d.ID, Fields: fields(d.Fields), Button: d.Button, Issue: d.Issue}, err
}

// KeepBugReport writes a prepared report to a file and sends nothing. The report
// can still be sent afterwards.
func (h *Head) KeepBugReport(id string) Outcome {
	defer h.bell.Ring()
	return Outcome(h.reporter.Keep(id))
}

// BugReportFile returns a prepared report as a file for a download. The report
// can still be sent afterwards. The error is one sentence for the user.
func (h *Head) BugReportFile(id string) (name string, content []byte, err error) {
	return h.reporter.File(id)
}

// EarlierReports returns what became of the last reports, the newest first. It
// tells what this computer knows: whether a report arrived, not what was done
// about it.
func (h *Head) EarlierReports() []EarlierReport {
	var out []EarlierReport
	for _, e := range h.reporter.Earlier() {
		out = append(out, EarlierReport(e))
	}
	return out
}

// SendBugReport sends a prepared report. Call it only for the user's click.
func (h *Head) SendBugReport(ctx context.Context, id string) Outcome {
	defer h.bell.Ring()
	return Outcome(h.reporter.SendDraft(ctx, id))
}

// WatchCrashes keeps the trace of a crash of this program for the next start.
// Call stop when Marshal ends well.
func (h *Head) WatchCrashes() (stop func(), err error) { return h.reporter.Watch() }

// Crashed looks for crashes of earlier runs. It returns a question for the user,
// or an outcome to show, or neither. It can take some seconds, since it sends
// the reports when the user has chosen "always".
func (h *Head) Crashed(ctx context.Context) (*CrashQuestion, *Outcome) {
	q, o := h.reporter.Crashed(ctx)
	if o != nil {
		out := Outcome(*o)
		return nil, &out
	}
	if q == nil {
		return nil, nil
	}
	return &CrashQuestion{
		ID:       q.ID,
		Sentence: "Marshal ended unexpectedly last time. May it send this report, so that it can be repaired?",
		Fields:   fields(q.Fields),
		Choices: []Choice{
			{report.Once, "Send this one"},
			{report.Always, "Always send"},
			{report.Never, "Never send"},
		},
	}, nil
}

// AnswerCrash carries out the choice of the user, given by its ID.
func (h *Head) AnswerCrash(ctx context.Context, question, choice string) Outcome {
	defer h.bell.Ring()
	return Outcome(h.reporter.Answer(ctx, question, choice))
}

func fields(in []report.Field) []Field {
	out := make([]Field, len(in))
	for i, f := range in {
		out[i] = Field(f)
	}
	return out
}
