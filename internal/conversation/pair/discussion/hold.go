package discussion

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The marker lines. The lead writes one above what it says to its adviser, and the adviser
// writes its verdict as its last line.
const (
	toAdviser = "TO THE ADVISER:"
	verdict   = "VERDICT:"
)

// longest is how many characters of a line are held back at most.
const longest = 200

// verdicts are what can stand behind the marker, a longer one before the one it begins with.
var verdicts = []struct {
	words  string
	result Result
}{
	{"AGAINST THE ORDER", Against}, {"ORDER NOT DONE", Against},
	{"ONLY THE CHOICE", OnlyChoice},
	{"NOTHING TO ADD", Nothing}, {"GUIDANCE", Guided}, {"ANSWERED", Answered},
	{"AGREE AND ADD", Adds}, {"AGREED", Agreed}, {"AGREE", Agreed},
	{"OBJECTION", Objected}, {"OBJECTED", Objected}, {"OBJECTS", Objected}, {"OBJECT", Objected},
}

// explained is what the adviser is told beside some of the verdicts and may copy with them.
var explained = []string{
	"", "(IT ONLY ASKED SOMETHING)", "(ONLY IF SOMETHING THAT THE USER CLEARLY ORDERED SHOULD NOT BE DONE AT ALL)",
	"(YOU STILL THINK, OR YOU BOTH DO, THAT SOMETHING THE USER CLEARLY ORDERED SHOULD NOT BE DONE AT ALL)",
	"(SOMETHING THE USER CLEARLY ORDERED WAS LEFT OUT ON PURPOSE)",
	"(YOUR ONLY OBJECTION IS TO WHAT THE USER HAS DECIDED)",
	"(IT IS RIGHT, AND ONE SMALL THING THAT YOU NAME SHALL STILL BE DONE OR SAID)",
}

// Hold takes the marker lines out of a text while it is written, and reads them. Capitals,
// bold and spaces in them do not matter. The lead can copy the verdict of its adviser: that is
// taken out too, in the capitals in which it was told, and is not read. Where more stands beside
// a marker only the marker itself goes, so that no word is lost.
type Hold struct {
	marker string
	blank  string // line ends that are shown when something follows them
	line   string // the beginning of a line that can still become a marker
	open   bool   // the rest of the line is shown
	hidden bool   // a marker line was just taken out
	quote  string // the beginning of a quotation that can still become one of a verdict
	code   bool   // between two lines of three backticks

	result Result
	asked  bool
	words  []byte
}

// NewHold is for a round of the lead or of the adviser.
func NewHold(lead bool) *Hold {
	if lead {
		return &Hold{marker: toAdviser}
	}
	return &Hold{marker: verdict}
}

// Verdict is the last one that was written on a line of its own, or Said. Something can
// follow it, such as after a plan that was not approved.
func (h *Hold) Verdict() Result {
	if h.result == "" {
		return Said
	}
	return h.result
}

// Asked is what the lead says to its adviser, and whether it does.
func (h *Hold) Asked() (words string, asked bool) {
	return strings.TrimSpace(string(h.words)), h.asked
}

// Step says that the lead went on with its work, so that what it said before does not count.
func (h *Hold) Step() {
	h.asked = false
	h.words = nil
}

// Add takes the next piece and returns what is to be shown now.
func (h *Hold) Add(piece string) string {
	var out strings.Builder
	for _, r := range piece {
		switch {
		case r == '\n' && h.open:
			out.WriteString(h.unquote())
			h.open, h.blank = false, "\n"
		case r == '\n':
			out.WriteString(h.close())
			if !h.hidden {
				h.blank += "\n"
			}
		case h.open:
			out.WriteString(h.quoted(string(r)))
		default:
			h.line += string(r)
			out.WriteString(h.decide(string(r)))
		}
	}
	return out.String()
}

// Flush ends the text, or a part of it before a step, and returns what is left to show.
func (h *Hold) Flush() string {
	out := h.close() + h.unquote()
	if !h.hidden {
		out += h.show(h.blank)
	}
	h.blank, h.open, h.hidden = "", false, false
	return out
}

// decide shows the line that is held as soon as it cannot be a marker.
func (h *Hold) decide(newest string) string {
	said := plain(h.line)
	line := strings.ToUpper(said)
	if len(line) <= len(h.marker) {
		if strings.HasPrefix(h.marker, line) {
			return ""
		}
	} else if strings.HasPrefix(line, h.marker) {
		if h.marker == verdict && len(h.line) < longest {
			return "" // the whole line decides
		}
		if h.marker == toAdviser && strings.HasPrefix(said, toAdviser) { // its words follow in the same line
			h.speaks()
			h.line = newest
		}
		if h.marker == verdict {
			h.line = bare(h.line)
		}
	}
	if h.copies(said) {
		if len(h.line) < longest {
			return ""
		}
		if strings.HasPrefix(said, verdict) {
			h.line = bare(h.line)
		}
	}
	return h.release()
}

