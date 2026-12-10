package marshal

import (
	"regexp"
	"strings"
)

var (
	deniedExecutable = regexp.MustCompile(`^("[^"\\\x60\r\n]+"|'[^'\r\n]+'|[^ \t\r\n"'\\\x60;&|<>()]+)(?:[ \t]|$)`)
	deniedProgram    = regexp.MustCompile(`^[A-Za-z0-9_.+][A-Za-z0-9_.+-]*$`)
	deniedSubcommand = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*$`)
)

// DisplayDeniedCommand gives a short summary for a Manual headless denial.
// Only the executable basename and up to two plain words for known programs
// can appear in the summary.
func DisplayDeniedCommand(command, workerTestCommand string) string {
	program, rest := deniedCommandProgram(command)
	if program == "" {
		return "[command] …"
	}
	if !hasDeniedSubcommands(program, workerTestCommand) {
		return program + " …"
	}
	words := []string{program}
	for range 2 {
		rest = strings.TrimLeft(rest, " \t")
		end := strings.IndexAny(rest, " \t")
		if end < 0 {
			end = len(rest)
		}
		word := rest[:end]
		if !deniedSubcommand.MatchString(word) {
			break
		}
		words = append(words, word)
		rest = rest[end:]
	}
	return strings.Join(words, " ") + " …"
}

func deniedCommandProgram(command string) (program, rest string) {
	line, _, _ := strings.Cut(command, "\n")
	line = strings.TrimLeft(line, " \t")
	match := deniedExecutable.FindStringSubmatch(line)
	if match == nil {
		return "", ""
	}
	executable := match[1]
	if executable[0] == '"' || executable[0] == '\'' {
		executable = executable[1 : len(executable)-1]
	}
	program = executable[strings.LastIndexByte(executable, '/')+1:]
	if !deniedProgram.MatchString(program) || program == "." || program == ".." {
		return "", ""
	}
	return program, line[len(match[0]):]
}

func hasDeniedSubcommands(program, workerTestCommand string) bool {
	switch program {
	case "go", "git", "gofmt", "make", "npm", "pnpm", "yarn", "cargo",
		"python", "python3", "pytest", "node", "docker", "kubectl":
		return true
	}
	testProgram, _ := deniedCommandProgram(workerTestCommand)
	return program == testProgram
}
