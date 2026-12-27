package lookup

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path"
	"strings"
)

// Page says which part of a long answer is wanted.
type Page struct{ Offset, Limit int }

const (
	usualLimit = 20
	mostLimit  = 200
	mostFound  = 2000 // plain search stops here
	mostLines  = 200  // of one place; the rest is asked for with Lines
)

// Place is one exact place in the code.
type Place struct {
	File     string
	From, To int
	Name     string // what is there, or why the file is named
	Kind     string // "function", "type", "use", "file", ...
	Text     string // the lines From to To
	Cut      bool   // Text ends early: the place is longer than 200 lines
}

// Answer is one page of places.
type Answer struct {
	Places []Place
	Total  int
	Next   int    // the offset of the next page, or 0
	Note   string // a plain sentence about the limits of this answer, or ""

	offset int
}

// Find returns the definitions of a name.
func (x *Index) Find(ctx context.Context, name string, page Page) (Answer, error) {
	return x.answer(ctx, page, true, func(db *sql.DB) ([]Place, string, error) {
		found, err := defined(ctx, db, name)
		return found, "", err
	})
}

func defined(ctx context.Context, db *sql.DB, name string) ([]Place, error) {
	name, owner := splitName(name)
	return places(ctx, db, `SELECT path, line, end_line, name, kind, receiver, places FROM entries JOIN files ON files.id=file_id
WHERE name=? AND (?='' OR receiver=?) AND kind IN `+definitions+` ORDER BY path, line`, name, owner, owner)
}

// Uses returns every line on which a name is used.
func (x *Index) Uses(ctx context.Context, name string, page Page) (Answer, error) {
	name, _ = splitName(name)
	return x.answer(ctx, page, true, func(db *sql.DB) ([]Place, string, error) {
		found, err := places(ctx, db, `SELECT path, line, end_line, name, kind, receiver, places FROM entries JOIN files ON files.id=file_id
WHERE name=? AND kind='use' ORDER BY path`, name)
		return found, "These are all places with this name; another thing of the same name is among them too.", err
	})
}

// splitName lets "Type.Method" be asked for as people write it.
func splitName(name string) (last, owner string) {
	name = strings.TrimSpace(name)
	if i := strings.LastIndex(name, "."); i >= 0 {
		return name[i+1:], strings.Trim(name[:i], "(*)")
	}
	return name, ""
}

// Search looks for plain text in names, paths and lines, without regard to
// capital letters. Definitions come first, then files, then lines.
func (x *Index) Search(ctx context.Context, text string, page Page) (Answer, error) {
	text = strings.ToLower(strings.TrimSpace(text))
	if text == "" {
		return Answer{}, errors.New("say what to search for")
	}
	return x.answer(ctx, page, true, func(db *sql.DB) ([]Place, string, error) {
		found, err := places(ctx, db, `SELECT path, line, end_line, name, kind, receiver, places FROM entries JOIN files ON files.id=file_id
WHERE instr(lower(name), ?)>0 AND kind IN `+definitions+` ORDER BY path, line LIMIT ?`, text, mostFound)
		if err != nil {
			return nil, "", err
		}
		named, err := places(ctx, db, `SELECT path, 1, 1, path, 'file', '', '' FROM files
WHERE instr(lower(path), ?)>0 AND lines>0 ORDER BY path LIMIT ?`, text, mostFound)
		if err != nil {
			return nil, "", err
		}
		found = append(found, named...)
		type spot struct {
			file string
			line int
		}
		seen := map[spot]bool{}
		for _, p := range found {
			seen[spot{p.File, p.From}] = true
		}
		all, err := strs(ctx, db, "SELECT path FROM files WHERE lines>0 ORDER BY path")
		if err != nil {
			return nil, "", err
		}
		for _, file := range all {
			if err := ctx.Err(); err != nil {
				return nil, "", err
			}
			data, err := x.needs.Read(file)
			if err != nil || !strings.Contains(strings.ToLower(string(data)), text) {
				continue
			}
			for n, line := range strings.Split(string(data), "\n") {
				if !strings.Contains(strings.ToLower(line), text) || seen[spot{file, n + 1}] {
					continue
				}
				if len(found) >= mostFound {
					return found, fmt.Sprintf("There are more than %d places; search for something more exact.", mostFound), nil
				}
				found = append(found, Place{File: file, From: n + 1, To: n + 1, Kind: "line"})
			}
		}
		return found, "", nil
	})
}

