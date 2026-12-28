package create

import (
	"fmt"
	"path"
	"slices"
	"strings"
)

// mostListed is how much of the question the list of files may take. Above it,
// folders are listed without the names of their files.
const mostListed = 150_000

const rules = `Divide this software project into the parts that a person would draw to explain it.
Read the code where the names are not enough. Change nothing in the project.

Answer with one JSON object and nothing else:
{"title": "...", "parts": [{"id": "small-letters-and-hyphens", "name": "...", "does": "one plain sentence", "parent": "id of the part it lies in, or empty", "files": ["folder/", "folder/file.go"]}],
 "areas": [{"id": "...", "name": "...", "parts": ["id"]}]}

Rules:
- "files" names folders (everything in them, with a closing slash) and files of the list below, exactly as written there. The nearest claim wins: a file named alone is taken out of its folder.
- Every code file belongs to exactly one part. Every part has files, itself or in the parts inside it.
- Between 4 and 12 parts on one level; use "parent" when there would be more.
- Group and name the parts. Marshal draws a link when a file in one part imports code from another, even when one part is inside the other. A script launching a program does not count as an import.
- "areas" group parts that belong together, such as everything the user sees; leave them empty when there are none.
- Write "name" and "does" for a person who does not know the code.
`

func write(o Order) string {
	var b strings.Builder
	b.WriteString(rules)
	now := map[string]string{} // file to its part on the map before
	if o.Before != nil {
		fmt.Fprintf(&b, "\nThere is a map already, %q. Keep its parts and their ids wherever they still fit. Its parts:\n", o.Before.Title)
		for _, p := range o.Before.Parts {
			fmt.Fprintf(&b, "- %s: %s. %s", p.ID, p.Name, p.Does)
			if p.Parent != "" {
				b.WriteString(" It lies in " + p.Parent + ".")
			}
			b.WriteByte('\n')
			for _, f := range p.Files {
				now[f] = p.ID
			}
		}
		for _, a := range o.Before.Areas {
			fmt.Fprintf(&b, "- area %s: %s (%s)\n", a.ID, a.Name, strings.Join(a.Parts, ", "))
		}
	}
	if o.Wish != "" {
		b.WriteString(`If the user requests connections other than imports, include "links": [{"from":"part id","to":"part id","label":"how they relate"}]. Marshal marks these as stated connections.`)
		if o.Before != nil && len(o.Before.Lines) > 0 {
			b.WriteString("\nReturn the full list of stated links, keeping those the user did not ask to change. Return an empty list only to remove them all. Current stated links:\n")
			for _, l := range o.Before.Lines {
				fmt.Fprintf(&b, "- %s to %s: %q\n", l.From, l.To, l.Label)
			}
		}
		b.WriteString("\nThe user wants: " + o.Wish + "\n")
	} else if o.Before != nil {
		b.WriteString("\nBring the map up to date with the code.\n")
	}
	list := listed(o, now, true)
	if len(list) > mostListed {
		list = listed(o, now, false)
	}
	b.WriteString("\nThe project, folder by folder:\n" + list)
	return b.String()
}

func listed(o Order, now map[string]string, withFiles bool) string {
	type folder struct {
		files, uses, parts []string
	}
	folders := map[string]*folder{}
	var order []string
	for _, f := range o.Files {
		dir := path.Dir(f)
		if folders[dir] == nil {
			folders[dir] = &folder{}
			order = append(order, dir)
		}
		d := folders[dir]
		d.files = append(d.files, f)
		if id := now[f]; !slices.Contains(d.parts, id) {
			d.parts = append(d.parts, id)
		}
	}
	for _, u := range o.Uses {
		from, to := path.Dir(u.From), path.Dir(u.To[0])
		if d := folders[from]; d != nil && from != to && !slices.Contains(d.uses, to) {
			d.uses = append(d.uses, to)
		}
	}
	slices.Sort(order)
	var b strings.Builder
	for _, dir := range order {
		d := folders[dir]
		fmt.Fprintf(&b, "%s/ (%d files)", dir, len(d.files))
		split := len(d.parts) > 1 // each file then says where it is
		if len(d.parts) == 1 && d.parts[0] != "" {
			b.WriteString(", now in " + d.parts[0])
		}
		if len(d.uses) > 0 {
			b.WriteString(", uses " + strings.Join(d.uses, " "))
		}
		if withFiles || split {
			b.WriteByte(':')
			for _, f := range d.files {
				b.WriteString(" " + path.Base(f))
				if split && now[f] != "" {
					b.WriteString("[" + now[f] + "]")
				}
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}
