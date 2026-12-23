package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/plan"
)

// Match launch diagnostics from the shell and interpreter entry points. A
// test can print similar words when the program under test fails.
var (
	planCheckShellLine    = regexp.MustCompile(`^((?:/[^:\n]*/)?(?:sh|bash|dash|ash|ksh|zsh)|[^:]+\.sh):[\t ]*(?:(?:-c: )?(?:line )?([0-9]+):[\t ]*)?(.*)$`)
	planCheckShellSyntax  = regexp.MustCompile(`(?i)^(?:syntax error\b|parse error\b|unexpected EOF\b|unterminated quot\w*\b|bad substitution\b)`)
	planCheckShellBuiltin = regexp.MustCompile(`^(?:test|\[):.*(?:illegal option|invalid option|unexpected operator|unary operator expected|binary operator expected|integer expression expected|bad number|illegal number|missing \]|too many arguments)`)
	planCheckShellMissing = regexp.MustCompile(`(?i)^(.+): (command not found|not found|no such file or directory)$`)
	planCheckShellInput   = regexp.MustCompile(`(?i)^cannot open (.+): (?:no such file(?: or directory)?|not found)$`)
	planCheckShellExec    = regexp.MustCompile(`(?i): (?:permission denied|exec format error|cannot execute: required file not found|bad interpreter: .+)$`)

	planCheckPHPInput     = regexp.MustCompile(`^Could not open input file: (.+)$`)
	planCheckPythonInput  = regexp.MustCompile(`^(?:[^:]*[/])?(?:[Pp]ython[0-9.]*(?:\.exe)?): can't open file ['"](.+)['"]: \[Errno 2\] No such file or directory$`)
	planCheckNodeInput    = regexp.MustCompile(`^Error: Cannot find module '(/[^']+)'$`)
	planCheckGoRun        = regexp.MustCompile(`(?:^|[;&|\n])[\t ]*(?:[^\s]+/)?go[\t ]+run[\t ]`)
	planCheckGoInput      = regexp.MustCompile(`^stat (.+\.go): no such file or directory$`)
	planCheckCat          = regexp.MustCompile(`(?:^|[;&|\n])[\t ]*(?:[^\s]+/)?cat[\t ]`)
	planCheckCatInput     = regexp.MustCompile(`^cat: (.+): No such file or directory$`)
	planCheckCheckoutPath = regexp.MustCompile(`^/(?:[^\n]*/)?marshal-check-[0-9]+/tree/(.*)$`)

	planCheckPythonEntry = regexp.MustCompile(`(?:^|[;&|\n(])[\t ]*(?:[\w]+=[^\s;&|]+[\t ]+)*(?:exec[\t ]+)?(?:[\w./-]+/)?python[0-9.]*(?:[\t ]+(?:-[ABDIEOPRSVWXbiqstuvx]+[\t ]+)*(-m[\t ]+[^\s;&|<>()]+|-[c]?|"[^"\n]+"|'[^'\n]+'|[^-\s;&|<>()][^\s;&|<>()]*)?)?`)
	planCheckPythonFrame = regexp.MustCompile(`^[\t ]+File "([^"]+)", line ([0-9]+)(?:,|$)`)
	planCheckPythonError = regexp.MustCompile(`^((?:SyntaxError|IndentationError|TabError|NameError|UnboundLocalError|ImportError|ModuleNotFoundError))(?::|$)`)
)

func (s *MarshalService) runPlanCheck(ctx context.Context, runID string, task marshal.Task, commit, command string, timeout time.Duration) marshal.CommandRecord {
	if task.Mode == marshal.Governed {
		var runner driver.CheckRunner
		if s.GovernedCheck != nil {
			runner = func(ctx context.Context, dir, command string) marshal.CommandRecord {
				return s.GovernedCheck(ctx, runID, task.PlanTaskID, task.Worker, dir, command)
			}
		}
		ctx = driver.WithCheckRunner(ctx, runner)
	}
	return driver.RunCheck(s.timeChecks(ctx, "plan"), s.Repository, commit, command, timeout)
}

type planCheckRun struct {
	base, task, command, scope string
	mode                       marshal.WorkerMode
}

