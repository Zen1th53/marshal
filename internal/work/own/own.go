package own

import (
	"strings"
	"unicode"
)

// File is one changed file, with the lines that came and went.
type File struct {
	Path        string
	Was         string // the earlier path of a renamed file, or empty
	Binary      bool
	Added, Gone []Line
}

// Line is one line. No is its number in the user's state: after his change, and
// before that of the worker.
type Line struct {
	No   int
	Text string
}

// Missing is a file with those of the user's lines that are not there any more. A
// file without lines, such as a picture, has none.
type Missing struct {
	Path  string
	Lines []string
}

// Lost are the lines that the user's changes brought and the worker's took out or
// wrote anew. A line that was only moved or indented is not lost, and one without a
// letter or a digit does not count.
func Lost(user, worker []File) []Missing {
	came := map[string]File{}
	for _, f := range user {
		came[f.Path] = f
	}
	again := map[string]int{} // what the worker's side has written
	for _, f := range worker {
		for _, l := range f.Added {
			again[strings.TrimSpace(l.Text)]++
		}
	}
	var all []Missing
	for _, f := range worker {
		path := f.Path
		if f.Was != "" {
			path = f.Was
		}
		mine, changed := came[path]
		if !changed {
			continue
		}
		if f.Binary && mine.Binary {
			all = append(all, Missing{Path: path})
			continue
		}
		new := map[int]bool{}
		for _, l := range mine.Added {
			new[l.No] = true
		}
		one := Missing{Path: path}
		for _, l := range f.Gone {
			text := strings.TrimSpace(l.Text)
			if !new[l.No] || !strings.ContainsFunc(text, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) {
				continue
			}
			if again[text] > 0 {
				again[text]--
				continue
			}
			one.Lines = append(one.Lines, text)
		}
		if len(one.Lines) > 0 {
			all = append(all, one)
		}
	}
	return all
}
