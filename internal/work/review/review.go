package review

import (
	"regexp"
	"strings"
)

// Finding is one thing that is wrong.
type Finding struct {
	Place   string // a file, mostly with a line; empty when it is about the whole
	Wrong   string
	Serious string // "high", "medium", "low", or empty when the reviewer did not say
}

// TooLong is the size in bytes from which a diff is not put into the message.
const TooLong = 200_000

// Brief is what the reviewer is told. files and compare stand in for a diff that
// is too long: the changed files, and the command that shows it. language is a
// sentence that says in which language the reviewer writes.
func Brief(language, title, do, done, diff string, files []string, compare string) string {
	if len(diff) > TooLong {
		diff = "The diff is long. Read it yourself with: " + compare + "\nThe changed files:\n" + strings.Join(files, "\n")
	}
	return `You review the work of somebody else. ` + language + `
Name files relative to the project's folder, and use no Markdown.
Below are the task and the diff. The folder you are in has the project with this work in it. Change nothing.
Look for what is really wrong: the task is not fulfilled, something breaks, something is missing. Leave out matters of taste.
Write one line for each finding, exactly like this. The word Finding and one of the words high, medium and low stay as they are here; Marshal reads them. What is wrong is in the language of the user's order:

Finding: high | path/to/file:12 | what is wrong

When nothing is wrong, write this one line, as it stands here:

No findings.

The task: ` + title + "\nWhat was to be done: " + do + "\nIt is done when: " + done + "\n\nThe diff:\n\n" + diff
}

var (
	finding = regexp.MustCompile(`(?i)^[\s\-*]*Finding\W*:\W*(high|medium|low)\W*?\|([^|]*)\|(.*)$`)
	// Accept one introductory progress sentence before the final verdict.
	// A correction or another sentence still needs a human look.
	progress = regexp.MustCompile(`(?i)^\s*i(?:['’]ll| will| am going to) (?:check|review|inspect|look at|verify|run) [^.!?\r\n]+\.\s*no findings\.?\s*$`)
	nothing  = regexp.MustCompile(`(?i)^\s*no findings\.?\s*$`)
)

// Read finds the findings in the reviewer's answer. An answer in another shape
// becomes one finding with the whole text, so that it never looks like a clean one.
func Read(answer string) []Finding {
	found := []Finding{}
	for _, line := range strings.Split(answer, "\n") {
		if f, is := read(line); is {
			found = append(found, f)
		}
	}
	if len(found) == 0 && !nothing.MatchString(answer) && !progress.MatchString(answer) {
		found = append(found, Finding{Wrong: strings.TrimSpace(answer)})
	}
	return found
}

// read reads the line of one finding.
func read(line string) (f Finding, is bool) {
	m := finding.FindStringSubmatch(strings.TrimSpace(line))
	if m == nil {
		return f, false
	}
	return Finding{Place: strings.Trim(m[2], " \t`*"), Wrong: strings.TrimSpace(m[3]), Serious: strings.ToLower(m[1])}, true
}
