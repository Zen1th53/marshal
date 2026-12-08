package tui

import (
	"context"
	"encoding/json"
	"github.com/Zen1th53/marshal/internal/architectureworkspace"

	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/webboard"
)

func (w *Workspace) webArchitectureCapabilities(ctx context.Context) []webboard.SettingCapability {
	w.mu.RLock()
	st, project := w.store, w.settingsProjectLocked()
	w.mu.RUnlock()
	if st == nil {
		return nil
	}
	r, err := st.ReadArchitectureWorkspace(ctx, project)
	if err != nil {
		return nil
	}
	var out []webboard.SettingCapability
	for id, e := range r.Elements {
		if !e.Tombstone {
			out = append(out, webboard.SettingCapability{Op: "architecture/note.add", Target: webboard.Target{Kind: "architecture-element", ID: id}, Revision: r.Revision})
		}
	}
	for id := range r.Findings {
		out = append(out, webboard.SettingCapability{Op: "architecture/finding.status", Target: webboard.Target{Kind: "architecture-element", ID: id}, Revision: r.Revision})
	}
	return out
}
func (w *Workspace) webArchitectureNote(a webboard.Action) webboard.Result {
	if a.Command == nil || a.Commit == nil {
		return refused("Note authority unavailable.")
	}
	i := *a.Command
	var p webboard.SettingPayload
	if json.Unmarshal([]byte(i.Value), &p) != nil {
		return refused("Invalid note.")
	}
	return a.Commit(func() webboard.Result {
		w.mu.RLock()
		defer w.mu.RUnlock()
		if w.store == nil || w.settingsProjectLocked() != i.ProjectID || webboard.SettingsEpoch(w.webSettingsFenceLocked()) != i.ProjectEpoch {
			return refused("The project or session changed.")
		}
		if err := w.store.StartWebRequest(context.Background(), i, i.Key); err != nil {
			return refused("Note journal unavailable.")
		}
		var err error
		if i.Op == "architecture/finding.status" {
			_, err = w.store.SetArchitectureFindingStatus(context.Background(), i.ProjectID, i.Key, p.Value, p.Text, i.Revision)
		} else {
			_, err = w.store.AddArchitectureNote(context.Background(), i.ProjectID, i.RequestID, i.Key, p.Text, i.Revision)
		}
		status, text := "applied", "Architecture update saved. Refresh architecture to read it."
		if err != nil {
			status = "refused"
			text = "The anchor or workspace changed; refresh architecture."
		}
		if e := w.store.FinishWebRequest(context.Background(), i, store.WebReceipt{RequestID: i.RequestID, Status: status, Code: status, Revision: i.Revision, Result: text}); e != nil {
			return refused("Check the note receipt before retrying.")
		}
		if err != nil {
			return refused(text)
		}
		return webboard.Result{Status: "done", Text: text}
	})
}

func (w *Workspace) architectureFindingList(ctx context.Context) (string, error) {
	s, err := w.runtime.ArchitectureWorkspace(ctx)
	if err != nil {
		return "", err
	}
	return architectureworkspace.FindingList(s), nil
}