func planCheckKey(base string, task marshal.Task, command string) planCheckRun {
	scope := strings.Join(task.Files, "\x00")
	if task.OpenScope {
		scope = "\x00"
	}
	return planCheckRun{base, task.PlanTaskID, command, scope, task.Mode}
}

// ownerEditTrial marks the trial of the checks before an owner's edit of a task
// is saved. It only has to show that the shell can run them, so it is short:
// the check then runs on the task's result, on its own, where it is seen and
// can be stopped. A trial cut short refuses nothing.
type ownerEditTrial struct {
	stopped bool // the owner pressed Stop during it
}

type ownerEditTrialKey struct{}

const ownerEditTrialLimit = 5 * time.Second

func (s *MarshalService) validatePlanChecks(ctx context.Context, runID, base string, tasks []marshal.Task, seen map[planCheckRun]string) error {
	var findings []string
	for i, task := range tasks {
		for j, check := range task.Checks {
			if err := ctx.Err(); err != nil {
				return err
			}
			key := planCheckKey(base, task, check.Command)
			reason, ran := seen[key]
			if !ran {
				var err error
				if reason, err = s.inspectPlanCheck(ctx, runID, task, base, check.Command); err != nil {
					return err
				}
				seen[key] = reason
			}
			if reason != "" {
				field := fmt.Sprintf("tasks[%d].checks[%d].command", i, j)
				findings = append(findings, field+": "+reason)
			}
		}
	}
	if len(findings) > 0 {
		reason := strings.Join(findings, "; ")
		firstField, rules, _ := strings.Cut(reason, ": ")
		return rejectDraft(fmt.Errorf("plan check fix required before publishing: %s", reason), firstField, "%s", rules)
	}
	return ctx.Err()
}

func (s *MarshalService) inspectPlanCheck(ctx context.Context, runID string, task marshal.Task, base, command string) (string, error) {
	// Parse even scripts whose shell exit status would otherwise be masked.
	// Parse the same script that the base check will run.
	parse := exec.CommandContext(ctx, "/bin/sh", append([]string{"-n"}, driver.ShellArgs(command)...)...)
	if output, err := parse.CombinedOutput(); err != nil {
		if ctx.Err() != nil {
			return "", nil
		}
		for _, line := range strings.Split(string(output), "\n") {
			if match := planCheckShellLine.FindStringSubmatch(line); match != nil && planCheckShellSyntax.MatchString(match[3]) {
				return planCheckCommandRule(command, "shell syntax error", "", planCheckOwnerShellLine(match)), nil
			}
		}
		if _, ok := err.(*exec.ExitError); ok {
			return planCheckCommandRule(command, "shell syntax error", "", 0), nil
		}
		return planCheckCommandRule(command, "shell interpreter could not start", "", 0), nil
	}
	trial, _ := ctx.Value(ownerEditTrialKey{}).(*ownerEditTrial)
	if trial != nil && trial.stopped {
		return "", nil
	}
	checkCtx, done := s.ownedChecks().track(ctx, task.PlanTaskID)
	defer done()
	if trial != nil {
		var cancel context.CancelFunc
		checkCtx, cancel = context.WithTimeout(checkCtx, ownerEditTrialLimit)
		defer cancel()
	}
	result := s.runPlanCheck(checkCtx, runID, task, base, command, 10*time.Minute)
	switch cause := context.Cause(checkCtx); {
	case cause == nil || ctx.Err() != nil:
	case trial != nil && errors.Is(cause, errCheckStoppedByOwner):
		trial.stopped = true
		return "", nil
	case trial != nil && errors.Is(cause, context.DeadlineExceeded):
		return "", nil
	default: // the owner's Stop, or Marshal closes
		return "", cause
	}
	reason := planCheckFailure(result, task)
	if reason == "" && result.ExitCode == 0 && result.Cut == "" && ctx.Err() == nil && s.RecordActivity != nil {
		s.RecordActivity(baselineCheckWarning)
	}
	return reason, nil
}

