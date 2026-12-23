package doctor

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"github.com/Zen1th53/marshal/internal/mcp"
	"github.com/Zen1th53/marshal/internal/statepath"
	"os"
	"os/exec"

	"github.com/Zen1th53/marshal/internal/workerlaunch"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/auth"
	"github.com/Zen1th53/marshal/internal/autolayer/adapters"
	"github.com/Zen1th53/marshal/internal/autolayer/detect"
	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/egm"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/policy"
	"github.com/Zen1th53/marshal/internal/processgroup"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/resources"
	"github.com/Zen1th53/marshal/internal/startup"
	"github.com/Zen1th53/marshal/internal/store"
	"go.yaml.in/yaml/v3"
)

type Verdict string

const (
	Pass     Verdict = "PASS"
	Degraded Verdict = "DEGRADED"
	Fail     Verdict = "FAIL"
	NotRun   Verdict = "NOT_RUN"
	// Optional is an optional add-on that is absent or unusable. It never
	// changes the report's verdict: Marshal works without it.
	Optional Verdict = "OPTIONAL"
	// NotInstalled is an optional program that is not on this machine. It is
	// neutral: it never changes the report's verdict.
	NotInstalled Verdict = "NOT_INSTALLED"
	// Warn is advisory: something worth knowing, such as resource pressure,
	// that never changes the report's verdict.
	Warn Verdict = "WARN"
)

type Result struct {
	Name       string  `json:"name"`
	Verdict    Verdict `json:"verdict"`
	Method     string  `json:"method"`
	Capability string  `json:"capability,omitempty"`
	Detail     string  `json:"detail"`
	// text, when set, is what the human report shows in place of Detail. The
	// machine-readable report keeps Detail unchanged.
	text string
	// verboseText, when set, takes the place of text with --verbose.
	verboseText string
	// folded rows are left out of the human report because another row
	// already says, once, why they fail; the machine-readable report keeps
	// them.
	folded bool
}

// notCheckedDetail marks a check that could not run because there is no
// project to run it in.
const notCheckedDetail = "not checked because repository discovery failed"

type Report struct {
	Verdict Verdict  `json:"verdict"`
	Results []Result `json:"results"`
	// NotSetUp is true when the only thing failing is that Marshal has not
	// been set up in this project yet: a state to go on from, not a fault.
	// The machine-readable verdict stays FAIL; the human report says
	// NOT SET UP.
	NotSetUp bool `json:"not_set_up,omitempty"`
	// Verbose lists every check in the human report; without it only failures
	// and warnings are listed.
	Verbose bool `json:"-"`
}

// NeedsAttention reports whether a row is a failure or a warning: the only
// rows the human report lists unless it is verbose.
func NeedsAttention(v Verdict) bool {
	return v == Fail || v == Degraded || v == Warn
}

// VerdictLabel is the verdict as the human report words it.
func (r Report) VerdictLabel() string {
	if r.NotSetUp {
		return "NOT SET UP"
	}
	return string(r.Verdict)
}

func (r Report) Check(name string) *Result {
	for i := range r.Results {
		if r.Results[i].Name == name {
			return &r.Results[i]
		}
	}
	return nil
}

func (r Report) FormattedText() string {
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("MARSHAL Doctor Verdict: %s\n", r.VerdictLabel()))
	sb.WriteString("========================================\n")
	notChecked := 0
	hidden := 0
	width := 10
	label := func(res Result) string {
		if r.NotSetUp && res.Verdict == Fail && res.text == notSetUpText {
			return "NOT SET UP"
		}
		return string(res.Verdict)
	}
	for _, res := range r.Results {
		width = max(width, len(label(res))+2)
	}
	for _, res := range r.Results {
		// Quiet by default: only a failure or a warning is listed, and a check
		// that could not run for lack of a project is one line below.
		// --verbose lists every check, each as its own row.
		if !r.Verbose {
			if res.Verdict == Fail && res.Detail == notCheckedDetail {
				notChecked++
				continue
			}
			if res.folded {
				// A failure another row already states once.
				continue
			}
			if !NeedsAttention(res.Verdict) {
				hidden++
				continue
			}
		}
		status := fmt.Sprintf("[%s]", label(res))
		detail := res.Detail
		if r.Verbose && res.verboseText != "" {
			detail = res.verboseText
		} else if res.text != "" {
			detail = res.text
		}
		sb.WriteString(fmt.Sprintf("%-*s %-16s %s\n", width, status, res.Name, detail))
		if res.Capability != "" {
			sb.WriteString(fmt.Sprintf("%s`- Capability: %s\n", strings.Repeat(" ", width+1), res.Capability))
		}
	}
	// Checks that need a project say so once rather than failing one by one.
	if notChecked > 0 && !r.Verbose {
		sb.WriteString("Other checks need a project; run marshal in your project folder first.\n")
	}
	if hidden > 0 {
		sb.WriteString(fmt.Sprintf("%d more checks are fine or optional; run with --verbose to list them.\n", hidden))
	}
	return strings.TrimSpace(sb.String())
}

// reportAdder returns the function that records a result in report: a FAIL
// fails the report and a DEGRADED degrades it; every other verdict is shown
// without changing it.
func reportAdder(report *Report) func(Result) {
	return func(result Result) {
		report.Results = append(report.Results, result)
		if result.Verdict == Fail {
			report.Verdict = Fail
		} else if result.Verdict == Degraded && report.Verdict != Fail {
			report.Verdict = Degraded
		}
	}
}

