package signals

import (
	"encoding/base64"
	"strings"
	"unicode"
)

// Knows is what a terminal understands.
type Knows struct {
	Titles  bool // the title of its tab can be set
	Notices bool // it shows notices of its own
}

// Of reads from the environment what the terminal understands. An unknown one is
// asked for nothing that it could paint as text.
func Of(getenv func(string) string) Knows {
	name := getenv("TERM")
	switch name {
	case "", "dumb", "linux":
		return Knows{}
	}
	k := Knows{Titles: true}
	inside := getenv("TMUX") != "" || getenv("STY") != "" || getenv("ZELLIJ") != "" ||
		strings.HasPrefix(name, "tmux") || strings.HasPrefix(name, "screen")
	switch getenv("TERM_PROGRAM") {
	case "iTerm.app", "WezTerm", "ghostty", "WarpTerminal":
		k.Notices = !inside
	}
	k.Notices = k.Notices || !inside && (name == "xterm-kitty" || name == "xterm-ghostty")
	return k
}

const (
	// KeepTitle puts the present title aside, and TitleBack brings it again. A
	// terminal that keeps none goes back to its own by the empty title.
	KeepTitle = "\x1b[22;0t"
	TitleBack = "\x1b]0;\x07\x1b[23;0t"

	// AskGround asks for the colour of the ground. A terminal that does not know the
	// question says nothing.
	AskGround = "\x1b]11;?\x07"

	// Bell is the bell of the terminal.
	Bell = "\a"

	noticeMost = 200 // bytes
)

// Title sets the title of the tab.
func Title(text string) string { return "\x1b]0;" + line(text) + "\x07" }

// Notice makes the terminal show a notice.
func Notice(text string) string { return "\x1b]9;" + line(text) + "\x07" }

// Copy asks the terminal to put a text on the clipboard. No terminal answers.
func Copy(text string) string {
	return "\x1b]52;c;" + base64.StdEncoding.EncodeToString([]byte(text)) + "\x07"
}

// line is one short line without anything that would end or steer a sequence.
func line(text string) string {
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) {
			return ' '
		}
		return r
	}, text)
	text = strings.Join(strings.Fields(text), " ")
	if len(text) > noticeMost {
		text = strings.ToValidUTF8(text[:noticeMost], "")
	}
	return text
}