func planCheckFailure(record marshal.CommandRecord, task marshal.Task) string {
	// Output includes both streams. Preserve stderr's original line starts
	// when stdout ends without a newline.
	missingShellInputInScope := false
	inputs := []*regexp.Regexp{planCheckPHPInput, planCheckPythonInput}
	if planCheckCat.MatchString(record.Command) {
		inputs = append(inputs, planCheckCatInput)
	}
	if planCheckGoRun.MatchString(record.Command) {
		inputs = append(inputs, planCheckGoInput)
	}
	for _, output := range []string{record.Stderr, record.Output} {
		// Node reports a nonempty require stack when a module imported by
		// the entry script is missing.
		entryInputs := inputs
		if strings.Contains(output, "requireStack: []") {
			entryInputs = append(entryInputs, planCheckNodeInput)
		}
		var pythonFile, pythonLine string
		for _, line := range strings.Split(output, "\n") {
			line = strings.TrimSuffix(line, "\r")
			if shell := planCheckShellLine.FindStringSubmatch(line); shell != nil {
				rule, subject, allowed := planCheckShellFailure(record.Command, task, shell[3])
				if rule != "" {
					if !strings.HasSuffix(shell[1], ".sh") {
						return planCheckCommandRule(record.Command, rule, subject, planCheckOwnerShellLine(shell))
					}
					// A child shell script may be part of the code under test.
					if ownerLine := planCheckSubjectLine(record.Command, planCheckRelativePath(shell[1])); ownerLine > 0 {
						return planCheckCommandRule(record.Command, rule, subject, ownerLine)
					}
				}
				if !strings.HasSuffix(shell[1], ".sh") {
					missingShellInputInScope = missingShellInputInScope || allowed
				}
			}
			for _, input := range entryInputs {
				if missing := input.FindStringSubmatch(line); missing != nil {
					if rule := planCheckMissingInputRule(record.Command, task, missing[1]); rule != "" {
						return rule
					}
				}
			}
			if frame := planCheckPythonFrame.FindStringSubmatch(line); frame != nil {
				pythonFile, pythonLine = frame[1], frame[2]
			}
			if strings.HasPrefix(line, "Traceback (most recent call last):") {
				pythonFile, pythonLine = "", ""
			}
			if problem := planCheckPythonError.FindStringSubmatch(line); problem != nil {
				if ownerLine := planCheckPythonFrameOwner(record.Command, pythonFile); ownerLine > 0 {
					return fmt.Sprintf("check script raises Python %s (command line %d, script line %s)", problem[1], ownerLine, pythonLine)
				}
				pythonFile, pythonLine = "", ""
			}
		}
	}
	switch {
	case record.ExitCode == 126:
		return planCheckCommandRule(record.Command, "command or interpreter could not execute (exit 126)", "", 0)
	case record.ExitCode == 127 && !missingShellInputInScope:
		return planCheckCommandRule(record.Command, planCheckNoCommand+" (exit 127)", "", 0)
	case record.Cut == "" && record.CheckCouldNotRun() && record.ExitCode != 127:
		return planCheckCommandRule(record.Command, "check runner could not start", "", 0)
	}
	return ""
}

// planCheckNoCommand is the rule of a check whose command was not found.
const planCheckNoCommand = "command not found or interpreter missing"

const planCheckMissingInput = "missing check input outside the task's file scope"

func planCheckShellFailure(command string, task marshal.Task, message string) (rule, subject string, allowedMissing bool) {
	switch {
	case planCheckShellSyntax.MatchString(message):
		return "shell syntax error", "", false
	case planCheckShellBuiltin.MatchString(message):
		return "shell check expression is invalid", "", false
	case planCheckShellExec.MatchString(message):
		subject, _, _ := strings.Cut(message, ": ")
		return "command or interpreter could not execute", subject, false
	}
	var inputFile string
	if input := planCheckShellInput.FindStringSubmatch(message); input != nil {
		inputFile = input[1]
	} else if name, ok := strings.CutPrefix(message, "command not found: "); ok {
		return planCheckNoCommand, name, false
	} else if missing := planCheckShellMissing.FindStringSubmatch(message); missing != nil {
		name, diagnostic := missing[1], missing[2]
		switch {
		case strings.EqualFold(diagnostic, "command not found"):
			return planCheckNoCommand, name, false
		case strings.EqualFold(diagnostic, "not found") && !strings.Contains(name, "/"):
			// A bare filename can be a redirection operand. Use the
			// command to disambiguate a shell's unspecific "not found".
			operand := regexp.MustCompile(`<[\t ]*[\x27\x22]?` + regexp.QuoteMeta(name) + `(?:$|[\s\x27\x22><;&|)])`)
			if !operand.MatchString(command) {
				return planCheckNoCommand, name, false
			}
		}
		inputFile = name
	}
	if inputFile == "" {
		return "", "", false
	}
	if marshal.InScope(task, planCheckRelativePath(inputFile)) {
		return "", "", true
	}
	return planCheckMissingInput, inputFile, false
}