// resourcesResult is the resources row. Pressure is advisory: it is shown as
// WARN with its reason, so the row never reads PASS while saying the computer
// is under pressure, yet it does not fail or degrade an otherwise healthy
// installation or change scheduler behaviour.
func resourcesResult(snapshot resources.Snapshot) Result {
	detail := fmt.Sprintf("%d effective CPUs, %s RAM available, %s disk free; safe concurrency %d", snapshot.CPU.Effective, formatBytes(snapshot.Memory.AvailableBytes), formatBytes(snapshot.Storage.FreeBytes), snapshot.Recommendation.Concurrency)
	if len(snapshot.Accelerators) == 0 {
		detail += "; accelerators: none detected"
	} else {
		var accelerators []string
		for _, accelerator := range snapshot.Accelerators {
			accelerators = append(accelerators, acceleratorName(accelerator))
		}
		detail += "; accelerators: " + strings.Join(accelerators, ", ")
	}
	verdict := Pass
	pressure := ""
	switch snapshot.Health.Overall {
	case resources.StatusCritical:
		verdict, pressure = Warn, "critical pressure"
	case resources.StatusWarn:
		verdict, pressure = Warn, "pressure warning"
	}
	if pressure != "" {
		if len(snapshot.Health.Warnings) > 0 {
			pressure += ": " + strings.Join(snapshot.Health.Warnings, ", ")
		}
		detail += " (" + pressure + ")"
	}
	return Result{Name: "resources", Verdict: verdict, Method: "bounded local inventory", Capability: "Community advisory only", Detail: detail}
}

// settingsResult is the settings row: which settings something other than
// Marshal changed, and what Marshal would choose and why. It is advisory and
// never fails the report; no choice in it is applied.
func settingsResult(report app.SettingsReport, err error) Result {
	result := Result{Name: "settings", Verdict: Pass, Method: "read settings and decision log", Capability: "For information only; no setting is changed"}
	if err != nil {
		result.Verdict, result.Detail = Warn, "the settings could not be read: "+err.Error()
		return result
	}
	var lines []string
	if len(report.Outside) > 0 {
		result.Verdict = Warn
		lines = append(lines, "changed outside Marshal: "+strings.Join(report.Outside, ", ")+"; set again in Marshal to confirm")
	}
	if len(report.Choices) == 0 {
		lines = append(lines, "Marshal has written down no choices of its own yet")
	}
	const next = "\n            "
	short := lines
	if n := len(report.Choices); n > 0 {
		// The row is a warning about the lines above; the choices are only
		// for information.
		short = append(slices.Clone(lines), fmt.Sprintf("choices that Marshal has written down: %d; run with --verbose to list them", n))
	}
	lines = append(append(slices.Clone(lines), report.Pinned...), report.Choices...)
	result.Detail = strings.Join(lines, "; ")
	result.text, result.verboseText = strings.Join(short, next), strings.Join(lines, next)
	return result
}

// acceleratorName is how one accelerator is shown: its vendor and model, with
// the vendor named once when the model already starts with it.
func acceleratorName(accelerator resources.Accelerator) string {
	model := accelerator.Model
	if model == "" {
		model = "UNKNOWN"
	}
	name := model
	vendor := strings.TrimSpace(accelerator.Vendor)
	if vendor != "" && !strings.HasPrefix(strings.ToLower(model), strings.ToLower(vendor)) {
		name = vendor + " " + model
	}
	telemetry := accelerator.TelemetrySource
	if telemetry == "" {
		telemetry = "UNKNOWN"
	}
	return fmt.Sprintf("%s (telemetry: %s)", name, telemetry)
}

type Options struct {
	Lookup         func(string) (string, error)
	Run            func(context.Context, string, ...string) (string, error)
	ProbeProviders bool
	Readiness      *marshal.Readiness
	// Shell marks a run printed in a plain shell (marshal doctor), where the
	// owner re-checks by running the command again.
	Shell bool
	// OnProgress, when set, is called with each check's name as it finishes
	// (skipped for checks marked NOT_RUN). Used by the Board opening screen to
	// show live startup progress.
	OnProgress func(name string)
	// machine replaces the running machine in tests.
	machine *detect.Host
}

