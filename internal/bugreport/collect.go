package bugreport

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/tmux"
)

// ReportSchema is the version of the local report's JSON block.
const ReportSchema = 1

// Settings are Marshal's sharing settings as enums; never a URL or id.
type Settings struct {
	// Telemetry is "on", "off" or "unknown".
	Telemetry string `json:"telemetry"`
	// UpdateCheck is "on" or "off".
	UpdateCheck string `json:"update_check"`
	// CloudEndpoint is "default", "custom", "off" or "development".
	CloudEndpoint string `json:"cloud_endpoint"`
}

// ProjectState is what a read-only look at the project's state found.
type ProjectState struct {
	// Found is whether the folder has Marshal state.
	Found bool `json:"found"`
	// Database is "ok", "missing", "unreadable" or "not_checked".
	Database      string `json:"database"`
	SchemaVersion int    `json:"schema_version"`
}

// FailureSummary is a failure record as a report shows it: no project root.
type FailureSummary struct {
	ID         string   `json:"id"`
	Sig        string   `json:"sig"`
	Kind       string   `json:"kind"`
	ErrorClass string   `json:"error_class"`
	Command    string   `json:"command"`
	ExitCode   int      `json:"exit_code"`
	Source     string   `json:"source"`
	OccurredAt string   `json:"occurred_at"`
	Stack      []string `json:"stack"`
}

// TUIChild is a kept control-centre exit and its structured traceback.
type TUIChild struct {
	Status string   `json:"status"`
	Stderr []string `json:"stderr"`
}

// Report is everything a local problem report holds. The Markdown and its
// JSON block are both rendered from one Report.
type Report struct {
	NotDelivered []string         `json:"not_delivered,omitempty"`
	Schema       int              `json:"schema"`
	ID           string           `json:"report_id"`
	Sig          string           `json:"sig"`
	CreatedAt    string           `json:"created_at"`
	Security     bool             `json:"security"`
	Env          Environment      `json:"environment"`
	Settings     Settings         `json:"settings"`
	Project      ProjectState     `json:"project_state"`
	Failure      *FailureSummary  `json:"failure"`
	Recent       []FailureSummary `json:"recent_failures"`
	TUIChild     *TUIChild        `json:"tui_child"`
	Problems     []string         `json:"collector_problems"`
	Scrub        ScrubCounts      `json:"scrub"`
}

// Inputs are what Collect is given. Values that need packages this one must
// not import (telemetry and cloud settings) arrive as enums.
type Inputs struct {
	// Root is the folder `marshal report` ran in.
	Root string
	// FailureID selects a stored failure; empty means the newest.
	FailureID string
	Ring      *Ring
	Settings  Settings
	Security  bool
	// Environ is the process environment, for the known-secret pass.
	Environ []string
	// Anonymiser overrides the system anonymiser (tests).
	Anonymiser *AnonymiserInput
	// Now is the clock; nil means time.Now.
	Now func() time.Time
	// CollectorTimeout bounds each collector; zero means 3s.
	CollectorTimeout time.Duration
}

