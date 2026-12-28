package connect

import (
	"path"
	"regexp"
	"strings"
)

// The names of a list can stand in brackets, or go on after a broken line.
var pythonFrom = regexp.MustCompile(`(?m)^[ \t]*from[ \t]+([\w.]+)[ \t]+import[ \t]+(\([^)]*\)|(?:[^\n\\;]|\\\r?\n)+)`)
var pythonImport = regexp.MustCompile(`(?m)^[ \t]*import[ \t]+(` + pythonModule + `(?:[ \t]*,[ \t]*` + pythonModule + `)*)[ \t]*(?:;|\r?$)`)
var pythonModules = regexp.MustCompile(`([\w.]+)(?:[ \t]+as[ \t]+(\w+))?`)

const pythonModule = `[\w.]+(?:[ \t]+as[ \t]+\w+)?`

// pythonNames gives the names under which a Python file has the branch, or something of it. A
// module that is imported whole is used by its path, such as tools.stars.
func pythonNames(text string, leads leading) (names []string) {
	for _, found := range pythonFrom.FindAllStringSubmatch(text, -1) {
		module := found[1]
		whole := leads(module)
		if !strings.HasSuffix(module, ".") {
			module += "."
		}
		for _, name := range pythonModules.FindAllStringSubmatch(found[2], -1) {
			switch {
			case !whole && !leads(module+name[1]): // it is another module of the same package
			case name[2] != "":
				names = append(names, name[2])
			default:
				names = append(names, name[1])
			}
		}
	}
	for _, found := range pythonImport.FindAllStringSubmatch(text, -1) {
		for _, module := range pythonModules.FindAllStringSubmatch(found[1], -1) {
			if !leads(module[1]) {
				continue
			}
			if module[2] != "" {
				names = append(names, module[2])
				continue
			}
			parts := strings.Split(module[1], ".")
			for i := range parts { // a file of the branch also gives the branch
				if part := strings.Join(parts[:i+1], "."); leads(part) {
					names = append(names, part)
					break
				}
			}
		}
	}
	return names
}

// pythonLeads tells which modules a Python file finds in the branch. A file of the parent can name
// the package from a folder above the project or below it. For any other file only a path counts
// that surely leads there.
func pythonLeads(file, folder string, parent bool) leading {
	return func(module string) bool {
		rest := strings.TrimLeft(module, ".")
		at := strings.ReplaceAll(rest, ".", "/")
		if up := len(module) - len(rest); up > 0 {
			from := path.Dir(file)
			for range up - 1 {
				from = path.Dir(from)
			}
			at = path.Join(from, at)
			parent = false
		}
		if at == folder || strings.HasPrefix(at, folder+"/") {
			return true
		}
		if !parent {
			return false
		}
		for ; at != "." && at != ""; at = path.Dir(at) {
			if strings.HasSuffix(at, "/"+folder) || strings.HasSuffix(folder, "/"+at) && path.Base(at) == path.Base(folder) {
				return true
			}
		}
		return false
	}
}

// The code in an f-string is no text.
var pythonFormat = regexp.MustCompile("(?s)\\b[fF][rR]?(?:\"\"\".*?\"\"\"|\x27\x27\x27.*?\x27\x27\x27)|\\b[fF][rR]?(?:\"(?:\\\\.|[^\"\\\\\n])*\"|\x27(?:\\\\.|[^\x27\\\\\n])*\x27)")
var inFormat = regexp.MustCompile(`\{([^{}]*)\}`)

func withFormats(text string) string {
	return pythonFormat.ReplaceAllStringFunc(text, func(s string) string {
		code := ";"
		for _, found := range inFormat.FindAllStringSubmatch(strings.NewReplacer("{{", "", "}}", "").Replace(s), -1) {
			code += "(" + found[1] + ");"
		}
		return code
	})
}
