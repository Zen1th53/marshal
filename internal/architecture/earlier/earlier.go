package earlier

import (
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// Map is a map: from an earlier Marshal, or the one that Turn makes of it.
type Map struct {
	Parts []Part
	Lines []Line
}

// Part is a piece of the project.
type Part struct {
	ID, Name, Does, Parent string
	// Paths of an earlier map name a file, a folder with all that is in it, or
	// "folder/*" for only the files directly in the folder. Those of Turn are files.
	Paths []string
}

// Line says that one part uses another.
type Line struct {
	ID, From, To, Label string
	Stated              bool
}

// Turn makes a map of today out of an earlier one. files are the files of the
// project now. A part of which no file is left goes, and its lines with it.
func Turn(m Map, files []string) Map {
	ids, taken := map[string]string{}, map[string]bool{}
	parent := map[string]string{}
	for _, p := range m.Parts {
		id := short(p.ID)
		for n := 2; taken[id]; n++ {
			id = short(p.ID) + "-" + strconv.Itoa(n)
		}
		ids[p.ID], taken[id] = id, true
		parent[p.ID] = p.Parent
	}
	depth := func(id string) int { // -1 for a part that lies in itself
		n := 0
		for at := parent[id]; at != ""; at = parent[at] {
			if n++; n > len(m.Parts) {
				return -1
			}
		}
		return n
	}
	type claim struct {
		part  string
		depth int
	}
	claims := map[string]claim{} // by path
	for _, p := range m.Parts {
		d := depth(p.ID)
		if _, known := parent[p.Parent]; d < 0 || !known {
			parent[p.ID] = ""
		}
		for _, at := range p.Paths {
			at = path.Clean(at)
			if had, ok := claims[at]; !ok || d > had.depth {
				claims[at] = claim{p.ID, d}
			}
		}
	}
	own := map[string][]string{}
	for _, f := range files {
		if part := owner(f, func(at string) string { return claims[at].part }); part != "" {
			own[part] = append(own[part], f)
		}
	}
	full := map[string]bool{}
	for id := range own {
		for at := id; at != "" && !full[at]; at = parent[at] {
			full[at] = true
		}
	}
	var out Map
	for _, p := range m.Parts {
		if full[p.ID] {
			out.Parts = append(out.Parts, Part{ID: ids[p.ID], Name: name(p.ID), Does: p.Does, Parent: ids[parent[p.ID]], Paths: own[p.ID]})
		}
	}
	for _, l := range m.Lines {
		if full[l.From] && full[l.To] && l.From != l.To {
			l.From, l.To = ids[l.From], ids[l.To]
			l.ID = l.From + "-to-" + l.To
			if !slices.ContainsFunc(out.Lines, func(x Line) bool { return x.ID == l.ID }) {
				out.Lines = append(out.Lines, l)
			}
		}
	}
	return out
}

// owner is the part that names a file most exactly.
func owner(file string, part func(string) string) string {
	if p := part(file); p != "" {
		return p
	}
	folder := path.Dir(file)
	if p := part(path.Join(folder, "*")); p != "" {
		return p
	}
	for ; ; folder = path.Dir(folder) {
		if p := part(folder); p != "" || folder == "." {
			return p
		}
	}
}

// short makes an id of small letters, digits and hyphens.
func short(id string) string {
	id = strings.Join(strings.FieldsFunc(strings.ToLower(id), func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9')
	}), "-")
	if id == "" {
		return "part"
	}
	return id
}

// name makes a name to read out of an id: "web-shop" is "Web shop".
func name(id string) string {
	words := strings.FieldsFunc(id, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	if len(words) == 0 {
		return id
	}
	first := []rune(words[0])
	first[0] = unicode.ToUpper(first[0])
	words[0] = string(first)
	return strings.Join(words, " ")
}