// Collect builds a report. It needs no tmux, daemon, network or project
// lock, and opens the project database read-only. A collector that fails or
// times out becomes one line under collector problems; Collect itself does
// not fail.
func Collect(ctx context.Context, in Inputs) Report {
	now := time.Now
	if in.Now != nil {
		now = in.Now
	}
	timeout := in.CollectorTimeout
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	report := Report{Schema: ReportSchema, CreatedAt: minuteUTC(now()), Security: in.Security, Recent: []FailureSummary{}, Problems: []string{}}
	// A collector computes in its own goroutine and returns an apply func;
	// only a collector that finished in time gets its result applied, on
	// this goroutine, so a late one cannot race the rest of the report.
	run := func(name string, fn func(context.Context) (func(), error)) {
		apply, err := runCollector(ctx, timeout, fn)
		if apply != nil {
			apply()
		}
		if err != nil {
			report.Problems = append(report.Problems, name+": "+collectorProblem(err))
		}
	}

	var records []FailureRecord
	var selected *FailureRecord
	if in.Ring != nil {
		run("failure records", func(context.Context) (func(), error) {
			list, err := in.Ring.List()
			if err != nil {
				return nil, err
			}
			var found *FailureRecord
			for i := range list {
				if (in.FailureID == "" && i == len(list)-1) || list[i].ID == in.FailureID {
					record := list[i]
					found = &record
				}
			}
			apply := func() { records, selected = list, found }
			if in.FailureID != "" && found == nil {
				return apply, fmt.Errorf("%w: no stored failure %s", errNotFound, in.FailureID)
			}
			return apply, nil
		})
	}

	// The folder the command ran in is a project only if it holds Marshal
	// state; ~ is not a project, and its name is the user's.
	projectRoots := []string{}
	fromProject := isProject(in.Root)
	if fromProject {
		projectRoots = append(projectRoots, in.Root)
	}
	for _, record := range records {
		if record.ProjectRoot != "" {
			projectRoots = append(projectRoots, record.ProjectRoot)
		}
	}
	anonInput := SystemAnonymiserInput(projectRoots...)
	if in.Anonymiser != nil {
		anonInput = *in.Anonymiser
		anonInput.ProjectRoots = append(anonInput.ProjectRoots, projectRoots...)
	}
	scrub := NewScrubber(NewAnonymiser(anonInput), CredentialEnvValues(in.Environ))

	projectRoot := in.Root
	if selected != nil && selected.ProjectRoot != "" {
		projectRoot = selected.ProjectRoot
	}
	// The ring is machine-wide. A default report from a project describes
	// its providers even when the last failure was in another project.
	// An explicit --id or a report outside a project follows the failure.
	providerRoot := projectRoot
	if in.FailureID == "" && fromProject {
		providerRoot = in.Root
	}
	initialEnv := environmentFor(providerRoot)
	report.Env = initialEnv
	run("environment", func(context.Context) (func(), error) {
		// FindBinary reads `tmux -V` once; a missing tmux is a fact, not a
		// problem.
		_, tmuxErr := tmux.FindBinary()
		env := initialEnv
		if tmuxErr != nil {
			env.TmuxVersion = ""
		}
		return func() { report.Env = env }, nil
	})
	report.Settings = normaliseSettings(in.Settings)

	if selected != nil {
		report.ID = selected.ID
		summary := summarise(*selected)
		report.Failure = &summary
		report.Sig = summary.Sig
	} else {
		report.ID = NewReportID()
	}
	for _, record := range records {
		if selected != nil && record.ID == selected.ID {
			continue
		}
		report.Recent = append(report.Recent, summarise(record))
	}
	if len(report.Recent) > 10 {
		report.Recent = report.Recent[len(report.Recent)-10:]
	}

	report.Project = ProjectState{Database: "not_checked"}
	run("project state", func(ctx context.Context) (func(), error) {
		state := readProjectState(ctx, projectRoot)
		return func() { report.Project = state }, nil
	})
	if selected == nil || selected.Kind == KindTUIExit || selected.Kind == KindPanic || selected.Kind == KindStartFailed {
		run("tui child", func(context.Context) (func(), error) {
			child := readTUIChild(projectRoot)
			return func() { report.TUIChild = child }, nil
		})
	}

	// Collector problems contain only collector names and fixed categories.
	report.Problems = scrub.Lines(report.Problems)
	report.Scrub = scrub.Counts
	return report
}

var errNotFound = errors.New("not found")

func isProject(root string) bool {
	if !filepath.IsAbs(root) {
		return false
	}
	if home, err := os.UserHomeDir(); err == nil && filepath.Clean(home) == filepath.Clean(root) {
		return false
	}
	info, err := os.Stat(filepath.Join(root, statepath.DirName))
	return err == nil && info.IsDir()
}

type collectorResult struct {
	apply func()
	err   error
}

func runCollector(ctx context.Context, timeout time.Duration, fn func(context.Context) (func(), error)) (func(), error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	done := make(chan collectorResult, 1)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				done <- collectorResult{err: fmt.Errorf("collector panicked (%s)", ClassifyRecovered(r))}
			}
		}()
		apply, err := fn(ctx)
		done <- collectorResult{apply, err}
	}()
	select {
	case result := <-done:
		return result.apply, result.err
	case <-ctx.Done():
		return nil, fmt.Errorf("timed out after %s: %w", timeout, ctx.Err())
	}
}

func collectorProblem(err error) string {
	switch {
	case errors.Is(err, errNotFound), errors.Is(err, os.ErrNotExist):
		return "not found"
	case errors.Is(err, context.DeadlineExceeded):
		return "timed out"
	case errors.Is(err, context.Canceled):
		return "cancelled"
	case errors.Is(err, os.ErrPermission):
		return "permission denied"
	default:
		return "could not read"
	}
}

func normaliseSettings(s Settings) Settings {
	if !oneOf(s.Telemetry, "on", "off") {
		s.Telemetry = "unknown"
	}
	if !oneOf(s.UpdateCheck, "on", "off") {
		s.UpdateCheck = "unknown"
	}
	if !oneOf(s.CloudEndpoint, "default", "custom", "off", "development") {
		s.CloudEndpoint = "unknown"
	}
	return s
}

func summarise(r FailureRecord) FailureSummary {
	stack := FilterStack(r.Stack)
	return FailureSummary{
		ID: r.ID, Sig: Sig(r.Kind, r.ErrorClass, stack), Kind: r.Kind, ErrorClass: r.ErrorClass,
		Command: CommandName(r.Command), ExitCode: r.ExitCode, Source: r.Source,
		OccurredAt: minuteUTC(r.OccurredAt), Stack: stack,
	}
}