// copies reports whether a line of the lead is a marker line of its adviser, or can become one.
func (h *Hold) copies(said string) bool {
	return h.marker == toAdviser && !h.code && (strings.HasPrefix(said, verdict) || strings.HasPrefix(verdict, said))
}

// bare is a line without the marker with which it begins.
func bare(line string) string {
	from, to := strings.IndexAny(line, "Vv"), strings.Index(line, ":")
	before, after := line[:from], line[to+1:]
	if strings.HasSuffix(before, "**") && strings.HasPrefix(after, "**") {
		before, after = before[:len(before)-2], after[2:]
	}
	return before + strings.TrimLeft(after, " ")
}

// release shows what was held.
func (h *Hold) release() string {
	if strings.HasPrefix(strings.TrimSpace(h.line), "```") {
		h.code = !h.code
	}
	out := h.show(h.blank) + h.quoted(h.line)
	h.blank, h.line, h.open, h.hidden = "", "", true, false
	return out
}

// close ends a line that was held to its end.
func (h *Hold) close() string {
	if strings.TrimSpace(h.line) == "" {
		if !h.hidden && h.line != "" {
			h.blank += h.line
		}
		h.line = ""
		return ""
	}
	line := strings.ToUpper(plain(h.line))
	if h.marker == toAdviser && line == toAdviser {
		h.speaks()
		h.line, h.hidden = "", true
		return ""
	}
	if rest, is := strings.CutPrefix(line, verdict); is && (h.marker == verdict || h.copies(plain(h.line))) {
		result, alone := read(rest)
		if result != "" && h.marker == verdict {
			h.result = result
		}
		if alone {
			h.line, h.hidden = "", true
			return ""
		}
		h.line = bare(h.line)
	}
	out := h.release() + h.unquote()
	h.open = false
	return out
}

func (h *Hold) speaks() {
	if !h.asked {
		h.asked = true
		h.words = nil
	}
}

// quoted shows text and leaves out the marker of a verdict that is quoted in it. In code it
// stays.
func (h *Hold) quoted(text string) string {
	var out strings.Builder
	for _, r := range text {
		if h.quote != "" {
			from, size := utf8.DecodeRuneInString(h.quote)
			said := h.quote[size:] + string(r)
			open := false
			for _, v := range verdicts {
				whole := verdict + " " + v.words
				if said == whole {
					out.WriteString(h.show(string(from) + v.words))
					h.quote, open = "", true
					break
				}
				open = open || strings.HasPrefix(whole, said)
			}
			if open {
				if h.quote != "" {
					h.quote += string(r)
				}
				continue
			}
			out.WriteString(h.unquote())
		}
		if !h.code && strings.ContainsRune("\"'“‘„«`", r) {
			h.quote = string(r)
			continue
		}
		out.WriteString(h.show(string(r)))
	}
	return out.String()
}

// unquote shows what was held of a quotation.
func (h *Hold) unquote() string {
	held := h.quote
	h.quote = ""
	return h.show(held)
}

func (h *Hold) show(text string) string {
	if h.asked {
		h.words = append(h.words, text...)
	}
	return text
}

// read finds the verdict in what follows its marker. alone is false when the adviser wrote
// more in the same line, which is then shown.
func read(rest string) (result Result, alone bool) {
	rest = strings.TrimSpace(rest)
	for _, v := range verdicts {
		after, is := strings.CutPrefix(rest, v.words)
		if !is || strings.IndexFunc(after, unicode.IsLetter) == 0 {
			continue
		}
		return v.result, slices.Contains(explained, strings.Trim(after, " .!"))
	}
	return "", false
}

// plain is a line without its Markdown signs, with one space between the words and none
// before a colon.
func plain(line string) string {
	line = strings.Map(func(r rune) rune {
		if strings.ContainsRune("*_`#>~", r) {
			return -1
		}
		return r
	}, line)
	line = strings.TrimLeft(strings.Join(strings.Fields(line), " "), "- ")
	return strings.Replace(line, " :", ":", 1)
}

// Whole leaves out the end of a text that was cut off inside a sentence. It is "" when no
// sentence was finished.
func Whole(text string) string {
	all := []rune(strings.TrimSpace(text))
	for n := len(all) - 1; n >= 0; n-- {
		if all[n] == '\n' || strings.ContainsRune(".!?…。！？", all[n]) && (n == len(all)-1 || unicode.IsSpace(all[n+1])) {
			return strings.TrimSpace(string(all[:n+1]))
		}
	}
	return ""
}
