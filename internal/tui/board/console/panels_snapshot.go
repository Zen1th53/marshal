package console

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/redaction"
)

// PanelSnapshot borrows the current Board. History contains earlier measured
// System readings, oldest first, excluding the current one. Do not record
// repaints as samples. EventFields is optional: Board activity has no branch,
// task or producer ID. Never attribute the current checkout to an old event.
type PanelSnapshot struct {
	Board        vm.Board
	History      []vm.System
	KnownSecrets []string
	EventFields  func(vm.Event) PanelFields
}

type PanelFields struct {
	ID, Source, Task, Branch, Level string
}

func (s PanelSnapshot) text(raw string) string {
	// RedactBoardLinks retains the address. Omit the entire field instead.
	joined := compactStatusText(raw)
	compact := strings.ToLower(joined)
	if strings.Contains(compact, "://") || strings.Contains(compact, "?token=") ||
		strings.Contains(compact, "?t=") || strings.Contains(compact, "#architecture/r=") ||
		redaction.RedactBoardLinks(raw) != raw {
		return redaction.Marker
	}
	for _, secret := range s.KnownSecrets {
		if secret != "" && strings.Contains(joined, secret) {
			return redaction.Marker
		}
	}
	return statusText(redaction.RedactContent(raw, s.KnownSecrets))
}

type panelTask struct {
	id, lane, name, worker string
	timing                 []string
	detail                 []string // what an open run says
}

type panelStage struct {
	name        string
	done, doing bool
}

// panelLimit is one provider account: its windows, or why it takes no work.
type panelLimit struct {
	name, why string
	current   bool
	rows      []panelWindow
}

type panelWindow struct {
	name, resets string
	left         int // percent, -1 unknown
}

// A lane carries the task ID followed by its title, with a review prefix
// for reviewers. Match the whole ID so T1 never picks up T10's clock.
func (s PanelSnapshot) taskTiming(id string) []string {
	var rows []string
	for _, l := range s.Board.Lanes.Items {
		task := l.Task
		if l.Reviewing {
			task = strings.TrimPrefix(task, "review ")
		}
		if id == "" || task != id && !strings.HasPrefix(task, id+" ") {
			continue
		}
		var times []string
		if l.Elapsed >= time.Second && l.Signal.State != vm.SignalExited {
			times = append(times, l.Elapsed.Truncate(time.Second).String())
		}
		if !l.Signal.At.IsZero() && l.LastSignal >= 0 && !l.Signal.At.After(s.Board.Now) {
			times = append(times, "last signal "+l.LastSignal.Truncate(time.Second).String()+" ago")
		}
		if len(times) > 0 {
			if l.Name != "" {
				times = append([]string{s.text(l.Name)}, times...)
			}
			rows = append(rows, strings.Join(times, " · "))
		}
		for _, words := range l.LaneActivity.Words(s.Board.Now) {
			rows = append(rows, s.text(words))
		}
	}
	return rows
}

type panelSample struct{ cpu, mem, temp, disk int }

// Sync refreshes just the open panel. Call after opening or switching panels
// and for each new snapshot. Host availability requires a collected System
// with -1 for unknown readings, as supplied by the Board collector.
func (p *Panels) Sync(c PanelControls, s PanelSnapshot) {
	if !p.Open() {
		return
	}
	if !p.available(c) {
		p.Close()
		return
	}
	switch p.active {
	case showLogs:
		p.logs.refresh(s)
	case showRuns:
		p.syncRuns(s)
	case showLimits:
		p.syncLimits(s)
		p.syncHost(s)
	case showTasks:
		p.auto, p.goal, p.stages = !c.Advanced && s.Board.Top.WorkMode == "auto", s.text(s.Board.Plan.Goal), nil
		if p.auto {
			for _, st := range s.Board.Plan.Stages {
				p.stages = append(p.stages, panelStage{s.text(st.Name), st.State == "done", st.State == "current"})
			}
		}
		selected := ""
		if len(p.tasks) > 0 {
			selected = p.tasks[p.task].id
		}
		lanes := []string{"waiting", "building", "review", "merged"}
		groups := map[string][]panelTask{}
		for _, t := range s.Board.Tasks {
			lane := s.text(t.State)
			if lane == "" {
				lane = "unknown"
			}
			if !slices.Contains(lanes, lane) {
				lanes = append(lanes, lane)
			}
			groups[lane] = append(groups[lane], panelTask{
				id: t.ID, lane: lane, name: s.text(t.ID + " " + t.Title), worker: s.text(t.WriterWords()), timing: s.taskTiming(t.ID),
			})
		}
		p.tasks = nil
		p.task = 0
		for _, lane := range lanes {
			for _, t := range groups[lane] {
				if selected != "" && t.id == selected {
					p.task = len(p.tasks)
				}
				p.tasks = append(p.tasks, t)
			}
		}
	case showHost:
		p.syncHost(s)
	}
}