// Related returns the files that belong to the work on a file: those beside it,
// those it imports and those that import it.
func (x *Index) Related(ctx context.Context, file string, page Page) (Answer, error) {
	return x.answer(ctx, page, true, func(db *sql.DB) ([]Place, string, error) {
		var lang string
		err := db.QueryRowContext(ctx, "SELECT language FROM files WHERE path=?", file).Scan(&lang)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, "", fmt.Errorf("%s is not a file of this project", file)
		}
		if err != nil {
			return nil, "", err
		}
		var found []Place
		seen := map[string]bool{file: true}
		add := func(p Place, why string) {
			if !seen[p.File] {
				seen[p.File] = true
				p.Name, p.Kind = why, "file"
				found = append(found, p)
			}
		}
		// top is a file's first telling line: its package clause, or line 1.
		const top = `SELECT path, COALESCE((SELECT line FROM entries WHERE file_id=files.id AND kind='package'), 1),
COALESCE((SELECT line FROM entries WHERE file_id=files.id AND kind='package'), 1), path, 'file', '', '' FROM files WHERE lines>0 `
		beside, err := places(ctx, db, top+"AND rtrim(path, replace(path, '/', ''))=? ORDER BY path", folderOf(file))
		if err != nil {
			return nil, "", err
		}
		stem := strings.TrimSuffix(path.Base(file), path.Ext(file))
		for _, p := range beside { // its own tests first
			if other := path.Base(p.File); strings.HasPrefix(other, stem+"_test.") || strings.HasPrefix(other, stem+".test.") || strings.HasPrefix(other, stem+".spec.") {
				add(p, "its test")
			}
		}
		if lang == "go" {
			if err := goRelated(ctx, db, file, top, add); err != nil {
				return nil, "", err
			}
		} else if x.needs.Imports != nil {
			if err := x.relatedImports(ctx, db, file, add); err != nil {
				return nil, "", err
			}
		}
		for _, p := range beside {
			add(p, "in the same folder")
		}
		return found, "", nil
	})
}

func (x *Index) relatedImports(ctx context.Context, db *sql.DB, file string, add func(Place, string)) error {
	paths, err := strs(ctx, db, "SELECT path FROM files ORDER BY path")
	if err != nil {
		return err
	}
	// Keep unreadable paths in resolution so another file cannot take
	// their place, but never ask for their text.
	unreadable, err := strs(ctx, db, "SELECT path FROM files WHERE hash=''")
	if err != nil {
		return err
	}
	skip := make(map[string]bool, len(unreadable))
	for _, name := range unreadable {
		skip[name] = true
	}
	var incoming []Place
	err = x.needs.Imports(ctx, file, paths, func(from, to string, line int) {
		if skip[from] || skip[to] {
			return
		}
		if from == file {
			add(Place{File: to, From: 1, To: 1}, "imported by it")
		}
		if to == file {
			incoming = append(incoming, Place{File: from, From: line, To: line})
		}
	})
	if err != nil {
		return err
	}
	for _, p := range incoming {
		add(p, "imports it")
	}
	return nil
}

func goRelated(ctx context.Context, db *sql.DB, file, top string, add func(Place, string)) error {
	modules, err := places(ctx, db, `SELECT path, line, end_line, name, kind, receiver, places FROM entries JOIN files ON files.id=file_id WHERE kind='module'`)
	if err != nil {
		return err
	}
	imports, err := places(ctx, db, `SELECT path, line, end_line, target, kind, receiver, places FROM entries JOIN files ON files.id=file_id
WHERE kind='import' AND language='go' ORDER BY path, line`)
	if err != nil {
		return err
	}
	code, err := places(ctx, db, top+"AND language='go' ORDER BY path")
	if err != nil {
		return err
	}
	var incoming []Place
	for _, i := range imports {
		folder, ok := goFolder(modules, i.Name)
		if !ok {
			continue
		}
		if i.File == file {
			for _, p := range code {
				if folderOf(p.File) == folder && !strings.HasSuffix(p.File, "_test.go") {
					add(p, "imported by it")
				}
			}
		}
		if folderOf(file) == folder && !strings.HasSuffix(file, "_test.go") {
			incoming = append(incoming, i)
		}
	}
	for _, p := range incoming {
		add(p, "imports it")
	}
	return nil
}

