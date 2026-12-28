package connect

import (
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
)

var orderPath = regexp.MustCompile("\x60[^\x60\n]+\x60|\x22[^\x22\n]+\x22|[\\pL\\pN._/-]+")

// OrderedFiles reads project paths and bare filenames at the parent and project root from the order.
// A named path never grants access to another file with the same basename.
func OrderedFiles(folder, order string) []string {
	var files []string
	add := func(file string) {
		if !slices.Contains(files, file) {
			files = append(files, file)
		}
	}
	for _, word := range orderPath.FindAllString(order, -1) {
		code := word[0] == '`' // quotation marks may also hold plain words, such as a label
		if code || word[0] == '"' {
			word = word[1 : len(word)-1]
		} else {
			word = strings.TrimSuffix(word, ".")
		}
		explicit := strings.Contains(word, "/")
		word = strings.TrimPrefix(word, "./")
		if !fs.ValidPath(strings.TrimSuffix(word, "/")) || strings.TrimSuffix(word, "/") == "." || strings.ContainsRune(word, 0) {
			continue
		}
		if !explicit {
			if path.Ext(word) == "" && word != "Makefile" && word != "Dockerfile" && !code {
				continue
			}
			add(path.Join(path.Dir(folder), word))
		}
		add(word)
	}
	return files
}
