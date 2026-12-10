package marshal

import (
	"errors"
	"path/filepath"
	"strings"
)

// ParseWorkerTestPrefix reads plain command words, allowing quotes around a
// complete word. The saved spelling is used in briefs and shell permissions.
func ParseWorkerTestPrefix(raw string) ([]string, error) {
	invalid := errors.New("worker-test-command needs a plain command prefix")
	if strings.ContainsAny(raw, "\r\n\x00;&|<>()*?[]{}$`\\") {
		return nil, invalid
	}
	var words []string
	for rest := strings.Trim(raw, " \t"); rest != ""; rest = strings.TrimLeft(rest, " \t") {
		if quote := rest[0]; quote == '"' || quote == '\'' {
			word, tail, ok := strings.Cut(rest[1:], string(quote))
			if !ok || tail != "" && tail[0] != ' ' && tail[0] != '\t' {
				return nil, invalid
			}
			words = append(words, word)
			rest = tail
			continue
		}
		end := strings.IndexAny(rest, " \t")
		if end < 0 {
			end = len(rest)
		}
		word := rest[:end]
		if strings.ContainsAny(word, "\"'") {
			return nil, invalid
		}
		words = append(words, word)
		rest = rest[end:]
	}
	if len(words) != 0 && words[0] == "" {
		return nil, invalid
	}
	return words, nil
}

// WorkerTestExecutables returns equivalent spellings of an executable under
// the worker's home. Paths outside that home have no aliases.
func WorkerTestExecutables(executable, home string) []string {
	home = strings.TrimRight(home, "/")
	if !filepath.IsAbs(home) {
		return nil
	}
	path, ok := strings.CutPrefix(executable, home+"/")
	if !ok {
		path, ok = strings.CutPrefix(executable, "~/")
	}
	if !ok || path == "" {
		return nil
	}
	return []string{home + "/" + path, "~/" + path, "$HOME/" + path}
}

// WorkerTestCommandForms renders the executable aliases for a shell, keeping
// the configured arguments verbatim. The first form is suitable for a brief.
func WorkerTestCommandForms(command, home string) []string {
	words, err := ParseWorkerTestPrefix(command)
	if err != nil || len(words) == 0 {
		return nil
	}
	programs := WorkerTestExecutables(words[0], home)
	if len(programs) == 0 {
		return nil
	}
	// The same prefix restrictions apply to the home-derived absolute path.
	absolutePath := quoteTestExecutable(programs[0])
	if _, err := ParseWorkerTestPrefix(absolutePath); err != nil {
		return nil
	}
	raw := strings.TrimLeft(command, " \t")
	end := len(words[0])
	if raw[0] == '"' || raw[0] == '\'' {
		end += 2
	}
	tail := raw[end:]
	absolute := absolutePath + tail
	if words[0] == programs[0] {
		absolute = command
	}
	dollar := programs[2]
	if absolutePath != programs[0] {
		dollar = `"` + strings.ReplaceAll(dollar, `"`, `\"`) + `"`
	}
	return []string{
		absolute,
		"~/" + quoteTestExecutable(programs[1][2:]) + tail,
		dollar + tail,
	}
}

func quoteTestExecutable(path string) string {
	if strings.ContainsRune(path, '"') {
		return "'" + path + "'"
	}
	if strings.ContainsAny(path, " \t'") {
		return `"` + path + `"`
	}
	return path
}