// folderOf returns "" or the folder with a closing slash.
func folderOf(p string) string { return p[:strings.LastIndex(p, "/")+1] }

// goFolder maps an import path to a folder of the project, by its go.mod files.
func goFolder(modules []Place, spec string) (string, bool) {
	folder, longest := "", -1
	for _, m := range modules {
		if (spec == m.Name || strings.HasPrefix(spec, m.Name+"/")) && len(m.Name) > longest {
			longest = len(m.Name)
			folder = folderOf(m.File)
			if rest := strings.TrimPrefix(spec[len(m.Name):], "/"); rest != "" {
				folder += rest + "/"
			}
		}
	}
	return folder, longest >= 0
}

// Overview returns one place for each folder with code: the project at a glance.
func (x *Index) Overview(ctx context.Context, page Page) (Answer, error) {
	return x.answer(ctx, page, false, func(db *sql.DB) ([]Place, string, error) {
		rows, err := db.QueryContext(ctx, `SELECT path, lines, language, package,
COALESCE((SELECT target FROM entries WHERE file_id=files.id AND kind='package'), ''),
COALESCE((SELECT line FROM entries WHERE file_id=files.id AND kind='package'), 1),
(SELECT COUNT(*) FROM entries WHERE file_id=files.id AND kind IN `+definitions+`) FROM files WHERE lines>0 ORDER BY path`)
		if err != nil {
			return nil, "", err
		}
		defer rows.Close()
		type group struct {
			place              Place
			files, lines, defs int
			pkg, about         string
			languages          []string
		}
		groups := map[string]*group{}
		var order []*group
		for rows.Next() {
			var file, lang, pkg, about string
			var lines, line, defs int
			if err := rows.Scan(&file, &lines, &lang, &pkg, &about, &line, &defs); err != nil {
				return nil, "", err
			}
			folder := path.Dir(file)
			g := groups[folder]
			if g == nil {
				g = &group{place: Place{File: file, From: line, To: line, Name: folder, Kind: "folder"}}
				groups[folder] = g
				order = append(order, g)
			}
			g.files, g.lines, g.defs = g.files+1, g.lines+lines, g.defs+defs
			if !strings.Contains(" "+strings.Join(g.languages, " ")+" ", " "+lang+" ") {
				g.languages = append(g.languages, lang)
			}
			if pkg != "" && (g.pkg == "" || strings.HasSuffix(g.pkg, "_test")) || g.about == "" && about != "" {
				g.pkg, g.about = pkg, about
				g.place.File, g.place.From, g.place.To = file, line, line
			}
		}
		if err := rows.Err(); err != nil {
			return nil, "", err
		}
		var found []Place
		for _, g := range order {
			if g.defs == 0 && g.place.Name != "." {
				continue
			}
			text := fmt.Sprintf("%d files (%s), %d lines, %d names", g.files, strings.Join(g.languages, ", "), g.lines, g.defs)
			if g.pkg != "" {
				text = "package " + g.pkg + ", " + text
			}
			if g.about != "" {
				text += ". " + g.about
			}
			g.place.Text = text
			found = append(found, g.place)
		}
		return found, "", nil
	})
}

// Lines returns exactly these lines of a file, as they are now. It needs no index.
func (x *Index) Lines(file string, from, to int) (Place, error) {
	data, err := x.needs.Read(file)
	if err != nil {
		return Place{}, err
	}
	if !isText(data) {
		return Place{}, fmt.Errorf("%s is not a text file", file)
	}
	last := countLines(string(data))
	if to == 0 || to > last {
		to = last
	}
	if from < 1 || from > to {
		return Place{}, fmt.Errorf("%s has %d lines; lines %d to %d are not in it", file, last, from, to)
	}
	p := Place{File: file, From: from, To: to, Kind: "lines"}
	p.Text, p.Cut = cut(string(data), from, to)
	return p, nil
}

