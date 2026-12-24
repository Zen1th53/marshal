package script

import (
	"context"
	"fmt"
	"path"
	"regexp"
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

// outside is a component's script that lies in a file of its own.
var outside = regexp.MustCompile(`<script\b[^>]*\ssrc=["']([^"']+)["']`)

// Read finds the uses between the files among paths. What is not among them, such
// as an installed package, is no use.
func Read(ctx context.Context, paths []string, read Reader) ([]Use, []Problem, error) {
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
		text, ending := string(data), path.Ext(file)
		masked, whole := mask(ending, text)
		found := sites(file, text, masked)
		if ending == ".vue" || ending == ".svelte" {
			for _, m := range outside.FindAllStringSubmatchIndex(text, -1) {
				found = append(found, site{line: 1 + strings.Count(text[:m[2]], "\n"), spec: text[m[2]:m[3]]})
			}
		}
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
				wrong(s.line, fmt.Sprintf("%s, line %d: what is loaded is only known when the program runs (%s)", file, s.line, s.spec))
				continue
			}
			to, known := r.resolve(file, s.spec)
			if !known {
				wrong(s.line, fmt.Sprintf("%s, line %d: no single file of the project was found for %q", file, s.line, s.spec))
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
				first.Text += fmt.Sprintf("; %d more like it", more)
			}
			first.Text += "."
			problems = append(problems, first)
		}
	})
	return uses, problems, err
}

// mask leaves only the code of a file. In plain JavaScript, tags are only tried.
func mask(ending, text string) (string, bool) {
	switch ending {
	case ".vue", ".svelte":
		return maskScripts(text)
	case ".js", ".jsx", ".tsx":
		if masked, ok := maskCode(text, true); ok || ending != ".js" {
			return masked, ok
		}
	}
	return maskCode(text, false)
}
