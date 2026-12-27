package web_test

import (
	"io/fs"
	"path"
	"regexp"
	"strings"
	"testing"

	"github.com/evanw/esbuild/pkg/api"

	"github.com/Zen1th53/marshal/internal/web"
)

// TestPageHoldsTogether reads the page without a browser: every script parses,
// every file and every name one part takes from another is there, and every
// element the frame's script asks for is in the page.
func TestPageHoldsTogether(t *testing.T) {
	files := map[string]string{}
	nodes := web.New().Describe().Nodes
	err := fs.WalkDir(nodes, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		switch path.Ext(name) {
		case ".js", ".css", ".html", ".svg":
			data, err := fs.ReadFile(nodes, name)
			if err != nil {
				return err
			}
			files["/"+path.Base(name)] = string(data)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	html := files["/index.html"]
	for _, m := range regexp.MustCompile(`(?:href|src)="(/[^"]+)"`).FindAllStringSubmatch(html, -1) {
		if files[m[1]] == "" {
			t.Errorf("index.html asks for %s, which is not there", m[1])
		}
	}
	for _, m := range regexp.MustCompile(`\$\("([a-z-]+)"\)|(?:show|setText)\("([a-z-]+)"`).FindAllStringSubmatch(files["/app.js"], -1) {
		if id := m[1] + m[2]; !strings.Contains(html, `id="`+id+`"`) {
			t.Errorf("app.js asks for the element %q, which is not in index.html", id)
		}
	}
	for name, text := range files {
		if path.Ext(name) == ".html" || path.Ext(name) == ".svg" {
			continue
		}
		for _, m := range regexp.MustCompile(`"\.?(/(?:console|app)[a-z-]*\.(?:js|css))"`).FindAllStringSubmatch(text, -1) {
			if files[m[1]] == "" {
				t.Errorf("%s asks for %s, which is not there", name, m[1])
			}
		}
		loader := api.LoaderJS
		if path.Ext(name) == ".css" {
			loader = api.LoaderCSS
		}
		result := api.Build(api.BuildOptions{
			Stdin: &api.StdinOptions{Contents: text, Sourcefile: name, Loader: loader}, Bundle: true, Format: api.FormatESModule,
			Plugins: []api.Plugin{{Name: "page", Setup: func(b api.PluginBuild) {
				b.OnResolve(api.OnResolveOptions{Filter: `\.(js|css)$`}, func(a api.OnResolveArgs) (api.OnResolveResult, error) {
					return api.OnResolveResult{Path: "/" + path.Base(a.Path), Namespace: "page"}, nil
				})
				b.OnLoad(api.OnLoadOptions{Filter: `.*`, Namespace: "page"}, func(a api.OnLoadArgs) (api.OnLoadResult, error) {
					text := files[a.Path]
					return api.OnLoadResult{Contents: &text, Loader: api.LoaderDefault}, nil
				})
			}}},
		})
		for _, m := range append(result.Errors, result.Warnings...) {
			at := name
			if m.Location != nil {
				at = m.Location.File + ": " + m.Location.LineText
			}
			t.Errorf("%s: %s", at, m.Text)
		}
	}
}

func TestConversationHeadingFocus(t *testing.T) {
	style, err := fs.ReadFile(web.New().Describe().Nodes, "shell/app.css")
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`#console-lead:focus[^{}]*\{[^}]*outline:\s*none`).Match(style) {
		t.Error("the conversation heading inherits the blue outline of interactive controls")
	}
}

func TestNarrowHeadings(t *testing.T) {
	style, err := fs.ReadFile(web.New().Describe().Nodes, "shell/console-nav.css")
	if err != nil {
		t.Fatal(err)
	}
	if regexp.MustCompile(`(\.cv h1|\.ca-title|#console-lead)[^{]*\{[^}]*(padding|margin)-left:`).Match(style) {
		t.Error("the phone menu indents the heading alone")
	}
}
