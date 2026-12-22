package app

import (
	"encoding/json"
	"fmt"
	"github.com/Zen1th53/marshal/internal/processgroup"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/tmux"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type NativeLaunchOrigin string

const (
	NativeLaunchOperator  NativeLaunchOrigin = "operator"
	NativeLaunchAutomated NativeLaunchOrigin = "automated"
)

func (origin NativeLaunchOrigin) ReadOnly(isChat bool) bool {
	return !isChat && origin != NativeLaunchOperator
}

type NativeAgentRecord struct {
	Namespace       string                 `json:"state_namespace,omitempty"`
	LaunchOrigin    NativeLaunchOrigin     `json:"launch_origin,omitempty"`
	ExecutionRunID  string                 `json:"execution_run_id"`
	CanonicalTaskID string                 `json:"canonical_task_id"`
	RunID           string                 `json:"run_id"`
	Project         string                 `json:"project"`
	Session         string                 `json:"session"`
	ID              string                 `json:"id"`
	Role            string                 `json:"role"`
	TaskID          string                 `json:"task_id"`
	Provider        string                 `json:"provider"`
	Label           string                 `json:"label"`
	Window          string                 `json:"window"`
	Pane            string                 `json:"pane"`
	PanePID         int                    `json:"pane_pid,omitempty"`
	Supervisor      processgroup.Reference `json:"supervisor"`
	Outcome         string                 `json:"outcome,omitempty"`
	// AttemptID names one launch of a task's worker, with or without a
	// window. Records of earlier versions have none.
	AttemptID string    `json:"attempt_id,omitempty"`
	StartedAt time.Time `json:"started_at,omitzero"`
	// CodexRule names the rules file Marshal keeps in the project for this
	// Codex session, so a Marshal that takes the session over removes it.
	CodexRule string `json:"codex_rule,omitempty"`
}

func NativeAgentRecordPath(root, pane string) string {
	return filepath.Join(root, statepath.DirName, "tmux-panes", strings.ReplaceAll(pane, "%", "pane-")+".json")
}
func LoadNativeAgentRecord(root, pane string) (NativeAgentRecord, error) {
	var record NativeAgentRecord
	if err := statepath.CheckPath(root, NativeAgentRecordPath(root, pane)); err != nil {
		return record, err
	}
	data, err := os.ReadFile(NativeAgentRecordPath(root, pane))
	if err != nil {
		return record, err
	}
	err = json.Unmarshal(data, &record)
	if err == nil && (record.Pane != pane || !tmux.SessionBelongs(record.Session, root) || (record.Namespace != statepath.DirName && (statepath.PublicEngine || record.Namespace != ""))) {
		err = fmt.Errorf("pane identity mismatch")
	}
	return record, err
}

func SaveNativeAgentRecord(root, session string, record NativeAgentRecord) error {
	if err := statepath.CheckPath(root, NativeAgentRecordPath(root, record.Pane)); err != nil {
		return err
	}
	if !tmux.SessionBelongs(session, root) {
		return fmt.Errorf("agent session belongs to a different namespace")
	}
	if record.Pane == "" {
		return nil
	}
	record.Namespace = statepath.DirName
	data, err := json.Marshal(record)
	if err != nil {
		return err
	}
	return writeNativeRecord(NativeAgentRecordPath(root, record.Pane), data)
}

// writeNativeRecord replaces the private file at path in one step.
func writeNativeRecord(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".record-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(data)
	if err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(file.Name(), path)
}
func NativeAgentOutcomePath(root, id string) string {
	return filepath.Join(root, statepath.DirName, "tmux-outcomes", id+".json")
}
func NativeAgentCompletion(root, id string) func(int) error {
	return func(code int) error {
		path := NativeAgentOutcomePath(root, id)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return err
		}
		f, err := os.CreateTemp(filepath.Dir(path), ".outcome-")
		if err != nil {
			return err
		}
		defer os.Remove(f.Name())
		data, _ := json.Marshal(code)
		_, err = f.Write(data)
		if err == nil {
			err = f.Sync()
		}
		closeErr := f.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
		return os.Rename(f.Name(), path)
	}
}

func ResetNativeAgentOutcome(root, id string) error {
	if id == "" || strings.ContainsAny(id, "/\\") {
		return fmt.Errorf("invalid outcome identity")
	}
	err := os.Remove(NativeAgentOutcomePath(root, id))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func NativeAgentHostedBy(record NativeAgentRecord, pane tmux.PaneInfo, centreWindow, centrePane string) bool {
	if record.PanePID > 0 {
		return record.PanePID == pane.PID
	}
	if record.Window != "" && record.Window == pane.WindowName {
		return true
	}
	return centreWindow != "" && pane.WindowID == centreWindow && pane.PaneID != centrePane
}
