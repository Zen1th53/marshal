package guard

import (
	"io/fs"
	"path"
	"slices"
	"strings"
)

type File struct {
	Data   string
	Mode   fs.FileMode
	Source bool
}

type Use struct {
	File                   string
	Line                   int
	Name, Folder, External string
}

type Snapshot struct {
	Files map[string]File
	Uses  []Use
}

type Finding struct {
	File              string
	Line              int
	Problem, Father   string
	Existing, Unknown bool
}

func Valid(p string) bool {
	return fs.ValidPath(p) && !strings.ContainsAny(p, "\\\x00\r\n") && !strings.Contains(p, ":")
}

func within(p, dir string) bool { return dir == "." || p == dir || strings.HasPrefix(p, dir+"/") }

// Match occurrences, not line numbers. Moving a line keeps an old break,
// adding another import of the same target introduces a new break.
type identity struct{ file, problem, detail string }

func Check(root, reserved string, before, after Snapshot) []Finding {
	if !Valid(root) || !Valid(reserved) {
		return []Finding{{Unknown: true, Problem: "Could not check the tree or reserved folder."}}
	}
	var out []Finding
	old := map[identity]int{}
	if len(before.Files) > 0 {
		before.inspect(root, func(f Finding, detail string) { old[identity{f.File, f.Problem, detail}]++ })
	}
	after.inspect(root, func(f Finding, detail string) {
		key := identity{f.File, f.Problem, detail}
		if old[key] > 0 {
			old[key]--
			f.Existing = true
		}
		out = append(out, f)
	})
	// The union covers both names of a rename and mode-only changes.
	for p := range before.Files {
		if _, ok := after.Files[p]; !ok && (!within(p, reserved) || p == reserved) {
			out = append(out, Finding{File: p, Problem: "Deleted outside the reserved folder."})
		}
	}
	for p, f := range after.Files {
		b, ok := before.Files[p]
		if (!ok || b.Data != f.Data || b.Mode != f.Mode) && (!within(p, reserved) || p == reserved) {
			out = append(out, Finding{File: p, Problem: "Changed outside the reserved folder."})
		}
	}
	slices.SortFunc(out, func(a, b Finding) int {
		if a.Existing != b.Existing {
			if a.Existing {
				return 1
			}
			return -1
		}
		if a.File != b.File {
			return strings.Compare(a.File, b.File)
		}
		if a.Line != b.Line {
			return a.Line - b.Line
		}
		return strings.Compare(a.Problem, b.Problem)
	})
	return out
}

func (s Snapshot) inspect(root string, report func(Finding, string)) {
	cards := s.cards(root, report)
	var lines []string
	var last string
	for _, u := range s.Uses {
		from, to := path.Dir(u.File), u.Folder
		f := Finding{File: u.File, Line: u.Line}
		detail := u.Name
		switch {
		case u.External != "":
			head, _, _ := strings.Cut(address(root, from), "/")
			if Valid(u.External) && within(from, root) && from != root && cards[path.Join(root, head)].allows(u.External) {
				continue
			}
			f.Problem = "External dependency is not listed by the branch head."
		case to == "":
			f.Unknown = true
			f.Problem = "Could not check this import."
			if u.Line > 0 {
				if last != u.File {
					last = u.File
					lines = strings.Split(s.Files[u.File].Data, "\n")
				}
				if u.Line <= len(lines) {
					detail += "\n" + strings.TrimSpace(lines[u.Line-1])
				}
			} else {
				f.Problem = "Could not check " + u.Name + "."
				detail += s.Files[u.File].Data
			}
		case from == to:
			continue
		case !within(to, root) || !within(from, root):
			f.Problem = "Import crosses the tree boundary."
		case path.Dir(to) == from && to != root:
			continue
		case within(from, to):
			f.Problem = "Upward import of " + to + "."
		case within(to, from):
			f.Problem = "Import skips a level to " + to + "."
		default:
			f.Problem = "Sideways import of " + to + "."
		}
		if to != "" && to != root && within(to, root) {
			f.Father = path.Dir(to)
		}
		report(f, detail)
	}
}
