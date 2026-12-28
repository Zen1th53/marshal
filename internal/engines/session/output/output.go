package output

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	// Most is how much of the end is kept, in bytes. What came before is dropped.
	Most  = 64 << 10
	spare = 16 << 10 // so that not every piece moves all the rest
)

// Output is what one call printed. Its zero value is one that printed nothing.
type Output struct {
	printed string // piece by piece, as in a terminal
	whole   string // told at once
	cut     bool
	exit    int
	exited  bool
	signal  string
}

// Take adds what a report about the call says: its texts, which are always the whole
// ones, its rawOutput and its _meta. The engines differ in which of them they use.
func (o *Output) Take(texts []string, raw, meta json.RawMessage) {
	var in struct {
		Delta *struct {
			Data string `json:"data"`
		} `json:"terminal_output_delta"`
		Output *struct {
			Data string `json:"data"`
		} `json:"terminal_output"`
		Exit *struct {
			Code   *int   `json:"exit_code"`
			Signal string `json:"signal"`
		} `json:"terminal_exit"`
	}
	if json.Unmarshal(meta, &in) == nil {
		if in.Output != nil {
			o.printed += in.Output.Data
		}
		if in.Delta != nil {
			o.printed += in.Delta.Data
		}
		if in.Exit != nil {
			if o.signal = in.Exit.Signal; in.Exit.Code != nil {
				o.exit, o.exited = *in.Exit.Code, true
			}
		}
	}
	var end struct {
		Code   *int   `json:"exit_code"`
		Output string `json:"output"`
	}
	if json.Unmarshal(raw, &end) == nil {
		if end.Code != nil {
			o.exit, o.exited = *end.Code, true
		}
		if end.Output != "" {
			o.whole = end.Output
		}
	}
	if text := strings.Join(texts, "\n"); text != "" {
		o.whole = unfenced(text)
	}
	if len(o.printed) > Most+spare {
		o.printed, o.cut = strings.Clone(tail(o.printed)), true
	}
	if len(o.whole) > Most {
		o.whole, o.cut = strings.Clone(tail(o.whole)), true
	}
}

// tail is the end of a text, from the beginning of a line where there is one.
func tail(text string) string {
	if len(text) <= Most {
		return text
	}
	text = text[len(text)-Most:]
	if _, rest, ok := strings.Cut(text, "\n"); ok && rest != "" {
		return rest
	}
	for len(text) > 0 && !utf8.RuneStart(text[0]) {
		text = text[1:]
	}
	return text
}

// Text is what was printed, as lines without colours. cut says that its beginning is
// missing.
func (o *Output) Text() (text string, cut bool) {
	text = first(clean(o.printed), clean(o.whole))
	return tail(text), o.cut || len(text) > Most
}

// Why says how a call ended that failed, or "" when the engine does not tell.
func (o *Output) Why() string {
	switch {
	case o.signal != "":
		return "It was ended by the signal " + clean(o.signal) + "."
	case o.exited && o.exit != 0:
		return fmt.Sprintf("It ended with exit code %d.", o.exit)
	}
	return ""
}

func first(texts ...string) string {
	for _, text := range texts {
		if text != "" {
			return text
		}
	}
	return ""
}

var sequence = regexp.MustCompile("\x1b\\[[0-?]*[ -/]*[@-~]|\x1b\\][^\x07\x1b]*(?:\x07|\x1b\\\\)?|\x1b[ -/]*[0-~]?")

func clean(text string) string {
	text = sequence.ReplaceAllString(strings.ToValidUTF8(text, ""), "")
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for i, line := range lines {
		line = strings.TrimRight(line, "\r")
		// A line that was written over, such as a progress bar, is shown as it was last.
		line = line[strings.LastIndexByte(line, '\r')+1:]
		lines[i] = strings.TrimRight(strings.Map(func(r rune) rune {
			if r < ' ' && r != '\t' || r >= 0x7f && r < 0xa0 || r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069 {
				return -1
			}
			return r
		}, line), " \t")
	}
	return strings.Trim(strings.Join(lines, "\n"), "\n")
}

// unfenced takes away the marks that make a text a block of code. A text that only
// begins so is left as it is.
func unfenced(text string) string {
	marks := len(text) - len(strings.TrimLeft(text, "`"))
	if marks < 3 {
		return text
	}
	fence := text[:marks]
	head, rest, ok := strings.Cut(text, "\n")
	inside, closed := strings.CutSuffix(strings.TrimRight(rest, "\n"), fence)
	if !ok || !closed || strings.Contains(head[marks:], "`") || strings.Contains(inside, fence) {
		return text
	}
	return inside
}

// Code returns the reported exit code, including zero, or nil if unknown.
func (o *Output) Code() *int {
	if !o.exited {
		return nil
	}
	code := o.exit
	return &code
}
