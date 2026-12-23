package driver

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/processgroup"
	"github.com/Zen1th53/marshal/internal/redaction"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/workerlog"
)

// StopRecovered delegates a persisted session's lifetime to its pinned supervisor.
func StopRecovered(ref processgroup.Reference) error { return processgroup.StopReference(ref) }

// attemptsDir holds what each worker attempt printed, in the project's state
// folder and outside every task worktree:
//
//	attempts/<hash of run and task>/<number>-<start in ms>-<provider>
//
// The files are private, and secrets and e-mail addresses are masked before they
// are written (see savedText). Paths are as printed: LastAttempt needs them.
const attemptsDir = "attempts"

// attemptGroup is the folder of all attempts of req's task, or "" when req
// names no task of a run or its project has no state folder.
func attemptGroup(req Request) (string, error) {
	if req.RunID == "" || req.Task.PlanTaskID == "" || !filepath.IsAbs(req.Repository) {
		return "", nil
	}
	// The state folder is never created here: that is the project's own step.
	if info, err := os.Lstat(statepath.Path(req.Repository)); errors.Is(err, fs.ErrNotExist) {
		return "", nil
	} else if err != nil {
		return "", err
	} else if !info.IsDir() {
		return "", errors.New("the project's state folder is not a folder")
	}
	sum := sha256.Sum256([]byte(req.RunID + "\x00" + req.Task.PlanTaskID))
	group := statepath.Path(req.Repository, attemptsDir, hex.EncodeToString(sum[:]))
	if inside(req.Worktree, group) {
		return "", nil // the worker could rewrite its own record
	}
	return group, statepath.CheckPath(req.Repository, group)
}

type attemptName struct {
	number   int
	started  int64
	provider string
}

func (n attemptName) String() string {
	return fmt.Sprintf("%06d-%d-%s", n.number, n.started, n.provider)
}

// listAttempts returns the attempts in group, the newest first.
func listAttempts(group string) ([]attemptName, error) {
	entries, err := os.ReadDir(group)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	var names []attemptName
	for _, entry := range entries {
		number, rest, _ := strings.Cut(entry.Name(), "-")
		started, provider, _ := strings.Cut(rest, "-")
		n, _ := strconv.Atoi(number)
		ms, _ := strconv.ParseInt(started, 10, 64)
		if name := (attemptName{n, ms, provider}); entry.IsDir() && name.String() == entry.Name() {
			names = append(names, name)
		}
	}
	slices.SortFunc(names, func(a, b attemptName) int { return b.number - a.number })
	return names, nil
}

// attemptRecorder keeps one worker's output on disk while it runs. A nil
// recorder records nothing. Recording never stops or fails the worker.
type attemptRecorder struct {
	log            *workerlog.Attempt
	stdout, stderr *savedText
	dir            string
	report         func()
}

// recordAttempt starts the record of the worker about to start for req.
func recordAttempt(provider string, req Request) *attemptRecorder {
	report := func() {
		if req.RecordActivity != nil {
			// The cause can name private paths, so only the effect is said.
			req.RecordActivity("Marshal could not save all of the worker output of task " + req.Task.PlanTaskID + " to disk. The task continues, but its result may not be recoverable if Marshal stops unexpectedly.")
		}
	}
	group, err := attemptGroup(req)
	if err != nil {
		report()
		return nil
	}
	if group == "" {
		return nil
	}
	names, err := listAttempts(group)
	if err != nil {
		report()
		return nil
	}
	next := attemptName{number: 1, started: time.Now().UnixMilli(), provider: provider}
	if len(names) > 0 {
		next.number = names[0].number + 1
	}
	for range 100 {
		dir := filepath.Join(group, next.String())
		log, err := workerlog.Create(dir, workerlog.Limits{Head: maxStream, Record: maxTerminalRecord, Stderr: maxOutput})
		if err == nil {
			return &attemptRecorder{log: log, stdout: newSavedText(log.Stdout()), stderr: newSavedText(log.Stderr()), dir: dir, report: report}
		}
		if !errors.Is(err, fs.ErrExist) {
			break
		}
		next.number++
	}
	report()
	return nil
}

// tee returns writers that record the output before handing it on.
func (a *attemptRecorder) tee(stdout, stderr io.Writer) (io.Writer, io.Writer) {
	if a == nil {
		return stdout, stderr
	}
	return io.MultiWriter(a.stdout, stdout), io.MultiWriter(a.stderr, stderr)
}

// flush waits until all output so far is masked and written.
func (a *attemptRecorder) flush() {
	a.stdout.end()
	a.stderr.end()
}

// finish stores the exit code and the final record of a worker that ended by itself.
func (a *attemptRecorder) finish(exitCode int) {
	if a == nil {
		return
	}
	a.flush()
	err := a.log.Finish(exitCode)
	failed := err != nil
	if errors.Is(err, workerlog.ErrNotStored) {
		err = a.log.Finish(exitCode)
	}
	if errors.Is(err, workerlog.ErrNotStored) {
		_ = a.log.Close()
	}
	if failed {
		a.report()
	}
}

