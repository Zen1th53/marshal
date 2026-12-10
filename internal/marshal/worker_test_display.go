package marshal

import (
	"os"
	"regexp"
	"strings"
)

var (
	testCommandWord = regexp.MustCompile(`"[^"]*"|'[^']*'|[^ \t"']+`)
	privateTestFlag = regexp.MustCompile(`(?i)^--(?:[a-z0-9]+[-_])*(?:token|email|password|secret|api[-_]key)(?:[-_][a-z0-9]+)*$`)
)

// DisplayWorkerTestCommand masks the saved prefix for owner-facing text and records.
func DisplayWorkerTestCommand(command string) string {
	if _, err := ParseWorkerTestPrefix(command); err != nil {
		return "[configured]"
	}
	home, _ := os.UserHomeDir()
	home = strings.TrimRight(home, "/")
	return testCommandWord.ReplaceAllStringFunc(command, func(word string) string {
		var quote string
		if word[0] == '"' || word[0] == '\'' {
			quote, word = word[:1], word[1:len(word)-1]
		}
		flag, _, hasValue := strings.Cut(word, "=")
		if hasValue && privateTestFlag.MatchString(flag) {
			return quote + flag + "=[redacted]" + quote
		}
		parts := strings.Split(word, ":")
		for i, part := range parts {
			prefix := ""
			if !strings.HasPrefix(part, "/") {
				if key, value, ok := strings.Cut(part, "="); ok {
					prefix, part = key+"=", value
				}
			}
			parts[i] = prefix + displayTestHome(part, home)
		}
		return quote + strings.Join(parts, ":") + quote
	})
}

func displayTestHome(path, home string) string {
	if home != "" && (path == home || strings.HasPrefix(path, home+"/")) {
		return "~" + path[len(home):]
	}
	for _, root := range []string{"/home/", "/Users/"} {
		if rest, ok := strings.CutPrefix(path, root); ok {
			name, tail, nested := strings.Cut(rest, "/")
			if name != "" && name != "." && name != ".." {
				if nested {
					return "~/" + tail
				}
				return "~"
			}
		}
	}
	return path
}
