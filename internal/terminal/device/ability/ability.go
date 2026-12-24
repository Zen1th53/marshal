package ability

import (
	"cmp"
	"strings"
)

// Ability is what a terminal can show.
type Ability struct {
	None  bool // no colours at all
	Few   bool // only its own eight or sixteen colours
	Plain bool // only the signs of ASCII
	Still bool // the user wants nothing to move
	Light bool // its ground is light
}

// Of reads it from the environment. What nobody says counts as possible, except
// for the many colours: a terminal that has them says so.
func Of(getenv func(string) string) Ability {
	name := getenv("TERM")
	depth := strings.ToLower(getenv("COLORTERM"))
	still := getenv("MARSHAL_REDUCED_MOTION")
	return Ability{
		None: getenv("NO_COLOR") != "" || name == "dumb",
		Few: name != "" && depth != "truecolor" && depth != "24bit" && !strings.Contains(name, "256color") &&
			!strings.Contains(name, "direct") && !manyColours[name],
		Plain: plain(cmp.Or(getenv("LC_ALL"), getenv("LC_CTYPE"), getenv("LANG"))),
		Still: still != "" && still != "0",
		Light: light(getenv("COLORFGBG")),
	}
}

// manyColours are terminals that have 256 colours without a name that says so.
var manyColours = map[string]bool{"xterm-kitty": true, "xterm-ghostty": true, "alacritty": true, "wezterm": true, "foot": true, "contour": true}

// light reads the colours that some terminals name, "0;15" or "0;default;15": the last one
// is the ground.
func light(colours string) bool {
	ground := colours[strings.LastIndex(colours, ";")+1:]
	return ground == "7" || ground == "15"
}

// plain reports whether a locale is named and is not one of UTF-8.
func plain(locale string) bool {
	locale = strings.ToLower(locale)
	return locale != "" && !strings.Contains(locale, "utf-8") && !strings.Contains(locale, "utf8")
}