func Check(ctx context.Context, root string, options Options) Report {
	lookup := options.Lookup
	if lookup == nil {
		lookup = project.FindBinary
	}
	run := options.Run
	if run == nil {
		run = commandOutput
	}
	runGit := options.Run
	if runGit == nil {
		runGit = gitProbeOutput
	}
	tools := newToolFacts(ctx, options, run, runGit)
	report := Report{Verdict: Pass}
	// Optional EGM failures select the built-in flow, leaving runtime health intact.
	for _, status := range egm.All() {
		report.Results = append(report.Results, egmResult(status))
	}
	baseAdd := reportAdder(&report)
	add := func(result Result) {
		baseAdd(result)
		if options.OnProgress != nil && result.Verdict != NotRun {
			options.OnProgress(result.Name)
		}
	}

	git, gitErr := lookup("git")
	if gitErr != nil {
		add(failure("git", "PATH lookup", "Git is unavailable: "+gitErr.Error()+tools.advice("git")))
	} else if _, err := runBounded(ctx, runGit, git, "--version"); err != nil {
		add(failure("git", "git --version", "Git probe failed: "+err.Error()+tools.advice("git")))
	} else {
		add(success("git", "git --version", "Git is available"))
	}

	layout, discoverErr := project.Discover(root)
	if discoverErr != nil {
		result := failure("repository", "git rev-parse", "not a usable Git repository")
		result.text = repositoryProblem(root, discoverErr)
		add(result)
		return finalizeMissing(report)
	}
	add(success("repository", "git rev-parse", "repository identity resolved"))
	if gitErr == nil {
		add(gitIdentityResult(ctx, runGit, git, layout.Root))
	}
	identity := startup.ProjectIdentityCheck(ctx, layout.Root)
	switch identity.Reason {
	case startup.ReasonProjectIdentityBad:
		add(failure(identity.ID, "compare recorded project identity", identity.Summary+" "+identity.Remedy))
	case startup.ReasonProjectMoved:
		add(Result{Name: identity.ID, Verdict: Warn, Method: "compare recorded project identity", Detail: identity.Summary + " " + identity.Remedy})
	}
	var verdict marshal.Readiness
	if options.Readiness != nil {
		verdict = *options.Readiness
	} else {
		verdict = startup.ObserveReadiness(ctx, startup.NewSystemProber(), layout.Root, marshal.ReviewPolicy{}, options.ProbeProviders)
	}
	if options.Shell {
		verdict.Blocker = startup.NoProviderBlockerFor(verdict.Blocker, startup.NoProviderAfterShell)
	}
	switch {
	case verdict.Blocker != "" && verdict.SetupPending:
		// A setup step not taken yet (no planner chosen, or its sign-in not
		// checked) degrades the report and names the next step; it is not
		// an observed failure.
		add(Result{Name: "execution.readiness", Verdict: Degraded, Method: "local provider evidence", Capability: "provider execution waits for this step", Detail: verdict.Blocker})
	case verdict.Blocker != "":
		add(failure("execution.readiness", "local provider evidence", verdict.Blocker))
	default:
		add(success("execution.readiness", "local provider evidence", verdict.Guarantee))
	}
	// Before Marshal is set up here the files and state its checks read do
	// not exist yet, so one row says so and what to do; the rows that fail
	// only for that reason are folded into it.
	_, runtimeErr := os.Lstat(layout.RuntimeDir)
	_, stateErr := os.Lstat(layout.Database)
	notSetUp := os.IsNotExist(runtimeErr) || os.IsNotExist(stateErr)
	add = foldNotSetUp(add, notSetUp)

	// A changed copy is only a warning whatever it says, also when it does not
	// parse, so it is looked at first.
	if addChangedCopy(add, "pack", layout.Root, constitution.CorePackVersion) {
	} else if value, err := versionValue(filepath.Join(layout.Root, "PACK-VERSION.yaml"), "pack_version"); err != nil || value == "" {
		add(failure("pack", "parse PACK-VERSION.yaml", coreCopyFailure(layout.Root, constitution.CorePackVersion, "pack version is invalid")))
	} else {
		add(success("pack", "parse PACK-VERSION.yaml", "pack version "+value))
	}
	if addChangedCopy(add, "runtime_version", layout.Root, constitution.CoreRuntimeVersion) {
	} else if value, err := versionValue(filepath.Join(layout.Root, "RUNTIME-VERSION.yaml"), "runtime_spec_version"); err != nil || value == "" {
		add(failure("runtime_version", "parse RUNTIME-VERSION.yaml", coreCopyFailure(layout.Root, constitution.CoreRuntimeVersion, "runtime version is invalid")))
	} else {
		add(success("runtime_version", "parse RUNTIME-VERSION.yaml", "runtime specification "+value))
	}

	if stateErr == nil && store.IsReadOnlyRecovery(store.ProbeHotJournal(ctx, layout.Database)) {
		add(failure("sqlite", "PRAGMA integrity_check", sqliteHotJournalDetail(layout.Database, layout.RuntimeDir)))
	} else {
		database, err := store.Open(ctx, layout.Database)
		if err != nil {
			detail := "canonical state cannot be opened"
			if stateErr == nil {
				if store.IsReadOnlyRecovery(err) {
					detail = sqliteHotJournalDetail(layout.Database, layout.RuntimeDir)
				} else if store.IsReadOnly(err) {
					detail = fmt.Sprintf("canonical state is read-only (SQLITE_READONLY): ensure %s and %s are writable (chmod 700 %s && chmod 600 %s)", layout.Database, layout.RuntimeDir, layout.RuntimeDir, layout.Database)
				}
			}
			add(failure("sqlite", "PRAGMA integrity_check", detail))
		} else {
			defer database.Close()
			version, versionErr := database.SchemaVersion(ctx)
			integrityErr := database.Integrity(ctx)
			if versionErr != nil || integrityErr != nil || version < 1 || !store.SchemaVersionSupported(version) {
				add(failure("sqlite", "PRAGMA integrity_check", "canonical state is invalid"))
			} else {
				add(success("sqlite", "PRAGMA integrity_check", fmt.Sprintf("schema version %d is healthy", version)))
				if _, err := database.ListCapabilityGrants(ctx); err != nil {
					add(failure("security_subsystems", "probe capability grants", "capability repository failed: "+err.Error()))
				} else {
					add(success("security_subsystems", "probe security engines", "capability, cell, gate, and secret engines are operational"))
				}
				add(settingsResult(app.ReadSettingsReport(ctx, database, layout.Root)))
			}
		}
	}
	if stateErr == nil {
		knowledgeDB := filepath.Join(layout.RuntimeDir, "knowledge", "index-v1.db")
		if _, kErr := os.Lstat(knowledgeDB); kErr == nil {
			if kProbe := store.ProbeHotJournal(ctx, knowledgeDB); store.IsReadOnlyRecovery(kProbe) {
				add(failure("knowledge_index", "read-only SQLite probe", fmt.Sprintf("project knowledge index has an unrecovered SQLite hot journal (SQLITE_READONLY_ROLLBACK) from an interrupted index build; reopen Marshal to roll it back and rebuild, or remove %s", filepath.Dir(knowledgeDB))))
			}
		}
	}

	add(statePermissions(layout.RuntimeDir))
	if info, err := os.Lstat(layout.Socket); errors.Is(err, os.ErrNotExist) {
		add(success("socket", "lstat runtime.sock", "daemon is not running"))
	} else if err == nil && info.Mode()&os.ModeSocket != 0 && info.Mode().Perm() == 0o600 {
		add(success("socket", "lstat runtime.sock", "daemon socket mode is 0600"))
	} else {
		add(failure("socket", "lstat runtime.sock", "socket state or permissions are unsafe"))
	}
	if gitErr != nil {
		add(failure("worktree", "git worktree list --porcelain", "Install Git and run Marshal Doctor again to check Git worktrees."))
	} else if _, err := runBounded(ctx, runGit, git, "-C", layout.Root, "worktree", "list", "--porcelain"); err != nil {
		add(failure("worktree", "git worktree list --porcelain", "Git worktree probe failed: "+err.Error()))
	} else {
		add(success("worktree", "git worktree list --porcelain", "Git worktrees are supported"))
	}
	resourceSnapshot := resources.NewCollector().Collect(ctx, layout.RuntimeDir)
	add(resourcesResult(resourceSnapshot))
	ollamaServer := resourceSnapshot.Ollama.Status == "DETECTED"
	ollamaDetail := "Ollama server does not answer on this machine"
	if ollamaServer {
		n := len(resourceSnapshot.Ollama.Models)
		ollamaDetail = fmt.Sprintf("Ollama server answers (%d model%s)", n, map[bool]string{true: "", false: "s"}[n == 1])
	}
	add(Result{Name: "ollama_models", Verdict: Pass, Method: "local Ollama API", Capability: "Local model advisory", Detail: ollamaDetail})

	if options.ProbeProviders {
		add(machineResult(tools.facts()))
		probeCodex(ctx, lookup, run, add, tools)
		probeOpenCode(ctx, lookup, run, add, tools)
		probeOllama(ctx, lookup, run, add, ollamaServer)
		probeAgy(ctx, lookup, run, add, tools)
		probeClaude(ctx, lookup, run, add, tools)
	} else {
		for _, name := range []string{"codex", "opencode", "ollama", "agy", "claude"} {
			add(Result{
				Name:       name,
				Verdict:    NotRun,
				Method:     "not requested",
				Capability: "run doctor --probe-providers",
				Detail:     "optional provider probe not run",
			})
		}
	}
	sandboxRun := options.Run
	if sandboxRun == nil {
		// The probe launches bubblewrap itself; wrapping it in the worker
		// boundary would nest namespaces and misreport a working sandbox.
		sandboxRun = sandboxProbeOutput
	}
	probeBwrap(ctx, lookup, sandboxRun, add, tools)
	probeMacIsolation(runtime.GOOS, add)
	if workerlaunch.OSConfinement && runtime.GOOS == "darwin" {
		const seatbelt = "/usr/bin/sandbox-exec"
		lookupSandbox := options.Lookup
		if lookupSandbox == nil {
			lookupSandbox = exec.LookPath
		}
		if _, err := lookupSandbox(seatbelt); err != nil {
			add(Result{Name: "sandbox-exec", Verdict: Degraded, Method: "executable lookup", Capability: "Marshal OS confinement unavailable", Detail: "sandbox-exec is missing"})
		} else {
			add(success("sandbox-exec", "executable lookup", "the Seatbelt launcher is available; it does not replace the isolation workers need"))
		}
	}
	if secureDirectory(layout.Artifacts) {
		add(success("artifacts", "stat artifacts", "artifact directory is writable and mode 0700"))
	} else {
		add(failure("artifacts", "stat artifacts", "artifact directory is unavailable or unsafe"))
	}
	if addChangedCopy(add, "policy", layout.Root, constitution.CoreCapabilities) {
	} else if _, err := policy.Load(filepath.Join(layout.Root, "CAPABILITIES.yaml")); err != nil {
		add(failure("policy", "strict parse CAPABILITIES.yaml", coreCopyFailure(layout.Root, constitution.CoreCapabilities, "policy is unavailable or invalid")))
	} else {
		add(success("policy", "strict parse CAPABILITIES.yaml", "policy is available"))
	}
	probeMCP(ctx, layout.Root, add)
	report.NotSetUp = notSetUp && onlyNotSetUpFails(report)
	return report
}