func planCheckRelativePath(file string) string {
	if match := planCheckCheckoutPath.FindStringSubmatch(file); match != nil {
		file = match[1]
	}
	return path.Clean(file)
}

func planCheckPythonFrameOwner(command, file string) int {
	if file == "" {
		return 0
	}
	relative := planCheckRelativePath(file)
	for _, entry := range planCheckPythonEntry.FindAllStringSubmatchIndex(command, -1) {
		// Leave a command separator available to start the next match
		// while ruling out executable names that only start with "python".
		if end := entry[1]; end < len(command) && !strings.ContainsRune(" \t\r\n;&|<>()", rune(command[end])) {
			continue
		}
		var script string
		if entry[2] >= 0 {
			script = command[entry[2]:entry[3]]
		}
		var owns bool
		switch {
		case script == "-c":
			owns = file == "<string>"
		case strings.HasPrefix(script, "-m"):
			// Use the entry module or package's __main__.py only. The
			// package initializer and any imports can be code under test.
			module := strings.Trim(strings.TrimSpace(strings.TrimPrefix(script, "-m")), `'"`)
			entryPath := strings.ReplaceAll(module, ".", "/")
			owns = entryPath != "" && (relative == entryPath+".py" || relative == entryPath+"/__main__.py")
		case script == "-" || script == "":
			owns = file == "<stdin>"
		default:
			owns = relative == path.Clean(strings.Trim(script, `'"`))
		}
		if owns {
			start := entry[0]
			if command[start] == '\n' {
				start++
			}
			return 1 + strings.Count(command[:start], "\n")
		}
	}
	return 0
}

func planCheckMissingInputRule(command string, task marshal.Task, input string) string {
	file := planCheckRelativePath(input)
	if marshal.InScope(task, file) {
		return ""
	}
	// Require the missing path on the check command itself. Runtime
	// output from code under test can contain these same diagnostics.
	if line := planCheckSubjectLine(command, file); line > 0 {
		return planCheckCommandRule(command, planCheckMissingInput, "", line)
	}
	return ""
}

// planCheckSubjectLine and the redirection-operand test in
// planCheckShellFailure build a regular expression around a file name taken
// from check output. regexp.QuoteMeta makes every character of the name a
// literal, quotes included; the quote characters around it are written as
// \x27 and \x22 so the pattern itself holds no quote a reader could take for
// string quoting. The pattern is only matched, never run by a shell.
func planCheckSubjectLine(command, subject string) int {
	literal := regexp.MustCompile(`(?:^|[\s\x27\x22<>&;|(])(?:\./)?` + regexp.QuoteMeta(subject) + `(?:$|[\s\x27\x22>&;|)])`)
	found := 0
	for i, line := range strings.Split(command, "\n") {
		if literal.MatchString(line) {
			if found > 0 {
				return 0
			}
			found = i + 1
		}
	}
	return found
}

func planCheckOwnerShellLine(shell []string) int {
	line, err := strconv.Atoi(shell[2])
	if err != nil {
		return 0
	}
	// ShellArgs inserts one physical line. The system sh on macOS
	// already omits one line from its numbered -c diagnostics.
	if runtime.GOOS == "darwin" &&
		(strings.HasPrefix(shell[0], shell[1]+": line ") || strings.HasPrefix(shell[0], shell[1]+": -c: line ")) {
		return max(1, line)
	}
	return max(1, line-1)
}

func planCheckCommandRule(command, rule, subject string, ownerLine int) string {
	lines := 1 + strings.Count(strings.TrimSuffix(command, "\n"), "\n")
	if ownerLine > 0 {
		return fmt.Sprintf("%s (command line %d)", rule, min(lines, ownerLine))
	}
	if subject != "" {
		if line := planCheckSubjectLine(command, planCheckRelativePath(subject)); line > 0 {
			return fmt.Sprintf("%s (command line %d)", rule, line)
		}
	}
	if lines == 1 {
		return rule + " (command line 1)"
	}
	return fmt.Sprintf("%s (command lines 1–%d, no exact line reported)", rule, lines)
}