// close ends the record of a worker that was stopped. It gets no result, so
// it can never be read back as finished work.
func (a *attemptRecorder) close() {
	if a != nil {
		a.flush()
		_ = a.log.Close()
	}
}

// discard removes the record of a launch that was refused, so that it does not
// stand in front of the task's last real attempt.
func (a *attemptRecorder) discard() {
	if a != nil {
		a.flush()
		_ = a.log.Close()
		_ = os.RemoveAll(a.dir)
	}
}

// RecoveredAttempt is what the saved output of a task's last worker shows. All
// text in it is masked.
type RecoveredAttempt struct {
	// Started is when Marshal launched this worker.
	Started  time.Time
	Provider string
	// State is workerlog.Finished only when the worker's exit was stored.
	State workerlog.State
	// ExitCode is nil unless State is Finished: unknown is never success.
	ExitCode *int
	// Ended reports that the output ends with the record the provider prints
	// last. Without it, Reply can be a message from the middle of the work.
	Ended bool
	// Reply is the worker's last reply, Reported the actions it reported and
	// Denials the actions it was refused. They are the worker's claims, as in
	// a hand-in, and never acceptance evidence.
	Reply    string
	Reported []marshal.CommandRecord
	Denials  []string
	Limits   []model.Limit
	// Usage is what the provider itself reported about the finished work.
	Usage execution.ProviderUsage
}

// LastAttempt reads the newest saved output of a worker of req's task. It uses
// req's Repository, RunID, Task and Worktree, and changes nothing. ok is false
// when nothing was saved, as for work done by an earlier version.
//
// A launch can leave no record: it was refused, or its files could not be
// written. The newest record is then from an earlier launch, so the caller
// must not use one whose Started is before the launch it asks about.
//
// A worker that is still running reads as workerlog.Unfinished, like one whose
// Marshal was killed: the caller first proves that the worker has ended.
func LastAttempt(req Request) (last RecoveredAttempt, ok bool, err error) {
	defer func() {
		if err != nil {
			err = fmt.Errorf("read saved worker output of task %s: %w", req.Task.PlanTaskID, err)
		}
	}()
	group, err := attemptGroup(req)
	if group == "" || err != nil {
		return RecoveredAttempt{}, false, err
	}
	names, err := listAttempts(group)
	if err != nil {
		return RecoveredAttempt{}, false, err
	}
	for _, name := range names {
		dir := filepath.Join(group, name.String())
		if err := statepath.CheckPath(req.Repository, dir); err != nil {
			return RecoveredAttempt{}, false, err
		}
		record, err := workerlog.Load(dir)
		if errors.Is(err, fs.ErrNotExist) {
			continue // Marshal ended while it created this one; no worker ran.
		}
		if err != nil {
			return RecoveredAttempt{}, false, err
		}
		last = recoverAttempt(req, name.provider, record)
		last.Started = time.UnixMilli(name.started)
		return last, true, nil
	}
	return RecoveredAttempt{}, false, nil
}

func recoverAttempt(req Request, provider string, record workerlog.Record) RecoveredAttempt {
	parse := map[string]func([]byte) []marshal.CommandRecord{"codex": parseCodex, "claude": parseClaude, "agy": parseAgy}[provider]
	if parse == nil {
		parse = parseNone
	}
	stream := recordedStream(record)
	out := RecoveredAttempt{Provider: provider, State: record.State, ExitCode: record.ExitCode}
	if final, _, ok := stream.terminal(); ok {
		out.Ended = providerEnded(provider, final)
	}
	// Masked after decoding: JSON escapes can hide a value from the rules.
	mask := func(text string) string {
		return redaction.RedactAll(redaction.Private(worktreeRelative(req, text)))
	}
	out.Reply = mask(stream.finalReply(provider))
	out.Reported, out.Limits = stream.result(parse)
	for i := range out.Reported {
		r := &out.Reported[i]
		r.Command, r.Output = redaction.RedactAll(maskReportedCommand(req, r.Command)), mask(r.Output)
	}
	kept := stream.kept()
	var agy agyUsage
	if provider == "agy" {
		eachJSON(kept, agy.event)
	}
	out.Usage = nativeUsage(provider, stream, &agy)
	switch provider {
	case "claude":
		out.Denials = claudePermissionDenials(kept, true, req.WorkerTestCommand)
	case "agy":
		var denials denialList
		eachJSON(kept, denials.agyEvent)
		denials.agyHints(string(record.Stderr.Head))
		out.Denials = denials
	}
	for i := range out.Denials {
		out.Denials[i] = mask(out.Denials[i])
	}
	return out
}

// providerEnded reports whether line is the record the provider's CLI prints
// when its turn is over, successful or not.
func providerEnded(provider string, line []byte) bool {
	var event struct {
		Type  string `json:"type"`
		Event string `json:"event"`
	}
	if json.Unmarshal(line, &event) != nil {
		return false
	}
	switch provider {
	case "claude":
		return event.Type == "result"
	case "codex":
		return event.Type == "turn.completed" || event.Type == "turn.failed"
	case "agy":
		return event.Event == "result"
	}
	// OpenCode ends every step with the same record, so its end is not known.
	return false
}
