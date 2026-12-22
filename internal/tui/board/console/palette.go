package console

import (
	"fmt"
	"strings"
)

// The Console paints with the 256-colour numbers below. Where the terminal
// shows 24-bit colour, Finish puts the exact colour in their place.
type shade struct {
	index int
	hex   string
}

var darkShades = []shade{
	{232, "07090c"}, // ground
	{235, "171a1e"}, // status line
	{253, "dfe5ec"}, // text
	{247, "9ba0aa"}, // secondary
	{75, "41b8ee"},  // accent
	{215, "edaf34"}, // warning
	{78, "4cc38a"},  // ok
	{210, "ff6b70"}, // failed
	{22, "12291d"},  // added line
	{52, "331517"},  // removed line
}

var lightShades = []shade{
	{231, "ffffff"},
	{254, "e4e5e5"},
	{233, "14171c"},
	{240, "586070"},
	{24, "09608f"},
	{94, "8a5a00"},
	{29, "17734a"},
	{124, "c0262c"},
	{194, "e4f5ea"},
	{224, "fbe6e6"},
}

func exactColours(shades []shade) *strings.Replacer {
	var pairs []string
	for _, s := range shades {
		var r, g, b int
		fmt.Sscanf(s.hex, "%02x%02x%02x", &r, &g, &b)
		for _, kind := range []string{"38", "48"} {
			for _, end := range []string{";", "m"} {
				pairs = append(pairs, fmt.Sprintf("%s;5;%d%s", kind, s.index, end), fmt.Sprintf("%s;2;%d;%d;%d%s", kind, r, g, b, end))
			}
		}
	}
	return strings.NewReplacer(pairs...)
}

var darkExact, lightExact = exactColours(darkShades), exactColours(lightShades)

// Finish gives every cell of the finished rows the Console's own ground, also
// where a row came from another view, and the exact colours when the terminal
// has them.
func Finish(rows []string, light, exact bool) []string {
	base, colours := "\x1b[38;5;253;48;5;232m", darkExact
	if light {
		base, colours = "\x1b[38;5;233;48;5;231m", lightExact
	}
	for i, row := range rows {
		row = ground(row, base)
		if exact {
			row = colours.Replace(row)
		}
		rows[i] = row
	}
	return rows
}

// ground sets base before each cell that no style gave a background.
func ground(row, base string) string {
	var out strings.Builder
	set, open := false, false // a background is set; the row ends inside a style
	for row != "" {
		if strings.HasPrefix(row, "\x1b[") {
			if end := strings.IndexByte(row, 'm'); end > 0 && strings.Trim(row[2:end], "0123456789;:") == "" {
				codes := row[2:end]
				reset := codes == "" || codes == "0" || strings.HasPrefix(codes, "0;")
				own := strings.HasPrefix(codes, "48;") || strings.Contains(codes, ";48;")
				if !set && !own && !reset {
					// Only the text has a colour: the ground goes under it.
					out.WriteString(base)
					set = true
				}
				set = own || set && !reset
				open = !reset
				out.WriteString(row[:end+1])
				row = row[end+1:]
				continue
			}
		}
		next := strings.IndexByte(row[1:], '\x1b') + 1
		if next == 0 {
			next = len(row)
		}
		if !set {
			out.WriteString(base)
			set, open = true, true
		}
		out.WriteString(row[:next])
		row = row[next:]
	}
	if open {
		out.WriteString("\x1b[0m")
	}
	return out.String()
}