// onlyNotSetUpFails reports whether every FAIL in the report is the project
// not being set up yet (the state row, or a row folded into it).
func onlyNotSetUpFails(report Report) bool {
	if report.Verdict != Fail {
		return false
	}
	for _, result := range report.Results {
		if result.Verdict == Fail && !result.folded && result.text != notSetUpText {
			return false
		}
	}
	return true
}

// toolFacts looks at the machine when the first row needs it, and only once.
// Most reports never do: a check that finds its program asks nothing here.
type toolFacts struct {
	ctx  context.Context
	host detect.Host
	once sync.Once
	seen detect.Facts
}

type probeRunner = func(context.Context, string, ...string) (string, error)

func newToolFacts(ctx context.Context, options Options, run, runGit probeRunner) *toolFacts {
	// The provider rows ask each provider for its version themselves, so only
	// the system's own two commands and git are answered here.
	host := detect.ThisHost(func(ctx context.Context, path string, args ...string) (string, error) {
		switch {
		case path == "/usr/bin/sw_vers", path == "/usr/bin/xcode-select":
			return run(ctx, path, args...)
		case filepath.Base(path) == "git":
			return runGit(ctx, path, args...)
		}
		return "", errors.New("not asked by this check")
	})
	if options.Lookup != nil {
		host.Look = adapters.Look(options.Lookup)
	} else {
		// Marshal also finds its tools outside PATH. A package manager must be
		// on PATH, or the command shown would not work when typed. FindBinary
		// does not say why it found nothing, so PATH is asked for the reason.
		tools := map[string]bool{}
		for _, spec := range detect.Specs() {
			tools[spec.Binary] = true
		}
		host.Look = func(name string) (string, error) {
			if tools[name] {
				if path, err := project.FindBinary(name); err == nil {
					return path, nil
				}
			}
			return exec.LookPath(name)
		}
	}
	if options.machine != nil {
		host = *options.machine
	}
	return &toolFacts{ctx: ctx, host: host}
}

func (t *toolFacts) facts() detect.Facts {
	t.once.Do(func() { t.seen = detect.Detect(t.ctx, t.host) })
	return t.seen
}