// reviewPlanCheckFindings lists the checks a review calls defective. One that
// could not run on the hand-in stops nothing where !NotRunCheckBlocks.
func reviewPlanCheckFindings(task marshal.Task, h marshal.HandIn, review marshal.Review) (commands, reasons []string) {
	add := func(verdict marshal.Verdict, reviewer, command string, why []string) {
		if verdict != marshal.VerdictReturn && verdict != marshal.VerdictEscalate || command == "" || !slices.ContainsFunc(task.Checks, func(c marshal.Check) bool { return c.Command == command }) {
			return
		}
		if !marshal.NotRunCheckBlocks {
			for i, result := range h.CheckResults {
				if result.Command == command && h.CheckDidNotRun(i) {
					return
				}
			}
		}
		var details []string
		for _, reason := range why {
			if reason = strings.Join(strings.Fields(reason), " "); reason != "" {
				details = append(details, reason)
			}
		}
		if len(details) == 0 {
			return
		}
		reasons = append(reasons, reviewer+": "+manualBuildText(strings.Join(details, " "), 500))
		if !slices.Contains(commands, command) {
			commands = append(commands, command)
		}
	}
	add(review.Verdict, review.Reviewer, review.BrokenCheck, review.Reasons)
	if independent := review.Independent; independent != nil {
		add(independent.Verdict, independent.Reviewer, independent.BrokenCheck, independent.Reasons)
	}
	return commands, reasons
}

func (s *MarshalService) pauseForPlanCheck(ctx context.Context, runID string, run marshal.Run, rev int64, task marshal.Task, attempt int, review marshal.Review, data map[string]any, commands, reasons []string) (marshal.Verdict, error) {
	reason := boundedRedacted("Task "+task.PlanTaskID+" needs a plan check fix. "+strings.Join(reasons, " "), 1200)
	pauseMarshal(&run, marshal.Pause{Code: marshal.CodePlanCheckFix, Action: marshal.PauseUsePlan, TaskID: task.PlanTaskID,
		Reason: reason, BrokenChecks: commands, Resolutions: []string{"Tell the planner about this check, then approve the check-only amendment."}})
	data["reason"] = reason
	event, err := s.decisionEvent(runID, task.PlanTaskID, events.EventTypeMarshalPlanCheckFix, data)
	if err != nil {
		return "", err
	}
	first, err := s.unrecordedReview(ctx, runID, task.PlanTaskID, attempt, review)
	if err != nil {
		return "", err
	}
	return marshal.VerdictEscalate, s.saveCommandResult(ctx, runID, run, rev, &event, nil, attempt, first)
}

// The planner can revise the commands while the approved task, routes and
// all runtime progress stay bound to the existing plan.
func (s *MarshalService) proposePlanCheckFix(ctx context.Context, runID string, run marshal.Run, reason string) (MarshalDraft, error) {
	i := taskIndex(run, run.Pause.TaskID)
	if i < 0 || run.Tasks[i].State != marshal.HandedIn {
		return MarshalDraft{}, model.ErrConflict
	}
	if s.Model == nil {
		return MarshalDraft{}, errors.New("planner unavailable")
	}
	if cli, ok := s.Model.(*MarshalCLI); ok && !s.projectSettingsSnapshot(ctx, run.Settings).ProviderEnabled(cli.Provider) {
		return MarshalDraft{}, &ProviderDisabledError{Provider: cli.Provider}
	}
	old := run.Tasks[i]
	p, err := s.Store.GetPlan(ctx, run.PlanID, run.PlanVersion)
	if err != nil {
		return MarshalDraft{}, err
	}
	var positions []string
	for i, check := range old.Checks {
		if slices.Contains(run.Pause.BrokenChecks, check.Command) {
			positions = append(positions, fmt.Sprint(i+1))
		}
	}
	instruction := old.PlanTaskID + " Fix only these check commands (numbered from 1 in the target task): " + strings.Join(positions, ", ") + ". Keep their order and criteria. "
	seen := make(map[planCheckRun]string)
	for turn := 0; ; turn++ {
		proposal, err := s.Model.Amend(ctx, run, instruction+reason)
		if err != nil {
			return MarshalDraft{}, maskProviderError(err)
		}
		tasks, err := planCheckFixTasks(run, p, proposal)
		if err != nil {
			return MarshalDraft{}, err
		}
		err = s.validatePlanChecks(ctx, runID, run.BaseCommit, tasks, seen)
		if err == nil {
			p = planWithTaskChecks(p, tasks)
			return MarshalDraft{Plan: p, Tasks: tasks, Pack: run.Pack, planChecks: seen}, nil
		}
		if turn != 0 || ctx.Err() != nil || errors.Is(err, errCheckStoppedByOwner) {
			return MarshalDraft{}, err
		}
		reason += "\nThe replacement failed its base run. Correct it using this diagnostic: " + err.Error()
	}
}

