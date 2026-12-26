package main

import (
	"fmt"
	"go/build"
	"path/filepath"
	"slices"
	"strings"
)

// function is one that the program cannot reach.
type function struct {
	folder, name string // name is "Type.Name" for a method
	file         string
	line         int
}

// allowance is one line of the list of what is unreachable on purpose.
type allowance struct {
	line   int
	folder string // with "/..." at its end also what lies below it
	names  []string
}

// readAllowed reads lines of the form "folder: names: reason". The names stand with commas
// between them; * is every function.
func readAllowed(text string) ([]allowance, error) {
	var all []allowance
	for i, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		part := strings.SplitN(line, ":", 3)
		if len(part) < 3 || strings.TrimSpace(part[2]) == "" {
			return nil, fmt.Errorf("%s:%d: a line is \"folder: names: reason\"", allowed, i+1)
		}
		one := allowance{line: i + 1, folder: strings.TrimSpace(part[0])}
		for name := range strings.SplitSeq(part[1], ",") {
			one.names = append(one.names, strings.TrimSpace(name))
		}
		all = append(all, one)
	}
	return all, nil
}

func (a allowance) covers(f function, name string) bool {
	above, below := strings.CutSuffix(a.folder, "/...")
	in := f.folder == above || below && strings.HasPrefix(f.folder, above+"/")
	return in && (name == "*" || name == f.name)
}

// onEvery keeps the functions that are unreachable on every system they are built for: one
// that only Linux uses is not dead because the program for macOS has it too.
func onEvery(found map[string][]function, built func(system, file string) bool) []function {
	var all []function
	for _, functions := range found {
		for _, f := range functions {
			dead := !slices.Contains(all, f)
			for system, there := range found {
				dead = dead && (slices.Contains(there, f) || !built(system, f.file))
			}
			if dead {
				all = append(all, f)
			}
		}
	}
	slices.SortFunc(all, func(a, b function) int {
		if a.file != b.file {
			return strings.Compare(a.file, b.file)
		}
		return a.line - b.line
	})
	return all
}

func isBuilt(system, file string) bool {
	to := build.Default
	to.GOOS, to.CgoEnabled = system, false
	is, err := to.MatchFile(filepath.Split(file))
	return is || err != nil // what cannot be read is not excused
}

// judge returns every function that no line allows, and every name in the list for which
// there is nothing unreachable any more.
func judge(dead []function, allow []allowance) []string {
	var problems []string
	for _, f := range dead {
		if !slices.ContainsFunc(allow, func(a allowance) bool {
			return slices.ContainsFunc(a.names, func(name string) bool { return a.covers(f, name) })
		}) {
			problems = append(problems, fmt.Sprintf("%s:%d: nothing reaches %s", f.file, f.line, f.name))
		}
	}
	for _, a := range allow {
		for _, name := range a.names {
			if !slices.ContainsFunc(dead, func(f function) bool { return a.covers(f, name) }) {
				problems = append(problems, fmt.Sprintf("%s:%d: %s in %s is reached or gone; take it out of the list", allowed, a.line, name, a.folder))
			}
		}
	}
	return problems
}