func (p *Panels) syncHost(s PanelSnapshot) {
	p.host = nil
	appendSystem := func(h vm.System) {
		p.host = append(p.host, panelSample{h.CPUPct, h.MemPct, h.TempC, h.DiskPct})
	}
	for _, h := range s.History[max(0, len(s.History)-39):] {
		appendSystem(h)
	}
	appendSystem(s.Board.System)
	p.notice = s.text(s.Board.System.Notice)
}

// syncRuns lists the tasks of this run, then those of earlier runs.
func (p *Panels) syncRuns(s PanelSnapshot) {
	selected := ""
	if p.task < len(p.tasks) {
		selected = p.tasks[p.task].id
	}
	p.auto = s.Board.Top.WorkMode == "auto"
	p.tasks, p.task = nil, 0
	add := func(run string, t vm.Task) {
		row := panelTask{id: run + "/" + t.ID, lane: s.text(t.State), name: s.text(t.ID + " " + t.Title), worker: s.text(t.Writer)}
		if row.lane == "" {
			row.lane = "unknown"
		}
		if t.Note != "" {
			row.detail = append(row.detail, s.text(t.Note))
		}
		if t.Waiting != nil && t.Waiting.Label != "" && t.Waiting.Label != t.Note {
			row.detail = append(row.detail, s.text(t.Waiting.Label))
		}
		if words := t.WriterWords(); words != "" {
			row.detail = append(row.detail, s.text("built with "+words))
		}
		if t.Reviewer != "" {
			row.detail = append(row.detail, s.text("reviewed by "+t.Reviewer))
		}
		if run == "" {
			row.detail = append(row.detail, s.taskTiming(t.ID)...)
		}
		if selected == row.id {
			p.task = len(p.tasks)
		}
		p.tasks = append(p.tasks, row)
	}
	for _, t := range s.Board.Tasks {
		add("", t)
	}
	for _, run := range s.Board.EarlierRuns {
		for _, t := range run.Tasks {
			add(run.ID, t)
		}
	}
}

func (p *Panels) syncLimits(s PanelSnapshot) {
	p.limits = nil
	for _, l := range s.Board.Limits {
		row := panelLimit{name: s.text(l.Provider), current: l.Provider == s.Board.Marshal.Provider}
		if l.Label != "" {
			row.name = s.text(strings.TrimSpace(l.Provider + " " + l.Label))
		}
		if l.State != vm.LimitUsable {
			row.why = s.text(string(l.State))
			if l.Reason != "" {
				row.why = s.text(l.Reason)
			}
		}
		for _, w := range l.Rows {
			if w.OtherModel || w.Window == "" {
				continue
			}
			out := panelWindow{name: s.text(w.Window), left: w.PercentLeft}
			if out.name == "weekly" {
				out.name = "wk"
			}
			if !w.ResetsAt.IsZero() && w.ResetsAt.After(s.Board.Now) {
				layout := "15:04"
				if w.ResetsAt.Sub(s.Board.Now) > 20*time.Hour {
					layout = "Mon 15:04"
				}
				out.resets = w.ResetsAt.Local().Format(layout)
			}
			row.rows = append(row.rows, out)
		}
		p.limits = append(p.limits, row)
	}
}

type panelEvent struct {
	PanelFields
	at           time.Time
	text, detail string
	count        int
}

type panelLogs struct {
	all, shown      []panelEvent
	sources, levels []string
	source, level   string
	cursor          int
	expanded        bool
	// scroll is how far an opened line taller than the panel is read, and
	// hidden the rows of it that did not fit at the last paint.
	scroll, hidden int
}

