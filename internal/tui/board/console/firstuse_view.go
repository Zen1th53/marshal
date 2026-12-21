package console

import (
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
	tl, tr, bl, br, bar, rule := "┌", "┐", "└", "┘", "│", "─"
	ok, bad := "✓", "✗"
	if v.ASCII {
		tl, tr, bl, br, bar, rule = "+", "+", "+", "+", "|", "-"
		ok, bad = "+", "x"
	}
	width := v.Cols - 8
	const title = "Engines on this machine"
	head := title
	if c.data.Guidance != nil {
		head = "waits on you"
	}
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
	if head != title {
		line(title, fuBold)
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
		row(mark+" ", ink, label+strings.Repeat(" ", max(1, 16-uniseg.StringWidth(label)))+string(e.State), fuNormal)
	}
	for _, e := range c.data.Engines {
		if reason := c.data.RowReason(e); reason != "" {
			line(reason, fuDim)
		}
	}
	if g := c.data.Guidance; g != nil {
		line("", fuNormal)
		line(g.Reason, fuNormal)
		// Keep the command stationary and fully selectable, even when
		// clipboard feedback would overflow the right side of the box.
		note, tone := "Run this yourself in a shell.", fuDim
		hint := ""
		if actions.Copy != nil {
			hint = "  c copy"
			switch {
			case c.copy.pending != nil:
				note, tone = "Copying...", fuAccent
			case c.copy.feedback != "":
				note, tone = c.copy.feedback, fuAccent
			}
		}
		line(note, tone)
		command := "$ " + g.CopyCommand
		if uniseg.StringWidth(command+hint) <= width {
			row(command, fuNormal, hint, fuAccent)
		} else {
			line(command, fuNormal)
			line(strings.TrimSpace(hint), fuAccent)
		}
	}
	if actions.CheckAgain != nil {
		line("", fuNormal)
		if c.check.pending != nil {
			line("Checking...", fuAccent)
		} else if c.check.feedback != "" {
			line(c.check.feedback, fuAccent)
		} else {
			row("1 ", fuAccent, "Check again", fuNormal)
		}
	}
	if !fits || len(lines) >= v.Rows {
		return nil
	}
	return append(lines, paint(fuDim, "   "+bl+strings.Repeat(rule, width+2)+br+" "))
}
