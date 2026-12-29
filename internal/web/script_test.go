package web_test

import (
	"io/fs"
	"os"
	"path"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dop251/goja"
	"github.com/evanw/esbuild/pkg/api"

	"github.com/Zen1th53/marshal/internal/web"
)

// browser runs the page's own scripts on a page that is not drawn. It finds a
// script that breaks, and what a section says and sends; not how it looks.
type browser struct {
	t     *testing.T
	files map[string]string
	js    *goja.Runtime
	late  string    // scripts stand still until arrive lets one in: "newest" or "oldest" first
	first string    // runs in whole before the page itself does
	held  time.Time // the time by the page's clock while it is drawn
}

func newBrowser(t *testing.T) *browser {
	t.Helper()
	b := &browser{t: t, files: map[string]string{}, js: goja.New()}
	nodes := web.New().Describe().Nodes
	if err := fs.WalkDir(nodes, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || path.Ext(name) != ".js" {
			return err
		}
		data, err := fs.ReadFile(nodes, name)
		b.files["/"+path.Base(name)] = string(data)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	dom, err := os.ReadFile("testdata/dom.js")
	if err != nil {
		t.Fatal(err)
	}
	b.js.SetTimeSource(func() time.Time {
		if b.held.IsZero() {
			return time.Now()
		}
		return b.held
	})
	b.program(string(dom))
	// What a script loads later on does not come here.
	b.run("globalThis.bring = () => new Promise(() => {})")
	return b
}

// script loads page scripts as the page does: plain ones, one after another.
func (b *browser) script(names ...string) {
	b.t.Helper()
	for _, name := range names {
		b.program(b.build(b.files["/"+name], api.FormatDefault, false))
	}
}

// module puts what a page module exports under a name.
func (b *browser) module(as, name string) {
	b.t.Helper()
	b.program(b.build("import * as m from '/"+name+"'; globalThis."+as+" = m;", api.FormatIIFE, true))
}

// The scripts of the page are the same in every test, so each is built and read once.
var built, read sync.Map

func once[T any](of *sync.Map, key any, make func() T) T {
	one, _ := of.LoadOrStore(key, sync.OnceValue(make))
	return one.(func() T)()
}

func (b *browser) build(text string, format api.Format, bundle bool) string {
	b.t.Helper()
	type script struct {
		text   string
		format api.Format
		bundle bool
	}
	out := once(&built, script{text, format, bundle}, func() api.BuildResult { return b.buildNow(text, format, bundle) })
	if len(out.Errors) > 0 {
		b.t.Fatalf("%v", out.Errors)
	}
	return strings.ReplaceAll(string(out.OutputFiles[0].Contents), "import(", "bring(")
}

func (b *browser) buildNow(text string, format api.Format, bundle bool) api.BuildResult {
	return api.Build(api.BuildOptions{
		Stdin: &api.StdinOptions{Contents: text, Loader: api.LoaderJS}, Bundle: bundle, Format: format, Target: api.ES2016,
		Plugins: []api.Plugin{{Name: "page", Setup: func(p api.PluginBuild) {
			p.OnResolve(api.OnResolveOptions{Filter: `\.js$`}, func(a api.OnResolveArgs) (api.OnResolveResult, error) {
				return api.OnResolveResult{Path: "/" + path.Base(a.Path), Namespace: "page"}, nil
			})
			p.OnLoad(api.OnLoadOptions{Filter: `.*`, Namespace: "page"}, func(a api.OnLoadArgs) (api.OnLoadResult, error) {
				text := b.files[a.Path]
				return api.OnLoadResult{Contents: &text, Loader: api.LoaderJS}, nil
			})
		}}},
	})
}

// atOnce holds the clock of the page while it is drawn. A browser does that in a moment. Here it
// can take longer, under the race detector, than the silence after which the page says that an
// engine is slow, and then a test would measure the computer.
func (b *browser) atOnce(draw func()) {
	b.t.Helper()
	b.held = time.Now()
	defer func() { b.held = time.Time{} }()
	draw()
}

// program runs a script that other tests run as well.
func (b *browser) program(text string) {
	b.t.Helper()
	type parsed struct {
		program *goja.Program
		err     error
	}
	one := once(&read, text, func() parsed { p, err := goja.Compile("", text, false); return parsed{p, err} })
	if one.err != nil {
		b.t.Fatalf("a script broke: %v", one.err)
	}
	b.carryOut(func() (goja.Value, error) { return b.js.RunProgram(one.program) })
}

func (b *browser) run(text string) goja.Value {
	b.t.Helper()
	return b.carryOut(func() (goja.Value, error) { return b.js.RunString(text) })
}

func (b *browser) carryOut(script func() (goja.Value, error)) goja.Value {
	b.t.Helper()
	// A script that never ends is a fault too. How long one takes depends on the computer,
	// so it is broken off, and named, only shortly before the whole run is.
	if last, has := b.t.Deadline(); has {
		end := time.AfterFunc(time.Until(last)*9/10, func() { b.js.Interrupt("a script does not end") })
		defer end.Stop()
	}
	v, err := script()
	if err != nil {
		b.t.Fatalf("a script broke: %v", err)
	}
	return v
}

// says evaluates to a text that has to contain all the words.
func (b *browser) says(expression string, words ...string) string {
	b.t.Helper()
	got := b.run("String(" + expression + ")").String()
	for _, w := range words {
		if !strings.Contains(got, w) {
			b.t.Errorf("%s does not say %q: %s", expression, w, got)
		}
	}
	return got
}

var notThere = regexp.MustCompile(`.{0,60}(\bundefined\b|\bNaN\b|\[object |\bnull\b).{0,40}`)

func (b *browser) calm() {
	b.t.Helper()
	if told := b.run("complaints.join('\\n')").String(); told != "" {
		b.t.Errorf("a script complained: %s", told)
	}
	// A value that is not there must not be read out.
	if odd := notThere.FindString(b.run(`document.body?.textContent || ""`).String()); odd != "" {
		b.t.Errorf("the page shows a value that is not there: %q", odd)
	}
}

const talkPage = `
  const at = {thread: document.createElement("div"), dock: document.createElement("div")};
  document.body.append(at.thread, at.dock);
  const board = {composer: {mount(box) { this.box = box; }, update(f, state) { this.box.update(state); }, dispose() {}}, draft: () => "", say: async () => ({accepted: true, message: ""}),
    provider: {post: async () => ({status: "done", text: ""}), id: () => "1", again: async () => {}}};
  const talk = mountConsoleConversation(at.thread, at.dock, board);
  const frame = turns => ({folder: "/p", console: {}, act: {tokens: {say: "x"}, sayMax: 2000}, marshal: {provider: "codex"},
    settings: {}, thread: {turns}, conversation: {id: "chat-1", facts: {generation: 1, provider: "codex", model: {current: "gpt-6-luna", options: []}, level: {current: "", options: []}, can: {stop: true}}}});
`

// TestTalkSaysWhatHappened draws the conversation while a reply runs, after it was stopped,
// and while Marshal is gone.
func TestTalkSaysWhatHappened(t *testing.T) {
	b := newBrowser(t)
	b.module("consoleNames", "console-engines.js")
	b.script("console-marks.js", "console-ask.js", "console-particles.js", "console-living.js", "console-level.js", "console-thread-turn.js", "console-reading.js", "console-thread.js",
		"console-composer.js", "console-provider.js", "console-conversation.js")
	b.run(talkPage)

	// A reply on its way is not unknown, and a link shows its words.
	b.run(`talk.update(frame([{id: "t1", state: "streaming", prompt: "Hello", blocks: [{id: "b1", kind: "text", state: "streaming",
		text: "See [hello.txt](/home/a/hello.txt) and [the page](https://example.org/x)."}]}]))`)
	if got := b.says(`at.thread.textContent`, "See hello.txt and the page."); strings.Contains(got, "unknown") {
		t.Errorf("a running reply is unknown: %s", got)
	}
	b.run(`at.thread.querySelector(".ct-path").click()`)
	b.says(`copied + " " + at.thread.querySelector(".ct-link").getAttribute("href")`, "/home/a/hello.txt https://example.org/x")

	// Nothing that is not known stands beside the box.
	if got := b.says(`at.dock.textContent`); strings.Contains(got, "?") {
		t.Errorf("the box shows a question mark: %s", got)
	}
	b.says(`at.dock.textContent`, "6 Luna")
	b.run(`consoleNames.learnModels([{id: "gpt-6-luna", name: "6 Luna"}])`)

	// The end of a reply that was stopped, with the one name of its model.
	b.run(`talk.update(frame([{id: "t1", state: "interrupted", cut: "Stopped by you", prompt: "Hello", engine: "codex", model: "gpt-6-luna", blocks: []}]))`)
	b.says(`at.thread.querySelectorAll(".ct-time").at(-1).textContent`, "Stopped by you", "Codex / 6 Luna")

	// Marshal is gone: the page says so, and is there again afterwards.
	b.run(`talk.update(null)`)
	b.says(`at.dock.textContent`, "Not connected to Marshal")
	b.run(`talk.update(frame([]))`)
	b.calm()
}