func planWithTaskChecks(p plan.ExecutionPlan, tasks []marshal.Task) plan.ExecutionPlan {
	p.Checks = make(map[string][]string, len(tasks))
	for _, task := range tasks {
		for _, check := range task.Checks {
			p.Checks[task.PlanTaskID] = append(p.Checks[task.PlanTaskID], check.Command)
		}
	}
	return p
}

func samePlanCheckTask(pause *marshal.Pause, old, next marshal.Task) bool {
	if len(old.Checks) != len(next.Checks) || slices.ContainsFunc(next.Checks, func(c marshal.Check) bool { return strings.TrimSpace(c.Command) == "" }) || marshal.TaskDefinitionUnchanged(old, next) {
		return false
	}
	for i, c := range old.Checks {
		n := next.Checks[i]
		if !slices.Equal(c.Criteria, n.Criteria) || slices.Contains(pause.BrokenChecks, n.Command) {
			return false
		}
		if !slices.Contains(pause.BrokenChecks, c.Command) && n.Command != c.Command {
			return false
		}
	}
	next.Checks = old.Checks
	return marshal.TaskDefinitionUnchanged(old, next)
}

func (s *MarshalService) savePlanCheckFix(ctx context.Context, runID string, run marshal.Run, rev int64, draft MarshalDraft) (marshal.Run, error) {
	p, err := draft.Plan.Revise(run.PlanVersion, run.Pause.Reason, s.clock())
	if err != nil {
		return run, err
	}
	p.State, p.ApprovedScope, p.ApprovalScopeDigest = plan.StateReady, nil, ""
	draft.Plan = p
	return s.savePausedPlanDraft(ctx, runID, run, rev, draft)
}

func (s *MarshalService) recheckPlanFix(ctx context.Context, runID string, run marshal.Run, rev int64, i, attempt int, h marshal.HandIn) (marshal.HandIn, error) {
	task := &run.Tasks[i]
	previous := h.CheckResults
	h.CheckResults = nil
	h.RuntimeObserved = slices.DeleteFunc(h.RuntimeObserved, func(r marshal.CommandRecord) bool {
		return slices.ContainsFunc(previous, func(c marshal.CheckResult) bool { return c.Command == r.Command })
	})
	if task.Mode == marshal.Governed && s.GovernedCheck == nil {
		return h, errors.New("governed check runner is unavailable")
	}
	for _, check := range task.Checks {
		r := s.runPlanCheck(ctx, runID, *task, h.ResultCommit, check.Command, driver.DefaultCheckTimeout)
		if err := ctx.Err(); err != nil {
			return h, err
		}
		h.RuntimeObserved = append(h.RuntimeObserved, r)
		h.CheckResults = append(h.CheckResults, marshal.CheckResult{Command: check.Command, Criteria: check.Criteria,
			Passed: r.ExitCode == 0, ResultCommit: h.ResultCommit, TreeDigest: h.TreeDigest})
	}
	command, state, line := handInCheckOutcome(*task, h, false)
	task.OwnerCheckCommand, task.OwnerCheckCommit, task.OwnerCheckState, task.OwnerCheckLine = command, h.ResultCommit, state, strings.TrimSpace(line)
	task.HandInNote = marshal.HandInNote(*task, h)
	task.HandInChecksOmitted = false
	task.EvidenceAttemptBase++
	task.PlanCheckRecheck = false
	event, err := s.decisionEvent(runID, task.PlanTaskID, events.EventTypeMarshalPlanCheckRechecked, map[string]any{
		"attempt": attempt + 1, "plan_version": run.PlanVersion, "result_commit": h.ResultCommit,
	})
	if err != nil {
		return h, err
	}
	return h, s.saveCommandResult(ctx, runID, run, rev, &event, &h, attempt+1)
}

