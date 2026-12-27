package marshal

import (
	"encoding/json"
	"fmt"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/architecture"
	"github.com/Zen1th53/marshal/internal/engines"
)

// testdata/hooks has the files of a public Go project (github.com/evilmartians/lefthook at
// a45e9fa8, MIT licence) with nothing in them but their package and the imports of one another, and
// fifteen answers of real engines that were asked for its map: five drawings, three answers each.

func recordedProject(t *testing.T) map[string]string {
	t.Helper()
	all, err := os.ReadFile("testdata/hooks/files.txt")
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, one := range strings.Split("\n"+string(all), "\n-- ")[1:] {
		name, text, _ := strings.Cut(one, "\n")
		files[name] = text + "\n"
	}
	return files
}

// importsOf reads the imports of every Go file by itself: each file, and the folders of the
// project that it uses.
func importsOf(t *testing.T, files map[string]string) (uses map[string][]string, count int) {
	t.Helper()
	module, _, _ := strings.Cut(strings.TrimPrefix(files["go.mod"], "module "), "\n")
	uses = map[string][]string{}
	for name, text := range files {
		if path.Ext(name) != ".go" {
			continue
		}
		read, err := parser.ParseFile(token.NewFileSet(), name, text, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, i := range read.Imports {
			whole, _ := strconv.Unquote(i.Path.Value)
			if folder, ours := strings.CutPrefix(whole, module+"/"); ours {
				uses[name] = append(uses[name], folder)
				count++
			}
		}
	}
	return uses, count
}

// between are the links that these imports are between the parts of a map.
func between(uses map[string][]string, owner map[string]string) []string {
	links := map[string]bool{}
	for from, folders := range uses {
		for _, folder := range folders {
			for file, part := range owner {
				if path.Dir(file) == folder && path.Ext(file) == ".go" && !strings.HasSuffix(file, "_test.go") && part != owner[from] {
					links[owner[from]+">"+part] = true
				}
			}
		}
	}
	return slices.Sorted(maps.Keys(links))
}

// Each recorded answer becomes a map at once, and its links are exactly the imports of the code,
// also between a part and one inside it. What the engine only said stands beside them, marked as
// that, on the page and in the terminal. The page draws one level at a time, and on none of them a
// link between a part and one inside it; the terminal lists those too.
func TestMapFromRecordedAnswers(t *testing.T) {
	var answers []json.RawMessage
	data, err := os.ReadFile("testdata/hooks/drafts.json")
	if err == nil {
		err = json.Unmarshal(data, &answers)
	}
	if err != nil || len(answers) != 15 {
		t.Fatal(len(answers), err)
	}
	files := recordedProject(t)
	uses, count := importsOf(t, files)
	if count < 280 {
		t.Fatalf("only %d imports", count)
	}
	w := plant(t, files)
	saidByEngine := 0
	for i, answer := range answers {
		name := fmt.Sprintf("drawing %d, answer %d", i/3+1, i%3+1)
		asked := 0
		w.state = t.TempDir() // the same map drawn again would be no new one
		w.restart()
		w.heard.mu.Lock()
		w.heard.plays = func(m engines.Message) <-chan engines.Event {
			if !strings.Contains(m.Text, "Divide this software project into the parts") {
				return nil
			}
			asked++
			out := make(chan engines.Event, 2)
			out <- engines.Event{Kind: engines.KindText, Text: string(answer)}
			out <- engines.Event{Kind: engines.KindFinished, Finished: engines.Finished{Engine: "Played"}}
			close(out)
			return out
		}
		w.heard.mu.Unlock()
		w.onMap("create", nil)
		s := w.sheet(name, func(sheet) bool { return true })
		drawn, err := w.r.mapped.Map()
		m := recordedMap{drawn}
		if err != nil || m.Revision != s.Revision {
			t.Fatal(err)
		}
		owner := map[string]string{}
		for _, p := range m.Parts {
			for _, file := range p.Files {
				owner[file] = p.ID
			}
		}
		for file := range uses {
			if owner[file] == "" {
				t.Errorf("%s: %s is in no part", name, file)
			}
		}
		want := between(uses, owner)
		var links []string
		ends, said := map[string]string{}, 0 // of the lines that a level of the page can show, by their IDs
		for _, l := range m.Lines {
			if l.Stated {
				said++
			} else {
				links = append(links, l.From+">"+l.To)
			}
			if !m.holds(l.From, l.To) && !m.holds(l.To, l.From) {
				ends[l.ID] = fmt.Sprint(l.Stated)
			}
		}
		w.sameLines(name, links, want)
		onPage := map[string]string{}
		for id, c := range s.Connections {
			onPage[id] = fmt.Sprint(c.Stated)
		}
		if !maps.Equal(onPage, ends) {
			t.Fatalf("%s: the page shows other lines or marks others:\n%v\n%v", name, onPage, ends)
		}
		saidByEngine += said

		glass, err := w.r.needsOfTerminal(nil).Tree.Map(t.Context(), 0)
		if err != nil {
			t.Fatal(err)
		}
		_, below, _ := strings.Cut(glass.Text, "\n\nLinks in the code\n")
		inCode, onlySaid, _ := strings.Cut(below, "\n\nSaid by the engine, not found in the code\n")
		if n, k := countLines(inCode), countLines(onlySaid); n != len(want) || k != said {
			t.Fatalf("%s: the terminal shows %d links of %d and %d said of %d:\n%s", name, n, len(want), k, said, glass.Text)
		}
		if asked != 1 {
			t.Logf("%s: the engine was asked %d times", name, asked)
		}
	}
	if saidByEngine == 0 {
		t.Fatal("the recorded answers say more than the code, and none of that is shown")
	}
}

type recordedMap struct{ architecture.Map }

// holds says whether a part lies in another one, however deep.
func (m recordedMap) holds(outer, inner string) bool {
	for inner != "" {
		at := slices.IndexFunc(m.Parts, func(p architecture.Part) bool { return p.ID == inner })
		if inner = m.Parts[at].Parent; inner == outer {
			return true
		}
	}
	return false
}

func countLines(text string) int {
	if text == "" {
		return 0
	}
	return strings.Count(text, "\n") + 1
}
