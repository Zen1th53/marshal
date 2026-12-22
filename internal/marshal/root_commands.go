package marshal

import (
	"encoding/json"
	"fmt"
	"path"
	"strings"
)

// RootCommandRefusal is what the owner and the agent read when an agent's
// request to run a command as root is refused. No approval changes it.
const RootCommandRefusal = "Marshal never runs commands as root. If you need this command, run it yourself in your own terminal."

// rootCommandNames switch to root for the command after them.
var rootCommandNames = []string{"sudo", "doas"}

// rootCommandDirs are where they are installed. agy matches a command rule
// against the name as typed, so /usr/bin/sudo needs a rule of its own.
var rootCommandDirs = []string{"/usr/bin", "/bin", "/usr/local/bin", "/opt/homebrew/bin", "/run/wrappers/bin"}

// RootCommandPrograms are the spellings a provider's deny rules name: the bare
// names, then their full paths.
func RootCommandPrograms() []string {
	programs := append([]string(nil), rootCommandNames...)
	for _, name := range rootCommandNames {
		for _, dir := range rootCommandDirs {
			programs = append(programs, dir+"/"+name)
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

// RunsAsRoot reports a shell command line that starts sudo or doas, alone or
// as one part of a chain, by name or by path. wraps names the programs that
// run a command given in their arguments (env, bash -c); every word after one
// of them is looked at too. It may be nil.
func RunsAsRoot(command string, wraps func(program string) bool) bool {
	parts := strings.FieldsFunc(command, func(r rune) bool { return strings.ContainsRune(";|&\n\r`(){}", r) })
	for _, part := range parts {
		wrapped := false
		for _, word := range strings.Fields(part) {
			word = strings.Trim(word, `"'\`)
			name := strings.ToLower(path.Base(word))
			for _, root := range rootCommandNames {
				if name == root {
					return true
				}
			}
			if wrapped {
				continue
			}
			if assigned, _, ok := strings.Cut(word, "="); ok && !strings.ContainsAny(assigned, "/-") {
				continue // NAME=value before the program
			}
			if wraps == nil || !wraps(name) {
				break
			}
			wrapped = true
		}
	}
	return false
}
