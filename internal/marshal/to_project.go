package marshal

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/terminal"
	"github.com/Zen1th53/marshal/internal/web"
)

// This computer and the journal for both windows, answered by the project branch.

// computer keeps the last reading for both windows.
type computer struct {
	there chan struct{} // closed with the first reading

	mu   sync.Mutex
	last project.Computer
}

// watch reads this computer until ctx ends. It always takes the next reading, because
// the warnings in the journal come with it.
func (c *computer) watch(ctx context.Context, p *project.Project, chosen func() project.HeatGuard) {
	first := true
	for one := range p.WatchComputerWith(ctx, chosen) {
		c.mu.Lock()
		c.last = one
		c.mu.Unlock()
		if first {
			first = false
			close(c.there)
		}
	}
}

func (c *computer) now(ctx context.Context) (project.Computer, error) {
	select {
	case <-c.there:
	case <-ctx.Done():
		return project.Computer{}, errors.New("This computer was not measured.")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.last, nil
}

// tellsDegrees says whether the system tells its temperature in degrees, false until the
// first reading.
func (c *computer) tellsDegrees() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.last.CelsiusKnown
}

// heatGuard is what the user chose about the warnings of heat, the usual with an error.
func (r *root) heatGuard() project.HeatGuard {
	now, _ := r.settings.Values()
	return project.HeatGuard(now.Heat)
}

const measured = "this computer's system"

func toWebReading(c project.Computer) web.Reading {
	out := web.Reading{Threads: c.Threads, At: c.Time, Source: measured, Heat: c.Heat,
		Warnings: convert(c.Warnings, func(w project.ComputerWarning) web.ComputerWarning { return web.ComputerWarning(w) })}
	if c.LoadKnown {
		out.Load = &c.Load[0]
	}
	if c.BusyKnown {
		out.Processor = &c.Busy
	}
	if c.CelsiusKnown {
		out.Temperature = &c.Celsius
	}
	if c.MemoryKnown {
		out.Memory = &web.Space{Used: int64(c.MemoryTotal - c.MemoryFree), Total: int64(c.MemoryTotal)}
	}
	if c.DiskKnown {
		out.Disk = &web.Space{Used: int64(c.DiskTotal - c.DiskFree), Total: int64(c.DiskTotal)}
	}
	for _, w := range c.Warnings {
		out.Hot = out.Hot || w.Kind == "hot"
		out.MemoryLow = out.MemoryLow || w.Kind == "memory"
		out.DiskLow = out.DiskLow || w.Kind == "disk"
	}
	known := func(is bool, v float64) *float64 {
		if !is {
			return nil
		}
		return &v
	}
	for _, d := range c.Disks {
		if d.Project { // it is the Disk above
			continue
		}
		var used []string
		if d.System {
			used = append(used, "The system is on it")
		}
		if d.GoCache {
			used = append(used, "Go keeps its builds on it")
		}
		out.Devices = append(out.Devices, web.ComputerDevice{Name: d.Place, Note: strings.Join(used, ". "), Space: &web.Space{Used: int64(d.Total - d.Free), Total: int64(d.Total)}})
	}
	for _, g := range c.Cards {
		one := web.ComputerDevice{Name: g.Name, Busy: known(g.BusyKnown, g.Busy), Temperature: known(g.CelsiusKnown, g.Celsius)}
		if g.MemoryKnown {
			one.Space = &web.Space{Used: int64(g.Used), Total: int64(g.Total)}
		}
		out.Devices = append(out.Devices, one)
	}
	for _, d := range c.Drives {
		out.Devices = append(out.Devices, web.ComputerDevice{Name: strings.TrimSpace("Drive " + d.Name), Temperature: &d.Celsius})
	}
	return out
}

