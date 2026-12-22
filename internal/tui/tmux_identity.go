package tui

import (
	"context"
	"fmt"
	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/statepath"
	"os"
	"path/filepath"
	"strings"

	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/tmux"
)

type agentRecord = app.NativeAgentRecord

func agentRecordPath(root, pane string) string { return app.NativeAgentRecordPath(root, pane) }
func loadAgentRecord(root, pane string) (agentRecord, error) {
	return app.LoadNativeAgentRecord(root, pane)
}

// tmux reuses pane IDs after its server restarts, so a pane ID alone does
// not identify the pane a record was written for. The pane's process pins it;
// records written before that was stored fall back to the hosting window.
func (w *Workspace) agentRecordHostedBy(record agentRecord, p tmux.PaneInfo) bool {
	return app.NativeAgentHostedBy(record, p, w.tmuxMarshalWinID, w.tmuxMarshalPaneID)
}

func saveAgentRecord(root, session string, a *activeTmuxAgent) error {
	record := agentRecord{Namespace: statepath.DirName, LaunchOrigin: a.launchOrigin, ExecutionRunID: a.executionRunID, CanonicalTaskID: a.canonicalTaskID, RunID: a.runID, Project: tmux.ProjectHash(root), Session: session, ID: a.id, Role: a.role, TaskID: a.taskID, Provider: a.provider, Label: a.label, Window: a.window, Pane: a.paneID, PanePID: a.pid, Supervisor: a.supervisor, Outcome: a.state}
	if a.briefingDir != nil && a.briefingDir.codexRule != "" {
		record.CodexRule = filepath.Base(a.briefingDir.codexRule)
	}
	return app.SaveNativeAgentRecord(root, session, record)
}
func (w *Workspace) stopAgent(a *activeTmuxAgent) error {
	w.tmuxMu.Lock()
	a = copyAgentLocked(a)
	w.tmuxMu.Unlock()
	if a.hostOwned && w.executionHost != nil {
		_, err := w.executionHost.NativeTransport().StopTask(context.Background(), a.id)
		return err
	}
	if a.role == "marshal-chat" {
		return fmt.Errorf("Marshal chat cannot be stopped as a worker")
	}
	if a.driver != nil && a.handle != nil {
		return a.driver.Cancel(a.handle)
	}
	return driver.StopRecovered(a.supervisor)
}
func (w *Workspace) retainAndCloseAgent(ctx context.Context, a *activeTmuxAgent, root, outcome string) error {
	if a.hostOwned && w.executionHost != nil {
		return nil
	}
	w.revokeProposalMCP(a)
	a.cleanupMu.Lock()
	if a.cleaned {
		a.cleanupMu.Unlock()
		return nil
	}
	if a.cleaning {
		a.cleanupMu.Unlock()
		return fmt.Errorf("cleanup for %s is already in flight", a.id)
	}
	a.cleaning = true
	a.cleanupMu.Unlock()
	defer func() { a.cleanupMu.Lock(); defer a.cleanupMu.Unlock(); a.cleaning = false }()
	w.tmuxMu.Lock()
	pane, id := a.paneID, a.id
	runID := a.runID
	if runID == "" {
		runID = a.executionRunID
	}
	launchID := a.mcpLaunchID
	if launchID == "" {
		launchID = a.paneID
	}
	actor := a.provider
	w.tmuxMu.Unlock()
	if strings.TrimSpace(pane) == "" {
		return fmt.Errorf("agent %s has no pane target", id)
	}
	evidence, err := tmux.CapturePaneJoined(ctx, pane)
	missing := false
	if err != nil {
		// A failed capture alone is not proof of death. Only a successful
		// inventory can retire an absent immutable pane without new evidence.
		panes, listErr := tmux.ListPanes(ctx, w.tmuxSession)
		if listErr != nil {
			return fmt.Errorf("capture evidence for %s: %w", id, err)
		}
		missing = true
		for _, p := range panes {
			if p.PaneID == pane {
				missing = false
				break
			}
		}
		if !missing {
			return fmt.Errorf("capture evidence for %s: %w", id, err)
		}
	} else {
		// A governed result view replaces the raw pane transcript. Keep its full
		// relay output in the canonical retained evidence as well as the relay file.
		relayPath := filepath.Join(root, statepath.DirName, "evidence", id+"-relay-latest.txt")
		if err := statepath.CheckPath(root, relayPath); err != nil {
			return fmt.Errorf("relay evidence path for %s: %w", id, err)
		}
		raw, readErr := os.ReadFile(relayPath)
		if readErr == nil {
			evidence += "\nFull relay output:\n" + string(raw)
		} else if !os.IsNotExist(readErr) {
			return fmt.Errorf("read relay evidence for %s: %w", id, readErr)
		}
		if _, err = writeRuntimeEvidence(root, id, evidence, runtimeEvidenceMeta{
			RunID:    runID,
			LaunchID: launchID,
			Event:    "agent-retain:" + outcome,
			Source:   "tmux-identity",
			Actor:    actor,
		}); err != nil {
			return fmt.Errorf("retain evidence for %s: %w", id, err)
		}
	}
	w.tmuxMu.Lock()
	a.state = outcome
	snapshot, session := copyAgentLocked(a), w.tmuxSession
	w.tmuxMu.Unlock()
	err = saveAgentRecord(root, session, snapshot)
	if err != nil {
		return fmt.Errorf("record stop/completion for %s: %w", id, err)
	}
	// Route ended provider shortcuts through the centre's normal launcher.
	// The same project table is used by the centre, chat and native panes.
	if key := providerFKey(a.provider); key != "" && id == a.provider {
		w.tmuxMu.Lock()
		target := w.marshalTarget()
		w.tmuxMu.Unlock()
		if err = tmux.BindWindowKey(ctx, target, statepath.Name+"-keys-"+tmux.ProjectHash(root), key, "send-keys", "-t", target, key); err != nil {
			return fmt.Errorf("reset provider shortcut for %s: %w", id, err)
		}
	}
	if !missing {
		if err = tmux.KillPane(ctx, pane); err != nil {
			return err
		}
	}
	a.cleanupMu.Lock()
	a.cleaned = true
	a.cleanupMu.Unlock()
	w.tmuxMu.Lock()
	if w.tmuxActiveWins[id] == a {
		delete(w.tmuxActiveWins, id)
	}
	cancel := a.cancel
	w.tmuxMu.Unlock()
	cleanupMarshalMCP(a.briefingDir)
	if missing && cancel != nil {
		cancel()
	}
	if missing {
		w.RecordActivity(fmt.Sprintf("%s pane closed externally; earlier evidence retained.", id))
	}
	return nil
}

// The relay exit status is not the worker result. Keep the driver result durable
// so a replacement workspace can finish observing a hosted worker.
func agentOutcomePath(root, id string) string         { return app.NativeAgentOutcomePath(root, id) }
func agentCompletion(root, id string) func(int) error { return app.NativeAgentCompletion(root, id) }
func resetAgentOutcome(root, id string) error         { return app.ResetNativeAgentOutcome(root, id) }
