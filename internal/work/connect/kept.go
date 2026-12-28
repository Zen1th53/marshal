package connect

import (
	"encoding/json"
	"path"
	"regexp"
	"slices"
	"strings"
)

// Lost means that a connection took out what another branch had connected in the same file.
type Lost struct{ File, Branch string }

func (l Lost) Error() string {
	return "The connection took the use of " + l.Branch + " out of " + l.File + ", which was connected before and was not asked to go. Try connecting again, or send the work back."
}

// Now is told to the one who connects: between the request and its connection the file moves on.
const Now = "The requests can describe an older version of a file. Read each file as it is now. What it does for other branches stays: combine the new call with their calls. Change nothing for a request that is fulfilled already. The whole project has to build and its tests have to compile afterwards: files outside the requests call what they called before, so change the arguments or results of a function that they use only where a request asks for that. What the work in this copy has made stays: when it gave a function other inputs, change the calls and not the function."

// uses counts what a source file does with a branch. An import, a comment, a text or a type
// alone uses nothing.
func uses(file, text, folder string) map[string]int {
	return usesOf(file, text, fromParent(file, folder))
}

func usesOf(file, text string, leads leading) map[string]int {
	if path.Ext(file) == ".go" {
		found, _ := goUses(file, text, leads)
		return found
	}
	return handedOn(withoutComments(file, text), leads)
}

func withoutComments(file, text string) string {
	if path.Ext(file) == ".py" {
		return pythonComments.ReplaceAllString(text, "")
	}
	return comments.ReplaceAllString(text, "")
}

var fileName = regexp.MustCompile(`[\w$@.-]*/[\w$@./-]*|\b[\w-]+\.(?:json|html|css|md|go|rs|py|rb|java|cpp|c|swift|[cm]?[jt]sx?)\b`)
var shorthand = regexp.MustCompile(`(?i)\b(?:e\.g|i\.e)\b`)
var codeName = regexp.MustCompile(`([A-Za-z_$][\w$]*)\(|\w\.([A-Za-z_$][\w$]*)|\b([a-z]+[A-Z][\w$]*)`)

// inPlace reports whether every function that the request writes as code stands in the file.
func inPlace(file, text, request string) bool {
	text = withoutComments(file, text)
	code := map[string]bool{}
	for _, name := range identifier.FindAllString(shortText.ReplaceAllString(text, ";"), -1) {
		code[name] = true
	}
	for _, found := range codeName.FindAllStringSubmatch(fileName.ReplaceAllString(shorthand.ReplaceAllString(request, " "), " "), -1) {
		if name := found[1] + found[2] + found[3]; !code[name] {
			return false
		}
	}
	return true
}

// asksToList reports whether a request for a card is about naming the branch in it.
func asksToList(request, folder string) bool {
	_, edit, _ := strings.Cut(request, "node.json")
	return strings.Contains(strings.ToLower(edit), "child") || strings.Contains(edit, path.Base(folder))
}

var takesOut = regexp.MustCompile(`(?i)\b(?:instead of|replac\w+|remov\w+|drop\w*|delet\w+)\b.*`)

// lost names another branch of the same parent that the file used before and uses less now, unless
// a request asks for that.
func lost(file, before, after, folder string, card []byte, requests []string) string {
	var listing struct{ Children []string }
	_ = json.Unmarshal(card, &listing) // without a card there is no other branch to look for
	for _, child := range listing.Children {
		if child == path.Base(folder) {
			continue
		}
		branch := path.Join(path.Dir(folder), child)
		old, now := uses(file, before, branch), uses(file, after, branch)
		var had, has int
		for _, count := range old {
			had += count
		}
		for _, count := range now {
			has += count
		}
		for name := range old {
			asked := slices.ContainsFunc(requests, func(request string) bool {
				gone := takesOut.FindString(request)
				return strings.Contains(gone, name) || strings.Contains(gone, child)
			})
			// The same use under another name is still there.
			if now[name] == 0 && has < had && !asked {
				return branch
			}
		}
	}
	return ""
}

var called = regexp.MustCompile(`([\w$.]+)\s*\(`)

// keepsCalls reports whether a file still declares and calls every function as often as before. A
// change that only brings a call up to date does.
func keepsCalls(file, before, after string) bool {
	count := func(text string) map[string]int {
		calls := map[string]int{}
		for _, found := range called.FindAllStringSubmatch(shortText.ReplaceAllString(withoutComments(file, text), ";"), -1) {
			calls[found[1]]++
		}
		return calls
	}
	now := count(after)
	for name, n := range count(before) {
		if now[name] < n {
			return false
		}
	}
	return true
}
