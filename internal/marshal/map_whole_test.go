package marshal

import (
	"encoding/json"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// The map of a project of 318 files in three languages, through the requests of the page.
// The test makes the project from its own list of links, so it knows each of them.

const (
	partsOfOne = 5  // parts of each language
	filesOfOne = 21 // files of each part
)

// mill is the made-up project.
type mill struct {
	files map[string][]string // each file, and the files that it uses
	trap  map[string]string   // a file that it names only in a comment and in a string
}

// partOf is the folder of a file, whose last word is the ID of its part.
func partOf(file string) string { return path.Base(path.Dir(file)) }

func newMill() *mill {
	m := &mill{files: map[string][]string{}, trap: map[string]string{}}
	dice := rand.New(rand.NewPCG(7, 31))
	for _, l := range []struct{ folder, letter, end string }{{"server", "s", "go"}, {"web", "w", "ts"}, {"jobs", "j", "py"}} {
		name := func(part, file int) string {
			return fmt.Sprintf("%s/%s%d/f%d.%s", l.folder, l.letter, part, file, l.end)
		}
		for part := range partsOfOne {
			for file := range filesOfOne {
				from := name(part, file)
				m.files[from] = nil
				for range dice.IntN(3) {
					to := dice.IntN(partsOfOne)
					if l.end == "go" && to >= part || to == (part+1)%partsOfOne { // packages of Go never go in a circle, and some parts have nothing to do with each other
						continue
					}
					if used := name(to, dice.IntN(filesOfOne)); used != from && !slices.Contains(m.files[from], used) {
						m.files[from] = append(m.files[from], used)
					}
				}
				m.trap[from] = name(dice.IntN(partsOfOne), dice.IntN(filesOfOne))
			}
		}
	}
	return m
}

// text is what stands in a file.
func (m *mill) text(file string) string {
	stem := func(f string) string { return strings.TrimSuffix(path.Base(f), path.Ext(f)) }
	var top, body strings.Builder
	trap := m.trap[file]
	switch path.Ext(file) {
	case ".go":
		fmt.Fprintf(&top, "package %s\n\n// import \"mill/%s\"\n", partOf(file), partOf(trap))
		seen := map[string]bool{}
		for _, to := range m.files[file] {
			if !seen[partOf(to)] {
				fmt.Fprintf(&top, "import \"mill/%s\"\n", partOf(to))
			}
			seen[partOf(to)] = true
			fmt.Fprintf(&body, "var _ = %s.%s\n", partOf(to), strings.ToUpper(stem(to)))
		}
		fmt.Fprintf(&body, "const %s = 1\nconst said%s = `import \"mill/%s\"`\n", strings.ToUpper(stem(file)), stem(file), partOf(trap))
	case ".ts":
		fmt.Fprintf(&top, "// import '../%s/%s'\n", partOf(trap), stem(trap))
		for i, to := range m.files[file] {
			fmt.Fprintf(&top, []string{"import {value as v%d} from '../%s/%s'\n", "export * as v%d from '../%s/%s.js'\n", "const v%d = () => import('../%s/%s')\n"}[i%3], i, partOf(to), stem(to))
		}
		fmt.Fprintf(&body, "export const value = \"import '../%s/%s'\"\n", partOf(trap), stem(trap))
	case ".py":
		fmt.Fprintf(&top, "\"\"\"\nfrom jobs.%s import %s\n\"\"\"\n# import jobs.%[1]s.%[2]s\n", partOf(trap), stem(trap))
		for i, to := range m.files[file] {
			fmt.Fprintf(&top, []string{"from jobs.%s import %s\n", "import jobs.%s.%s\n", "from ..%s.%s import value\n"}[i%3], partOf(to), stem(to))
		}
		fmt.Fprintf(&body, "value = 'import jobs.%s.%s'\n", partOf(trap), stem(trap))
	}
	return top.String() + body.String()
}

func (m *mill) all() map[string]string {
	out := map[string]string{"server/go.mod": "module mill\n", "README.md": "A mill.\n", "go.work": "go 1.24\nuse ./server\n"}
	for file := range m.files {
		out[file] = m.text(file)
	}
	return out
}

// lines are the links between other groups of files than the same.
func (m *mill) lines(group func(file string) string) []string {
	all := map[string]bool{}
	for from, uses := range m.files {
		for _, to := range uses {
			if group(from) != group(to) {
				all[group(from)+">"+group(to)] = true
			}
		}
	}
	return slices.Sorted(maps.Keys(all))
}

func alonePart(file string) string {
	return strings.NewReplacer("/", "-", ".", "-").Replace(file)
}

// draws is a script of the played engine that answers with these parts, files by their part.
func draws(t *testing.T, claims map[string]string, more ...string) string {
	t.Helper()
	plain, err := os.ReadFile("trees.play")
	if err != nil {
		t.Fatal(err)
	}
	begin := strings.Index(string(plain), "when it begins: Divide this software project into the parts")
	end := strings.Index(string(plain), "when it begins: You plan work.")
	var b strings.Builder
	b.WriteString(string(plain[:begin]) + "when it begins: Divide this software project into the parts\n  say\n    | {\"title\":\"Mill\",\"parts\":[\n")
	for i, id := range slices.Sorted(maps.Keys(claims)) {
		if i > 0 {
			b.WriteString(",\n")
		}
		fmt.Fprintf(&b, "    | {\"id\":%q,\"name\":%q,\"does\":\"Works.\",\"files\":[%q]}", id, "Part "+id, claims[id])
	}
	b.WriteString("],\n    | \"lines\":[" + strings.Join(more, ",") + "]}\n\n" + string(plain[end:]))
	b.WriteString("\n")
	script := filepath.Join(t.TempDir(), "mill.play")
	text := strings.Replace(b.String(), "when: greeting\n  edit: screens/greeting.js\n    | export const greeting = 'Welcome'\n",
		"when: greeting\n  edit: jobs/j3/f4.py\n    | value = 'Welcome'\n", 1)
	if err := os.WriteFile(script, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return script
}

// sheet is the map as the page gets it.
type sheet struct {
	Revision    int
	Digest      string
	Accepted    bool
	Parts       map[string]struct{ File_count int }
	Connections map[string]struct {
		From, To string
		Stated   bool
	}
	Findings map[string][]struct {
		Title, Evidence, Status string
		Unknown                 bool
	}
	Conform *struct {
		Matches              bool
		Differences, Unknown int
	}
	Revisions []struct {
		Number   int
		Accepted bool
		Parts    int
		Lines    int
	}
}

// drawn are the lines that the code shows, and those that only the engine named.
func (s sheet) drawn() (shown, stated []string) {
	for _, c := range s.Connections {
		if c.Stated {
			stated = append(stated, c.From+">"+c.To)
		} else {
			shown = append(shown, c.From+">"+c.To)
		}
	}
	slices.Sort(shown)
	return shown, stated
}

// named are the parts that the engine named. What it forgot stands in others, by its folder.
func (s sheet) named() (n int) {
	for id := range s.Parts {
		if !strings.HasPrefix(id, "folder-") {
			n++
		}
	}
	return n
}

func (s sheet) found() (all []string) {
	for _, at := range s.Findings {
		for _, f := range at {
			all = append(all, f.Title)
		}
	}
	slices.Sort(all)
	return all
}

func (w *wood) sheet(what string, ok func(sheet) bool) (s sheet) {
	w.Helper()
	soonTrue(w.T, what, func() bool {
		s = sheet{}
		return json.Unmarshal([]byte(w.p.get("/api/architecture")), &s) == nil && s.Revision > 0 && ok(s)
	})
	return s
}

func (w *wood) onMap(action string, more map[string]any) {
	w.Helper()
	body := map[string]any{"section": "map", "action": action}
	maps.Copy(body, more)
	if got := w.p.ask("/api/do", body); got["status"] != "done" {
		w.Fatalf("%s: %v", action, got)
	}
}

func (w *wood) sameLines(what string, got, want []string) {
	w.Helper()
	var missing, invented []string
	for _, l := range want {
		if !slices.Contains(got, l) {
			missing = append(missing, l)
		}
	}
	for _, l := range got {
		if !slices.Contains(want, l) {
			invented = append(invented, l)
		}
	}
	if len(missing)+len(invented) > 0 || len(got) != len(want) {
		w.Fatalf("%s: %d instead of %d, missing %v, invented %v", what, len(got), len(want), missing, invented)
	}
	w.Logf("%s: %d, none missing, none invented", what, len(got))
}

func TestMapOfALargeProject(t *testing.T) {
	m := newMill()
	files := m.all()
	if len(files) != 3*partsOfOne*filesOfOne+3 {
		t.Fatal(len(files))
	}
	w := plant(t, files)
	parts, alone := map[string]string{}, map[string]string{}
	for file := range m.files {
		parts[partOf(file)] = path.Dir(file) + "/"
		alone[alonePart(file)] = file
	}
	play := func(script string) {
		t.Helper()
		t.Setenv("MARSHAL_PLAYED_ENGINE", script)
		w.restart()
	}
	const network = `{"from":"w0","to":"s0","label":"asks over the network"}`

	// Each file alone on the map: its lines are the links between files.
	play(draws(t, alone))
	begun := time.Now()
	w.onMap("create", nil)
	s := w.sheet("the map of the files", func(s sheet) bool { return s.named() == len(m.files) })
	t.Logf("drawn in %v", time.Since(begun).Round(time.Millisecond))
	got, _ := s.drawn()
	w.sameLines("links between files", got, m.lines(alonePart))

	// The map that a person reads.
	play(draws(t, parts, network))
	w.onMap("create", map[string]any{"words": "Fifteen parts"})
	s = w.sheet("the map of the parts", func(s sheet) bool { return s.named() == 3*partsOfOne })
	got, stated := s.drawn()
	w.sameLines("lines between parts", got, m.lines(partOf))
	if !slices.Equal(stated, []string{"w0>s0"}) || s.Accepted || s.Parts["j3"].File_count != filesOfOne {
		t.Fatalf("%v %+v", stated, s)
	}
	if w.p.ask("/api/do", map[string]any{"section": "map", "action": "accept", "revision": s.Revision, "digest": "another"})["status"] != "refused" {
		t.Fatal("another map than the shown one was accepted")
	}
	w.onMap("accept", map[string]any{"revision": s.Revision, "digest": s.Digest})
	w.restart()
	kept := w.sheet("the accepted map after a restart", func(s sheet) bool { return s.Accepted })
	if again, _ := kept.drawn(); kept.Digest != s.Digest || !slices.Equal(again, got) {
		t.Fatal("another map after the restart")
	}
	w.onMap("conform", nil)
	if s = w.sheet("the comparison", func(s sheet) bool { return s.Conform != nil }); !s.Conform.Matches || len(s.found()) > 0 {
		t.Fatalf("it differs before anything was changed: %v", s.found())
	}

	// The code moves on. What the map must say of it follows from the changed list of links.
	want := m.drift(w, kept)
	w.onMap("conform", nil)
	s = w.sheet("the drift", func(s sheet) bool { return s.Conform != nil && !s.Conform.Matches })
	if found := s.found(); !slices.Equal(found, want) || s.Conform.Differences != len(want) || s.Conform.Unknown != 0 {
		t.Fatalf("found:\n%s\nwant:\n%s", strings.Join(found, "\n"), strings.Join(want, "\n"))
	}
	t.Logf("the drift: %d differences, exactly those\n%s", len(want), strings.Join(want, "\n"))
	w.restart()
	if s = w.sheet("the drift after a restart", func(s sheet) bool { return s.Conform != nil }); !slices.Equal(s.found(), want) {
		t.Fatalf("after a restart: %v", s.found())
	}

	// A part is chosen on the map and given to a worker, which gets its files with the words.
	w.commit()
	chosen := map[string]any{"kind": "part", "id": "j3", "name": "Part j3", "revision": s.Revision, "digest": s.Digest, "words": "Add a greeting"}
	w.onMap("order", chosen)
	k := w.run("the work", "greeting", finished)
	if saved := w.r.runNamed(k.ID); !strings.Contains(saved.Task.Do+saved.Task.Reference+w.heard.message("Add a greeting"), "j3") {
		t.Fatalf("the worker does not know the part: %+v", saved.Task)
	}
	w.restart()
	k = w.run("the work after a restart", "greeting", finished)
	if why := w.accept(k); why != "" || w.read("jobs/j3/f4.py") != "value = 'Welcome'\n" {
		t.Fatalf("not merged: %q", why)
	}
	m.files["jobs/j3/f4.py"] = nil

	// Drawn again: the new map has the links of now, and the old one is in the history.
	w.onMap("create", nil)
	now := w.sheet("the next map", func(n sheet) bool { return n.Revision > s.Revision })
	got, _ = now.drawn()
	w.sameLines("lines after the changes", got, m.lines(partOf))
	if now.Accepted || len(now.Revisions) != 3 {
		t.Fatalf("%+v", now.Revisions)
	}
	w.onMap("accept", map[string]any{"revision": now.Revision, "digest": now.Digest})
	w.restart()
	w.onMap("conform", nil)
	if s = w.sheet("the comparison with the new map", func(s sheet) bool { return s.Conform != nil && s.Accepted }); !s.Conform.Matches {
		t.Fatalf("the new map differs: %v", s.found())
	}
	var past struct{ Map sheet }
	if err := json.Unmarshal([]byte(w.p.get(fmt.Sprint("/api/places/map?what=revision&number=", kept.Revision))), &past); err != nil {
		t.Fatal(err)
	}
	if was, _ := past.Map.drawn(); past.Map.Digest != kept.Digest || !slices.Equal(was, func() []string { l, _ := kept.drawn(); return l }()) {
		t.Fatal("the history has another map")
	}
	w.onMap("restore", map[string]any{"revision": kept.Revision})
	if s = w.sheet("the earlier map brought back", func(s sheet) bool { return s.Revision > now.Revision }); s.Accepted {
		t.Fatal("nobody has accepted it again")
	}

	// The terminal shows the same.
	glass, err := w.r.needsOfTerminal(nil).Tree.Map(t.Context(), 0)
	if err != nil || len(glass.Parts) != len(kept.Parts) || len(glass.Earlier) != 3 {
		t.Fatalf("%d parts, %d earlier: %v", len(glass.Parts), len(glass.Earlier), err)
	}
}

// drift changes the project in each language, and gives what differs from the map then.
func (m *mill) drift(w *wood, s sheet) (want []string) {
	w.Helper()
	shown, _ := s.drawn()
	changed := func(file string) { w.write(file, m.text(file)) }
	for _, l := range []struct{ folder, letter, end string }{{"server", "s", "go"}, {"web", "w", "ts"}, {"jobs", "j", "py"}} {
		// All uses behind one line go.
		var gone string
		for _, line := range shown {
			if strings.HasPrefix(line, l.letter) {
				gone = line
				break
			}
		}
		for file, uses := range m.files {
			left := slices.DeleteFunc(slices.Clone(uses), func(to string) bool { return partOf(file)+">"+partOf(to) == gone })
			if len(left) != len(uses) {
				m.files[file] = left
				changed(file)
			}
		}
		from, to, _ := strings.Cut(gone, ">")
		want = append(want, fmt.Sprintf("The map says that \"Part %s\" uses \"Part %s\", but the code does not show it.", from, to))

		// A file that nothing uses is taken away, and another one comes.
		for _, file := range slices.Sorted(maps.Keys(m.files)) {
			if path.Ext(file) == "."+l.end && len(m.files[file]) == 0 && !slices.ContainsFunc(slices.Collect(maps.Values(m.files)), func(all []string) bool { return slices.Contains(all, file) }) {
				delete(m.files, file)
				if err := os.Remove(filepath.Join(w.folder, file)); err != nil {
					w.Fatal(err)
				}
				want = append(want, fmt.Sprintf("%s is on the map in \"Part %s\", but it is no longer in the project.", file, partOf(file)))
				break
			}
		}
		fresh := fmt.Sprintf("%s/%s0/fresh.%s", l.folder, l.letter, l.end)
		m.files[fresh], m.trap[fresh] = nil, fresh
		changed(fresh)
		want = append(want, fresh+" is in no part of the map.")
	}
	// One new use that the map does not have, and one along a line that it has.
	unknown := func(letter string) (from, to string) {
		for _, a := range slices.Sorted(maps.Keys(m.files)) {
			for _, b := range slices.Sorted(maps.Keys(m.files)) {
				if line := partOf(a) + ">" + partOf(b); path.Base(b) != "fresh"+path.Ext(b) && path.Base(a) != "fresh"+path.Ext(a) && strings.HasPrefix(line, letter) &&
					strings.Contains(line, ">"+letter) && partOf(a) != partOf(b) && !slices.Contains(shown, line) {
					return a, b
				}
			}
		}
		return "", ""
	}
	news := 0
	for _, letter := range []string{"s", "w", "j"} {
		from, to := unknown(letter)
		if from == "" {
			continue
		}
		news++
		m.files[from] = append(m.files[from], to)
		changed(from)
		// It is the last of its uses, so it is written last above the other words of the file.
		name := strings.TrimSuffix(path.Base(to), path.Ext(to))
		lines := strings.Split(m.text(from), "\n")
		at, spec := 0, map[string]string{"s": partOf(to) + "." + strings.ToUpper(name), "w": name, "j": "jobs." + partOf(to) + "." + name}[letter]
		for i, line := range lines {
			switch letter {
			case "s":
				if strings.HasSuffix(line, " = "+spec) {
					at = i + 1
				}
			case "w":
				if strings.Contains(line, "/"+partOf(to)+"/"+name) && !strings.HasPrefix(line, "//") && !strings.HasPrefix(line, "export const value") {
					if at = i + 1; strings.Contains(line, name+".js") {
						spec = name + ".js"
					}
				}
			case "j":
				if i > 3 && !strings.HasPrefix(line, "value") && strings.Contains(line, partOf(to)) && strings.Contains(line, name) {
					at = i + 1
				}
			}
		}
		want = append(want, fmt.Sprintf("\"Part %s\" uses \"Part %s\" (%s, line %d: %s), but the map has no such line.", partOf(from), partOf(to), from, at, spec))
	}
	if news == 0 {
		w.Fatal("no use to add")
	}
	slices.Sort(want)
	return want
}
