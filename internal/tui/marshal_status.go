package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/model"
)

func (w *Workspace) marshalStatus(ctx context.Context) (string, error) {
	panel := w.marshalPanel()
	if w.runtime != nil && (panel == nil || !w.runtime.IsLifecycleOwner()) {
		service := w.runtime.Marshal()
		if service != nil {
			id, record, err := service.Store.LatestMarshalRun(ctx, service.ProjectID)
			if err != nil && !errors.Is(err, model.ErrNotFound) {
				return "", err
			}
			if err == nil {
				provider := ""
				if panel != nil && panel.RunID == id {
					provider = panel.Provider
				}
				panel = newMarshalPanel(id, provider, record.Value, "stored Marshal run")
				report, err := service.CompletionReport(ctx, id)
				if err != nil {
					return "", err
				}
				panel.Report = &report
				// The Board on screen keeps its workers.
				w.showHostRun(ctx, panel)
			} else {
				panel = nil
				w.setMarshalPanel(nil)
			}
		}
	}
	var notice string
	if panel != nil && w.runtime != nil {
		notice = app.ManualDeliveryNotice(ctx, w.store, w.runtime.ProjectID(), panel.RunID, panel.run)
	}
	status := marshalStatusTextWithDelivery(panel, notice)
	project := w.projectID
	if w.runtime != nil {
		project = w.runtime.ProjectID()
	}
	w.readManualRunHistory(ctx, project)
	if runs := w.manualRunHistory.Load(); runs != nil {
		var history strings.Builder
		for _, saved := range *runs {
			p := saved.panel
			if panel != nil && panel.RunID == p.RunID {
				continue
			}
			counts := countTasks(p.Board.Tasks)
			fmt.Fprintf(&history, "\n%s (%s): %d of %d merged", p.RunID, p.State, counts.merged, counts.total)
			for _, task := range p.Board.Tasks {
				fmt.Fprintf(&history, "\n  %s/%s · %s · %s", p.RunID, task.ID, task.Title, task.State)
			}
		}
		if history.Len() != 0 {
			status += "\n\nOther Manual runs" + history.String()
		}
	}
	return status, nil
}
