package asroot

import (
	"slices"
	"strings"
)

// programs run the command after them as root, or as another user.
var programs = []string{"sudo", "doas", "sudoedit", "su", "pkexec", "run0"}

// Runs reports a shell command line that starts one of the programs: alone or in
// a chain, by name or by path, after the shell's own words and redirections, with
// quotes in the name, in a substitution, or through a program that runs what its
// arguments say. What cannot be read for certain counts as well.
//
// A name that is only known when the line runs ($S, $(which sudo)) counts when
// one of the programs is a word anywhere in the line. What is not in the line
// cannot be seen: a script or Makefile that uses one, or a name put together from
// parts.
func Runs(command string) bool {
	if script, ok := shellScript(command); ok {
		return Runs(script)
	}
	scan := newRootScan(command)
	scan.script(command, false, 0)
	if scan.runsRoot() {
		return true
	}
	if scan.broken {
		// The reading may have gone wrong at the quote: each line for itself.
		for _, line := range strings.FieldsFunc(command, func(r rune) bool { return r == '\n' || r == '\r' }) {
			one := newRootScan(line)
			if one.script(line, false, 0); one.hit {
				return true
			}
		}
	}
	return (scan.other || scan.broken) && partsRun(command)
}

// RunsWords is Runs for a command that comes as a list of words.
func RunsWords(words []string) bool {
	quoted := make([]string, len(words))
	for i, word := range words {
		quoted[i] = "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
	}
	return Runs(strings.Join(quoted, " "))
}

// Named reports one of the programs as a word of a text that only describes a
// command. Such a text does not tell what runs, so the name alone counts.
func Named(text string) bool { return namesRoot(text) }

// partsRun cuts the line at every separator, also inside quotes: a text that some
// program is given can be code.
func partsRun(command string) bool {
	parts := strings.FieldsFunc(command, func(r rune) bool { return strings.ContainsRune(";|&\n\r`(){}", r) })
	for _, part := range parts {
		wrapped, words := false, strings.Fields(part)
		for i, word := range words {
			word = strings.Trim(word, `"'\`)
			name := programName(word)
			if slices.Contains(programs, name) {
				return true
			}
			if wrapped {
				continue
			}
			if assigned, _, ok := strings.Cut(word, "="); ok && !strings.ContainsAny(assigned, "/-") {
				continue // NAME=value before the program
			}
			if !rootWrappers[name] || name == "command" && i+1 < len(words) && shellLookup.MatchString(words[i+1]) {
				break
			}
			wrapped = true
		}
	}
	return false
}
