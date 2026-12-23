package app

import (
	"cmp"
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/processgroup"
)

// Two agents never work in one folder. A worker of a task does not start while a
// conversation of the owner's own is open on that task, and such a conversation
// does not open while a worker runs there. Every start of a worker passes
// MarshalService.claimTask, and every conversation passes HostSessions.Open.
// Marshal never closes the owner's conversation to make room.

// taskFolder names the work of one task, and the folders it is done in.
type taskFolder struct {
	RunID, TaskID string
	Folders       []string
}

func (f taskFolder) empty() bool { return f.TaskID == "" && len(f.Folders) == 0 }

// meets reports whether both are about the same task, or one of them has a folder
// inside the worktree of the other. A task can get another worktree when its
// build starts anew, so the folder alone does not tell.
func (f taskFolder) meets(worker taskFolder) bool {
	if f.TaskID != "" && f.RunID == worker.RunID && f.TaskID == worker.TaskID {
		return true
	}
	return slices.ContainsFunc(f.Folders, func(folder string) bool {
		return slices.ContainsFunc(worker.Folders, func(worktree string) bool {
			rel, err := filepath.Rel(realDir(worktree), realDir(folder))
			return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
		})
	})
}

// openOnTaskLocked is the owner's conversation that is open on this work, or being
// opened: its provider, or empty. The caller holds mu.
func (s *HostSessions) openOnTaskLocked(work taskFolder) (provider string, takenOver bool) {
	if s.opening != nil && s.opening.Work.meets(work) {
		return s.opening.Provider, s.opening.Work.TaskID != ""
	}
	for _, c := range s.open {
		if c.work.empty() || !c.work.meets(work) {
			continue
		}
		c.mu.Lock()
		over := c.ended
		c.mu.Unlock()
		if !over {
			return c.provider, c.work.TaskID != ""
		}
	}
	return "", false
}

// running reports whether the conversation is open and its provider has not ended.
func (s *HostSessions) running(id string) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.open[id]
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return !c.ended
}

// beginOpening keeps workers away from the work of a conversation while it is
// opened. It refuses when a worker runs or starts there.
func (s *HostSessions) beginOpening(start HostSessionStart) (done func(), err error) {
	if start.Work.empty() {
		return func() {}, nil
	}
	s.mu.Lock()
	for _, work := range s.starting {
		if start.Work.meets(*work) {
			s.mu.Unlock()
			return nil, fmt.Errorf("%w: a worker of this task is starting; stop it first", model.ErrConflict)
		}
	}
	s.opening = &start
	s.mu.Unlock()
	done = func() {
		s.mu.Lock()
		s.opening = nil
		s.mu.Unlock()
	}
	// A record that cannot be read names no process that could be proven.
	records, _ := WorkerAttempts(s.runtime.ProjectRoot())
	for _, r := range records {
		work := taskFolder{RunID: r.RunID, TaskID: r.TaskID}
		if r.Worktree != "" {
			work.Folders = []string{r.Worktree}
		}
		if r.Supervisor.PID <= 0 || !start.Work.meets(work) {
			continue
		}
		if runs, err := processgroup.RunningReference(r.Supervisor); err != nil || runs {
			done()
			return nil, fmt.Errorf("%w: a worker of this task still runs; stop it first", model.ErrConflict)
		}
	}
	return done, nil
}

func (s *MarshalService) taskFolderOf(runID string, t marshal.Task) taskFolder {
	work := taskFolder{RunID: runID, TaskID: t.PlanTaskID}
	if s.Worktrees != "" {
		work.Folders = []string{filepath.Join(s.Worktrees, taskArtifactID(runID, t))}
	}
	if t.OwnerWork != nil {
		for _, f := range t.OwnerWork.Folders {
			work.Folders = append(work.Folders, f.Path)
		}
	}
	return work
}

func (s *MarshalService) hostSessions() *HostSessions {
	if s == nil || s.runtime == nil {
		return nil
	}
	return s.runtime.hostSessions.Load()
}

// claimTask admits the start of a worker for the task. Until release is called,
// after the worker has started or was refused, no conversation of the owner opens
// there. While one is open, the error says what the owner can do.
func (s *MarshalService) claimTask(runID string, t marshal.Task) (release func(), err error) {
	sessions := s.hostSessions()
	if sessions == nil {
		return func() {}, nil
	}
	work := s.taskFolderOf(runID, t)
	sessions.mu.Lock()
	defer sessions.mu.Unlock()
	if provider, takenOver := sessions.openOnTaskLocked(work); provider != "" {
		return nil, ownerConversationRefusal(t.PlanTaskID, provider, takenOver)
	}
	sessions.starting = append(sessions.starting, &work)
	return func() {
		sessions.mu.Lock()
		defer sessions.mu.Unlock()
		sessions.starting = slices.DeleteFunc(sessions.starting, func(w *taskFolder) bool { return w == &work })
	}, nil
}

