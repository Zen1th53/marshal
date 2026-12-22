package tui

import (
	"context"
	"fmt"
	"strings"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/redaction"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// webWorkerOutput is what openWorker shows, for the Web Board. Every page has
// its own place in the output.
func (w *Workspace) webWorkerOutput() webboard.WorkerOutputSource {
	return webboard.WorkerOutputSource{Newest: w.webNewestWorker, Read: w.webReadWorker}
}

// webNewestWorker finds the last worker of a task as the page names it: a task
// of an earlier run carries the run's ID in front.
func (w *Workspace) webNewestWorker(ctx context.Context, task string) (worker, attempt string, err error) {
	runID, id, earlier := strings.Cut(task, "/")
	if !earlier {
		id = task
		if _, runID, _ = w.webDetailRun(ctx); runID == "" {
			runID = w.currentRunID()
		}
	}
	record, ok := app.NewestWorkerAttempt(w.providerRoot(), runID, id)
	if !ok {
		return "", "", fmt.Errorf("%w: no worker of this task", model.ErrNotFound)
	}
	return record.ID, record.AttemptID, nil
}

func (w *Workspace) webReadWorker(ctx context.Context, worker, attempt string, after uint64) (webboard.WorkerOutputPart, error) {
	page, err := w.readWorker(ctx, control.ReadWorkerOutput{Worker: control.Ref(worker), Attempt: control.Ref(attempt), After: after})
	if err != nil {
		return webboard.WorkerOutputPart{}, err
	}
	part := webboard.WorkerOutputPart{Skipped: page.Skipped, Next: page.Next, Ended: page.Ended, ExitCode: page.ExitCode}
	secrets := w.GetUIState().KnownSecrets
	for _, line := range page.Lines {
		read := workerLine(string(line))
		if len(read) == 0 {
			continue
		}
		entry := webboard.WorkerEntry{Result: strings.Contains(string(line), `"type":"result"`)}
		for _, text := range read {
			text = RedactContent(redaction.StripDiagnosticControls(StripANSI(text)), secrets)
			if r := []rune(text); len(r) > workerTranscriptWide {
				text = string(r[:workerTranscriptWide]) + " …"
			}
			entry.Lines = append(entry.Lines, text)
		}
		part.Entries = append(part.Entries, entry)
	}
	return part, nil
}
