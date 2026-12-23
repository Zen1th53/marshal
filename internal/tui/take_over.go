package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
)

// takeOverStops is how long an ordered stop may take before the take-over gives
// up. Nothing is opened in a folder where a worker may still write.
const takeOverStops = 30 * time.Second

// handleTakeoverCommand stops a worker and goes on with its conversation in its
// own folder, as a conversation of the owner's own.
func (w *Workspace) handleTakeoverCommand(ctx context.Context, args ...string) (answer string, err error) {
	defer func() { err = inItsOwnWords(ctx, err) }()
	if commandSourceOf(ctx) == commandSourceWeb {
		return "", errors.New("a worker is taken over in Marshal's terminal; type /takeover there")
	}
	if !w.stopsWorkers() && !w.attachedWindow() {
		return "", errors.New("the workers belong to the Marshal in another terminal; take one over there")
	}
	anew := len(args) > 0 && strings.EqualFold(args[len(args)-1], "new")
	if anew {
		args = args[:len(args)-1]
	}
	if len(args) > 1 {
		return "Usage: /takeover [worker] [new]", nil
	}
	workers := w.liveWorkers()
	if len(args) == 1 {
		workers = slices.DeleteFunc(workers, func(l liveWorker) bool {
			return !slices.ContainsFunc([]string{l.ID, l.TaskID, l.Provider, canonicalNeutralProvider(l.Provider)}, func(name string) bool { return strings.EqualFold(name, args[0]) })
		})
	}
	switch len(workers) {
	case 0:
		if len(args) == 1 {
			return "", fmt.Errorf("no worker %s is running", args[0])
		}
		return "No worker is running, so there is nothing to take over.", nil
	case 1:
	default:
		var b strings.Builder
		b.WriteString("More than one worker is running. Name the task to take over:")
		for _, l := range workers {
			fmt.Fprintf(&b, "\n/takeover %s  %s", l.TaskID, providerDisplayName(l.Provider))
		}
		return b.String(), nil
	}
	worker := workers[0]
	name := providerDisplayName(worker.Provider)
	if worker.AttemptID == "" {
		return "", errors.New("this worker was started by an older Marshal, which kept no record to go on from; nothing was stopped")
	}
	if !anew {
		if _, err := app.WorkerConversation(w.providerRoot(), worker.NativeAgentRecord); err != nil {
			return "", fmt.Errorf("%s's conversation for task %s cannot go on here, so the worker was left running. /takeover %s new stops it and opens a new conversation in its folder", name, worker.TaskID, worker.TaskID)
		}
	}
	// The whole run stops: otherwise it would give the task to another worker in
	// the same folder.
	if err := w.stopRunForTakeover(ctx); err != nil {
		return "", fmt.Errorf("the worker was not taken over, because the run could not be stopped: %w", err)
	}
	stopped := time.Now().Add(takeOverStops)
	same := func(l liveWorker) bool { return l.RunID == worker.RunID && l.TaskID == worker.TaskID }
	for slices.ContainsFunc(w.liveWorkers(), same) {
		if w.stopsWorkers() {
			if err := w.stopWorker(worker.ID); err != nil {
				return "", fmt.Errorf("the worker could not be stopped, so nothing was opened: %w", err)
			}
		}
		if time.Now().After(stopped) {
			return "", errors.New("the worker has not ended yet, so nothing was opened; try /takeover again in a moment")
		}
		select {
		case <-time.After(200 * time.Millisecond):
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	if _, err := w.openHandSession(ctx, worker.Provider, handOpen{worker: worker.AttemptID, anew: anew}); err != nil {
		return "", fmt.Errorf("the worker for task %s is stopped and its files are kept, but its conversation did not open: %w", worker.TaskID, err)
	}
	how := "goes on with the worker's conversation"
	if anew {
		how = "is a new conversation"
	}
	told := fmt.Sprintf("You have taken over task %s: %s %s, in the worker's own folder. The run is stopped. When you are done, /end closes this conversation, and Continue gives the task back to Marshal with the files as you leave them.", worker.TaskID, name, how)
	if s := w.handShown(); s != nil {
		s.note(chat.Note, told)
	}
	return told, nil
}

// stopRunForTakeover is Stop. An attached window has it done by the host, which
// ends its own workers.
func (w *Workspace) stopRunForTakeover(ctx context.Context) error {
	if w.attachedWindow() {
		_, err, asked := w.cmd.inHost(ctx, "/stop")
		if !asked {
			return errors.New("the workers belong to the Marshal in another terminal; take one over there")
		}
		return err
	}
	_, err := w.cmd.controlWork(ctx, false, nil)
	return err
}
