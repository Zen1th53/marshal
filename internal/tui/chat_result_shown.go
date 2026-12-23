package tui

import (
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// chatResultFacts is what a result line shown in the conversation is about. The
// line stays in the transcript; under the card it is repeated only while the
// run still is as the line says.
type chatResultFacts struct {
	Text    string            `json:",omitempty"`
	Run     string            `json:",omitempty"`
	Task    string            `json:",omitempty"`
	State   marshal.TaskState `json:",omitempty"`
	Commit  string            `json:",omitempty"`
	Check   string            `json:",omitempty"`
	Attempt int               `json:",omitempty"`
	Built   bool              `json:",omitempty"`
	Failed  bool              `json:",omitempty"`
	Refused bool              `json:",omitempty"`
}

// chatResultFactsKept is how many lines are remembered; only the newest can
// stand under the card.
const chatResultFactsKept = 24

// reachesBranchLater is how the line of a merge ends while other tasks are open.
const reachesBranchLater = "it reaches your branch when the run's last task is merged."

func (line chatResultLine) facts() *chatResultFacts {
	return &chatResultFacts{Text: line.text, Run: line.run, Task: line.task, State: line.state, Commit: line.commit,
		Check: line.check, Attempt: line.attempt, Built: line.built, Failed: line.failed, Refused: line.refused}
}

// rememberChatResult keeps what a shown line is about.
func (w *Workspace) rememberChatResult(f *chatResultFacts) {
	if f == nil {
		return
	}
	s := &w.chatResults
	s.mu.Lock()
	defer s.mu.Unlock()
	s.facts = append(s.facts, *f)
	if extra := len(s.facts) - chatResultFactsKept; extra > 0 {
		s.facts = s.facts[extra:]
	}
}

// chatResultOver reports a result line that is no longer true of its run: the
// task was rebuilt, merged or dropped since, or its check ended another way.
// Any other note is never over.
func (w *Workspace) chatResultOver(text string) bool {
	s := &w.chatResults
	s.mu.Lock()
	var f chatResultFacts
	for i := len(s.facts) - 1; i >= 0 && f.Text == ""; i-- {
		if s.facts[i].Text == text {
			f = s.facts[i]
		}
	}
	s.mu.Unlock()
	if f.Text == "" {
		return false
	}
	p := w.marshalPanel()
	if p == nil || p.RunID != f.Run {
		// What was merged stays merged; a next step belongs to its run.
		return f.State != marshal.Merged || strings.HasSuffix(text, reachesBranchLater)
	}
	if f.State == marshal.Merged && strings.HasSuffix(text, reachesBranchLater) &&
		!slices.ContainsFunc(p.run.Tasks, func(t marshal.Task) bool { return t.State != marshal.Merged && t.State != marshal.Cancelled }) {
		return true // nothing is left to merge
	}
	line := chatResultLine{run: f.Run, task: f.Task, state: f.State, commit: f.Commit, attempt: f.Attempt, built: f.Built, failed: f.Failed, refused: f.Refused}
	if line.obsolete(p.run) {
		return true
	}
	i := manualTaskIndex(p.run, f.Task)
	return f.State == marshal.HandedIn && !f.Failed && !f.Refused && p.run.Tasks[i].CheckLine() != f.Check
}