func cut(text string, from, to int) (string, bool) {
	long := to-from+1 > mostLines
	if long {
		to = from + mostLines - 1
	}
	lines := strings.Split(text, "\n")
	if from < 1 || from > len(lines) {
		return "", false
	}
	return strings.Join(lines[from-1:min(to, len(lines))], "\n"), long
}

// answer runs a question on a fresh index, takes the page and adds the text. A
// file that changes at that very moment makes it ask once more.
func (x *Index) answer(ctx context.Context, page Page, withText bool, ask func(*sql.DB) ([]Place, string, error)) (Answer, error) {
	if page.Limit == 0 {
		page.Limit = usualLimit
	}
	if page.Offset < 0 || page.Limit < 1 || page.Limit > mostLimit {
		return Answer{}, fmt.Errorf("a page begins at 0 or later and has 1 to %d places", mostLimit)
	}
	for range 3 {
		db, err := x.fresh(ctx)
		if err != nil {
			return Answer{}, err
		}
		found, note, err := ask(db)
		if err != nil {
			return Answer{}, err
		}
		a := Answer{Total: len(found), Note: note, offset: page.Offset}
		begin := min(page.Offset, len(found))
		end := min(begin+page.Limit, len(found))
		a.Places = found[begin:end]
		if end < len(found) {
			a.Next = end
		}
		if !withText {
			return a, nil
		}
		same, err := x.addText(ctx, db, a.Places)
		if err != nil {
			return Answer{}, err
		}
		if same {
			return a, nil
		}
	}
	return Answer{}, errors.New("the files are changing right now; ask again")
}

// addText reports false when a file is no longer the one that the index knows.
func (x *Index) addText(ctx context.Context, db *sql.DB, list []Place) (bool, error) {
	texts := map[string]string{}
	for i := range list {
		p := &list[i]
		text, ok := texts[p.File]
		if !ok {
			var hash string
			err := db.QueryRowContext(ctx, "SELECT hash FROM files WHERE path=?", p.File).Scan(&hash)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return false, err
			}
			data, err := x.needs.Read(p.File)
			if err != nil || digest(data) != hash {
				_, err := db.ExecContext(ctx, "UPDATE files SET stamp=-1 WHERE path=?", p.File)
				return false, err
			}
			text = string(data)
			texts[p.File] = text
		}
		p.Text, p.Cut = cut(text, p.From, p.To)
	}
	return true, nil
}

// places reads rows; a "use" row becomes one place for each of its lines.
func places(ctx context.Context, db *sql.DB, query string, args ...any) ([]Place, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Place
	for rows.Next() {
		var p Place
		var receiver, at string
		if err := rows.Scan(&p.File, &p.From, &p.To, &p.Name, &p.Kind, &receiver, &at); err != nil {
			return nil, err
		}
		if receiver != "" {
			p.Name = receiver + "." + p.Name
		}
		if p.Kind != "use" {
			out = append(out, p)
			continue
		}
		for _, line := range splitInts(at) {
			p.From, p.To = line, line
			out = append(out, p)
		}
	}
	return out, rows.Err()
}

func strs(ctx context.Context, db *sql.DB, query string) ([]string, error) {
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// Defined returns the definitions of several names at once, without their text.
func (x *Index) Defined(ctx context.Context, names []string) ([]Place, error) {
	db, err := x.fresh(ctx)
	if err != nil {
		return nil, err
	}
	var out []Place
	for _, name := range names {
		found, err := defined(ctx, db, name)
		if err != nil {
			return nil, err
		}
		out = append(out, found...)
	}
	return out, nil
}

// Symbols returns definition ranges from the same rows as find_symbol.
func (x *Index) Symbols(ctx context.Context) ([]Place, error) {
	if err := x.Verify(ctx, nil); err != nil {
		return nil, err
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	db, err := x.open(ctx, false)
	if err != nil {
		return nil, err
	}
	return places(ctx, db, `SELECT path, line, end_line, name, kind, receiver, places FROM entries JOIN files ON files.id=file_id
WHERE kind IN `+definitions+` ORDER BY path, line, name`)
}
