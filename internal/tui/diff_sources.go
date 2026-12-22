package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// The diff view and the Web Board show the same sources: a task's result, the
// working tree, the branch, a recent commit, and what the newest reply of the
// chat changed when its engine tells that.

const (
	diffSourceTurn = "turn"
	diffSourceTask = "task:" // followed by the task's ID

	noChangesNote = "No changes."
	cutDiffNote   = "The diff is long; only its beginning is shown."
)

func (w *Workspace) webDiffSources() webboard.DiffSources {
	return webboard.DiffSources{
		List: func(ctx context.Context) ([]webboard.DiffChoice, error) {
			list, err := app.ListDiffSources(ctx, w.workDir)
			out := make([]webboard.DiffChoice, 0, len(list))
			for _, s := range list {
				out = append(out, webboard.DiffChoice{ID: s.ID, Label: w.webSecret(s.Label)})
			}
			return out, err
		},
		Read: func(ctx context.Context, id string) (webboard.DiffPart, error) {
			d, err := app.ReadDiffSource(ctx, w.workDir, id)
			if errors.Is(err, app.ErrDiffSourceGone) {
				return webboard.DiffPart{}, model.ErrNotFound
			}
			if err != nil {
				return webboard.DiffPart{}, err
			}
			part := webboard.DiffPart{Text: w.webSecret(d.Text)}
			switch {
			case d.Cut:
				part.Note = cutDiffNote
			case d.Text == "":
				part.Note = noChangesNote
			}
			return part, nil
		},
	}
}

// diffTurn is what the newest reply of the shown chat changed.
func (w *Workspace) diffTurn(ctx context.Context) (string, bool) {
	src, ok := w.webThreadSource()
	if !ok || src.Conversation == "" {
		return "", false
	}
	out, err := w.toolOutput(ctx, src.Conversation, 0)
	return string(out.Text), err == nil
}

// diffChoices are the sources the diff view goes through, first being the one
// it was opened with when that is a task.
func (w *Workspace) diffChoices(ctx context.Context, first string) []app.DiffSource {
	var out []app.DiffSource
	if task, ok := strings.CutPrefix(first, diffSourceTask); ok {
		out = append(out, app.DiffSource{ID: first, Label: "Task " + task})
	}
	list, _ := app.ListDiffSources(ctx, w.workDir)
	at := slices.IndexFunc(list, func(s app.DiffSource) bool { return s.ID != app.DiffSourceTree && s.ID != app.DiffSourceBranch })
	if at < 0 {
		at = len(list)
	}
	if _, ok := w.diffTurn(ctx); ok {
		list = slices.Insert(list, at, app.DiffSource{ID: diffSourceTurn, Label: "Last turn"})
	}
	return append(out, list...)
}

// diffTask is the task called id in the run on screen, or else in the newest
// earlier Manual run that has one.
func (w *Workspace) diffTask(ctx context.Context, id string) (*app.MarshalService, string, marshal.Task, bool) {
	service, runID, run := w.webDetailRun(ctx)
	if service == nil {
		return nil, "", marshal.Task{}, false
	}
	t, ok := runTask(run, id)
	if history := w.manualRunHistory.Load(); !ok && history != nil {
		for _, saved := range *history {
			if t, ok = runTask(saved.panel.run, id); ok {
				runID = saved.panel.RunID
				break
			}
		}
	}
	return service, runID, t, ok
}

// diffSourceNamed finds what the owner typed after /diff: a source, a task of
// the run, or the beginning of a recent commit.
func (w *Workspace) diffSourceNamed(ctx context.Context, name string) (string, error) {
	switch name {
	case app.DiffSourceTree, app.DiffSourceBranch, diffSourceTurn:
		return name, nil
	}
	if _, _, _, ok := w.diffTask(ctx, name); ok {
		return diffSourceTask + name, nil
	}
	if len(name) >= 4 {
		list, err := app.ListDiffSources(ctx, w.workDir)
		if err != nil {
			return "", err
		}
		for _, s := range list {
			if strings.HasPrefix(s.ID, strings.ToLower(name)) {
				return s.ID, nil
			}
		}
	}
	return "", fmt.Errorf("%q is no task of this run and none of the last commits", name)
}

