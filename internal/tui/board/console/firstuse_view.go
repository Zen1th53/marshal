package console

import (
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/rivo/uniseg"
)

// FirstUseView describes the available transcript area, excluding the rule,
// prompt and status line. Focused means the card owns KEYS input.
type FirstUseView struct {
	Cols, Rows             int
	ASCII, Light, Plain    bool
	Focused, LaunchBlocked bool
}

type firstUseInk int

const (
	fuNormal firstUseInk = iota
	fuBold
	fuDim
	fuAccent
	fuReady
	fuMissing
	fuUnknown
)

func (v FirstUseView) paint(i firstUseInk, text string) string {
	if v.Plain || text == "" {
		return text
	}
	fg, bg := [...]string{"253", "253", "247", "75", "78", "210", "215"}, "232"
	if v.Light {
		fg, bg = [...]string{"233", "233", "240", "24", "29", "124", "94"}, "231"
	}
	attr := ""
	if i == fuBold {
		attr = "1;"
	}
	return "\x1b[" + attr + "38;5;" + fg[i] + ";48;5;" + bg + "m" + text + "\x1b[0m"
}

// Render returns only occupied rows, padded to Cols. Nil leaves the existing
// screen intact, including when a complete command or worker label won't fit.
func (c *FirstUseCard) Render(v FirstUseView, actions FirstUseActions) []string {
	if v.LaunchBlocked || len(c.data.Engines) == 0 || v.Cols < 40 || v.Rows < 3 {
		return nil
	}
	// The rows already say "missing". On a short screen the reasons and the
	// blank lines give way before any command does.
	for _, compact := range []bool{false, true} {
		if lines := c.lines(v, actions, compact); len(lines) != 0 && len(lines) <= v.Rows {
			return lines
		}
	}
	return nil
}

func (c *FirstUseCard) lines(v FirstUseView, actions FirstUseActions, compact bool) []string {
	tl, tr, bl, br, bar, rule := "┌", "┐", "└", "┘", "│", "─"
	ok, bad := "✓", "✗"
	if v.ASCII {
		tl, tr, bl, br, bar, rule = "+", "+", "+", "+", "|", "-"
		ok, bad = "+", "x"
	}
	width := v.Cols - 8
	title := "Engines on this machine"
	if slices.ContainsFunc(c.data.Engines, vm.EngineReadiness.Required) {
		title = "Programs on this machine"
	}
	const head = "waits on you"
	paint := v.paint
	top := paint(fuDim, "   "+tl+rule+" ") + paint(fuAccent, head) + paint(fuDim, " "+strings.Repeat(rule, width-1-len(head))+tr+" ")
	lines := []string{top}
	// Measure plain segments before applying colour.
	fits := true
	row := func(left string, ink firstUseInk, right string, tone firstUseInk) {
		padding := width - uniseg.StringWidth(left) - uniseg.StringWidth(right)
		if padding < 0 {
			fits = false
			return
		}
		lines = append(lines, paint(fuDim, "   "+bar+" ")+paint(ink, left)+paint(tone, right)+paint(fuDim, strings.Repeat(" ", padding)+" "+bar+" "))
	}
	line := func(s string, i firstUseInk) { row(s, i, "", fuNormal) }
	gap := func() {
		if !compact {
			line("", fuNormal)
		}
	}
	// Keep the text stationary and fully selectable, even when clipboard
	// feedback would overflow the right side of the box.
	install := func(t FirstUseTarget) {
		text, indent := t.Text, ""
		if t.Command {
			text, indent = "$ "+text, "  "
		}
		hint := ""
		if actions.Copy != nil {
			hint = "  " + string(t.Key) + " copy"
		}
		// A link has no space to break at. Copy takes it whole.
		for !t.Command && len(text) > width {
			line(text[:width], fuNormal)
			text = text[width:]
		}
		if uniseg.StringWidth(text+hint) <= width {
			row(text, fuNormal, hint, fuAccent)
			return
		}
		// Copy always takes the whole command, however it is broken here.
		words := strings.Split(text, " ")
		text = words[0]
		for _, word := range words[1:] {
			if uniseg.StringWidth(text+" "+word) > width {
				line(text, fuNormal)
				text = indent + word
				continue
			}
			text += " " + word
		}
		if uniseg.StringWidth(text+hint) <= width {
			row(text, fuNormal, hint, fuAccent)
		} else {
			line(text, fuNormal)
			line(strings.TrimSpace(hint), fuAccent)
		}
	}
	line(title, fuBold)
	names := 16
	for _, e := range c.data.Engines {
		names = max(names, uniseg.StringWidth(e.Label())+1)
	}
	for _, e := range c.data.Engines {
		mark, ink := "?", fuUnknown
		switch e.State {
		case vm.EngineReady:
			mark, ink = ok, fuReady
		case vm.EngineMissing:
			mark, ink = bad, fuMissing
		}
		label := e.Label()
		row(mark+" ", ink, label+strings.Repeat(" ", max(1, names-uniseg.StringWidth(label)))+string(e.State), fuNormal)
	}
	targets := FirstUseTargets(c.data)
	command := slices.ContainsFunc(targets, func(t FirstUseTarget) bool { return t.Command })
	for _, e := range c.data.Engines {
		i := slices.IndexFunc(targets, func(t FirstUseTarget) bool { return t.Provider == e.Provider })
		if reason := c.data.RowReason(e); reason != "" && (!compact || i < 0) {
			line(reason, fuDim)
		}
		if i >= 0 && (c.data.Guidance == nil || i > 0) {
			install(targets[i])
		}
	}
	if len(targets) != 0 {
		gap()
		note, tone := "Run this yourself in a shell.", fuDim
		switch {
		case !command:
			note = "Open the link to install."
		case len(targets) > 1:
			note = "Run a command yourself in a shell."
		}
		if actions.Copy != nil {
			switch {
			case c.copy.pending != nil:
				note, tone = "Copying...", fuAccent
			case c.copy.feedback != "":
				note, tone = c.copy.feedback, fuAccent
			}
		}
		if g := c.data.Guidance; g != nil {
			line(g.Reason, fuNormal)
			line(note, tone)
			install(targets[0])
		} else {
			line(note, tone)
		}
	}
	if actions.CheckAgain != nil {
		gap()
		if c.check.pending != nil {
			line("Checking...", fuAccent)
		} else if c.check.feedback != "" {
			line(c.check.feedback, fuAccent)
		} else {
			row("1 ", fuAccent, "Check again", fuNormal)
		}
	}
	if !fits {
		return nil
	}
	return append(lines, paint(fuDim, "   "+bl+strings.Repeat(rule, width+2)+br+" "))
}