// readProjectState opens the project database read-only. It never runs
// migrations, creates files or takes the runtime lock.
func readProjectState(ctx context.Context, root string) ProjectState {
	state := ProjectState{Database: "not_checked"}
	if !filepath.IsAbs(root) {
		return state
	}
	dir := filepath.Join(root, statepath.DirName)
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return state
	}
	state.Found = true
	db := filepath.Join(dir, "state.db")
	if _, err := os.Stat(db); err != nil {
		state.Database = "missing"
		return state
	}
	st, err := store.OpenReadOnly(ctx, db)
	if err != nil {
		state.Database = "unreadable"
		return state
	}
	defer st.Close()
	version, err := st.SchemaVersion(ctx)
	if err != nil {
		state.Database = "unreadable"
		return state
	}
	state.Database = "ok"
	state.SchemaVersion = version
	return state
}

// tuiChildLines bounds how much of the control centre's stderr a report
// shows.
const (
	tuiChildLines    = 60
	tuiChildMaxBytes = 64 << 10
)

// ParseTUIChildStatus accepts the original numeric status file and the
// current status with a second line identifying an enabled report endpoint.
func ParseTUIChildStatus(data []byte) (code int, endpointEnabled bool, err error) {
	line, metadata, _ := strings.Cut(strings.TrimSpace(string(data)), "\n")
	metadata, _, _ = strings.Cut(metadata, "\n")
	code, err = strconv.Atoi(line)
	if err == nil && (code < 0 || code > 255) {
		err = errors.New("invalid exit status")
	}
	return code, metadata == "reports-enabled", err
}

// TUIChildRefused is returned by the internal CLI after a handled refusal.
const TUIChildRefused = 125

// FailedTUIChildExit excludes normal completion, refusals and user signals.
func FailedTUIChildExit(code int) bool {
	return code != 0 && code != TUIChildRefused && code != 129 && code != 130 && code != 143
}

// readTUIChild prefers the newest failed run, then the newest clean exit.
// A running generation has no status file.
func readTUIChild(root string) *TUIChild {
	if !filepath.IsAbs(root) {
		return nil
	}
	var clean *TUIChild
	for _, generation := range TUIChildGenerations(root) {
		status, err := os.ReadFile(generation.Status)
		if err != nil {
			continue
		}
		code, _, err := ParseTUIChildStatus(status)
		if err != nil {
			continue
		}
		if !FailedTUIChildExit(code) {
			if clean == nil {
				clean = tuiChildSummary(generation, code)
			}
			continue
		}
		return tuiChildSummary(generation, code)
	}
	return clean
}

func tuiChildSummary(generation TUIChildGeneration, code int) *TUIChild {
	if code == TUIChildRefused {
		// Older builds kept raw refusal text, which is never a panic trace.
		return &TUIChild{Status: strconv.Itoa(code)}
	}
	stderr, _ := readCapped(generation.Stderr, tuiChildMaxBytes)
	lines := ReduceTraceback(string(stderr))
	if len(lines) > tuiChildLines {
		lines = lines[len(lines)-tuiChildLines:]
	}
	return &TUIChild{Status: strconv.Itoa(code), Stderr: lines}
}

func readCapped(path string, limit int64) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if info.Size() > limit {
		if _, err := file.Seek(info.Size()-limit, io.SeekStart); err != nil {
			return nil, err
		}
	}
	return io.ReadAll(io.LimitReader(file, limit))
}

// TUIChildGeneration is one kept control-centre run.
type TUIChildGeneration struct{ Stderr, Status string }

// TUIChildGenerations lists the kept generations, newest first: the current
// files, then .1 and .2.
func TUIChildGenerations(root string) []TUIChildGeneration {
	stderr := statepath.Path(root, "logs", "tui-child.stderr")
	status := statepath.Path(root, "logs", "tui-child.status")
	gens := []TUIChildGeneration{{stderr, status}}
	for i := 1; i < TUIChildKeep; i++ {
		gens = append(gens, TUIChildGeneration{fmt.Sprintf("%s.%d", stderr, i), fmt.Sprintf("%s.%d", status, i)})
	}
	return gens
}

// TUIChildKeep is how many control-centre runs keep their stderr and status.
const TUIChildKeep = 3

// ReduceTraceback renders only classified failures and Marshal frames.
func ReduceTraceback(text string) []string {
	out := []string{}
	for _, crash := range ParseCrashes(text) {
		kind := "panic"
		if strings.HasPrefix(crash.ErrorClass, "fatal.") {
			kind = "fatal error"
		}
		out = append(out, kind+": <"+crash.ErrorClass+">")
		for _, frame := range crash.Stack {
			out = append(out, "  "+frame)
		}
	}
	return out
}
