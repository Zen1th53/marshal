package app

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/model"
)

// recordArchitectureCommit binds a commit (HEAD of dir when commit is empty)
// to the project's accepted architecture, for the given event: accepted,
// merged or delivered. It is a record, never a gate: a failure changes
// nothing about the run. A failure is not dropped either: it is kept as an
// ARCHITECTURE_BINDING_NOT_RECORDED project event and returned, so the
// caller can name it in its own record.
func (r *Runtime) recordArchitectureCommit(ctx context.Context, dir, commit, event, task string) error {
	if r == nil || r.store == nil || dir == "" {
		return nil
	}
	err := r.recordArchitectureCommitEdition(ctx, dir, commit, event, task)
	if err == nil {
		return nil
	}
	err = fmt.Errorf("architecture binding for %s commit %s not recorded: %w", event, commit, err)
	now := time.Now().UTC()
	data := map[string]any{"event": event, "commit": commit, "error": err.Error()}
	if task != "" {
		data["task"] = task
	}
	_ = r.store.AppendEvent(context.WithoutCancel(ctx), nil, model.Event{ID: fmt.Sprintf("architecture-binding-not-recorded-%d", now.UnixNano()), Type: "ARCHITECTURE_BINDING_NOT_RECORDED", ProjectID: r.ProjectID(), Timestamp: now, Data: data})
	return err
}

func (s *MarshalService) recordArchitectureCommit(ctx context.Context, dir, commit, event, task string) error {
	if s == nil {
		return nil
	}
	return s.runtime.recordArchitectureCommit(ctx, dir, commit, event, task)
}

// commitArgument is the shape of a commit a caller may name: an id, branch,
// tag or HEAD expression, never an option or a range.
var commitArgument = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z._/~^@{}-]{0,199}$`)

// ValidCommitArgument reports whether commit may be passed to Git as a
// commit to read: an id, branch, tag or HEAD expression, not an option or a
// range. Callers check it before opening anything.
func ValidCommitArgument(commit string) bool {
	return commitArgument.MatchString(commit) && !strings.Contains(commit, "..")
}
