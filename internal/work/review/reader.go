package review

import "strings"

// Reader makes the reviewer's answer readable while it comes in pieces: the lines
// that are written for Marshal become plain ones. A line is held back until it is
// whole.
type Reader struct{ part string }

// Part is a piece of the readable answer. Found is what its Text only puts into words:
// one finding, or an empty list where it says that nothing is wrong. It is nil in all
// else that the reviewer wrote.
type Part struct {
	Text  string
	Found []Finding
}

// Read takes a piece and returns the lines that are whole now.
func (r *Reader) Read(text string) (all []Part) {
	r.part += text
	at := strings.LastIndexByte(r.part, '\n')
	if at < 0 {
		return nil
	}
	lines := strings.Split(r.part[:at], "\n")
	r.part = strings.Clone(r.part[at+1:])
	for _, line := range lines {
		p := plainly(line)
		p.Text += "\n"
		if n := len(all); n > 0 && p.Found == nil && all[n-1].Found == nil {
			all[n-1].Text += p.Text
			continue
		}
		all = append(all, p)
	}
	return all
}

// Rest returns what is still held back; its Text is empty when that is nothing.
func (r *Reader) Rest() Part {
	line := r.part
	r.part = ""
	return plainly(line)
}

func plainly(line string) Part {
	if nothing.MatchString(line) {
		return Part{"The reviewer found nothing wrong.", []Finding{}}
	}
	f, is := read(line)
	if !is {
		return Part{Text: line}
	}
	place := f.Place
	if place != "" {
		place += ": "
	}
	return Part{"- " + place + f.Wrong + " (" + f.Serious + ")", []Finding{f}}
}