func (t *toolFacts) need(id string) adapters.Need {
	facts := t.facts()
	now := time.Now()
	if t.host.Now != nil {
		now = t.host.Now()
	}
	need, _ := adapters.For(facts, id, now)
	return need
}

// advice ends a sentence that says a tool is missing with how to install it:
// one command, or why there is none and the tool's page. It is empty when the
// tool is not known to be missing.
func (t *toolFacts) advice(id string) string {
	card := t.need(id).Card
	switch {
	case card.Command != "":
		return "; install it with " + card.Command
	case card.Page != "":
		return "; " + card.NoCommand + ", see " + card.Page
	}
	return ""
}

// providerNotFound is the row of a provider CLI the lookup did not find.
func (t *toolFacts) providerNotFound(id, label, capability string) Result {
	result := Result{Name: id, Verdict: NotInstalled, Method: "PATH lookup", Capability: capability}
	if need := t.need(id); need.State == detect.Unknown {
		result.Verdict = NotRun
		result.Detail = "it is not known whether the " + label + " CLI is installed: " + need.Why
		return result
	}
	result.Detail = label + " CLI is not installed" + t.advice(id)
	return result
}

// machineResult is the machine row: what install advice is based on. What
// could not be read is said with its reason.
func machineResult(facts detect.Facts) Result {
	say := func(fact detect.Fact[string], name string) string {
		if !fact.Known {
			return name + " unknown (" + fact.Why + ")"
		}
		return strings.TrimSpace(name + " " + fact.Value)
	}
	system := say(facts.Version, "macOS")
	if facts.OS.Value != "darwin" {
		system = say(facts.Distro, "Linux") + ", " + say(facts.Version, "version")
	}
	git, _ := facts.Tool("git")
	return success("machine", "system files, PATH, sw_vers and git --version",
		strings.Join([]string{system, say(facts.Arch, ""), say(facts.Manager, "package manager"), say(git.Version, "git")}, "; "))
}

func probeMCP(_ context.Context, _ string, add func(Result)) {
	states := mcp.CheckProviderStates(nil)
	parts := make([]string, 0, len(states))
	for _, provider := range []string{"claude", "codex", "opencode", "antigravity"} {
		if state, ok := states[provider]; ok {
			parts = append(parts, provider+": "+state.Detail)
		}
	}
	detail := strings.Join(parts, "; ") + ". Configuration does not prove a live connection."
	add(Result{Name: "mcp_providers", Verdict: Pass, Method: "session configuration", Capability: "shared durable memory", Detail: detail})
}

func probeCodex(ctx context.Context, lookup func(string) (string, error), run func(context.Context, string, ...string) (string, error), add func(Result), tools *toolFacts) {
	binary, err := lookup("codex")
	if err != nil {
		add(tools.providerNotFound("codex", "Codex", "Codex execution unavailable"))
		return
	}
	version, versionErr := runBounded(ctx, run, binary, "--version")
	help, helpErr := runBounded(ctx, run, binary, "exec", "--help")
	if versionErr != nil || helpErr != nil {
		probeErr := versionErr
		if probeErr == nil {
			probeErr = helpErr
		}
		add(Result{Name: "codex", Verdict: Degraded, Method: "codex --version; codex exec --help", Capability: "Codex execution unavailable", Detail: "Codex probe failed: " + probeErr.Error()})
		return
	}
	for _, flag := range []string{"--json", "--sandbox", "--ephemeral", "--ignore-user-config", "--cd"} {
		if !strings.Contains(help, flag) {
			add(Result{Name: "codex", Verdict: Degraded, Method: "codex exec --help", Capability: "Codex execution unavailable", Detail: "required non-interactive flags are missing"})
			return
		}
	}
	add(success("codex", "codex --version; codex exec --help", strings.TrimSpace(version)))
}

func probeOpenCode(ctx context.Context, lookup func(string) (string, error), run func(context.Context, string, ...string) (string, error), add func(Result), tools *toolFacts) {
	binary, err := lookup("opencode")
	if err != nil {
		add(tools.providerNotFound("opencode", "OpenCode", "OpenCode execution unavailable"))
		return
	}
	version, versionErr := runBounded(ctx, run, binary, "--version")
	if versionErr != nil {
		add(Result{Name: "opencode", Verdict: Degraded, Method: "opencode --version", Capability: "OpenCode execution unavailable", Detail: "OpenCode probe failed: " + versionErr.Error()})
		return
	}
	add(success("opencode", "opencode --version", strings.TrimSpace(version)))
}

// ollamaMissingDetail words a missing ollama binary truthfully: the local
// server, which the ollama_models row detects on its own, may still answer.
func ollamaMissingDetail(serverAnswers bool) string {
	if serverAnswers {
		return "Ollama CLI is not on PATH (optional); the Ollama server still answers"
	}
	return "Ollama CLI is not installed (optional)"
}

func probeOllama(ctx context.Context, lookup func(string) (string, error), run func(context.Context, string, ...string) (string, error), add func(Result), serverAnswers bool) {
	binary, err := lookup("ollama")
	if err != nil {
		add(Result{Name: "ollama", Verdict: NotInstalled, Method: "PATH lookup", Capability: "Local Ollama optional", Detail: ollamaMissingDetail(serverAnswers)})
		return
	}
	version, versionErr := runBounded(ctx, run, binary, "--version")
	if versionErr != nil {
		add(Result{Name: "ollama", Verdict: Pass, Method: "ollama --version", Capability: "Local Ollama optional", Detail: "Ollama version probe failed (optional): " + versionErr.Error()})
		return
	}
	host := os.Getenv("OLLAMA_HOST")
	if host == "" {
		host = "http://localhost:11434"
	}
	add(success("ollama", "ollama --version", fmt.Sprintf("%s (%s)", strings.TrimSpace(version), host)))
}