func toTerminalReadings(c project.Computer) []terminal.Reading {
	warning := map[string]string{}
	for _, w := range c.Warnings {
		warning[w.Kind] = w.Reason + ". " + w.Advice + "."
	}
	var all []terminal.Reading
	add := func(known bool, kind, name, value string) {
		if known {
			all = append(all, terminal.Reading{Name: name, Value: value, From: measured, Warning: warning[kind]})
		}
	}
	free := func(free, total uint64) string {
		return fmt.Sprintf("%.1f GB of %.0f GB free", float64(free)/1e9, float64(total)/1e9)
	}
	add(c.BusyKnown, "", "Processor", fmt.Sprintf("%.0f%% in use", c.Busy))
	add(c.LoadKnown, "load", "Load", fmt.Sprintf("%.1f of %d", c.Load[0], c.Threads))
	add(c.MemoryKnown, "memory", "Memory", free(c.MemoryFree, c.MemoryTotal))
	add(c.DiskKnown, "disk", "Disk", free(c.DiskFree, c.DiskTotal))
	add(c.CelsiusKnown, "hot", "Temperature", fmt.Sprintf("%.0f °C", c.Celsius))
	add(!c.CelsiusKnown && c.Heat != "", "hot", "Heat", c.Heat)
	for _, g := range c.Cards {
		var says []string
		if g.CelsiusKnown {
			says = append(says, fmt.Sprintf("%.0f °C", g.Celsius))
		}
		if g.BusyKnown {
			says = append(says, fmt.Sprintf("%.0f%% in use", g.Busy))
		}
		if g.MemoryKnown {
			says = append(says, free(g.Total-min(g.Used, g.Total), g.Total))
		}
		add(true, "", g.Name, strings.Join(says, ", "))
	}
	for _, d := range c.Drives {
		add(true, "", strings.TrimSpace("Drive "+d.Name), fmt.Sprintf("%.0f °C", d.Celsius))
	}
	for _, d := range c.Disks {
		add(!d.Project, "", "Disk "+d.Place, free(d.Free, d.Total))
	}
	add(c.OwnKnown, "", "Marshal and its programs", fmt.Sprintf("%.1f GB of memory", float64(c.OwnMemory)/1e9))
	for _, w := range c.Warnings { // those without a row of their own above
		if slices.Contains([]string{"throttled", "graphics", "drive", "disks"}, w.Kind) {
			all = append(all, terminal.Reading{Name: w.Reason, Value: w.Reading, From: measured, Warning: w.Reason + ". " + w.Advice + "."})
		}
	}
	return all
}

// othersOfTerminal are the other Marshals that run on this computer now.
func othersOfTerminal(all []project.Running) (rows []terminal.Reading) {
	for _, m := range all {
		if m.Self {
			continue
		}
		where := m.Folder + ", since " + m.Started.Local().Format("2 January, 15:04")
		if m.Same {
			where = "the same project, " + where
		}
		rows = append(rows, terminal.Reading{Name: "Marshal in " + m.Name, Value: where})
	}
	return rows
}

var figureNames = map[project.FigureKind]string{project.FigureCheck: "Check", project.FigureSilence: "Longest silence of a worker",
	project.FigureLimit: "Waiting for a limit", project.FigureMemory: "Most memory at once"}

// toTerminalFigure says what was measured in this project, in the words of the page.
func toTerminalFigure(f project.Figure) terminal.Reading {
	tell := func(took time.Duration, memory uint64) string {
		if f.Kind == project.FigureMemory {
			return fmt.Sprintf("%.1f GB", float64(memory)/1e9)
		}
		return took.Round(time.Second).String()
	}
	says := tell(f.Longest, f.LargestMemory) + ", once"
	if f.Count > 1 {
		says = fmt.Sprintf("usually %s, at most %s, %d times", tell(f.Usual, f.UsualMemory), tell(f.Longest, f.LargestMemory), f.Count)
	}
	return terminal.Reading{Name: strings.TrimSpace(figureNames[f.Kind] + " " + f.About), Value: says, From: "measured in this project"}
}

func (r *root) journalOfTerminal(_ context.Context, most int) ([]terminal.JournalLine, error) {
	lines, err := r.opened.LastLines(most)
	return convert(lines, func(l project.Line) terminal.JournalLine {
		return terminal.JournalLine{At: l.Time, Text: lineShown(l)}
	}), err
}

// lineShown is a line as the windows show it: with the names that a report leaves out.
func lineShown(l project.Line) string {
	if l.Here != "" {
		return l.Here
	}
	return l.Text
}
