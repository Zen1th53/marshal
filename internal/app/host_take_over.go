package app

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
)

// ErrNoWorkerConversation: the provider's own conversation of this worker is not
// known, so nothing can go on with it. It is also a model.ErrConflict.
var ErrNoWorkerConversation = errors.New("the conversation of this worker is not known, so it cannot go on")

// workerConversationLines is how far from the start the output of a worker names
// its conversation. All providers do so in their first event.
const workerConversationLines = 20

// WorkerConversation is the provider's own ID of the conversation a worker had,
// as its output tells it.
func WorkerConversation(root string, worker NativeAgentRecord) (string, error) {
	if hostEdition() != hostEditionDefault {
		// The governed worker's provider keeps its conversations in a home that
		// ends with the worker.
		return "", fmt.Errorf("%w: %w", model.ErrConflict, ErrNoWorkerConversation)
	}
	last := WorkerOutputFile(root, worker.RunID, worker.TaskID, worker.StartedAt)
	if last != "" {
		// Long output is in several files. Most providers name the conversation in
		// each event, Codex only in the first.
		files, _ := filepath.Glob(filepath.Join(filepath.Dir(last), "stdout.*"))
		place := func(file string) int64 {
			n, _ := strconv.ParseInt(strings.TrimPrefix(filepath.Base(file), "stdout."), 10, 64)
			return n
		}
		slices.SortFunc(files, func(a, b string) int { return cmp.Compare(place(a), place(b)) })
		for _, file := range files {
			if id := conversationNamedIn(file); id != "" {
				return id, nil
			}
		}
	}
	return "", fmt.Errorf("%w: %w", model.ErrConflict, ErrNoWorkerConversation)
}

func conversationNamedIn(file string) string {
	f, err := os.Open(file)
	if err != nil {
		return ""
	}
	defer f.Close()
	lines := bufio.NewReader(io.LimitReader(f, 4<<20))
	for range workerConversationLines {
		line, err := lines.ReadBytes('\n')
		var event struct {
			Claude   string `json:"session_id"`
			Codex    string `json:"thread_id"`
			Agy      string `json:"conversation_id"`
			OpenCode string `json:"sessionID"`
		}
		if json.Unmarshal(line, &event) == nil {
			for _, id := range []string{event.Claude, event.Codex, event.Agy, event.OpenCode} {
				if id != "" && !strings.HasPrefix(id, "-") && control.Ref(id).Valid() {
					return id
				}
			}
		}
		if err != nil {
			return ""
		}
	}
	return ""
}

// takeOver makes the launch go on with the work of a worker that has ended.
// notOpened is for a launch that fails: the owner did not work there then.
func (h *ExecutionHost) takeOver(ctx context.Context, launch *HostLaunch, op control.NewSession) (notOpened func() error, _ error) {
	root := h.runtime.ProjectRoot()
	records, err := WorkerAttempts(root)
	at := slices.IndexFunc(records, func(r NativeAgentRecord) bool { return r.AttemptID != "" && r.AttemptID == string(op.Worker) })
	if at < 0 {
		return nil, errors.Join(fmt.Errorf("%w: there is no such worker in this project", model.ErrNotFound), err)
	}
	worker := records[at]
	if providerspec.Canonical(worker.Provider) != providerspec.Canonical(launch.Provider) {
		return nil, fmt.Errorf("%w: this worker is another provider's", model.ErrInvalid)
	}
	// Open refuses while a worker of this task runs.
	launch.RunID, launch.TaskID = worker.RunID, worker.TaskID
	service := h.runtime.Marshal()
	if service == nil {
		return nil, model.ErrUnavailable
	}
	run, err := service.Snapshot(ctx, worker.RunID)
	if err != nil {
		return nil, err
	}
	task := slices.IndexFunc(run.Tasks, func(t marshal.Task) bool { return t.PlanTaskID == worker.TaskID })
	if task < 0 {
		return nil, fmt.Errorf("%w: the task of this worker is not in its run", model.ErrNotFound)
	}
	if !op.Anew {
		if launch.ProviderSession, err = WorkerConversation(root, worker); err != nil {
			return nil, err
		}
	}
	lane, err := h.runtime.workerLane(ctx, worker)
	if err != nil {
		return nil, err
	}
	if lane.Path == "" {
		lane = marshal.OwnerFolder{Path: worker.Worktree, BaseCommit: run.Tasks[task].BaseCommit}
		if worker.CanonicalTaskID != "" {
			lane.Path = filepath.Join(service.Worktrees, worker.CanonicalTaskID)
		} else if filepath.Dir(lane.Path) != filepath.Clean(service.Worktrees) {
			lane.Path = filepath.Join(service.Worktrees, taskArtifactID(worker.RunID, run.Tasks[task]))
		}
	}
	// The task can have a newer base by now than this folder.
	if lane.BaseCommit, err = gitMarshal(ctx, lane.Path, "merge-base", "HEAD", lane.BaseCommit); err != nil {
		return nil, fmt.Errorf("the folder of this worker cannot be read: %w", err)
	}
	launch.Folder = lane.Path
	// The next worker can get another folder. Kept before the conversation opens,
	// so that nothing written there can be forgotten.
	added, err := service.keepOwnerFolder(ctx, worker.RunID, worker.TaskID, lane)
	if err != nil {
		return nil, err
	}
	return func() error {
		if !added || service.hostSessions().running(launch.ID) {
			return nil
		}
		if err := service.forgetOwnerFolder(context.WithoutCancel(ctx), worker.RunID, worker.TaskID, lane.Path); err != nil {
			return fmt.Errorf("the worker's folder is still noted as your work, so the next worker starts with its files: %w", err)
		}
		return nil
	}, nil
}