func probeAgy(ctx context.Context, lookup func(string) (string, error), run func(context.Context, string, ...string) (string, error), add func(Result), tools *toolFacts) {
	binary, err := lookup("agy")
	if err != nil {
		add(tools.providerNotFound("agy", "Antigravity", "Antigravity execution optional"))
		return
	}
	version, versionErr := runBounded(ctx, run, binary, "--version")
	if versionErr != nil {
		add(Result{Name: "agy", Verdict: Pass, Method: "agy --version", Capability: "Antigravity execution optional", Detail: "Antigravity probe failed (optional provider): " + versionErr.Error()})
		return
	}
	add(success("agy", "agy --version", strings.TrimSpace(version)))
}

func probeClaude(ctx context.Context, lookup func(string) (string, error), run func(context.Context, string, ...string) (string, error), add func(Result), tools *toolFacts) {
	binary, err := lookup("claude")
	if err != nil {
		add(tools.providerNotFound("claude", "Claude", "Claude execution optional"))
		return
	}
	version, versionErr := runBounded(ctx, run, binary, "--version")
	if versionErr != nil {
		add(Result{Name: "claude", Verdict: Pass, Method: "claude --version", Capability: "Claude execution optional", Detail: "Claude probe failed (optional provider): " + versionErr.Error()})
		return
	}
	add(success("claude", "claude --version", strings.TrimSpace(version)))
}

func probeBwrap(ctx context.Context, lookup func(string) (string, error), run func(context.Context, string, ...string) (string, error), add func(Result), tools *toolFacts) {
	probeBwrapForOS(ctx, runtime.GOOS, lookup, run, add, tools)
}

func probeBwrapForOS(ctx context.Context, goos string, lookup func(string) (string, error), run func(context.Context, string, ...string) (string, error), add func(Result), tools *toolFacts) {
	if !workerlaunch.OSConfinement {
		add(Result{Name: "bwrap", Verdict: Optional, Method: "edition check", Capability: "provider sandbox", Detail: "default edition uses provider sandboxes"})
		return
	}
	if goos == "darwin" {
		add(Result{Name: "bwrap", Verdict: Optional, Method: "platform check", Capability: "Linux namespace isolation only", Detail: "bubblewrap is Linux-only"})
		return
	}
	binary, err := lookup("bwrap")
	if err != nil {
		add(Result{Name: "bwrap", Verdict: Degraded, Method: "PATH lookup", Capability: "R2/R3 execution blocked", Detail: "bubblewrap is missing; isolation is process_only" + tools.advice("bubblewrap")})
		return
	}
	if _, err := runBounded(ctx, run, binary, "--ro-bind", "/", "/", "--proc", "/proc", "--dev", "/dev", "--unshare-pid", "--", "true"); err != nil {
		add(Result{Name: "bwrap", Verdict: Degraded, Method: "bwrap namespace probe", Capability: "R2/R3 execution blocked", Detail: "bubblewrap cannot create the required namespace: " + err.Error()})
		return
	}
	add(success("bwrap", "bwrap namespace probe", "strong local isolation is available"))
}

// Version and help probes must never parse a partial response as success.
const probeStreamLimit = 1 << 20

type probeStream struct {
	buf    bytes.Buffer
	cancel context.CancelCauseFunc
}

func (s *probeStream) Write(p []byte) (int, error) {
	if remaining := probeStreamLimit - s.buf.Len(); len(p) > remaining {
		n, _ := s.buf.Write(p[:remaining])
		s.cancel(workerlaunch.ErrProviderOutputLimit)
		return n, workerlaunch.ErrProviderOutputLimit
	}
	return s.buf.Write(p)
}

func commandOutput(ctx context.Context, path string, args ...string) (string, error) {
	probeCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	command := exec.CommandContext(probeCtx, path, args...)
	stdout, stderr := probeStream{cancel: cancel}, probeStream{cancel: cancel}
	command.Stdout, command.Stderr = &stdout, &stderr

	// As in workerlaunch.Output, prepare the actual probe first. The
	// supervisor must own the entire launch, including any sandbox helpers.
	cleanup, err := workerlaunch.Prepare(command)
	if err != nil {
		return "", err
	}
	defer cleanup()
	release, err := superviseProbe(command)
	if err != nil {
		return "", err
	}
	defer release()
	err = exitedProbe(command, command.Run())
	if ctx.Err() != nil {
		err = errors.Join(ctx.Err(), err)
	} else if context.Cause(probeCtx) == workerlaunch.ErrProviderOutputLimit {
		err = errors.Join(workerlaunch.ErrProviderOutputLimit, err)
	}
	if err != nil {
		if msg := strings.TrimSpace(stderr.buf.String()); msg != "" {
			return "", fmt.Errorf("%w: %s", err, msg)
		}
		return "", err
	}
	return stdout.buf.String(), nil
}

// superviseProbe puts a prepared probe and its helpers under a supervisor and
// bounds the wait for their output: a context alone ends only the program, not
// the copying from a pipe that something else keeps open.
func superviseProbe(command *exec.Cmd) (func(), error) {
	release := func() {}
	if runtime.GOOS == "linux" {
		if err := processgroup.Wrap(command); err != nil {
			return nil, err
		}
	} else {
		var err error
		if release, err = processgroup.WrapParent(command, true); err != nil {
			return nil, err
		}
	}
	// Allow time for supervised shutdown, then close stale pipes.
	command.WaitDelay = time.Second
	return release, nil
}

// exitedProbe keeps the answer of a program that succeeded but whose output
// pipe had to be closed, so a leftover helper does not read as a broken tool.
func exitedProbe(command *exec.Cmd, err error) error {
	if errors.Is(err, exec.ErrWaitDelay) && command.ProcessState.Success() {
		return nil
	}
	return err
}