// diffSourceView reads one source into a view of its own.
func (w *Workspace) diffSourceView(ctx context.Context, s app.DiffSource) (*DiffViewer, error) {
	v := NewDiffViewer(w.theme, w.workDir)
	v.source = s.ID
	if s.ID == app.DiffSourceTree {
		return v, v.Open()
	}
	text, cut := "", false
	switch task, isTask := strings.CutPrefix(s.ID, diffSourceTask); {
	case isTask:
		if service, runID, t, known := w.diffTask(ctx, task); known {
			if h, _, ok := latestAttempt(ctx, service, runID, t); ok {
				text = h.Diff
			}
		}
		if text == "" {
			return nil, fmt.Errorf("task %s has no diff to show yet", task)
		}
	case s.ID == diffSourceTurn:
		var ok bool
		if text, ok = w.diffTurn(ctx); !ok {
			return nil, errors.New("the chat did not report what its last turn changed")
		}
	default:
		d, err := app.ReadDiffSource(ctx, w.workDir, s.ID)
		if errors.Is(err, app.ErrDiffSourceGone) {
			return nil, errors.New("there is no other branch to compare with")
		}
		if err != nil {
			return nil, err
		}
		text, cut = d.Text, d.Cut
	}
	title := cleanBoard(w.webSecret(s.Label))
	if cut {
		title += " [cut]"
	}
	v.OpenRaw(title, w.webSecret(text))
	return v, nil
}

// openDiffSource opens the diff view on source id, which the owner called name.
func (w *Workspace) openDiffSource(ctx context.Context, id, name string) error {
	list := w.diffChoices(ctx, id)
	s := app.DiffSource{ID: id, Label: name}
	if i := slices.IndexFunc(list, func(x app.DiffSource) bool { return x.ID == id }); i >= 0 {
		s = list[i]
	}
	v, err := w.diffSourceView(ctx, s)
	if err != nil {
		return err
	}
	v.choices = list
	w.postUI(ctx, func() { w.diffViewer = v })
	return nil
}

// switchDiffSource is s and S in the diff view: the next source and the one
// before. It reads off the UI, and a view that was closed or switched
// meanwhile stays as it is.
func (w *Workspace) switchDiffSource(ctx context.Context, ev KeyEvent) bool {
	from := w.diffViewer
	if ev.Type != KeyRune || ev.Rune != 's' && ev.Rune != 'S' || from.switching {
		return false
	}
	step := 1
	if ev.Rune == 'S' {
		step = -1
	}
	from.switching = true
	w.startBackground(ctx, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		list, at := from.choices, 0
		if list == nil {
			list = w.diffChoices(ctx, "")
		}
		if i := slices.IndexFunc(list, func(s app.DiffSource) bool { return s.ID == from.source }); i > 0 {
			at = i
		}
		// A source that cannot be read now is passed over.
		var next *DiffViewer
		for n := 1; n < len(list) && next == nil; n++ {
			if v, err := w.diffSourceView(ctx, list[((at+n*step)%len(list)+len(list))%len(list)]); err == nil {
				next = v
			}
		}
		w.postUI(ctx, func() {
			from.switching = false
			if next == nil || w.diffViewer != from || !from.IsOpen() {
				return
			}
			next.choices, next.knownSecrets = list, from.knownSecrets
			w.diffViewer = next
			w.requestRepaint()
		})
	})
	return true
}

// taskFigures is what the attempt of h took and changed; the parts that nobody
// reported stay unknown.
func (w *Workspace) taskFigures(ctx context.Context, h marshal.HandIn, runID, taskID string) (f vm.TaskFigures) {
	usage := app.MarshalTaskUsage(h, runID, taskID)
	if usage.DurationMs > 0 {
		f.DurationMs = &usage.DurationMs
	}
	if usage.Reported {
		f.OutputTokens, f.ModelMs = usage.CompletionTokens, usage.ModelMs
	}
	if w.workDir != "" && h.ResultCommit != "" {
		if n, ok := app.CountChangedLines(ctx, w.workDir, h.BaseCommit, h.ResultCommit); ok {
			f.Files, f.Added, f.Removed = &n.Files, &n.Added, &n.Removed
		}
	}
	return f
}
