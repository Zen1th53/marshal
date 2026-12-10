package marshal

import (
	"os"
	"regexp"
	"strings"
)

var (
	testCommandWord = regexp.MustCompile(`"[^"]*"|'[^']*'|[^ \t"']+`)
	replyWord       = regexp.MustCompile(`"[/-][^"\r\n]*"|'[/-][^'\r\n]*'|[^\s"'=\x60(){}<>|;&]+=(?:"[^"\r\n]*"|'[^'\r\n]*')|[^\s"'\x60(){}<>|;&]+`)
	privateTestFlag = regexp.MustCompile(`(?i)^--(?:[a-z0-9]+[-_])*(?:token|email|password|secret|api[-_]key)(?:[-_][a-z0-9]+)*$`)
	workerEmail     = regexp.MustCompile(`[\pL\pN._%+-]+@[\pL\pN.-]+\.[\pL]{2,}`)
)

// DisplayWorkerTestCommand masks the saved prefix for owner-facing text and records.
func DisplayWorkerTestCommand(command string) string {
	if _, err := ParseWorkerTestPrefix(command); err != nil {
		return "[configured]"
	}
	return maskWorkerDisplay(command, testCommandWord)
}

// DisplayWorkerReply applies the settings display masks to command words in prose.
func DisplayWorkerReply(reply string) string {
	return maskWorkerDisplay(reply, replyWord)
}

func maskWorkerDisplay(text string, words *regexp.Regexp) string {
	home, _ := os.UserHomeDir()
	home = strings.TrimRight(home, "/")
	masked := words.ReplaceAllStringFunc(text, func(word string) string {
		var quote string
		if word[0] == '"' || word[0] == '\'' {
			quote, word = word[:1], word[1:len(word)-1]
		}
		key, value, hasValue := strings.Cut(word, "=")
		if hasValue && privateTestFlag.MatchString(key) {
			return quote + key + "=[redacted]" + quote
		}
		if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
			maskedPath := displayTestHome(value[1:len(value)-1], home)
			return quote + key + "=" + value[:1] + maskedPath + value[:1] + quote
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
		maskedWord := strings.Join(parts, ":")
		// A reply can quote a whole command beginning with an absolute path.
		// Scan the contents too so its later arguments receive the same masks.
		if words == replyWord && quote != "" && strings.ContainsAny(maskedWord, " \t") {
			maskedWord = maskWorkerDisplay(maskedWord, words)
		}
		return quote + maskedWord + quote
	})
	return workerEmail.ReplaceAllString(masked, "<email>")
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
