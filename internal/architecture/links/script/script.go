package script

import (
	"context"
	"fmt"
	"path"
	"strings"
)

// Use says that a file uses something of another file.
type Use struct {
	From string
	Line int    // the first line that does so
	Name string // what is used
	To   string
}

// Problem is a file of which not every use is known: the first place, in a sentence.
type Problem struct {
	File string
	Line int // or 0
	Text string
}

// Reader reads files in order and says why one cannot be read.
type Reader = func(ctx context.Context, paths []string, visit func(path string, data []byte, problem string)) error

var endings = map[string]bool{
	".js": true, ".jsx": true, ".mjs": true, ".cjs": true, ".ts": true, ".tsx": true, ".mts": true, ".cts": true,
	".vue": true, ".svelte": true,
}

// Reads reports whether a file is in one of these languages.
func Reads(p string) bool { return endings[path.Ext(p)] && !strings.HasSuffix(p, ".min.js") }

// Scan holds syntax before names are resolved against the project.
type Scan struct {
	found []site
	whole bool
}

// Parse collects the imports of one file.
func Parse(file string, data []byte) Scan {
	found, _, whole := scan(file, string(data))
	return Scan{found, whole}
}

// Read finds the uses between the files among paths. What is not among them, such
// as an installed package, is no use.
func Read(ctx context.Context, paths []string, read Reader, parse func(string, []byte) Scan) ([]Use, []Problem, error) {
	var code []string
	for _, p := range paths {
		if Reads(p) {
			code = append(code, p)
		}
	}
	if len(code) == 0 {
		return nil, nil, nil
	}
	r, err := settle(ctx, paths, read)
	if err != nil {
		return nil, nil, err
	}
	var uses []Use
	var problems []Problem
	err = read(ctx, code, func(file string, data []byte, problem string) {
		if problem != "" {
			problems = append(problems, Problem{File: file, Text: problem})
			return
		}
		parsed := parse(file, data)
		found, whole := parsed.found, parsed.whole
		var first Problem
		more := 0
		wrong := func(line int, say string) {
			if first.Text == "" {
				first = Problem{File: file, Line: line, Text: say}
			} else {
				more++
			}
		}
		seen := map[string]bool{file: true}
		for _, s := range found {
			if s.computed {
				wrong(s.line, fmt.Sprintf("%s, line %d: the computed import path cannot be resolved without running the program", file, s.line))
				continue
			}
			mode := "import"
			if s.require {
				mode = "require"
			}
			to, known := r.resolve(file, s.spec, mode)
			if !known {
				wrong(s.line, fmt.Sprintf("%s, line %d: no matching project file could be identified for %q", file, s.line, s.spec))
			}
			if to == "" || seen[to] {
				continue
			}
			seen[to] = true
			name := s.name
			if name == "" {
				name = path.Base(s.spec)
			}
			uses = append(uses, Use{From: file, Line: s.line, Name: name, To: to})
		}
		if !whole {
			wrong(0, file+" could not be read to its end, so not everything that it uses is known")
		}
		if first.Text != "" {
			if more > 0 {
				if more == 1 {
					first.Text += " (one more unresolved import)"
				} else {
					first.Text += fmt.Sprintf(" (%d more unresolved imports)", more)
				}
			}
			first.Text += "."
			problems = append(problems, first)
		}
	})
	return uses, problems, err
}

// scan collects inline imports and external scripts from the same tags.
func scan(file, text string) ([]site, string, bool) {
	var masked string
	var whole bool
	var sources []site
	switch ext := path.Ext(file); ext {
	case ".vue", ".svelte":
		masked, sources, whole = maskScripts(text)
	case ".js", ".jsx", ".tsx":
		masked, whole = maskCode(text, true)
		if !whole && ext == ".js" {
			masked, whole = maskCode(text, false)
		}
	default:
		masked, whole = maskCode(text, false)
	}
	return append(sites(file, text, masked), sources...), masked, whole
}
