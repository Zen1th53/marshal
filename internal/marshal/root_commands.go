package marshal

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// RootCommandRefusal is what the owner and the agent read when an agent's
// request to run a command as root is refused. No approval changes it.
const RootCommandRefusal = "Marshal never runs commands as root. If you need this command, run it yourself in your own terminal."

// rootCommandNames run the command after them as root, or as another user. They
// are one rule: the first two are the usual names, the others do the same.
var rootCommandNames = []string{"sudo", "doas", "sudoedit", "su", "pkexec", "run0"}

// rootCommandDirs are where they are installed. agy matches a command rule
// against the name as typed, so /usr/bin/sudo needs a rule of its own.
var rootCommandDirs = []string{"/usr/bin", "/bin", "/usr/local/bin", "/opt/homebrew/bin", "/run/wrappers/bin"}

// RootCommandPrograms are the spellings a provider's deny rules name: the bare
// names, then their full paths, for sudo and doas first.
func RootCommandPrograms() []string {
	var programs []string
	for _, names := range [][]string{rootCommandNames[:2], rootCommandNames[2:]} {
		programs = append(programs, names...)
		for _, name := range names {
			for _, dir := range rootCommandDirs {
				programs = append(programs, dir+"/"+name)
			}
		}
	}
	return programs
}

// ClaudeRootDenyRules are the Claude Code deny rules for RootCommandPrograms.
func ClaudeRootDenyRules() []string {
	var rules []string
	for _, program := range RootCommandPrograms() {
		rules = append(rules, "Bash("+program+":*)")
	}
	return rules
}

// AgyRootDenyRules are the Antigravity deny rules for RootCommandPrograms.
func AgyRootDenyRules() []string {
	var rules []string
	for _, program := range RootCommandPrograms() {
		rules = append(rules, "command("+program+")")
	}
	return rules
}

// CodexRootDenyRule is the Codex rules-file line for RootCommandPrograms. The
// strictest matching rule wins in Codex, so it holds over any allow rule.
func CodexRootDenyRule() string {
	pattern, _ := json.Marshal([][]string{RootCommandPrograms()})
	return fmt.Sprintf("prefix_rule(pattern = %s, decision = \"forbidden\", justification = %q)\n", pattern, RootCommandRefusal)
}

// RunsAsRoot reports a shell command line that starts one of the root programs:
// alone or in a chain, by name or by path, after the shell's own words and
// redirections, with quotes in the name, in a substitution, or through a program
// that runs what its arguments say. wraps names more such programs than
// rootWrappers has. It may be nil.
//
// A name that is only known when the line runs ($S, $(which sudo)) counts when a
// root program is a word anywhere in the line. What is not in the line cannot be
// seen: a script or Makefile that uses one, a name put together from parts, code
// for an interpreter such as python -c.
func RunsAsRoot(command string, wraps func(program string) bool) bool {
	if script, ok := shellScript(command); ok {
		return RunsAsRoot(script, wraps)
	}
	scan := newRootScan(command, wraps)
	scan.script(command, false, 0)
	if scan.runsRoot() {
		return true
	}
	if scan.broken {
		// The reading may have gone wrong at the quote: each line for itself.
		for _, line := range strings.FieldsFunc(command, func(r rune) bool { return r == '\n' || r == '\r' }) {
			one := newRootScan(line, wraps)
			if one.script(line, false, 0); one.hit {
				return true
			}
		}
	}
	return (scan.other || scan.broken) && partsRunAsRoot(command, scan.wrapper)
}

// partsRunAsRoot cuts the line at every separator, also inside quotes: a text
// that some program is given can be code.
func partsRunAsRoot(command string, wraps func(program string) bool) bool {
	parts := strings.FieldsFunc(command, func(r rune) bool { return strings.ContainsRune(";|&\n\r`(){}", r) })
	for _, part := range parts {
		wrapped, words := false, strings.Fields(part)
		for i, word := range words {
			word = strings.Trim(word, `"'\`)
			name := programName(word)
			if slices.Contains(rootCommandNames, name) {
				return true
			}
			if wrapped {
				continue
			}
			if assigned, _, ok := strings.Cut(word, "="); ok && !strings.ContainsAny(assigned, "/-") {
				continue // NAME=value before the program
			}
			if !wraps(name) || name == "command" && i+1 < len(words) && shellLookup.MatchString(words[i+1]) {
				break
			}
			wrapped = true
		}
	}
	return false
}
