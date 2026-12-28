package connect

import (
	"context"
	"path"
	"regexp"
	"slices"
	"strings"
)

// A parent can load a branch by a name that its code puts together, such as missing + '/index.js',
// and use what the branch defines for all. No import names the branch then.

var madeForAll = regexp.MustCompile(`\b(?:window|globalThis|self|module\.exports|exports)\.([\w$]+)\s*=[^=]`)
var defined = regexp.MustCompile(`(?m)^(?:export\s+)?(?:default\s+)?(?:async\s+)?(?:function\*?|class|const|let|var|def)\s+([\w$]+)`)

// offers are the names that the files of the branch define for others.
func offers(ctx context.Context, git Git, top, sub, folder, commit string) (names []string) {
	found, _, code := git(ctx, top, "grep", "-l", "-z", "-I", "-F", "-e", "", commit, "--", ":(literal)"+sub+folder)
	if code != 0 {
		return nil
	}
	for _, name := range strings.Split(found, "\x00") {
		file := strings.TrimPrefix(strings.TrimPrefix(name, commit+":"), sub)
		if !strings.HasPrefix(file, folder+"/") || !source(file) {
			continue
		}
		text, _, code := git(ctx, top, "show", commit+":"+sub+file)
		if code != 0 {
			continue
		}
		text = withoutComments(file, text)
		for _, re := range []*regexp.Regexp{madeForAll, defined} {
			for _, name := range re.FindAllStringSubmatch(text, -1) {
				names = append(names, name[1])
			}
		}
	}
	return names
}

// naming counts the texts in the code of a file that name the folder of the branch or a file in it.
// An import does not count, and words to read, such as 'Your order', do not either.
func naming(file, text, folder string) (count int) {
	if path.Ext(file) == ".go" {
		return 0 // an import of Go always names the branch
	}
	text = withoutImports(withoutComments(file, text))
	for _, re := range []*regexp.Regexp{shortText, template} {
		for _, literal := range re.FindAllString(text, -1) {
			literal = inTemplate.ReplaceAllString(literal[1:len(literal)-1], "")
			if !strings.ContainsAny(literal, " \t\n<>") && slices.Contains(strings.Split(literal, "/"), path.Base(folder)) {
				count++
			}
		}
	}
	return count
}

func withoutImports(text string) string {
	for _, re := range []*regexp.Regexp{scriptExport, scriptImport, scriptRequire, pythonFrom, pythonImport} {
		text = re.ReplaceAllString(text, ";")
	}
	return text
}

// usesOffered reports whether the code of a file uses one of these names and does not define it.
func usesOffered(file, text string, offered []string) bool {
	code := shortText.ReplaceAllString(withoutImports(withoutComments(file, text)), ";")
	code = template.ReplaceAllStringFunc(code, func(s string) string { return strings.Join(inTemplate.FindAllString(s, -1), ";") })
	var own []string
	for _, found := range defined.FindAllStringSubmatch(code, -1) {
		own = append(own, found[1])
	}
	for _, at := range identifier.FindAllStringIndex(code, -1) {
		name, after := code[at[0]:at[1]], strings.TrimSpace(code[at[1]:])
		if slices.Contains(offered, name) && !slices.Contains(own, name) && !strings.HasPrefix(after, ":") &&
			(!strings.HasPrefix(after, "=") || strings.HasPrefix(after, "==")) {
			return true
		}
	}
	return false
}