// claimFolder is claimTask for a folder that is about to be removed.
func (s *HostSessions) claimFolder(path string) (release func(), err error) {
	if s == nil {
		return func() {}, nil
	}
	work := taskFolder{Folders: []string{path}}
	s.mu.Lock()
	defer s.mu.Unlock()
	if provider, _ := s.openOnTaskLocked(work); provider != "" {
		return nil, fmt.Errorf("%w: a conversation with %s is open in this folder", model.ErrConflict, provider)
	}
	s.starting = append(s.starting, &work)
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.starting = slices.DeleteFunc(s.starting, func(w *taskFolder) bool { return w == &work })
	}, nil
}

// OwnerConversationOn refuses when a conversation of the owner's own is open on
// one of these tasks. It says early what claimTask decides.
func (s *MarshalService) OwnerConversationOn(runID string, tasks ...marshal.Task) error {
	sessions := s.hostSessions()
	if sessions == nil {
		return nil
	}
	sessions.mu.Lock()
	defer sessions.mu.Unlock()
	for _, t := range tasks {
		if provider, takenOver := sessions.openOnTaskLocked(s.taskFolderOf(runID, t)); provider != "" {
			return ownerConversationRefusal(t.PlanTaskID, provider, takenOver)
		}
	}
	return nil
}

// OwnerConversationIn is OwnerConversationOn for every task of the run that is
// not finished. Continue starts all of them, and it sets their folders back.
func (s *MarshalService) OwnerConversationIn(runID string, run marshal.Run) error {
	if run.State == marshal.Closed {
		return nil
	}
	return s.OwnerConversationOn(runID, slices.DeleteFunc(slices.Clone(run.Tasks), func(t marshal.Task) bool {
		return t.State == marshal.Merged || t.State == marshal.Cancelled
	})...)
}

const (
	ownerConversationWords = "You have taken over "
	// The conversation was opened with the folder among its own (--add-dir).
	ownerFolderWords = "Your conversation may write in the folder of "
)

// OwnerConversationSentence is the refusal of claimTask in the text of an error,
// which can have come from another process, or empty.
func OwnerConversationSentence(text string) string {
	at := max(strings.Index(text, ownerConversationWords), strings.Index(text, ownerFolderWords))
	if at < 0 || !strings.Contains(text[at:], "finish or close your conversation") {
		return ""
	}
	text, _, _ = strings.Cut(text[at:], "\n")
	return strings.TrimSuffix(text, ".") + "."
}

func ownerConversationRefusal(task, provider string, takenOver bool) error {
	words := ownerFolderWords
	if takenOver {
		words = ownerConversationWords
	}
	name := provider
	if spec, ok := providerspec.Lookup(provider); ok {
		name = cmp.Or(spec.Name, name)
	}
	return &DispatchAdmissionError{Admission: DispatchAdmission{Code: AdmissionOwnerConversation, TaskID: safeAdmissionTaskID(task), Reason: fmt.Sprintf(
		words+"%s: finish or close your conversation with %s first. /%s shows it, and /end in it closes it", task, name, provider)}}
}

func init() {
	registerSessionOperation(func(ctx context.Context, h *ExecutionHost, c control.SessionCommand, _ control.EndSession) (control.SessionReply, error) {
		return control.SessionReply{}, hostSessionError(h.endConversation(ctx, c.Session))
	})
}

// endSettles is how long the end of a conversation waits for one that is only busy
// for a moment.
const endSettles = time.Second

// endConversation closes a conversation of the owner's own, on his word only. Its
// history stays in the list, and a task he had taken over is Marshal's again.
func (h *ExecutionHost) endConversation(ctx context.Context, id string) error {
	sessions, err := h.conversations(ctx)
	if err != nil {
		return err
	}
	switch c, ok := sessions.conversation(id); {
	case !ok:
		return fmt.Errorf("%w: there is no such conversation", model.ErrNotFound)
	case c.Role != HostRoleSession:
		return fmt.Errorf("%w: only a conversation of your own is closed this way", model.ErrInvalid)
	}
	session, err := sessions.Session(id)
	if err != nil {
		return nil // it is closed already
	}
	// The look at an empty queue counts as busy for a moment. A message that is
	// really under way stays so.
	for until := time.Now().Add(endSettles); session.busy() && time.Now().Before(until); {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
	if session.busy() {
		return fmt.Errorf("%w: the agent still works on a message; wait for its answer or stop it first", model.ErrConflict)
	}
	return sessions.CloseSession(id)
}