func (s *MarshalService) preflightDraft(ctx context.Context, runID, base string, d MarshalDraft) error {
	seen := d.planChecks
	if seen == nil {
		seen = make(map[planCheckRun]string)
	}
	return s.validatePlanChecks(ctx, runID, base, d.Tasks, seen)
}

func (s *MarshalService) applyPlanCheckFix(ctx context.Context, runID string, run marshal.Run, rev int64, p plan.ExecutionPlan, draft MarshalDraft) (marshal.Run, error) {
	if run.State != marshal.AwaitingUser || run.AmendmentPendingResume {
		return run, errors.New("a plan check amendment already awaits owner approval")
	}
	tasks, err := planCheckFixTasks(run, p, draft)
	if err != nil {
		return run, err
	}
	return s.savePlanCheckFix(ctx, runID, run, rev, MarshalDraft{Plan: planWithTaskChecks(p, tasks), Tasks: tasks, Pack: run.Pack, planChecks: draft.planChecks})
}

func planCheckFixTasks(run marshal.Run, p plan.ExecutionPlan, draft MarshalDraft) ([]marshal.Task, error) {
	if err := validateCheckFixPlanFields(p, draft); err != nil {
		return nil, err
	}
	if draft.Pack != nil && !reflect.DeepEqual(run.Pack, draft.Pack) {
		return nil, errors.New("a plan check fix cannot change Pack")
	}
	if policy := draft.ReviewPolicy; policy != nil {
		effective := policy.Effective()
		if policy.FinalModel != "" {
			effective.FinalModel = policy.FinalModel
		}
		if field := changedCheckFixField(run.EffectiveReviewPolicy(), effective); field != "" {
			return nil, fmt.Errorf("a plan check fix cannot change ReviewPolicy.%s", field)
		}
	}
	if len(draft.Tasks) != len(run.Tasks) {
		return nil, errors.New("a plan check fix cannot change Tasks: keep the same tasks in the same order")
	}
	if taskIndex(run, run.Pause.TaskID) < 0 {
		return nil, errors.New("the task that needs a plan check fix is missing")
	}
	tasks := slices.Clone(run.Tasks)
	for i, old := range tasks {
		next := draft.Tasks[i]
		definition := old
		if draft.materializedPlan != nil {
			// A task list carries definitions and worker choices. The runtime
			// supplies the hand-in, branch, attempts and other execution state.
			definition = marshal.Task{
				PlanTaskID: old.PlanTaskID, Title: old.Title, Type: old.EffectiveType(),
				Worker: old.Worker, Mode: old.Mode, WorkerChoice: old.WorkerChoice,
				Files: old.Files, Criteria: old.Criteria, DependsOn: old.DependsOn,
				Components: old.Components, Instructions: old.Instructions,
				ExpectedOutput: old.ExpectedOutput, Control: old.Control,
			}
			if old.Control == "" && next.Control == marshal.ControlFree || old.Control == marshal.ControlFree && next.Control == "" {
				definition.Control = next.Control
			}
			if len(definition.DependsOn) == 0 && len(next.DependsOn) == 0 {
				definition.DependsOn = next.DependsOn
			}
			if len(definition.Components) == 0 && len(next.Components) == 0 {
				definition.Components = next.Components
			}
		}
		checks := next.Checks
		definition.Checks, next.Checks = nil, nil
		if field := changedCheckFixField(definition, next); field != "" {
			return nil, fmt.Errorf("a plan check fix cannot change Tasks[%s].%s", old.PlanTaskID, field)
		}
		next.Checks = checks
		if old.PlanTaskID == run.Pause.TaskID {
			if !samePlanCheckTask(run.Pause, old, next) {
				return nil, fmt.Errorf("task %s must replace each flagged command with a nonempty command and preserve the other commands, check order and criteria", old.PlanTaskID)
			}
			tasks[i].Checks = slices.Clone(old.Checks)
			for j, check := range checks {
				tasks[i].Checks[j].Command = check.Command
			}
		} else if !marshal.TaskDefinitionUnchanged(old, next) {
			return nil, fmt.Errorf("the draft changes checks on task %s; the review flagged checks only on %s", old.PlanTaskID, run.Pause.TaskID)
		}
	}
	if !reflect.DeepEqual(draft.Plan.Checks, p.Checks) && !reflect.DeepEqual(draft.Plan.Checks, planWithTaskChecks(p, tasks).Checks) {
		return nil, errors.New("a plan check fix cannot change Checks independently of the task commands")
	}
	return tasks, nil
}

