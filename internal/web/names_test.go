package web_test

import (
	"io/fs"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/web"
)

// Beginnings to which scripts add the rest of a name, with every rest that has a look
// of its own. A new beginning is written down here, so that its styles are looked for too.
var builtNames = map[string]string{
	"ca-": "stop note", "ca-dot-": "warn info", "ca-dot-fn-": "bad warn ok muted", "ca-key-": "bad area logic", "ca-layer-": "problems",
	"ca-pill-": "bad warn info ok muted", "ca-problem-": "bad warn", "ca-row-": "bad warn info ok",
	"cf-": "functions", "cp-pick-": "model level mode", "cs-": "bad warn", "ct-": "ok none wait back look run stop you prompt text", "ct-plan-": "done started",
	"me-is-": "waits confirmed", "rd-": "head code", "ca-arrow-": "", "cp-": "", "cp-list-": "", "pl-waiting-": "", "tv-": "",
}

// Names without a style, by which scripts find an element again or which only say what it is.
var plainNames = strings.Fields(`ch-accounts cn-arriving-says cp-files cp-list-model cs-branch-name cs-dir ct-help ct-in ct-lanes
	ct-plan ct-thought me-beside me-body rp-installed rp-more tv-body tv-root`)

// TestNamesOfThePage compares the names in the scripts with the styles and the page,
// without a browser: a class that a script gives has its style, an element that it
// looks for by its id is made somewhere, a movement that is named is described, and
// every section has its files.
func TestNamesOfThePage(t *testing.T) {
	files := map[string]string{}
	nodes := web.New().Describe().Nodes
	if err := fs.WalkDir(nodes, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !slices.Contains([]string{".js", ".css", ".html"}, path.Ext(name)) {
			return err
		}
		data, err := fs.ReadFile(nodes, name)
		files[path.Base(name)] = string(data)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	names := func(text, pattern string) map[string]bool {
		all := map[string]bool{}
		for _, m := range regexp.MustCompile(pattern).FindAllStringSubmatch(text, -1) {
			all[strings.Join(m[1:], "")] = true
		}
		return all
	}
	var styles, scripts strings.Builder
	quoted := map[string][]string{} // by file, what stands in quotes
	for _, name := range slices.Sorted(maps.Keys(files)) {
		text := regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(files[name], "")
		switch path.Ext(name) {
		case ".css":
			styles.WriteString(text + "\n")
		case ".js":
			text = regexp.MustCompile(`(?m)(^|\s)//\s.*$`).ReplaceAllString(text, "")
			scripts.WriteString(text + "\n")
			fallthrough
		default:
			for _, m := range regexp.MustCompile("\"((?:[^\"\\\\\n]|\\\\.)*)\"|'((?:[^'\\\\\n]|\\\\.)*)'|`([^`]*)`").FindAllStringSubmatch(text, -1) {
				quoted[name] = append(quoted[name], m[1]+m[2]+m[3])
			}
		}
	}
	css, js := styles.String(), scripts.String()
	selectors := regexp.MustCompile(`\{[^{}]*\}`).ReplaceAllString(css, "{}")
	classes, movements := names(selectors, `\.([A-Za-z_][\w-]*)`), names(css, `@keyframes\s+([\w-]+)`)

	// The families of names: two letters and a dash.
	family := map[string]bool{}
	for class := range classes {
		if len(class) > 3 && class[2] == '-' {
			family[class[:2]] = true
		}
	}
	ofPage := regexp.MustCompile(`(?:^|[^\w-])((?:` + strings.Join(slices.Sorted(maps.Keys(family)), "|") + `)-[\w-]*)`)
	usedPlain, usedBuilt := map[string]bool{}, map[string]bool{}
	for file, all := range quoted {
		for _, text := range all {
			for _, m := range ofPage.FindAllStringSubmatch(text, -1) {
				name := m[1]
				if strings.HasSuffix(name, "-") {
					if _, known := builtNames[name]; !known {
						t.Errorf("%s puts names together that begin with %q: write into builtNames what can follow", file, name)
					}
					usedBuilt[name] = true
				} else if !classes[name] {
					if !slices.Contains(plainNames, name) {
						t.Errorf("%s names %q, and no style does", file, name)
					}
					usedPlain[name] = true
				}
			}
		}
	}
	for begin, ends := range builtNames {
		if !usedBuilt[begin] {
			t.Errorf("no script puts names together with %q any more", begin)
		}
		for end := range strings.FieldsSeq(ends) {
			if name := begin + end; !classes[name] && !slices.Contains(plainNames, name) {
				t.Errorf("a script makes %q, and no style does", name)
			}
		}
	}
	for _, name := range plainNames {
		if !usedPlain[name] {
			t.Errorf("%q needs no exception any more", name)
		}
	}

	// Movements, from the styles and from a script.
	words := names(css, `animation(?:-name)?\s*:\s*([^;}]+)`)
	maps.Copy(words, names(js, `animation(?:Name)?\s*===?\s*["']([^"']+)`))
	maps.Copy(words, names(js, `style\.animation(?:Name)?\s*=\s*["']([^"']+)`))
	for text := range words {
		for name := range names(text, `(?:^|[\s,])((?:[a-z]{2}|console)-[a-z-]+)`) {
			if !movements[name] {
				t.Errorf("the movement %q is not described: %s", name, text)
			}
		}
	}

	// Elements that a script looks for by their id.
	made := names(files["index.html"]+js, `\bid(?:=|\s*[:=]\s*)"([\w-]+)"`)
	asked := names(js, `getElementById\("([\w-]+)"\)|querySelector(?:All)?\(["'`+"`"+`]#([\w-]+)`)
	for id := range asked {
		if !made[id] {
			t.Errorf("a script looks for the element %q, which nothing makes", id)
		}
	}
	if len(asked) == 0 || len(movements) == 0 || len(usedPlain) == 0 {
		t.Error("the reading of the files found nothing")
	}

	// A section is loaded by its name.
	own := regexp.MustCompile(`var ownSections = \[([^\]]*)\]`).FindStringSubmatch(files["app.js"])
	if own == nil {
		t.Fatal("app.js has no table of sections")
	}
	for id := range names(own[1], `"([a-z]+)"`) {
		if id == "reviews" { // the other view of Tasks
			id = "tasks"
		}
		for _, kind := range []string{".js", ".css"} {
			if files["console-"+id+kind] == "" {
				t.Errorf("the section %s has no console-%s%s", id, id, kind)
			}
		}
	}
}
