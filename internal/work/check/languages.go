package check

import (
	"path"
	"regexp"
	"slices"
	"strings"
)

var languages = map[string]string{
	".go": "Go", ".ts": "TypeScript", ".tsx": "TypeScript", ".mts": "TypeScript", ".cts": "TypeScript",
	".js": "JavaScript", ".jsx": "JavaScript", ".mjs": "JavaScript", ".cjs": "JavaScript",
	".py": "Python", ".rs": "Rust", ".java": "Java", ".kt": "Kotlin", ".cs": "C#", ".rb": "Ruby", ".php": "PHP", ".swift": "Swift",
	".c": "C", ".h": "C", ".cc": "C++", ".cpp": "C++", ".hpp": "C++", ".vue": "Vue", ".svelte": "Svelte",
}

// Unread are the languages of these files that are not among those a compiler has read.
func Unread(files, read []string) (left []string) {
	for _, file := range files {
		if l := languages[strings.ToLower(path.Ext(file))]; l != "" && !slices.Contains(read, l) && !slices.Contains(left, l) {
			left = append(left, l)
		}
	}
	slices.Sort(left)
	return left
}

// place is the beginning of a line of a compiler: a file and where in it something is wrong.
var place = regexp.MustCompile(`(?m)^(?:vet: )?(?:\./)?([^\s:()][^:()\n]*\.\w+)(?::\d+|\(\d+,)`)

// Named are the files in which a compiler found something wrong.
func Named(output string) (files []string) {
	for _, found := range place.FindAllStringSubmatch(output, -1) {
		if !slices.Contains(files, found[1]) {
			files = append(files, found[1])
		}
	}
	return files
}