func validateCheckFixPlanFields(approved plan.ExecutionPlan, draft MarshalDraft) error {
	baseline, proposed := approved, draft.Plan
	if draft.materializedPlan != nil {
		// Compare task-list drafts to their original runtime-generated
		// envelope. That envelope has no authority to revise the approved plan.
		baseline = plan.ExecutionPlan{}
		if err := json.Unmarshal(draft.materializedPlan, &baseline); err != nil {
			return err
		}
		encoded, err := json.Marshal(proposed)
		if err != nil {
			return err
		}
		proposed = plan.ExecutionPlan{}
		if err := json.Unmarshal(encoded, &proposed); err != nil {
			return err
		}
	}
	baseline.Checks, proposed.Checks = nil, nil
	if field := changedCheckFixField(baseline, proposed); field != "" {
		return fmt.Errorf("a plan check fix cannot change %s", field)
	}
	return nil
}

// Compare the full structs so new fields are covered by default.
func changedCheckFixField[T plan.ExecutionPlan | marshal.Task | marshal.ReviewPolicy](old, next T) string {
	a, b := reflect.ValueOf(old), reflect.ValueOf(next)
	for _, field := range reflect.VisibleFields(a.Type()) {
		if field.IsExported() && !reflect.DeepEqual(a.FieldByIndex(field.Index).Interface(), b.FieldByIndex(field.Index).Interface()) {
			return field.Name
		}
	}
	return ""
}

// SubmitPlanCheckFix saves commands from the bound planner for owner approval.
// The pause notice binds the submission to the review that requested the fix.
func (s *MarshalService) SubmitPlanCheckFix(ctx context.Context, runID, noticeID, taskID string, commands []string) (marshal.Run, error) {
	w := s.runWriter(runID)
	w.mu.Lock()
	defer w.mu.Unlock()
	run, rev, err := s.load(ctx, runID)
	if err != nil {
		return run, err
	}
	pause := run.Pause
	if noticeID == "" || pause == nil || pause.Code != marshal.CodePlanCheckFix || pause.NoticeID != noticeID || pause.TaskID != taskID {
		return run, errors.New("this task and notice do not match the current plan check fix")
	}
	i := taskIndex(run, taskID)
	if i < 0 || run.Tasks[i].State != marshal.HandedIn {
		return run, errors.New("the task no longer has the reviewed hand-in")
	}
	task := run.Tasks[i]
	if len(commands) != len(task.Checks) {
		return run, fmt.Errorf("provide all %d check commands in their current order", len(task.Checks))
	}
	task.Checks = slices.Clone(task.Checks)
	for j, command := range commands {
		task.Checks[j].Command = command
	}
	if pending := run.PendingAmendment; pending != nil {
		j := taskIndex(marshal.Run{Tasks: pending.Tasks}, taskID)
		if j >= 0 && slices.EqualFunc(pending.Tasks[j].Checks, task.Checks, func(a, b marshal.Check) bool {
			return a.Command == b.Command && slices.Equal(a.Criteria, b.Criteria)
		}) {
			return run, nil
		}
	}
	if run.State != marshal.AwaitingUser || run.AmendmentPendingResume {
		return run, errors.New("a plan check amendment already awaits owner approval")
	}
	p, err := s.Store.GetPlan(ctx, run.PlanID, run.PlanVersion)
	if err != nil {
		return run, err
	}
	tasks := slices.Clone(run.Tasks)
	tasks[i] = task
	return s.applyPlanCheckFix(ctx, runID, run, rev, p, MarshalDraft{Plan: p, Tasks: tasks})
}