// gitProbeOutput runs the fixed version and worktree-list diagnostics as the owner.
func gitProbeOutput(ctx context.Context, path string, args ...string) (string, error) {
	command := exec.CommandContext(ctx, path, append([]string{"--no-pager"}, args...)...)
	command.Env = append(command.Environ(), "GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL=")
	release, err := superviseProbe(command)
	if err != nil {
		return "", err
	}
	defer release()
	output, err := command.Output()
	err = exitedProbe(command, err)
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if detail := strings.TrimSpace(string(exit.Stderr)); detail != "" {
			return "", fmt.Errorf("%w: %s", err, detail)
		}
	}
	return string(output), err
}

// sandboxProbeOutput runs the trusted bubblewrap bootstrap the way worker
// launches do, so the probe exercises the same entry point without nesting.
func sandboxProbeOutput(ctx context.Context, path string, args ...string) (string, error) {
	command := exec.CommandContext(ctx, path, args...)
	var stderr bytes.Buffer
	command.Stderr = &stderr
	if err := workerlaunch.PrepareSupervised(command); err != nil {
		return "", err
	}
	command.WaitDelay = time.Second
	output, err := command.Output()
	if err = exitedProbe(command, err); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return "", fmt.Errorf("%w: %s", err, msg)
		}
		return "", err
	}
	return string(output), nil
}

func runBounded(ctx context.Context, run func(context.Context, string, ...string) (string, error), path string, args ...string) (string, error) {
	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return run(probeCtx, path, args...)
}

// addChangedCopy adds a warning row when the project's copy of a core file is
// not the one this release ships, and reports whether it did. Marshal works
// with its own copy, so the row never changes the report's verdict.
func addChangedCopy(add func(Result), row, root, name string) bool {
	if !slices.Contains(app.ChangedCoreCopies(root), name) {
		return false
	}
	add(Result{Name: row, Verdict: Warn, Method: "compare " + name + " with this release", Detail: app.CoreCopyNotice(name) + coreCopyAdvice(root, name)})
	return true
}

// coreCopyAdvice finishes the notice about a changed copy: the line that
// cannot be used, when the parser names one, and how to get Marshal's copy back.
func coreCopyAdvice(root, name string) string {
	advice := ". Nothing has to be done; to get Marshal's copy back, move the file away and run marshal init"
	data, err := os.ReadFile(filepath.Join(root, name))
	if err != nil {
		return advice
	}
	var node yaml.Node
	problem, err := "does not parse", yaml.Unmarshal(data, &node)
	if err == nil && name == constitution.CoreCapabilities {
		problem, err = "is not accepted", func() error { _, err := policy.LoadBytes(data); return err }()
	}
	if err != nil {
		if found := yamlErrorLine.FindStringSubmatch(err.Error()); found != nil {
			return "; line " + found[1] + " " + problem + advice
		}
	}
	return advice
}

var yamlErrorLine = regexp.MustCompile(`\bline (\d+):`)

// coreCopyFailure says what is wrong with a core file that could not even be
// compared, and the command that fixes it. marshal init writes a missing file
// only: one that is there is left as it is. other is the text for any cause
// that is none of these.
func coreCopyFailure(root, name, other string) string {
	path := filepath.Join(root, name)
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return name + " is missing. Run marshal init"
	}
	if err != nil {
		return other
	}
	if info.Mode()&os.ModeSymlink != 0 {
		info, err = os.Stat(path)
	}
	moveAway := name + " is not a readable file. Run mv " + name + " " + name + ".old && marshal init"
	if err != nil || !info.Mode().IsRegular() {
		return moveAway
	}
	if file, err := os.Open(path); errors.Is(err, os.ErrPermission) {
		return name + " cannot be read. Run chmod u+r " + name
	} else if err == nil {
		file.Close()
	}
	return other
}

func versionValue(path, key string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	var document map[string]any
	if err := yaml.Unmarshal(data, &document); err != nil {
		return "", err
	}
	value, ok := document[key].(string)
	if !ok {
		return "", fmt.Errorf("missing %s", key)
	}
	return value, nil
}

// statePermissions is the permissions row: the state folder and every entry
// in it must be private to the owner, since each reader below it (the
// knowledge index, the architecture review, the MCP briefing with its token)
// refuses an entry open to others. It only reports; opening Marshal restores
// the entries it may change (auth.RepairStatePermissions).
//
// It fails, and so blocks a launch, only for what makes the folder unsafe or
// unusable: a folder mode other than 0700, a folder that lets others in, or
// an entry others can write. An entry Marshal never changes (another
// account's, hard-linked or unreadable) inside a private folder, or a part
// of the folder the walk could not inspect, is DEGRADED and named: the
// launch goes on, and the row never claims what it did not see.
func statePermissions(dir string) Result {
	const method = "walk " + statepath.DirName
	if !secureDirectory(dir) {
		if info, err := os.Lstat(dir); err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return failure("permissions", method, "runtime directory must be a private folder with mode 0700")
		}
	}
	found, err := auth.InspectStatePermissions(dir)
	if err != nil {
		return failure("permissions", method, "could not check the state folder's permissions: "+err.Error())
	}
	if len(found.Loose) == 0 && len(found.Left) == 0 && len(found.Incomplete) == 0 && len(found.Writable) == 0 {
		return success("permissions", method, "runtime directory mode is 0700 and every entry in it is private to you")
	}
	detail := found.Notice(statepath.DirName)
	if len(found.Loose) > 0 {
		detail += " Opening Marshal (marshal, or marshal status) makes them owner-only again."
	}
	switch {
	case found.FolderMode != 0o700 || found.Exposed || found.LeftWritable:
		return failure("permissions", method, detail)
	case len(found.Left) > 0 || len(found.Incomplete) > 0 || len(found.Writable) > 0:
		// The folder is 0700 and nothing inside is writable by others: the
		// launch is safe, but these entries are not Marshal's to fix.
		return Result{Name: "permissions", Verdict: Degraded, Method: method, Capability: "some entries in the state folder are not private or not checked", Detail: "runtime directory mode is 0700. " + detail}
	}
	// The folder is 0700 and nothing inside is writable by others: what is
	// wider is out of everyone else's reach, and Marshal tightens it before
	// any reader runs.
	return success("permissions", method, "runtime directory mode is 0700. "+detail)
}