func (l *panelLogs) refresh(s PanelSnapshot) {
	follow := !l.expanded && l.cursor == len(l.shown)-1
	l.all = nil
	seen := map[string]int{}
	for _, e := range s.Board.Activity {
		var f PanelFields
		if s.EventFields != nil {
			f = s.EventFields(e)
		}
		// Folded rows change Count and Last. Neither is part of their identity.
		if f.ID == "" {
			f.ID = fmt.Sprintf("%d %q %q %q", e.At.UnixNano(), e.Kind, e.Text, e.Detail)
		}
		f.ID = fmt.Sprintf("%x", sha256.Sum256([]byte(f.ID)))
		seen[f.ID]++
		f.ID = fmt.Sprintf("%d/%s", seen[f.ID], f.ID)
		if f.Source == "" {
			f.Source = e.Kind
		}
		f.Source = s.text(f.Source)
		f.Task = s.text(f.Task)
		f.Branch = s.text(f.Branch)
		if f.Level == "" {
			switch e.Tone {
			case vm.ToneWarn:
				f.Level = "warn"
			case vm.ToneBad:
				f.Level = "error"
			case vm.ToneInfo:
				f.Level = "info"
			}
		}
		f.Level = s.text(f.Level)
		at := e.Last
		if at.IsZero() {
			at = e.At
		}
		// Run events are stored in UTC and notes in the machine's own zone.
		l.all = append(l.all, panelEvent{f, at.Local(), s.text(e.Text), s.text(e.Detail), e.Count})
	}
	slices.SortStableFunc(l.all, func(a, b panelEvent) int { return a.at.Compare(b.at) })
	l.sources, l.levels = nil, nil
	for _, e := range l.all {
		if e.Source != "" && !slices.Contains(l.sources, e.Source) {
			l.sources = append(l.sources, e.Source)
		}
		if e.Level != "" && !slices.Contains(l.levels, e.Level) {
			l.levels = append(l.levels, e.Level)
		}
	}
	slices.Sort(l.sources)
	slices.SortFunc(l.levels, func(a, b string) int { return levelRank(a) - levelRank(b) })
	l.filter(follow)
}

func levelRank(level string) int {
	switch level {
	case "debug":
		return 0
	case "info":
		return 1
	case "warn":
		return 2
	case "error":
		return 3
	}
	return -1
}

func (l *panelLogs) filter(follow bool) {
	id := ""
	if len(l.shown) > 0 {
		id = l.shown[l.cursor].ID
	}
	l.shown = nil
	for _, e := range l.all {
		if l.source != "" && e.Source != l.source {
			continue
		}
		if l.level != "" && e.Level != l.level && (levelRank(l.level) < 0 || levelRank(e.Level) < levelRank(l.level)) {
			continue
		}
		l.shown = append(l.shown, e)
	}
	if !follow {
		for i, e := range l.shown {
			if e.ID == id {
				l.cursor = i
				return
			}
		}
	}
	l.cursor = max(0, len(l.shown)-1)
	l.expanded = false
}

func nextFilter(options []string, current string) string {
	if current == "" && len(options) > 0 {
		return options[0]
	}
	if i := slices.Index(options, current); i >= 0 && i+1 < len(options) {
		return options[i+1]
	}
	return ""
}

func (l *panelLogs) key(key string) bool {
	switch key {
	case "esc":
		if l.expanded {
			l.expanded = false
			return true
		}
		if l.source == "" && l.level == "" {
			return false
		}
		l.source, l.level = "", ""
		l.filter(false)
	case "f", "v":
		if key == "f" {
			l.source = nextFilter(l.sources, l.source)
		} else {
			l.level = nextFilter(l.levels, l.level)
		}
		l.filter(false)
	case "enter":
		if len(l.shown) > 0 {
			l.expanded = !l.expanded
			l.scroll = 0
		}
	case "j", "down", "k", "up":
		delta := 1
		if key == "k" || key == "up" {
			delta = -1
		}
		// Read a tall opened line to its end before leaving it.
		if to := l.scroll + delta; l.expanded && to >= 0 && to <= l.hidden {
			l.scroll = to
			break
		}
		next := max(0, min(len(l.shown)-1, l.cursor+delta))
		if next != l.cursor {
			l.cursor = next
			l.expanded = false
		}
	default:
		return false
	}
	return true
}