func secureDirectory(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir() && info.Mode().Perm() == 0o700
}

func success(name, method, detail string) Result {
	return Result{Name: name, Verdict: Pass, Method: method, Detail: detail}
}

func failure(name, method, detail string) Result {
	return Result{Name: name, Verdict: Fail, Method: method, Detail: detail}
}

func sqliteHotJournalDetail(dbPath, runtimeDir string) string {
	return fmt.Sprintf("canonical state has an unrecovered SQLite hot journal (SQLITE_READONLY_ROLLBACK) from an interrupted open; ensure %s and %s are writable (chmod 700 %s && chmod 600 %s) and run `marshal status` or `marshal` to roll it back", dbPath, runtimeDir, runtimeDir, dbPath)
}

func finalizeMissing(report Report) Report {
	for _, name := range []string{"pack", "runtime_version", "sqlite", "permissions", "socket", "worktree", "resources", "ollama_models", "codex", "opencode", "ollama", "agy", "claude", "bwrap", "artifacts", "policy"} {
		report.Results = append(report.Results, failure(name, "repository prerequisite", notCheckedDetail))
	}
	report.Verdict = Fail
	return report
}

// notSetUpText is the doctor's one line for a Git project Marshal has not
// been set up in yet.
const notSetUpText = "Marshal isn't set up in this project yet. Run marshal here and it sets the project up."

// foldNotSetUp wraps add for a project Marshal is not set up in: the state
// row says so in plain words, and the rows that read the files setup writes
// fail without being shown one by one. The verdict is unchanged.
func foldNotSetUp(add func(Result), notSetUp bool) func(Result) {
	if !notSetUp {
		return add
	}
	return func(result Result) {
		if result.Verdict == Fail {
			switch result.Name {
			case "sqlite":
				result.text = notSetUpText
			case "pack", "runtime_version", "permissions", "artifacts", "policy":
				result.folded = true
			}
		}
		add(result)
	}
}

// repositoryProblem says why no project could be found in root and what to
// do next, in the same words setup uses.
func repositoryProblem(root string, err error) string {
	var refused *statepath.RefusedRootError
	if errors.As(err, &refused) {
		if statepath.ValidateRoot(root) != nil {
			return refused.Error()
		}
		return refused.InsideReason()
	}
	if errors.Is(err, project.ErrStatePreparation) {
		return "Marshal's files in this project cannot be used: " + strings.TrimPrefix(err.Error(), project.ErrStatePreparation.Error()+": ") + "."
	}
	if strings.HasPrefix(err.Error(), "discover repository root") {
		return "This folder is not in a Git repository yet. Run marshal here and it will start one for this project."
	}
	return "This folder's Git repository needs a checked-out branch with a first commit. Run marshal init here for the next step."
}

func formatBytes(value uint64) string {
	const gib = uint64(1 << 30)
	if value >= gib {
		return fmt.Sprintf("%.1f GiB", float64(value)/float64(gib))
	}
	return fmt.Sprintf("%d MiB", value>>20)
}

// egmResult is one provider's optional EGM design-review plugin as a doctor
// line. Only a usable plugin passes; an absent one is OPTIONAL and says so in
// plain words (the setup details stay in `marshal egm status`); one present
// but unusable is OPTIONAL with its reason.
func egmResult(status egm.Status) Result {
	result := Result{Name: "egm_" + status.Provider, Verdict: Pass, Method: "local plugin compatibility", Capability: "optional design review", Detail: status.String()}
	switch status.State {
	case egm.Pinned, egm.Compatible:
		return result
	case egm.Missing:
		result.Verdict = Optional
		result.Detail = "EGM design-review plugin for " + status.Provider + " is not installed (optional); Marshal uses its built-in design review"
	default:
		result.Verdict = Optional
	}
	return result
}

// GitIdentityFix is the two commands that give Git the name and email a
// build's hand-in is committed under; the doctor row and the Board's
// readiness both show them.
const GitIdentityFix = "git config --global user.name \"Your Name\"\ngit config --global user.email \"you@example.com\""

// MissingGitIdentity lists the Git identity keys (user.name, user.email)
// that get reads as unset or empty.
func MissingGitIdentity(get func(key string) (string, error)) []string {
	var missing []string
	for _, key := range []string{"user.name", "user.email"} {
		if out, err := get(key); err != nil || strings.TrimSpace(out) == "" {
			missing = append(missing, key)
		}
	}
	return missing
}

// gitIdentityResult is the git.identity row: a build's hand-in is committed
// under the owner's own Git name and email, so without them every build is
// refused at dispatch. Saying so here, with the commands, comes before the
// first build instead of after it.
func gitIdentityResult(ctx context.Context, run func(context.Context, string, ...string) (string, error), git, root string) Result {
	const method = "git config --get user.name / user.email"
	missing := MissingGitIdentity(func(key string) (string, error) {
		return runBounded(ctx, run, git, "-C", root, "config", "--get", key)
	})
	if len(missing) == 0 {
		return success("git.identity", method, "Git knows who commits the builds")
	}
	return Result{Name: "git.identity", Verdict: Warn, Method: method, Capability: "builds are refused until it is set",
		Detail: "Git has no " + strings.Join(missing, " and ") + " here, so Marshal cannot commit a build. Set them:\n    " +
			strings.ReplaceAll(GitIdentityFix, "\n", "\n    ")}
}
